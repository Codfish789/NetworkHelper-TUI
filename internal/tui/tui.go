package tui

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Codfish789/NetworkHelper-TUI/internal/buildinfo"
	"github.com/Codfish789/NetworkHelper-TUI/internal/client"
	"github.com/Codfish789/NetworkHelper-TUI/internal/coremgr"
	"github.com/Codfish789/NetworkHelper-TUI/internal/i18n"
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
	in              io.Reader
	out             io.Writer
	cliMu           sync.RWMutex
	cli             *client.Client
	cliProvider     *client.Provider
	ownsProvider    bool
	web             *webui.Server
	lang            i18n.Lang
	coreBin         string
	dataDir         string
	dataDirExplicit bool

	linesOnce sync.Once
	lineCh    chan scanLine
	readErrMu sync.Mutex
	readErr   error
}

// Options configures an interactive TUI session.
type Options struct {
	In              io.Reader
	Out             io.Writer
	Client          *client.Client
	ClientProvider  *client.Provider
	Lang            i18n.Lang
	CoreBinary      string
	DataDir         string
	DataDirExplicit bool
	WebUIListen     string
	WebUIConfig     *webui.Config
	WebUIConfigPath string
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
			DataDir:  opts.DataDir,
			Language: string(opts.Lang),
		})
		ownsProv = true
	}

	app := &App{
		in:              in,
		out:             out,
		cli:             opts.Client,
		cliProvider:     cliProv,
		ownsProvider:    ownsProv,
		lang:            opts.Lang,
		coreBin:         opts.CoreBinary,
		dataDir:         opts.DataDir,
		dataDirExplicit: opts.DataDirExplicit,
	}
	app.web = webui.NewServer(webui.Options{
		Listen:         webCfg.Listen,
		AllowLAN:       webCfg.AllowLAN,
		RequireAuth:    webCfg.RequireAuth,
		Token:          webCfg.Token,
		TLSCertFile:    webCfg.TLSCertFile,
		TLSKeyFile:     webCfg.TLSKeyFile,
		ConfigPath:     webCfgPath,
		Client:         opts.Client,
		ClientProvider: app.currentClient,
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
	fallback := client.New(client.Config{DataDir: a.dataDir, Language: string(a.lang)})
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
	next := client.New(client.Config{DataDir: a.dataDir, Language: string(a.lang)})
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
		case "w":
			a.menuWebUI(ctx)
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
		fmt.Fprintf(a.out, "  %-16s: %s (%s)\n", i18n.T(a.lang, "core_status"), i18n.T(a.lang, "disconnected"), a.currentClient().EndpointSummary())
		fmt.Fprintf(a.out, "  Hint            : %s\n", i18n.T(a.lang, "no_core_hint"))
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
			proxyState = fmt.Sprintf("%s (%s, SNI=%s)", i18n.T(a.lang, "running"), snap.Proxy.Listen, snap.Proxy.SNIMode)
		}
		schedState := i18n.T(a.lang, "stopped")
		if snap.Scheduler.Running {
			schedState = fmt.Sprintf("%s (runs=%d)", i18n.T(a.lang, "running"), snap.Scheduler.RunCount)
		}
		ipUpState := i18n.T(a.lang, "stopped")
		if snap.IPAutoUpdate.Running {
			ipUpState = fmt.Sprintf("%s (%d/%ds, every %ds, total=%d)", i18n.T(a.lang, "running"), snap.IPAutoUpdate.AttemptsPerInterval, snap.IPAutoUpdate.IntervalSec, snap.IPAutoUpdate.AttemptSpacingSec, snap.IPAutoUpdate.TotalAttempts)
		}
		fmt.Fprintf(a.out, "  %-16s: %s v%s (%s/%s, mode=%s)\n", i18n.T(a.lang, "core_status"), i18n.T(a.lang, "connected"), snap.Info.Version, snap.Info.OS, snap.Info.Arch, snap.Info.Mode)
		fmt.Fprintf(a.out, "  %-16s: Hosts Optimize [%s] · SNI Guard [%s] (%s)\n", i18n.T(a.lang, "modes_status"), onOff(snap.Modes.HostsOptimize), onOff(snap.Modes.SNIGuard), snap.Modes.EffectiveMode)
		fmt.Fprintf(a.out, "  %-16s: %s [%d entries · %s · mode=%s]\n", i18n.T(a.lang, "hosts_status"), snap.Hosts.Path, snap.Hosts.EntryCount, hostsPerm, snap.Hosts.Mode)
		fmt.Fprintf(a.out, "  %-16s: %d / %d (%d groups · %d subscriptions)\n", i18n.T(a.lang, "rules_status"), enabled, len(snap.Rules), len(snap.Groups), len(snap.Subscriptions))
		fmt.Fprintf(a.out, "  %-16s: %s\n", i18n.T(a.lang, "proxy_status"), proxyState)
		fmt.Fprintf(a.out, "  %-16s: %s\n", i18n.T(a.lang, "scheduler_status"), schedState)
		fmt.Fprintf(a.out, "  %-16s: %s\n", i18n.T(a.lang, "ipupdate_status"), ipUpState)
	}

	if webOn, webURL := a.web.Running(); webOn {
		fmt.Fprintf(a.out, "  %-16s: %s (%s)\n", i18n.T(a.lang, "webui_status"), i18n.T(a.lang, "running"), webURL)
	} else {
		fmt.Fprintf(a.out, "  %-16s: %s\n", i18n.T(a.lang, "webui_status"), i18n.T(a.lang, "stopped"))
	}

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

func (a *App) menuRules(ctx context.Context) {
	for {
		resp, err := a.currentClient().ListRules(ctx)
		if err != nil {
			fmt.Fprintf(a.out, "Error listing rules: %v\n", err)
			return
		}
		fmt.Fprintf(a.out, "\n%s\n", i18n.T(a.lang, "rules_header", len(resp.Rules), resp.Version))
		for i, r := range resp.Rules {
			mark := "[ ]"
			if r.Enabled {
				mark = "[x]"
			}
			fmt.Fprintf(a.out, "  %2d) %s %-24s %-16s %s\n", i+1, mark,
				truncate(sanitizeTerminalText(r.ID), 24),
				truncate(sanitizeTerminalText(r.Group), 16),
				truncate(sanitizeTerminalText(strings.Join(r.Domains, ", ")), 38))
		}
		fmt.Fprintln(a.out, "\n"+i18n.T(a.lang, "rules_cmds"))
		cmd, ok := a.prompt(ctx, "rules> ")
		if !ok || strings.EqualFold(cmd, "b") || cmd == "" {
			return
		}
		if idx, err := strconv.Atoi(cmd); err == nil && idx >= 1 && idx <= len(resp.Rules) {
			r := resp.Rules[idx-1]
			next := !r.Enabled
			if _, err := a.currentClient().PatchRule(ctx, r.ID, client.RulePatch{Enabled: &next}); err != nil {
				fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "rules_toggle_ok", r.ID, next))
			}
			continue
		}
		switch strings.ToLower(cmd) {
		case "g":
			for i, g := range resp.Groups {
				fmt.Fprintf(a.out, "  %2d) %-20s (%d/%d)\n", i+1, g.Name, g.Enabled, g.Total)
			}
			line, ok := a.prompt(ctx, i18n.T(a.lang, "rules_group_prompt"))
			if !ok {
				return
			}
			if line == "" {
				continue
			}
			parts := strings.Fields(line)
			if len(parts) != 2 {
				continue
			}
			gi, gerr := strconv.Atoi(parts[0])
			if gerr != nil || gi < 1 || gi > len(resp.Groups) {
				continue
			}
			en, valid := parseBoolInput(parts[1])
			if !valid {
				fmt.Fprintf(a.out, "Invalid on/off value: %q\n", parts[1])
				continue
			}
			res, err := a.currentClient().ToggleGroup(ctx, resp.Groups[gi-1].Name, en)
			if err != nil {
				fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "rules_group_ok", resp.Groups[gi-1].Name, res.Changed, res.Total))
			}
		case "a":
			id, ok := a.prompt(ctx, i18n.T(a.lang, "rules_add_id"))
			if !ok {
				return
			}
			name, ok := a.prompt(ctx, i18n.T(a.lang, "rules_add_name"))
			if !ok {
				return
			}
			group, ok := a.prompt(ctx, i18n.T(a.lang, "rules_add_group"))
			if !ok {
				return
			}
			domsRaw, ok := a.prompt(ctx, i18n.T(a.lang, "rules_add_domains"))
			if !ok {
				return
			}
			if id == "" || domsRaw == "" {
				continue
			}
			var doms []string
			for _, d := range strings.Split(domsRaw, ",") {
				if t := strings.TrimSpace(d); t != "" {
					doms = append(doms, t)
				}
			}
			if _, err := a.currentClient().UpsertRule(ctx, client.Rule{
				ID: id, Name: name, Group: group, Enabled: true, Domains: doms,
			}); err != nil {
				fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "rules_saved", id))
			}
		case "d":
			id, ok := a.prompt(ctx, i18n.T(a.lang, "rules_del_prompt"))
			if !ok {
				return
			}
			if id == "" {
				continue
			}
			if _, err := a.currentClient().DeleteRule(ctx, id); err != nil {
				fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "rules_deleted", id))
			}
		case "i":
			src, ok := a.prompt(ctx, i18n.T(a.lang, "rules_import_prompt"))
			if !ok {
				return
			}
			if src == "" {
				continue
			}
			var res client.RuleImportResponse
			var ierr error
			if strings.HasPrefix(src, "http://") || strings.HasPrefix(src, "https://") {
				res, ierr = a.currentClient().ImportRules(ctx, "", src)
			} else {
				raw, rerr := readBoundedRegularFile(src, maxRuleImportBytes)
				if rerr != nil {
					fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", rerr))
					continue
				}
				res, ierr = a.currentClient().ImportRules(ctx, string(raw), "")
			}
			if ierr != nil {
				fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", ierr))
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "rules_imported", res.Imported, res.Total))
			}
		case "e":
			raw, err := a.currentClient().ExportRulesYAML(ctx)
			if err != nil {
				fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
			} else {
				fmt.Fprintf(a.out, "\n%s\n", string(raw))
			}
		}
	}
}

func readBoundedRegularFile(path string, maxBytes int64) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s must be a regular non-symlink file", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	finfo, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !finfo.Mode().IsRegular() {
		return nil, fmt.Errorf("%s must be a regular file", path)
	}
	if finfo.Size() > maxBytes {
		return nil, fmt.Errorf("%s exceeds maximum size of %d bytes", path, maxBytes)
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > maxBytes {
		return nil, fmt.Errorf("%s exceeds maximum size of %d bytes", path, maxBytes)
	}
	return raw, nil
}

func (a *App) runProbeOrPreview(ctx context.Context, withPreview bool) {
	freshStr, ok := a.prompt(ctx, i18n.T(a.lang, "probe_fresh_prompt"))
	if !ok {
		return
	}
	fresh := strings.EqualFold(freshStr, "y")
	speedStr, ok := a.prompt(ctx, i18n.T(a.lang, "probe_speed_prompt"))
	if !ok {
		return
	}
	withSpeed := strings.EqualFold(speedStr, "y")

	var job client.JobSnapshot
	var err error
	if withPreview {
		job, err = a.currentClient().StartPreview(ctx, nil, fresh, withSpeed)
	} else {
		job, err = a.currentClient().StartProbe(ctx, nil, fresh, withSpeed)
	}
	if err != nil {
		fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
		return
	}
	fmt.Fprintln(a.out, i18n.T(a.lang, "probe_started", job.Kind, job.JobID))
	final, err := a.currentClient().WaitJob(ctx, job.JobID, func(s client.JobSnapshot) {
		fmt.Fprintf(a.out, "  [%s] %d/%d %s\n", s.Phase, s.Done, s.Total, s.Message)
	})
	if err != nil {
		fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
		return
	}
	if final.Status != "completed" {
		detail := final.Message
		if final.Error != nil {
			detail = final.Error.Error()
		}
		fmt.Fprintf(a.out, "Job ended with status=%s (%s)\n", final.Status, detail)
		return
	}
	if !withPreview {
		fmt.Fprintln(a.out, i18n.T(a.lang, "probe_completed"))
		return
	}

	raw, _ := json.Marshal(final.Report)
	var plan client.ApplyPlan
	if json.Unmarshal(raw, &plan) != nil || plan.PlanID == "" {
		return
	}
	fmt.Fprintf(a.out, "\n%s\n", i18n.T(a.lang, "preview_header", plan.PlanID, plan.ExpiresAt.Format(time.RFC3339)))
	fmt.Fprintln(a.out, i18n.T(a.lang, "preview_summary", plan.Summary.Added, plan.Summary.Replaced, plan.Summary.Removed, plan.Summary.Unchanged))
	for _, ch := range plan.Changes {
		if ch.Action == "unchanged" {
			continue
		}
		fmt.Fprintf(a.out, "  [%-7s] %-36s %s -> %s\n", ch.Action, truncate(ch.Domain, 36), ch.OldIP, ch.NewIP)
	}
	confirm, ok := a.prompt(ctx, i18n.T(a.lang, "confirm_commit"))
	if !ok {
		return
	}
	if strings.EqualFold(confirm, "y") {
		out, err := a.currentClient().CommitPreview(ctx, plan.PlanID)
		if err != nil {
			fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
		} else {
			fmt.Fprintln(a.out, i18n.T(a.lang, "preview_committed", out.EntryCount, out.Flush.Status, out.Flush.Successes, out.Flush.Attempts))
		}
	} else {
		fmt.Fprintln(a.out, i18n.T(a.lang, "canceled"))
	}
}

func (a *App) showLastResults(ctx context.Context) {
	snap, err := a.currentClient().Snapshot(ctx)
	if err != nil {
		fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
		return
	}
	fmt.Fprintf(a.out, "\n%s\n", i18n.T(a.lang, "results_header", len(snap.LastResults)))
	for _, r := range snap.LastResults {
		fmt.Fprintf(a.out, "  %-24s %-11s %-18s %6.1fms  %s\n",
			truncate(sanitizeTerminalText(r.RuleName), 24), sanitizeTerminalText(r.Status), truncate(sanitizeTerminalText(r.SelectedIP), 18), r.BestLatencyMs, truncate(sanitizeTerminalText(r.Reason), 40))
	}
}

func (a *App) menuScheduler(ctx context.Context) {
	snap, err := a.currentClient().Snapshot(ctx)
	if err != nil {
		fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
		return
	}
	sc := snap.Scheduler
	fmt.Fprintf(a.out, "\n%s\n", i18n.T(a.lang, "scheduler_header", sc.Running, sc.RefreshIntervalSec, sc.HealthCheckSec, sc.RunCount))
	fmt.Fprintln(a.out, i18n.T(a.lang, "scheduler_menu"))
	c, ok := a.prompt(ctx, "scheduler> ")
	if !ok {
		return
	}
	switch c {
	case "1":
		if _, err := a.currentClient().SchedulerStart(ctx, nil, nil); err != nil {
			fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
		} else {
			fmt.Fprintln(a.out, i18n.T(a.lang, "scheduler_started"))
		}
	case "2":
		if _, err := a.currentClient().SchedulerStop(ctx); err != nil {
			fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
		} else {
			fmt.Fprintln(a.out, i18n.T(a.lang, "scheduler_stopped"))
		}
	}
}

func (a *App) runResolverBench(ctx context.Context) {
	dom, ok := a.prompt(ctx, i18n.T(a.lang, "resolver_prompt"))
	if !ok {
		return
	}
	if dom == "" {
		dom = "store.steampowered.com"
	}
	job, err := a.currentClient().StartResolverBench(ctx, dom)
	if err != nil {
		fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
		return
	}
	final, err := a.currentClient().WaitJob(ctx, job.JobID, nil)
	if err != nil {
		fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
		return
	}
	if final.Status != "completed" {
		detail := final.Message
		if final.Error != nil {
			detail = final.Error.Error()
		}
		fmt.Fprintf(a.out, "Job ended with status=%s (%s)\n", sanitizeTerminalText(final.Status), sanitizeTerminalText(detail))
		return
	}
	raw, _ := json.Marshal(final.Report)
	var list []client.ResolverNodeResult
	_ = json.Unmarshal(raw, &list)
	fmt.Fprintf(a.out, "\n%s\n", i18n.T(a.lang, "resolver_header", sanitizeTerminalText(dom)))
	for _, r := range list {
		st := "OK"
		if !r.Success {
			st = "FAIL"
		}
		fmt.Fprintf(a.out, "  [%-4s] %-18s %-6s %6.1fms  %s\n", st,
			truncate(sanitizeTerminalText(r.Name), 18),
			strings.ToUpper(sanitizeTerminalText(r.Type)),
			r.LatencyMs,
			truncate(sanitizeTerminalText(strings.Join(r.IPs, ", ")+r.Error), 36))
	}
}

func (a *App) runHealthCheck(ctx context.Context) {
	job, err := a.currentClient().StartHealthCheck(ctx)
	if err != nil {
		fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
		return
	}
	final, err := a.currentClient().WaitJob(ctx, job.JobID, nil)
	if err != nil {
		fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
		return
	}
	if final.Status != "completed" {
		detail := final.Message
		if final.Error != nil {
			detail = final.Error.Error()
		}
		fmt.Fprintf(a.out, "Job ended with status=%s (%s)\n", sanitizeTerminalText(final.Status), sanitizeTerminalText(detail))
		return
	}
	raw, _ := json.Marshal(final.Report)
	var rep client.HealthReport
	_ = json.Unmarshal(raw, &rep)
	fmt.Fprintf(a.out, "\n%s\n", i18n.T(a.lang, "health_header", rep.Healthy, rep.Total))
	for _, it := range rep.Items {
		st := "OK"
		if !it.Healthy {
			st = "BAD"
		}
		fmt.Fprintf(a.out, "  [%-3s] %-34s %-16s %6.1fms %s\n", st,
			truncate(sanitizeTerminalText(it.Domain), 34),
			sanitizeTerminalText(it.IP),
			it.LatencyMs,
			sanitizeTerminalText(it.Error))
	}
}

func (a *App) menuRestore(ctx context.Context) {
	fmt.Fprintf(a.out, "\n%s\n", i18n.T(a.lang, "restore_menu"))
	c, ok := a.prompt(ctx, "restore> ")
	if !ok {
		return
	}
	switch c {
	case "1", "2":
		out, err := a.currentClient().RestoreHosts(ctx, c == "2")
		if err != nil {
			fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
		} else {
			fmt.Fprintln(a.out, i18n.T(a.lang, "restore_done", out.Flush.Status))
		}
	case "3":
		backups, err := a.currentClient().HostsBackups(ctx)
		if err != nil {
			fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
			return
		}
		if len(backups) == 0 {
			fmt.Fprintln(a.out, i18n.T(a.lang, "backups_empty"))
			return
		}
		for i, b := range backups {
			fmt.Fprintf(a.out, "  %2d) %-28s %6d B  %s\n", i+1, b.ID, b.SizeBytes, b.CreatedAt.Format(time.RFC3339))
		}
		pick, ok := a.prompt(ctx, i18n.T(a.lang, "backups_pick_prompt"))
		if !ok || pick == "" {
			return
		}
		id := pick
		if idx, err := strconv.Atoi(pick); err == nil && idx >= 1 && idx <= len(backups) {
			id = backups[idx-1].ID
		}
		out, err := a.currentClient().RestoreBackupByID(ctx, id)
		if err != nil {
			fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
		} else {
			fmt.Fprintln(a.out, i18n.T(a.lang, "restore_done", out.Flush.Status))
		}
	}
}

func (a *App) menuProxyAndCA(ctx context.Context) {
	snap, err := a.currentClient().Snapshot(ctx)
	if err != nil {
		fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
		return
	}
	fmt.Fprintf(a.out, "\n%s\n", i18n.T(a.lang, "proxy_header", snap.Proxy.Running, snap.Proxy.Listen, snap.Proxy.SNIMode))
	fmt.Fprintln(a.out, i18n.T(a.lang, "ca_header", snap.CA.Exists, snap.CA.SystemTrusted, snap.CA.CertPath))
	fmt.Fprintln(a.out, i18n.T(a.lang, "proxy_menu_1"))
	fmt.Fprintln(a.out, i18n.T(a.lang, "proxy_menu_2"))
	fmt.Fprintln(a.out, i18n.T(a.lang, "proxy_menu_3"))
	c, ok := a.prompt(ctx, "proxy> ")
	if !ok {
		return
	}
	switch c {
	case "1":
		_, err = a.currentClient().ProxyStart(ctx)
	case "2":
		_, err = a.currentClient().ProxyStop(ctx)
	case "3":
		_, err = a.currentClient().ProxyRestart(ctx)
	case "4":
		_, err = a.currentClient().CAInit(ctx)
	case "5":
		_, err = a.currentClient().CAInstall(ctx)
	case "6":
		_, err = a.currentClient().CARemove(ctx)
	case "7":
		_, err = a.currentClient().RedirectInstall(ctx)
	case "8":
		_, err = a.currentClient().RedirectRemove(ctx)
	case "9":
		_, err = a.currentClient().CARotate(ctx, true)
	default:
		return
	}
	if err != nil {
		fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
	} else {
		fmt.Fprintln(a.out, i18n.T(a.lang, "op_succeeded"))
	}
}

func (a *App) menuCoreAndService(ctx context.Context) {
	svc := coremgr.StatusService(ctx)
	fmt.Fprintf(a.out, "\n%s\n", i18n.T(a.lang, "core_header", svc.Platform, svc.Manager))
	fmt.Fprintln(a.out, i18n.T(a.lang, "core_svc_line", svc.Installed, svc.Running, svc.Detail))
	fmt.Fprintln(a.out, i18n.T(a.lang, "core_menu_1"))
	fmt.Fprintln(a.out, i18n.T(a.lang, "core_menu_2"))
	c, ok := a.prompt(ctx, "core> ")
	if !ok {
		return
	}
	switch c {
	case "1":
		pid, err := coremgr.StartDetached(coremgr.LaunchOptions{CoreBinary: a.coreBin, DataDir: a.dataDir})
		if err != nil {
			fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
		} else {
			fmt.Fprintln(a.out, i18n.T(a.lang, "core_started", pid))
			a.refreshClient()
		}
	case "2":
		if err := a.currentClient().ShutdownCore(ctx); err != nil {
			fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
		} else {
			fmt.Fprintln(a.out, i18n.T(a.lang, "core_stopped"))
		}
	case "3":
		svcDataDir := ""
		if a.dataDirExplicit {
			svcDataDir = a.dataDir
		}
		st, err := coremgr.InstallService(ctx, coremgr.LaunchOptions{CoreBinary: a.coreBin, DataDir: svcDataDir})
		if err != nil {
			fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
		} else {
			fmt.Fprintln(a.out, i18n.T(a.lang, "svc_installed", st.UnitPath, st.Running))
			a.refreshClient()
		}
	case "4":
		if _, err := coremgr.UninstallService(ctx); err != nil {
			fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
		} else {
			fmt.Fprintln(a.out, i18n.T(a.lang, "svc_removed"))
		}
	}
}

func (a *App) showDoctor(ctx context.Context) {
	rep, err := a.currentClient().Doctor(ctx)
	if err != nil {
		fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
		return
	}
	fmt.Fprintf(a.out, "\n%s\n", i18n.T(a.lang, "doctor_header", rep.Problems, rep.Warnings))
	for _, it := range rep.Items {
		fmt.Fprintf(a.out, "  [%-4s] %-22s %s\n", strings.ToUpper(sanitizeTerminalText(it.Status)), sanitizeTerminalText(it.Name), sanitizeTerminalText(it.Detail))
		if it.Hint != "" {
			fmt.Fprintf(a.out, "         -> %s\n", sanitizeTerminalText(it.Hint))
		}
	}
}

func (a *App) showLogs(ctx context.Context) {
	list, err := a.currentClient().Logs(ctx, "", 30)
	if err != nil {
		fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
		return
	}
	fmt.Fprintf(a.out, "\n%s\n", i18n.T(a.lang, "logs_header", len(list)))
	for _, l := range list {
		fmt.Fprintf(a.out, "  %s [%-5s] %s: %s\n", l.Timestamp.Format("15:04:05"), strings.ToUpper(sanitizeTerminalText(l.Level)), sanitizeTerminalText(l.Component), sanitizeTerminalText(l.Message))
	}
}

func (a *App) showAuditLogs(ctx context.Context) {
	entries, err := a.currentClient().AuditLogs(ctx, 30)
	if err != nil {
		fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
		return
	}
	fmt.Fprintf(a.out, "\n%s\n", i18n.T(a.lang, "audit_header", len(entries)))
	if len(entries) == 0 {
		fmt.Fprintln(a.out, i18n.T(a.lang, "audit_empty"))
		return
	}
	for _, e := range entries {
		fmt.Fprintf(a.out, "  %s [%-8s] %-16s actor=%-8s %s\n",
			e.Timestamp.Format("2006-01-02 15:04:05"),
			sanitizeTerminalText(e.Outcome),
			sanitizeTerminalText(e.Action),
			sanitizeTerminalText(e.Actor),
			sanitizeTerminalText(e.Detail))
	}
}

func (a *App) menuModes(ctx context.Context) {
	snap, err := a.currentClient().Snapshot(ctx)
	if err != nil {
		fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
		return
	}
	m := snap.Modes
	fmt.Fprintf(a.out, "\n%s\n", i18n.T(a.lang, "modes_header", m.EffectiveMode))
	fmt.Fprintln(a.out, i18n.T(a.lang, "modes_ho_line", a.onOffLabel(m.HostsOptimize)))
	fmt.Fprintln(a.out, i18n.T(a.lang, "modes_sg_line", a.onOffLabel(m.SNIGuard)))
	fmt.Fprintln(a.out, i18n.T(a.lang, "modes_menu_1"))
	fmt.Fprintln(a.out, i18n.T(a.lang, "modes_menu_2"))
	fmt.Fprintln(a.out, i18n.T(a.lang, "modes_menu_3"))
	c, ok := a.prompt(ctx, "modes> ")
	if !ok {
		return
	}
	var ho, sg bool
	switch c {
	case "1":
		ho, sg = !m.HostsOptimize, m.SNIGuard
	case "2":
		ho, sg = m.HostsOptimize, !m.SNIGuard
	case "3":
		ho, sg = true, false
	case "4":
		ho, sg = false, true
	case "5":
		ho, sg = true, true
	default:
		return
	}
	if _, err := a.currentClient().PatchConfig(ctx, map[string]any{
		"expectedVersion": snap.ConfigVersion,
		"hostsOptimize":   ho,
		"sniGuard":        sg,
	}); err != nil {
		fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
	} else {
		fmt.Fprintln(a.out, i18n.T(a.lang, "modes_updated", a.onOffLabel(ho), a.onOffLabel(sg)))
	}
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

func (a *App) menuSubscriptions(ctx context.Context) {
	for {
		resp, err := a.currentClient().ListSubscriptions(ctx)
		if err != nil {
			fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
			return
		}
		fmt.Fprintf(a.out, "\n%s\n", i18n.T(a.lang, "subs_header", len(resp.Subscriptions), resp.Version))
		for i, s := range resp.Subscriptions {
			mark := "[ ]"
			if s.Enabled {
				mark = "[x]"
			}
			errInfo := ""
			if s.LastError != "" {
				errInfo = " ERR=" + truncate(s.LastError, 32)
			}
			fmt.Fprintf(a.out, "  %2d) %s %-18s rules=%-3d int=%ds autoApply=%v %s%s\n",
				i+1, mark, truncate(s.ID, 18), s.RuleCount, s.UpdateIntervalSec, s.AutoApply, truncate(s.URL, 34), errInfo)
		}
		fmt.Fprintln(a.out, "\n"+i18n.T(a.lang, "subs_cmds"))
		cmd, ok := a.prompt(ctx, "subs> ")
		if !ok || strings.EqualFold(cmd, "b") || cmd == "" {
			return
		}
		if idx, err := strconv.Atoi(cmd); err == nil && idx >= 1 && idx <= len(resp.Subscriptions) {
			s := resp.Subscriptions[idx-1]
			next := !s.Enabled
			if _, err := a.currentClient().PatchSubscription(ctx, s.ID, client.SubscriptionPatch{Enabled: &next}); err != nil {
				fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "op_succeeded"))
			}
			continue
		}
		switch strings.ToLower(cmd) {
		case "a":
			id, ok := a.prompt(ctx, i18n.T(a.lang, "subs_add_id"))
			if !ok {
				return
			}
			name, ok := a.prompt(ctx, i18n.T(a.lang, "subs_add_name"))
			if !ok {
				return
			}
			rawURL, ok := a.prompt(ctx, i18n.T(a.lang, "subs_add_url"))
			if !ok {
				return
			}
			intStr, ok := a.prompt(ctx, i18n.T(a.lang, "subs_add_interval"))
			if !ok {
				return
			}
			autoStr, ok := a.prompt(ctx, i18n.T(a.lang, "subs_add_auto"))
			if !ok {
				return
			}
			prefix, ok := a.prompt(ctx, i18n.T(a.lang, "subs_add_prefix"))
			if !ok {
				return
			}
			if id == "" || rawURL == "" {
				continue
			}
			interval := 3600
			if intStr != "" {
				if v, err := strconv.Atoi(intStr); err == nil && v >= 0 {
					interval = v
				} else {
					fmt.Fprintf(a.out, "Invalid interval: %q\n", intStr)
					continue
				}
			}
			autoApply := !strings.EqualFold(autoStr, "n")
			if _, err := a.currentClient().UpsertSubscription(ctx, client.Subscription{
				ID: id, Name: name, URL: rawURL, Enabled: true,
				UpdateIntervalSec: interval, AutoApply: autoApply, GroupPrefix: prefix,
			}); err != nil {
				fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "subs_saved", id))
			}
		case "s":
			id, ok := a.prompt(ctx, i18n.T(a.lang, "subs_sync_id"))
			if !ok {
				return
			}
			if id == "" {
				continue
			}
			forceStr, ok := a.prompt(ctx, i18n.T(a.lang, "subs_sync_force"))
			if !ok {
				return
			}
			applyStr, ok := a.prompt(ctx, i18n.T(a.lang, "subs_sync_apply"))
			if !ok {
				return
			}
			res, err := a.currentClient().SyncSubscription(ctx, id, client.SubscriptionSyncRequest{
				Force: strings.EqualFold(forceStr, "y"),
				Apply: strings.EqualFold(applyStr, "y"),
			})
			if err != nil {
				fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
			} else {
				fmt.Fprintf(a.out, "%s: changed=%v notModified=%v rules=%d applied=%v %s\n",
					res.SubscriptionID, res.Changed, res.NotModified, res.RuleCount, res.Applied, res.Error)
			}
		case "x":
			results, err := a.currentClient().SyncAllSubscriptions(ctx, client.SubscriptionSyncRequest{})
			if err != nil {
				fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
			} else {
				for _, r := range results {
					fmt.Fprintf(a.out, "  %-18s changed=%-5v rules=%-3d applied=%-5v %s\n",
						truncate(r.SubscriptionID, 18), r.Changed, r.RuleCount, r.Applied, r.Error)
				}
			}
		case "p":
			id, ok := a.prompt(ctx, i18n.T(a.lang, "subs_sync_id"))
			if !ok {
				return
			}
			if id == "" {
				continue
			}
			prev, err := a.currentClient().PreviewSubscription(ctx, id)
			if err != nil {
				fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
			} else {
				fmt.Fprintf(a.out, "%s: sha256=%s incoming=%d (+%d ~%d -%d)\n",
					prev.SubscriptionID, truncate(prev.SHA256, 16), prev.IncomingRules,
					len(prev.AddedIDs), len(prev.UpdatedIDs), len(prev.RemovedIDs))
			}
		case "d":
			id, ok := a.prompt(ctx, i18n.T(a.lang, "subs_del_id"))
			if !ok {
				return
			}
			if id == "" {
				continue
			}
			keepStr, ok := a.prompt(ctx, i18n.T(a.lang, "subs_del_keep"))
			if !ok {
				return
			}
			if _, err := a.currentClient().DeleteSubscription(ctx, id, !strings.EqualFold(keepStr, "y")); err != nil {
				fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "subs_deleted", id))
			}
		}
	}
}

func (a *App) menuIPAutoUpdate(ctx context.Context) {
	for {
		snap, err := a.currentClient().Snapshot(ctx)
		if err != nil {
			fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
			return
		}
		st := snap.IPAutoUpdate
		fmt.Fprintf(a.out, "\n%s\n", i18n.T(a.lang, "ipup_header", st.Running, st.Enabled))
		fmt.Fprintf(a.out, "  Window         : %d / %ds (spacing=%ds, retryBackoff=%ds)\n",
			st.AttemptsPerInterval, st.IntervalSec, st.AttemptSpacingSec, st.RetryBackoffSec)
		fmt.Fprintf(a.out, "  Actions        : refreshCF=%v  probe=%v  apply=%v\n",
			st.RefreshCloudflarePool, st.ProbeOnUpdate, st.ApplyOnUpdate)
		fmt.Fprintf(a.out, "  Telemetry      : window=%d  total=%d  pool=%d\n",
			st.AttemptsInWindow, st.TotalAttempts, st.LastPoolSize)
		if len(st.CustomFeedURLs) > 0 {
			fmt.Fprintf(a.out, "  Feeds          : %s\n", strings.Join(st.CustomFeedURLs, ", "))
		}
		if st.LastError != "" {
			fmt.Fprintf(a.out, "  Error          : %s\n", st.LastError)
		}
		for _, ev := range st.RecentEvents {
			fmt.Fprintf(a.out, "    %s [%-7s] %s\n", ev.Timestamp.Format("15:04:05"), ev.Kind, ev.Message)
		}
		fmt.Fprintln(a.out, "\n"+i18n.T(a.lang, "ipup_menu_1"))
		fmt.Fprintln(a.out, i18n.T(a.lang, "ipup_menu_2"))
		c, ok := a.prompt(ctx, "ip-update> ")
		if !ok || strings.EqualFold(c, "b") || c == "" {
			return
		}
		switch c {
		case "1":
			enStr, ok := a.prompt(ctx, fmt.Sprintf("Enabled [%v] (true/false): ", st.Enabled))
			if !ok {
				return
			}
			intStr, ok := a.prompt(ctx, fmt.Sprintf("Interval sec [%d]: ", st.IntervalSec))
			if !ok {
				return
			}
			attStr, ok := a.prompt(ctx, fmt.Sprintf("Attempts/interval [%d]: ", st.AttemptsPerInterval))
			if !ok {
				return
			}
			retStr, ok := a.prompt(ctx, fmt.Sprintf("Retry backoff sec [%d]: ", st.RetryBackoffSec))
			if !ok {
				return
			}
			probeStr, ok := a.prompt(ctx, fmt.Sprintf("Probe on update [%v] (true/false): ", st.ProbeOnUpdate))
			if !ok {
				return
			}
			applyStr, ok := a.prompt(ctx, fmt.Sprintf("Apply on update [%v] (true/false): ", st.ApplyOnUpdate))
			if !ok {
				return
			}
			feedsStr, ok := a.prompt(ctx, "Custom feed URLs (comma-separated, '-' clear): ")
			if !ok {
				return
			}

			next := client.IPAutoUpdateConfig{
				Enabled:               st.Enabled,
				IntervalSec:           st.IntervalSec,
				AttemptsPerInterval:   st.AttemptsPerInterval,
				RetryBackoffSec:       st.RetryBackoffSec,
				RefreshCloudflarePool: st.RefreshCloudflarePool,
				ProbeOnUpdate:         st.ProbeOnUpdate,
				ApplyOnUpdate:         st.ApplyOnUpdate,
				CustomFeedURLs:        st.CustomFeedURLs,
			}
			if enStr != "" {
				v, valid := parseBoolInput(enStr)
				if !valid {
					fmt.Fprintf(a.out, "Invalid boolean for Enabled: %q\n", enStr)
					continue
				}
				next.Enabled = v
			}
			if intStr != "" {
				v, err := strconv.Atoi(intStr)
				if err != nil || v <= 0 {
					fmt.Fprintf(a.out, "Invalid interval: %q\n", intStr)
					continue
				}
				next.IntervalSec = v
			}
			if attStr != "" {
				v, err := strconv.Atoi(attStr)
				if err != nil || v <= 0 {
					fmt.Fprintf(a.out, "Invalid attempts/interval: %q\n", attStr)
					continue
				}
				next.AttemptsPerInterval = v
			}
			if retStr != "" {
				v, err := strconv.Atoi(retStr)
				if err != nil || v <= 0 {
					fmt.Fprintf(a.out, "Invalid retry backoff: %q\n", retStr)
					continue
				}
				next.RetryBackoffSec = v
			}
			if probeStr != "" {
				v, valid := parseBoolInput(probeStr)
				if !valid {
					fmt.Fprintf(a.out, "Invalid boolean for Probe on update: %q\n", probeStr)
					continue
				}
				next.ProbeOnUpdate = v
			}
			if applyStr != "" {
				v, valid := parseBoolInput(applyStr)
				if !valid {
					fmt.Fprintf(a.out, "Invalid boolean for Apply on update: %q\n", applyStr)
					continue
				}
				next.ApplyOnUpdate = v
			}
			if feedsStr == "-" {
				next.CustomFeedURLs = nil
			} else if feedsStr != "" {
				var urls []string
				for _, p := range strings.Split(feedsStr, ",") {
					if u := strings.TrimSpace(p); u != "" {
						urls = append(urls, u)
					}
				}
				next.CustomFeedURLs = urls
			}
			if _, err := a.currentClient().PatchConfig(ctx, map[string]any{
				"expectedVersion": snap.ConfigVersion,
				"ipAutoUpdate":    next,
			}); err != nil {
				fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "ipup_saved"))
			}
		case "2":
			res, err := a.currentClient().IPAutoUpdateRunNow(ctx)
			if err != nil {
				fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
			} else {
				fmt.Fprintf(a.out, "#%d (pool=%d, err=%q)\n", res.TotalAttempts, res.LastPoolSize, res.LastError)
			}
		case "3":
			if _, err := a.currentClient().IPAutoUpdateStart(ctx); err != nil {
				fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "ipup_started"))
			}
		case "4":
			if _, err := a.currentClient().IPAutoUpdateStop(ctx); err != nil {
				fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "ipup_stopped"))
			}
		case "5":
			cf, err := a.currentClient().CloudflareRefresh(ctx)
			if err != nil {
				fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
			} else {
				fmt.Fprintf(a.out, "Cloudflare pool refreshed (size=%d, source=%s)\n", cf.PoolSize, sanitizeTerminalText(cf.Source))
			}
		}
	}
}

func (a *App) menuWebUI(ctx context.Context) {
	on, u := a.web.Running()
	cfg := a.web.Config()
	fmt.Fprintf(a.out, "\n%s\n", i18n.T(a.lang, "webui_header", on))
	fmt.Fprintf(a.out, "  Listen : %s (allowLAN=%v, auth=%v, tokenSet=%v, tls=%v)\n",
		cfg.Listen, cfg.AllowLAN, cfg.RequireAuth, cfg.Token != "", cfg.TLSCertFile != "" && cfg.TLSKeyFile != "")
	if on {
		fmt.Fprintf(a.out, "  URL    : %s\n", u)
		fmt.Fprintln(a.out, i18n.T(a.lang, "webui_stop_menu"))
		c, ok := a.prompt(ctx, "webui> ")
		if !ok {
			return
		}
		switch c {
		case "1":
			_ = a.web.Stop()
			fmt.Fprintln(a.out, i18n.T(a.lang, "webui_stopped"))
		case "2":
			a.configureWebUI(ctx, cfg, true)
		}
		return
	}
	fmt.Fprintln(a.out, i18n.T(a.lang, "webui_start_menu"))
	c, ok := a.prompt(ctx, "webui> ")
	if !ok {
		return
	}
	switch c {
	case "1":
		launchURL, err := a.web.Start()
		if err != nil {
			fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
			return
		}
		fmt.Fprintln(a.out, i18n.T(a.lang, "webui_started", launchURL))
	case "2":
		a.configureWebUI(ctx, cfg, false)
	}
}

func (a *App) configureWebUI(ctx context.Context, cur webui.Config, running bool) {
	listenStr, ok := a.prompt(ctx, fmt.Sprintf("Listen address [%s]: ", cur.Listen))
	if !ok {
		return
	}
	lanStr, ok := a.prompt(ctx, fmt.Sprintf("Allow LAN bind [%v] (true/false, requires auth=true): ", cur.AllowLAN))
	if !ok {
		return
	}
	authStr, ok := a.prompt(ctx, fmt.Sprintf("Require token auth [%v] (true/false): ", cur.RequireAuth))
	if !ok {
		return
	}
	tokStr, ok := a.prompt(ctx, "Custom static token >=16 chars (blank=keep, '-'=clear/ephemeral): ")
	if !ok {
		return
	}
	certStr, ok := a.prompt(ctx, fmt.Sprintf("TLS certificate PEM path [%s] (blank=keep, '-'=clear): ", cur.TLSCertFile))
	if !ok {
		return
	}
	keyStr, ok := a.prompt(ctx, fmt.Sprintf("TLS private key PEM path [%s] (blank=keep, '-'=clear): ", cur.TLSKeyFile))
	if !ok {
		return
	}

	next := cur
	if listenStr != "" {
		next.Listen = listenStr
	}
	if lanStr != "" {
		v, valid := parseBoolInput(lanStr)
		if !valid {
			fmt.Fprintf(a.out, "Invalid boolean for Allow LAN: %q\n", lanStr)
			return
		}
		next.AllowLAN = v
	}
	if authStr != "" {
		v, valid := parseBoolInput(authStr)
		if !valid {
			fmt.Fprintf(a.out, "Invalid boolean for Require token auth: %q\n", authStr)
			return
		}
		next.RequireAuth = v
	}
	if tokStr == "-" {
		next.Token = ""
	} else if tokStr != "" {
		next.Token = tokStr
	}
	if certStr == "-" {
		next.TLSCertFile = ""
	} else if certStr != "" {
		next.TLSCertFile = certStr
	}
	if keyStr == "-" {
		next.TLSKeyFile = ""
	} else if keyStr != "" {
		next.TLSKeyFile = keyStr
	}
	if err := a.web.ApplyConfig(next); err != nil {
		fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
		return
	}
	fmt.Fprintln(a.out, i18n.T(a.lang, "webui_cfg_saved"))
	if running {
		fmt.Fprintln(a.out, i18n.T(a.lang, "webui_restart_hint"))
	}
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

// sanitizeTerminalText strips ANSI/VT escape sequences and C0/C1 control characters
// before printing untrusted remote strings to a terminal.
func sanitizeTerminalText(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		ch := s[i]
		if ch == 0x1b { // ESC
			i++
			if i < len(s) && s[i] == '[' { // CSI: ESC [ ... final byte 0x40..0x7E
				i++
				for i < len(s) && (s[i] < 0x40 || s[i] > 0x7e) {
					i++
				}
				if i < len(s) {
					i++
				}
				continue
			}
			if i < len(s) && s[i] == ']' { // OSC: ESC ] ... BEL or ST (ESC \)
				i++
				for i < len(s) {
					if s[i] == 0x07 {
						i++
						break
					}
					if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '\\' {
						i += 2
						break
					}
					i++
				}
				continue
			}
			continue
		}
		if ch < 0x20 || ch == 0x7f {
			if ch == '\t' {
				b.WriteByte(' ')
			}
			i++
			continue
		}
		// Skip UTF-8 encoded C1 controls (U+0080..U+009F -> 0xC2 0x80..0x9F).
		if ch == 0xc2 && i+1 < len(s) && s[i+1] >= 0x80 && s[i+1] <= 0x9f {
			i += 2
			continue
		}
		b.WriteByte(ch)
		i++
	}
	return b.String()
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
