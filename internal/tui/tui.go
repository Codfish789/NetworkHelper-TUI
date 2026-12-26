package tui

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/Codfish789/NetworkHelper-TUI/internal/buildinfo"
	"github.com/Codfish789/NetworkHelper-TUI/internal/client"
	"github.com/Codfish789/NetworkHelper-TUI/internal/i18n"
	"github.com/Codfish789/NetworkHelper-TUI/internal/termutil"
	"github.com/Codfish789/NetworkHelper-TUI/internal/webui"
)

const maxRuleImportBytes = 2 * 1024 * 1024

type scanLine struct {
	text string
	ok   bool
	err  error
}

// App drives the interactive terminal UI controlling NetworkHelper-Core via API v1.
type App struct {
	in                  io.Reader
	out                 io.Writer
	cliMu               sync.RWMutex
	cli                 *client.Client
	cliProvider         *client.Provider
	ownsProvider        bool
	injectedClient      bool
	web                 *webui.Server
	webCfgPath          string
	lang                i18n.Lang
	coreBin             string
	coreIPC             string
	coreIPCExplicit     bool
	dataDir             string
	dataDirExplicit     bool
	persistCore         bool
	onPersistCoreChange func(ctx context.Context, enabled bool) error
	corePersistStatusFn func(ctx context.Context) *webui.CorePersistStatus

	linesOnce sync.Once
	lineCh    chan scanLine
	readErrMu sync.Mutex
	readErr   error
}

// Options configures an interactive TUI session.
type Options struct {
	In                   io.Reader
	Out                  io.Writer
	Client               *client.Client
	ClientProvider       *client.Provider
	Lang                 i18n.Lang
	CoreBinary           string
	CoreIPC              string
	CoreIPCExplicit      bool
	DataDir              string
	DataDirExplicit      bool
	PersistCore          bool
	OnPersistCoreChange  func(ctx context.Context, enabled bool) error
	CorePersistStatusFn  func(ctx context.Context) *webui.CorePersistStatus
	WebUIListen          string
	WebUIConfig          *webui.Config
	WebUIPersistedConfig *webui.Config
	WebUIConfigPath      string
}

// New constructs an interactive TUI App.
func New(opts Options) *App {
	in := opts.In
	if in == nil {
		in = os.Stdin
	}
	out := opts.Out
	if out == nil {
		out = os.Stdout
	}

	webCfg := webui.DefaultConfig()
	if opts.WebUIConfig != nil {
		webCfg = webui.NormalizeConfig(*opts.WebUIConfig)
	} else if strings.TrimSpace(opts.WebUIListen) != "" {
		webCfg.Listen = strings.TrimSpace(opts.WebUIListen)
	}
	webCfgPath := strings.TrimSpace(opts.WebUIConfigPath)
	if webCfgPath == "" && strings.TrimSpace(opts.DataDir) != "" {
		webCfgPath = filepath.Join(opts.DataDir, "webui.json")
	}

	cliProv := opts.ClientProvider
	ownsProv := false
	if opts.Client == nil && cliProv == nil {
		cliProv = client.NewProvider(client.Config{
			IPCPath:  opts.CoreIPC,
			DataDir:  opts.DataDir,
			Language: string(opts.Lang),
		})
		ownsProv = true
	}

	persistCore := opts.PersistCore || webCfg.PersistCore
	if opts.WebUIPersistedConfig != nil && opts.WebUIPersistedConfig.PersistCore {
		persistCore = true
	}

	app := &App{
		in:                  in,
		out:                 out,
		cli:                 opts.Client,
		cliProvider:         cliProv,
		ownsProvider:        ownsProv,
		injectedClient:      opts.Client != nil && opts.ClientProvider == nil,
		webCfgPath:          webCfgPath,
		lang:                opts.Lang,
		coreBin:             opts.CoreBinary,
		coreIPC:             opts.CoreIPC,
		coreIPCExplicit:     opts.CoreIPCExplicit,
		dataDir:             opts.DataDir,
		dataDirExplicit:     opts.DataDirExplicit,
		persistCore:         persistCore,
		onPersistCoreChange: opts.OnPersistCoreChange,
		corePersistStatusFn: opts.CorePersistStatusFn,
	}
	app.web = webui.NewServer(webui.Options{
		Listen:             webCfg.Listen,
		BasePath:           webCfg.BasePath,
		AllowLAN:           webCfg.AllowLAN,
		TrustProxy:         webCfg.TrustProxy,
		RequireAuth:        webCfg.RequireAuth,
		Token:              webCfg.Token,
		TLSCertFile:        webCfg.TLSCertFile,
		TLSKeyFile:         webCfg.TLSKeyFile,
		PersistCore:        persistCore,
		AutoCheckUpdates:   webCfg.AutoCheckUpdates,
		CoreBinary:         opts.CoreBinary,
		DataDir:            opts.DataDir,
		CoreIPC:            opts.CoreIPC,
		ConfigPath:         webCfgPath,
		PersistedConfig:    opts.WebUIPersistedConfig,
		Client:             opts.Client,
		ClientProvider:     app.currentClient,
		OnCoreUnauthorized: app.refreshClient,
		OnPersistCoreChange: func(ctx context.Context, enabled bool) error {
			app.persistCore = enabled
			if app.onPersistCoreChange != nil {
				return app.onPersistCoreChange(ctx, enabled)
			}
			return nil
		},
		CorePersistStatusFn: opts.CorePersistStatusFn,
	})
	return app
}

func (a *App) startLineReader(ctx context.Context) {
	a.linesOnce.Do(func() {
		ch := make(chan scanLine, 1)
		a.lineCh = ch
		go func() {
			defer close(ch)
			sc := bufio.NewScanner(a.in)
			sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
			for sc.Scan() {
				item := scanLine{text: strings.TrimSpace(sc.Text()), ok: true}
				select {
				case ch <- item:
				case <-ctx.Done():
					return
				}
			}
			if err := sc.Err(); err != nil {
				select {
				case ch <- scanLine{ok: false, err: err}:
				case <-ctx.Done():
				}
			}
		}()
	})
}

func (a *App) setReadErr(err error) {
	if err == nil {
		return
	}
	a.readErrMu.Lock()
	if a.readErr == nil {
		a.readErr = err
	}
	a.readErrMu.Unlock()
}

func (a *App) inputErr() error {
	a.readErrMu.Lock()
	defer a.readErrMu.Unlock()
	return a.readErr
}

func (a *App) currentClient() *client.Client {
	if a.cliProvider != nil {
		if c := a.cliProvider.Current(); c != nil {
			return c
		}
	}
	a.cliMu.RLock()
	c := a.cli
	a.cliMu.RUnlock()
	if c != nil {
		return c
	}
	// Defensive fallback if an external provider was already closed so Run() never panics on nil client.
	fallback := client.New(client.Config{IPCPath: a.coreIPC, DataDir: a.dataDir, Language: string(a.lang)})
	a.cliMu.Lock()
	if a.cli == nil {
		a.cli = fallback
	} else {
		fallback.Close()
	}
	c = a.cli
	a.cliMu.Unlock()
	return c
}

func (a *App) refreshClient() {
	if a.cliProvider != nil {
		a.cliProvider.Refresh()
		return
	}
	if a.injectedClient {
		// Preserve an explicitly injected *client.Client instead of replacing it with an
		// auto-discovered default endpoint (e.g., 127.0.0.1:35566).
		return
	}
	next := client.New(client.Config{IPCPath: a.coreIPC, DataDir: a.dataDir, Language: string(a.lang)})
	a.cliMu.Lock()
	old := a.cli
	a.cli = next
	a.cliMu.Unlock()
	if old != nil {
		old.Close()
	}
}

func (a *App) setClientLanguage(lang string) {
	if a.cliProvider != nil {
		a.cliProvider.SetLanguage(lang)
		return
	}
	if c := a.currentClient(); c != nil {
		c.SetLanguage(lang)
	}
}

func (a *App) printOpFailed(err error) {
	if err == nil {
		return
	}
	fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", sanitizeTerminalText(err.Error())))
}

// Run executes the main TUI menu loop until the user quits, context is canceled, or input reaches EOF.
func (a *App) Run(ctx context.Context) error {
	defer func() {
		_ = a.web.Stop()
		if a.ownsProvider && a.cliProvider != nil {
			a.cliProvider.Close()
		}
	}()
	a.startLineReader(ctx)

	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		snap, err := a.currentClient().Snapshot(ctx)
		a.renderDashboard(snap, err)

		choice, ok := a.prompt(ctx, i18n.T(a.lang, "prompt_choice"))
		if !ok {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return a.inputErr()
		}
		switch strings.ToLower(strings.TrimSpace(choice)) {
		case "1":
			a.menuRules(ctx)
		case "2":
			a.runProbeOrPreview(ctx, false)
		case "3":
			a.runProbeOrPreview(ctx, true)
		case "4":
			a.showLastResults(ctx)
		case "5":
			a.menuScheduler(ctx)
		case "6":
			a.runResolverBench(ctx)
		case "7":
			a.runHealthCheck(ctx)
		case "8":
			a.menuRestore(ctx)
		case "9":
			a.menuProxyAndCA(ctx)
		case "0":
			a.menuCoreAndService(ctx)
		case "m":
			a.menuModes(ctx)
		case "h":
			a.menuHostsManual(ctx)
		case "s":
			a.menuSubscriptions(ctx)
		case "u":
			a.menuIPAutoUpdate(ctx)
		case "d":
			a.showDoctor(ctx)
		case "l":
			a.showLogs(ctx)
		case "a":
			a.showAuditLogs(ctx)
		case "n", "dns":
			a.menuLocalDNS(ctx)
		case "o", "net", "iface":
			a.menuOutboundInterface(ctx)
		case "t", "traffic":
			a.menuProxyStats(ctx)
		case "e", "alerts":
			a.menuAlerts(ctx)
		case "w":
			a.menuWebUI(ctx)
		case "v", "update":
			a.menuUpdate(ctx)
		case "b", "bundle", "support-bundle":
			a.showSupportBundle(ctx)
		case "g":
			a.lang = i18n.Next(a.lang)
			a.setClientLanguage(string(a.lang))
			if snap.ConfigVersion > 0 {
				_, _ = a.currentClient().PatchConfig(ctx, map[string]any{
					"expectedVersion": snap.ConfigVersion,
					"language":        string(a.lang),
				})
			}
			info := i18n.Info(a.lang)
			fmt.Fprintln(a.out, i18n.T(a.lang, "lang_switched", info.NativeName, string(info.Code)))
		case "r", "":
			continue
		case "q", "quit", "exit":
			return nil
		default:
			fmt.Fprintln(a.out, i18n.T(a.lang, "unknown_choice", sanitizeTerminalText(choice)))
		}
	}
}

func (a *App) renderDashboard(snap client.Snapshot, err error) {
	line := strings.Repeat("═", 68)
	sep := strings.Repeat("─", 68)
	fmt.Fprintf(a.out, "\n%s\n  %s %s\n%s\n", line, i18n.T(a.lang, "title"), buildinfo.Version, line)

	if err != nil {
		fmt.Fprintf(a.out, "  %-16s: %s (%s)\n", i18n.T(a.lang, "core_status"), i18n.T(a.lang, "disconnected"), sanitizeTerminalText(a.currentClient().EndpointSummary()))
		fmt.Fprintf(a.out, "  Hint            : %s\n", i18n.T(a.lang, "no_core_hint"))
		if hint := a.currentClient().MissingSecretHint(); hint != "" {
			fmt.Fprintf(a.out, "  Secret Hint     : %s\n", sanitizeTerminalText(hint))
		}
	} else {
		enabled := 0
		for _, r := range snap.Rules {
			if r.Enabled {
				enabled++
			}
		}
		hostsPerm := i18n.T(a.lang, "readonly")
		if snap.Hosts.Writable {
			hostsPerm = i18n.T(a.lang, "writable")
		}
		proxyState := i18n.T(a.lang, "stopped")
		if snap.Proxy.Running {
			proxyState = fmt.Sprintf("%s (%s, SNI=%s)", i18n.T(a.lang, "running"), sanitizeTerminalText(snap.Proxy.Listen), sanitizeTerminalText(snap.DisplayProxySNIMode()))
		} else if sni := snap.ConfiguredProxySNIMode(); sni != "" {
			proxyState = fmt.Sprintf("%s (SNI=%s)", i18n.T(a.lang, "stopped"), sanitizeTerminalText(sni))
		}
		if snap.Proxy.RestartRequired {
			proxyState += " [restart required]"
		}
		schedState := i18n.T(a.lang, "stopped")
		if snap.Scheduler.Running {
			schedState = fmt.Sprintf("%s (runs=%d)", i18n.T(a.lang, "running"), snap.Scheduler.RunCount)
		}
		ipUpState := i18n.T(a.lang, "stopped")
		if snap.IPAutoUpdate.Running {
			ipUpState = fmt.Sprintf("%s (%d/%ds, every %ds, total=%d)", i18n.T(a.lang, "running"), snap.IPAutoUpdate.AttemptsPerInterval, snap.IPAutoUpdate.IntervalSec, snap.IPAutoUpdate.AttemptSpacingSec, snap.IPAutoUpdate.TotalAttempts)
		}
		speedState := i18n.T(a.lang, "stopped")
		if snap.SpeedTestSchedule.Running {
			speedState = fmt.Sprintf("%s (every %ds, runs=%d, avg=%.1f KB/s)", i18n.T(a.lang, "running"), snap.SpeedTestSchedule.IntervalSec, snap.SpeedTestSchedule.RunCount, snap.SpeedTestSchedule.LastAvgKBps)
		} else if snap.SpeedTestSchedule.RunCount > 0 {
			speedState = fmt.Sprintf("%s (runs=%d, avg=%.1f KB/s)", i18n.T(a.lang, "stopped"), snap.SpeedTestSchedule.RunCount, snap.SpeedTestSchedule.LastAvgKBps)
		}
		fmt.Fprintf(a.out, "  %-16s: %s v%s (%s/%s, mode=%s)\n", i18n.T(a.lang, "core_status"), i18n.T(a.lang, "connected"),
			sanitizeTerminalText(snap.Info.Version), sanitizeTerminalText(snap.Info.OS), sanitizeTerminalText(snap.Info.Arch), sanitizeTerminalText(snap.Info.Mode))
		fmt.Fprintf(a.out, "  %-16s: Hosts Optimize [%s] · SNI Guard [%s] (%s)\n", i18n.T(a.lang, "modes_status"),
			onOff(snap.Modes.HostsOptimize), onOff(snap.Modes.SNIGuard), sanitizeTerminalText(snap.Modes.EffectiveMode))
		fmt.Fprintf(a.out, "  %-16s: %s [%d entries · %s · mode=%s]\n", i18n.T(a.lang, "hosts_status"),
			sanitizeTerminalText(snap.Hosts.Path), snap.Hosts.EntryCount, hostsPerm, sanitizeTerminalText(snap.Hosts.Mode))
		fmt.Fprintf(a.out, "  %-16s: %d / %d (%d groups · %d subscriptions)\n", i18n.T(a.lang, "rules_status"), enabled, len(snap.Rules), len(snap.Groups), len(snap.Subscriptions))
		fmt.Fprintf(a.out, "  %-16s: %s\n", i18n.T(a.lang, "proxy_status"), proxyState)
		if snap.DNSServer.Enabled || snap.DNSServer.Running || snap.DNSServer.Listen != "" || snap.DNSServer.SystemDNSActive {
			dnsState := i18n.T(a.lang, "stopped")
			if snap.DNSServer.Running {
				sysTag := ""
				if snap.DNSServer.SystemDNSActive {
					sysTag = ", sysDNS=ON"
				}
				privTag := ""
				if snap.DNSServer.PrivateForwarded > 0 {
					privTag = fmt.Sprintf(", privFwd=%d", snap.DNSServer.PrivateForwarded)
				}
				dnsState = fmt.Sprintf("%s (%s, queries=%d, hits=%d%s%s)", i18n.T(a.lang, "running"), sanitizeTerminalText(snap.DNSServer.Listen), snap.DNSServer.Queries, snap.DNSServer.RuleHits, sysTag, privTag)
			} else if snap.DNSServer.Listen != "" {
				dnsState = fmt.Sprintf("%s (%s)", i18n.T(a.lang, "stopped"), sanitizeTerminalText(snap.DNSServer.Listen))
			}
			fmt.Fprintf(a.out, "  %-16s: %s\n", i18n.T(a.lang, "dns_status"), dnsState)
		}
		fmt.Fprintf(a.out, "  %-16s: %s\n", i18n.T(a.lang, "scheduler_status"), schedState)
		fmt.Fprintf(a.out, "  %-16s: %s\n", i18n.T(a.lang, "ipupdate_status"), ipUpState)
		fmt.Fprintf(a.out, "  %-16s: %s\n", i18n.T(a.lang, "speedtest_status"), speedState)
		if snap.Alerts.Enabled || snap.Alerts.SentCount > 0 || snap.Alerts.FailedCount > 0 {
			prov := sanitizeTerminalText(snap.Alerts.Provider)
			if prov == "" {
				prov = "webhook"
			}
			fmt.Fprintf(a.out, "  %-16s: %s (%s, sent=%d, failed=%d)\n", i18n.T(a.lang, "alerts_status"), a.onOffLabel(snap.Alerts.Enabled), prov, snap.Alerts.SentCount, snap.Alerts.FailedCount)
		}
		if iface, _ := snap.Config["outboundInterface"].(string); strings.TrimSpace(iface) != "" {
			fmt.Fprintf(a.out, "  %-16s: %s\n", i18n.T(a.lang, "outbound_status"), sanitizeTerminalText(strings.TrimSpace(iface)))
		}
		if snap.Logging.Level != "" || snap.Logging.RingCap > 0 {
			logLevel := sanitizeTerminalText(snap.Logging.Level)
			if logLevel == "" {
				logLevel = "info"
			}
			var logState string
			if snap.Logging.FileEnabled {
				logState = fmt.Sprintf("%s (file=%s, %s, ring=%d/%d)", logLevel, a.onOffLabel(true), termutil.FormatBytes(snap.Logging.FileSize), snap.Logging.RingCount, snap.Logging.RingCap)
			} else if snap.Logging.RingCap > 0 {
				logState = fmt.Sprintf("%s (file=%s, ring=%d/%d)", logLevel, a.onOffLabel(false), snap.Logging.RingCount, snap.Logging.RingCap)
			} else {
				logState = fmt.Sprintf("%s (file=%s)", logLevel, a.onOffLabel(false))
			}
			fmt.Fprintf(a.out, "  %-16s: %s\n", i18n.T(a.lang, "logging_status"), logState)
		}
	}

	if webOn, webURL := a.web.Running(); webOn {
		if strings.Contains(webURL, "#token=") {
			fmt.Fprintf(a.out, "  %-16s: %s (%s — %s)\n",
				i18n.T(a.lang, "webui_status"), i18n.T(a.lang, "running"),
				sanitizeTerminalText(redactLaunchURL(webURL)),
				i18n.T(a.lang, "webui_token_hidden_hint"))
		} else {
			fmt.Fprintf(a.out, "  %-16s: %s (%s)\n", i18n.T(a.lang, "webui_status"), i18n.T(a.lang, "running"), sanitizeTerminalText(webURL))
		}
	} else {
		fmt.Fprintf(a.out, "  %-16s: %s\n", i18n.T(a.lang, "webui_status"), i18n.T(a.lang, "stopped"))
	}
	persistEnabled, persistModeLabel := a.formatCorePersistSummary(snap, err == nil)
	fmt.Fprintf(a.out, "  %-16s: %s (%s)\n", i18n.T(a.lang, "core_persist_status"), a.onOffLabel(persistEnabled), persistModeLabel)

	fmt.Fprintf(a.out, "%s\n", sep)
	for _, k := range []string{
		"menu_rules", "menu_probe", "menu_optimize", "menu_results",
		"menu_scheduler", "menu_resolvers", "menu_health", "menu_restore",
		"menu_proxy", "menu_core",
	} {
		fmt.Fprintf(a.out, "  %s\n", i18n.T(a.lang, k))
	}
	fmt.Fprintf(a.out, "%s\n  %s\n%s\n", sep, i18n.T(a.lang, "menu_extra"), sep)
}

func (a *App) onOffLabel(v bool) string {
	if v {
		return i18n.T(a.lang, "on")
	}
	return i18n.T(a.lang, "off")
}

func onOff(v bool) string {
	if v {
		return "ON"
	}
	return "OFF"
}

func redactLaunchURL(raw string) string {
	if idx := strings.Index(raw, "#token="); idx >= 0 {
		return raw[:idx] + " [token hidden]"
	}
	return raw
}

func (a *App) promptSecret(ctx context.Context, label string) (string, bool) {
	restore, _ := disableTerminalEcho(a.in)
	if restore != nil {
		defer func() {
			restore()
			fmt.Fprintln(a.out)
		}()
	}
	return a.prompt(ctx, label)
}

func (a *App) prompt(ctx context.Context, label string) (string, bool) {
	a.startLineReader(ctx)
	fmt.Fprint(a.out, label)
	select {
	case <-ctx.Done():
		return "", false
	case item, ok := <-a.lineCh:
		if !ok {
			return "", false
		}
		if item.err != nil {
			a.setReadErr(item.err)
			return "", false
		}
		return item.text, item.ok
	}
}

func parseBoolInput(raw string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "true", "1", "y", "yes", "on":
		return true, true
	case "false", "0", "n", "no", "off":
		return false, true
	default:
		return false, false
	}
}

func sanitizeTerminalText(s string) string {
	return termutil.Sanitize(s)
}

func truncate(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	if max <= 1 {
		return "…"
	}
	return string(r[:max-1]) + "…"
}
