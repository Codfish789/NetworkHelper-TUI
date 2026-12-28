package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Codfish789/NetworkHelper-TUI/internal/client"
	"github.com/Codfish789/NetworkHelper-TUI/internal/coremgr"
	"github.com/Codfish789/NetworkHelper-TUI/internal/devca"
	"github.com/Codfish789/NetworkHelper-TUI/internal/gitca"
	"github.com/Codfish789/NetworkHelper-TUI/internal/termutil"
	"github.com/Codfish789/NetworkHelper-TUI/internal/webui"
)

var (
	cliGitCAManager = gitca.DefaultManager()
	cliDevCAManager = devca.DefaultManager()
)

func isValidProxySNIMode(mode string) bool {
	switch mode {
	case "auto", "real", "random", "empty", "fragment", "passthrough", "ech":
		return true
	default:
		return false
	}
}

func coreSessionHooks(prov *client.Provider) coremgr.SessionHooks {
	return coremgr.SessionHooks{
		ProbeIdentity: func(pctx context.Context) (coremgr.CoreIdentity, bool) {
			cctx, cancel := context.WithTimeout(pctx, 1500*time.Millisecond)
			defer cancel()
			snap, err := prov.Current().Snapshot(cctx)
			if err != nil {
				return coremgr.CoreIdentity{}, false
			}
			return coremgr.CoreIdentity{Mode: snap.Info.Mode, PID: snap.Info.PID, InstanceID: snap.Info.InstanceID}, true
		},
		SchedulerRunning: func(pctx context.Context) bool {
			cctx, cancel := context.WithTimeout(pctx, 1500*time.Millisecond)
			defer cancel()
			snap, err := prov.Current().Snapshot(cctx)
			return err == nil && snap.Scheduler.Running
		},
		StartScheduler: func(pctx context.Context) error {
			cctx, cancel := context.WithTimeout(pctx, 2*time.Second)
			defer cancel()
			_, err := prov.Current().SchedulerStart(cctx, nil, nil)
			return err
		},
		ShutdownCore: func(pctx context.Context) error {
			return prov.Current().ShutdownCore(pctx)
		},
		RefreshClient: func() {
			prov.Refresh()
		},
	}
}

func initCoreSession(
	ctx context.Context,
	prov *client.Provider,
	g globalOpts,
	isRemote bool,
	persistCore bool,
) (
	*coremgr.SessionController,
	coremgr.SessionHooks,
	webui.PersistenceCommit,
	func(context.Context) *webui.CorePersistStatus,
) {
	launchOpts := coremgr.LaunchOptions{
		CoreBinary: g.coreBin,
		DataDir:    g.dataDir,
		ControlIPC: g.coreIPC,
	}
	sess := coremgr.NewSessionController(launchOpts, isRemote, persistCore)
	hooks := coreSessionHooks(prov)
	// Best-effort auto-start local Core when not already running (ignores missing binary on remote-only hosts).
	_, _, _ = sess.EnsureStarted(ctx, hooks)

	onPersistChange := func(pctx context.Context, enabled bool, commit func() error) error {
		return sess.SetPersistWithCommit(pctx, enabled, hooks, commit)
	}
	persistStatusFn := func(pctx context.Context) *webui.CorePersistStatus {
		st := sess.Status(pctx, hooks)
		return &webui.CorePersistStatus{
			Enabled:          st.Enabled,
			Active:           st.Active,
			EffectiveMode:    st.EffectiveMode,
			ServiceInstalled: st.ServiceInstalled,
			ServiceRunning:   st.ServiceRunning,
			ManagedPID:       st.ManagedPID,
		}
	}
	return sess, hooks, onPersistChange, persistStatusFn
}

func runWebUICommand(
	ctx context.Context,
	prov *client.Provider,
	g globalOpts,
	persistedCfg, effectiveCfg webui.Config,
	webCfgPath string,
	onPersistChange webui.PersistenceCommit,
	persistStatusFn func(context.Context) *webui.CorePersistStatus,
	subArgs []string,
) int {
	if len(subArgs) > 0 {
		fmt.Fprintf(os.Stderr, "unexpected webui arguments: %v\n", subArgs)
		return 2
	}
	restartCh := make(chan struct{}, 1)
	srv := webui.NewServer(webui.Options{
		Listen:              effectiveCfg.Listen,
		BasePath:            effectiveCfg.BasePath,
		AllowLAN:            effectiveCfg.AllowLAN,
		TrustProxy:          effectiveCfg.TrustProxy,
		RequireAuth:         effectiveCfg.RequireAuth,
		Token:               effectiveCfg.Token,
		TLSCertFile:         effectiveCfg.TLSCertFile,
		TLSKeyFile:          effectiveCfg.TLSKeyFile,
		PersistCore:         persistedCfg.PersistCore,
		AutoCheckUpdates:    persistedCfg.AutoCheckUpdates,
		CoreBinary:          g.coreBin,
		DataDir:             g.dataDir,
		CoreIPC:             g.coreIPC,
		ConfigPath:          webCfgPath,
		PersistedConfig:     &persistedCfg,
		ClientProvider:      prov.Current,
		OnCoreUnauthorized:  func() { prov.Refresh() },
		OnPersistCoreCommit: onPersistChange,
		CorePersistStatusFn: persistStatusFn,
		OnRestart: func(context.Context) error {
			select {
			case restartCh <- struct{}{}:
			default:
			}
			return nil
		},
	})
	launchURL, err := srv.Start()
	if err != nil {
		fmt.Fprintf(os.Stderr, "WebUI error: %s\n", termutil.Sanitize(err.Error()))
		return 1
	}
	authDesc := "disabled (WARNING: unauthenticated loopback)"
	if effectiveCfg.RequireAuth {
		if effectiveCfg.Token != "" {
			authDesc = "enabled (custom token)"
		} else {
			authDesc = "enabled (ephemeral session token, default)"
		}
	}
	bindDesc := "127.0.0.1 / loopback only (default)"
	if effectiveCfg.AllowLAN {
		bindDesc = "LAN allowed"
	}
	fmt.Printf("NetworkHelper Built-in WebUI listening!\n")
	fmt.Printf("  Launch URL : %s\n", termutil.Sanitize(launchURL))
	fmt.Printf("  Bind Policy: %s\n", bindDesc)
	fmt.Printf("  Auth Mode  : %s\n", authDesc)
	if effectiveCfg.BasePath != "" {
		fmt.Printf("  Base Path  : %s\n", termutil.Sanitize(effectiveCfg.BasePath))
	}
	if effectiveCfg.TrustProxy {
		fmt.Printf("  Proxy Trust: enabled (loopback peer only)\n")
	}
	if webCfgPath != "" {
		fmt.Printf("  Config File: %s\n", termutil.Sanitize(webCfgPath))
	}
	fmt.Printf("  Core Target: %s\n", termutil.Sanitize(prov.Current().EndpointSummary()))
	fmt.Printf("  Press Ctrl+C to stop.\n")
	for {
		select {
		case <-ctx.Done():
			_ = srv.Stop()
			return 0
		case <-restartCh:
			nextURL, rerr := srv.Restart()
			if rerr != nil {
				fmt.Fprintf(os.Stderr, "WebUI restart error: %s\n", termutil.Sanitize(rerr.Error()))
				return 1
			}
			fmt.Printf("NetworkHelper Built-in WebUI restarted: %s\n", termutil.Sanitize(nextURL))
		case <-srv.Done():
			if serr := srv.Err(); serr != nil {
				fmt.Fprintf(os.Stderr, "WebUI listener exited unexpectedly: %s\n", termutil.Sanitize(serr.Error()))
				return 1
			}
			return 0
		}
	}
}

func runWebUIConfigCommand(g globalOpts, args []string) int {
	action := "show"
	var rest []string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		action = strings.ToLower(strings.TrimSpace(args[0]))
		rest = args[1:]
	} else {
		rest = args
	}
	cfgPath := ""
	if strings.TrimSpace(g.dataDir) != "" {
		cfgPath = filepath.Join(g.dataDir, "webui.json")
	}
	cfg, err := webui.LoadConfig(cfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "webui config load error: %s\n", termutil.Sanitize(err.Error()))
		return 1
	}

	printWebUICfg := func(c webui.Config) {
		if g.asJSON {
			printJSON(map[string]any{
				"configPath":       cfgPath,
				"listen":           c.Listen,
				"basePath":         c.BasePath,
				"allowLan":         c.AllowLAN,
				"requireAuth":      c.RequireAuth,
				"tokenConfigured":  c.Token != "",
				"trustProxy":       c.TrustProxy,
				"tlsCertFile":      c.TLSCertFile,
				"tlsKeyFile":       c.TLSKeyFile,
				"tlsEnabled":       c.TLSCertFile != "" && c.TLSKeyFile != "",
				"persistCore":      c.PersistCore,
				"autoCheckUpdates": c.AutoCheckUpdatesEnabled(),
			})
			return
		}
		fmt.Printf("Config File      : %s\n", termutil.Sanitize(cfgPath))
		fmt.Printf("Listen           : %s\n", termutil.Sanitize(c.Listen))
		basePathDisp := "(root)"
		if c.BasePath != "" {
			basePathDisp = c.BasePath
		}
		fmt.Printf("Base Path        : %s\n", termutil.Sanitize(basePathDisp))
		fmt.Printf("Allow LAN        : %v\n", c.AllowLAN)
		fmt.Printf("Require Auth     : %v (staticToken=%v)\n", c.RequireAuth, c.Token != "")
		fmt.Printf("Trust Proxy      : %v\n", c.TrustProxy)
		fmt.Printf("TLS Enabled      : %v\n", c.TLSCertFile != "" && c.TLSKeyFile != "")
		if c.TLSCertFile != "" {
			fmt.Printf("TLS Cert / Key   : %s / %s\n", termutil.Sanitize(c.TLSCertFile), termutil.Sanitize(c.TLSKeyFile))
		}
		fmt.Printf("Persist Core     : %v\n", c.PersistCore)
		fmt.Printf("Auto Check Update: %v\n", c.AutoCheckUpdatesEnabled())
	}

	switch action {
	case "show", "get":
		if len(rest) > 0 {
			fmt.Fprintf(os.Stderr, "unexpected webui config show arguments: %v\n", rest)
			return 2
		}
		printWebUICfg(cfg)
		return 0

	case "set":
		wfs := flag.NewFlagSet("webui config set", flag.ContinueOnError)
		listen := wfs.String("listen", "", "WebUI listen address (host:port)")
		basePath := wfs.String("base-path", "", "Sub-path prefix for reverse proxy (e.g. /nh, or 'off' to clear)")
		allowLANStr := wfs.String("allow-lan", "", "Allow non-loopback LAN bind (true|false)")
		authStr := wfs.String("auth", "", "Require Bearer token auth (true|false)")
		trustProxyStr := wfs.String("trust-proxy", "", "Trust forwarded headers from loopback proxy (true|false)")
		persistCoreStr := wfs.String("persist-core", "", "Keep Core running after TUI/WebUI exits (true|false)")
		autoUpdatesStr := wfs.String("auto-check-updates", "", "Auto-check GitHub Releases on WebUI startup (true|false)")
		tlsCert := wfs.String("tls-cert", "", "TLS certificate PEM path ('-' to clear)")
		tlsKey := wfs.String("tls-key", "", "TLS private key PEM path ('-' to clear)")
		if err := wfs.Parse(rest); err != nil {
			return 2
		}
		visited := map[string]bool{}
		wfs.Visit(func(f *flag.Flag) { visited[f.Name] = true })
		posBasePathSet := false
		posBasePathVal := ""
		if wfs.NArg() > 0 {
			if wfs.NArg() == 2 {
				posKey := strings.ToLower(strings.TrimSpace(wfs.Arg(0)))
				if posKey == "basepath" || posKey == "base-path" || posKey == "base_path" {
					if visited["base-path"] {
						fmt.Fprintln(os.Stderr, "webui config set error: basePath specified both positionally and via --base-path")
						return 2
					}
					posBasePathSet = true
					posBasePathVal = wfs.Arg(1)
				} else {
					fmt.Fprintf(os.Stderr, "unexpected webui config set arguments: %v\n", wfs.Args())
					return 2
				}
			} else {
				fmt.Fprintf(os.Stderr, "unexpected webui config set arguments: %v\n", wfs.Args())
				return 2
			}
		}
		if len(visited) == 0 && !posBasePathSet {
			fmt.Fprintln(os.Stderr, "usage: nhctl webui config set [basePath <path|off>] [--base-path PATH|off] [--listen ADDR] [--allow-lan true|false] [--auth true|false] [--trust-proxy true|false] [--persist-core true|false] [--auto-check-updates true|false] [--tls-cert PATH] [--tls-key PATH]")
			return 2
		}
		next := cfg
		if visited["listen"] {
			next.Listen = strings.TrimSpace(*listen)
		}
		if visited["base-path"] || posBasePathSet {
			rawBP := strings.TrimSpace(*basePath)
			if posBasePathSet {
				rawBP = strings.TrimSpace(posBasePathVal)
			}
			switch strings.ToLower(rawBP) {
			case "", "off", "none", "root", "-":
				next.BasePath = ""
			default:
				bp, berr := webui.ValidateBasePath(rawBP)
				if berr != nil {
					fmt.Fprintf(os.Stderr, "webui config set error: invalid basePath %q: %s\n", rawBP, termutil.Sanitize(berr.Error()))
					return 2
				}
				next.BasePath = bp
			}
		}
		if visited["allow-lan"] {
			b, berr := parseBoolStrict("allow-lan", *allowLANStr)
			if berr != nil {
				fmt.Fprintf(os.Stderr, "webui config set error: %v\n", berr)
				return 2
			}
			next.AllowLAN = b
		}
		if visited["auth"] {
			b, berr := parseBoolStrict("auth", *authStr)
			if berr != nil {
				fmt.Fprintf(os.Stderr, "webui config set error: %v\n", berr)
				return 2
			}
			next.RequireAuth = b
		}
		if visited["trust-proxy"] {
			b, berr := parseBoolStrict("trust-proxy", *trustProxyStr)
			if berr != nil {
				fmt.Fprintf(os.Stderr, "webui config set error: %v\n", berr)
				return 2
			}
			next.TrustProxy = b
		}
		if visited["persist-core"] {
			b, berr := parseBoolStrict("persist-core", *persistCoreStr)
			if berr != nil {
				fmt.Fprintf(os.Stderr, "webui config set error: %v\n", berr)
				return 2
			}
			next.PersistCore = b
		}
		if visited["auto-check-updates"] {
			b, berr := parseBoolStrict("auto-check-updates", *autoUpdatesStr)
			if berr != nil {
				fmt.Fprintf(os.Stderr, "webui config set error: %v\n", berr)
				return 2
			}
			next.AutoCheckUpdates = &b
		}
		if visited["tls-cert"] {
			v := strings.TrimSpace(*tlsCert)
			if v == "-" {
				v = ""
			}
			next.TLSCertFile = v
		}
		if visited["tls-key"] {
			v := strings.TrimSpace(*tlsKey)
			if v == "-" {
				v = ""
			}
			next.TLSKeyFile = v
		}
		next = webui.NormalizeConfig(next)
		if err := webui.ValidateConfig(next); err != nil {
			fmt.Fprintf(os.Stderr, "webui config set error: %s\n", termutil.Sanitize(err.Error()))
			return 2
		}
		saved, err := webui.SaveConfigChanges(cfgPath, cfg, next)
		if err != nil {
			fmt.Fprintf(os.Stderr, "webui config save error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		printWebUICfg(saved)
		return 0

	default:
		fmt.Fprintf(os.Stderr, "unknown webui config action: %s (use show|set)\n", termutil.Sanitize(action))
		return 2
	}
}

func runWebUITLSInitCommand(g globalOpts, args []string) int {
	tfs := flag.NewFlagSet("webui tls-init", flag.ContinueOnError)
	outDir := tfs.String("out-dir", "", "Output directory for webui-cert.pem and webui-key.pem")
	hostsStr := tfs.String("hosts", "", "Comma-separated SAN hostnames or IPs (default: 127.0.0.1,::1,localhost)")
	if err := tfs.Parse(args); err != nil {
		return 2
	}
	if tfs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "unexpected webui tls-init arguments: %v\n", tfs.Args())
		return 2
	}
	dir := strings.TrimSpace(*outDir)
	if dir == "" {
		base := strings.TrimSpace(g.dataDir)
		if base == "" {
			base = coremgr.DefaultDataDir()
		}
		dir = filepath.Join(base, "tls")
	}
	var hosts []string
	if strings.TrimSpace(*hostsStr) != "" {
		hosts = splitCSV(*hostsStr)
	}
	res, err := webui.GenerateSelfSignedTLS(dir, hosts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "webui tls-init error: %s\n", termutil.Sanitize(err.Error()))
		return 1
	}
	if g.asJSON {
		printJSON(res)
		return 0
	}
	fmt.Printf("Generated self-signed WebUI TLS certificate (ECDSA P-256):\n")
	fmt.Printf("  Cert        : %s\n", termutil.Sanitize(res.CertPath))
	fmt.Printf("  Private Key : %s (0600)\n", termutil.Sanitize(res.KeyPath))
	fmt.Printf("  Hosts / SAN : %s\n", termutil.Sanitize(strings.Join(res.Hosts, ", ")))
	fmt.Printf("  Expires     : %s\n", res.NotAfter.UTC().Format("2006-01-02"))
	fmt.Printf("  SHA-256     : %s\n", termutil.Sanitize(res.FingerprintSHA256))
	return 0
}

func runProxyCommand(ctx context.Context, cli *client.Client, args []string, asJSON bool) int {
	action := "status"
	var rest []string
	if len(args) > 0 {
		action = strings.ToLower(args[0])
		rest = args[1:]
	}
	switch action {
	case "status":
		if len(rest) > 0 {
			fmt.Fprintf(os.Stderr, "unexpected proxy status arguments: %v\n", rest)
			return 2
		}
		snap, err := cli.Snapshot(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "proxy status error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(snap.Proxy)
			return 0
		}
		fmt.Printf("Running         : %v\nListen          : %s\nSNI Mode        : %s\nRestartRequired : %v\nHTTPS / Tunnel  : %d / %d (certCache=%d)\n",
			snap.Proxy.Running,
			termutil.Sanitize(snap.Proxy.Listen),
			termutil.Sanitize(snap.DisplayProxySNIMode()),
			snap.Proxy.RestartRequired,
			snap.Proxy.HTTPSRequests, snap.Proxy.TunneledConns, snap.Proxy.CertCacheSize)
		if snap.Proxy.ForwardListen != "" {
			fmt.Printf("Forward Proxy   : %s (conns=%d)\n", termutil.Sanitize(snap.Proxy.ForwardListen), snap.Proxy.ForwardConns)
		}
		if snap.Proxy.ForwardListenError != "" {
			fmt.Printf("Forward Error   : %s\n", termutil.Sanitize(snap.Proxy.ForwardListenError))
		}
		if len(snap.Proxy.ExtraPorts) > 0 {
			fmt.Printf("Extra Ports     : %v\n", snap.Proxy.ExtraPorts)
		}
		if snap.Proxy.BlockQUIC {
			fmt.Printf("Block QUIC      : enabled (blocked=%d)\n", snap.Proxy.QUICBlockedCount)
		}
		if snap.Proxy.BytesIn > 0 || snap.Proxy.BytesOut > 0 {
			fmt.Printf("Traffic         : in=%s out=%s\n", termutil.FormatBytes(snap.Proxy.BytesIn), termutil.FormatBytes(snap.Proxy.BytesOut))
		}
		if snap.Proxy.HTTPListenError != "" {
			fmt.Printf("HTTP Error      : %s\n", termutil.Sanitize(snap.Proxy.HTTPListenError))
		}
		if snap.Proxy.LastError != "" {
			fmt.Printf("Last Error      : %s\n", termutil.Sanitize(snap.Proxy.LastError))
		}
		return 0

	case "start":
		if len(rest) > 0 {
			fmt.Fprintf(os.Stderr, "unexpected proxy start arguments: %v\n", rest)
			return 2
		}
		st, err := cli.ProxyStart(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "proxy start error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(st)
		} else {
			fmt.Printf("Proxy started: running=%v listen=%s sni=%s\n", st.Running, termutil.Sanitize(st.Listen), termutil.Sanitize(st.SNIMode))
		}
		return 0

	case "stop":
		if len(rest) > 0 {
			fmt.Fprintf(os.Stderr, "unexpected proxy stop arguments: %v\n", rest)
			return 2
		}
		st, err := cli.ProxyStop(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "proxy stop error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(st)
		} else {
			fmt.Printf("Proxy stopped: running=%v\n", st.Running)
		}
		return 0

	case "restart":
		if len(rest) > 0 {
			fmt.Fprintf(os.Stderr, "unexpected proxy restart arguments: %v\n", rest)
			return 2
		}
		st, err := cli.ProxyRestart(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "proxy restart error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(st)
		} else {
			fmt.Printf("Proxy restarted: running=%v listen=%s sni=%s\n", st.Running, termutil.Sanitize(st.Listen), termutil.Sanitize(st.SNIMode))
		}
		return 0

	case "sni-mode", "sni":
		if len(rest) != 1 {
			fmt.Fprintln(os.Stderr, "usage: nhctl proxy sni-mode <auto|real|random|empty|fragment|passthrough|ech>")
			return 2
		}
		mode := strings.ToLower(strings.TrimSpace(rest[0]))
		if !isValidProxySNIMode(mode) {
			fmt.Fprintf(os.Stderr, "invalid proxy SNI mode %q (use auto|real|random|empty|fragment|passthrough|ech)\n", rest[0])
			return 2
		}
		snap, err := cli.Snapshot(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "proxy sni-mode error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if _, err := cli.PatchConfig(ctx, map[string]any{
			"expectedVersion": snap.ConfigVersion,
			"proxySniMode":    mode,
		}); err != nil {
			fmt.Fprintf(os.Stderr, "proxy sni-mode save error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		updated, err := cli.Snapshot(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "proxy sni-mode saved, but failed to fetch status: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(updated.Proxy)
		} else {
			fmt.Printf("Proxy SNI mode updated to %s (restartRequired=%v).\n", termutil.Sanitize(updated.DisplayProxySNIMode()), updated.Proxy.RestartRequired)
			if updated.Proxy.RestartRequired {
				fmt.Println("Notice: Run `nhctl proxy restart` for the new SNI mode to take effect.")
			}
		}
		return 0

	case "upstreams":
		if len(rest) > 0 {
			fmt.Fprintf(os.Stderr, "unexpected proxy upstreams arguments: %v\n", rest)
			return 2
		}
		res, err := cli.ProxyUpstreams(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "proxy upstreams error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(res)
			return 0
		}
		if len(res.Upstreams) == 0 {
			fmt.Println("No proxy upstream mappings.")
			return 0
		}
		hosts := make([]string, 0, len(res.Upstreams))
		for h := range res.Upstreams {
			hosts = append(hosts, h)
		}
		sort.Strings(hosts)
		for _, h := range hosts {
			fmt.Printf("%-36s -> %s\n", termutil.Sanitize(h), termutil.Sanitize(strings.Join(res.Upstreams[h], ", ")))
		}
		return 0

	case "sni-cache":
		if len(rest) > 0 {
			fmt.Fprintf(os.Stderr, "unexpected proxy sni-cache arguments: %v\n", rest)
			return 2
		}
		res, err := cli.ProxySNICache(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "proxy sni-cache error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(res)
			return 0
		}
		if len(res.Entries) == 0 {
			fmt.Println("Proxy SNI cache is empty.")
			return 0
		}
		for _, e := range res.Entries {
			exp := "-"
			if !e.ExpiresAt.IsZero() {
				exp = e.ExpiresAt.Format(time.RFC3339)
			}
			fmt.Printf("%-36s %-10s expires=%s\n", termutil.Sanitize(e.Host), termutil.Sanitize(e.Mode), exp)
		}
		return 0

	case "stats":
		sfs := flag.NewFlagSet("proxy stats", flag.ContinueOnError)
		limit := sfs.Int("limit", 50, "Maximum domain entries to return")
		clearFlag := sfs.Bool("clear", false, "Reset live proxy domain traffic stats")
		if err := sfs.Parse(rest); err != nil {
			return 2
		}
		if sfs.NArg() > 0 {
			fmt.Fprintf(os.Stderr, "unexpected proxy stats arguments: %v\n", sfs.Args())
			return 2
		}
		if *limit < 0 {
			fmt.Fprintln(os.Stderr, "proxy stats error: --limit must be >= 0")
			return 2
		}
		if *clearFlag {
			if err := cli.ResetProxyStats(ctx); err != nil {
				fmt.Fprintf(os.Stderr, "proxy stats clear error: %s\n", termutil.Sanitize(err.Error()))
				return 1
			}
			if asJSON {
				printJSON(map[string]any{"reset": true})
			} else {
				fmt.Println("Cleared live proxy domain traffic stats.")
			}
			return 0
		}
		res, err := cli.ProxyStats(ctx, *limit)
		if err != nil {
			fmt.Fprintf(os.Stderr, "proxy stats error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(res)
			return 0
		}
		fmt.Printf("Total Traffic: in=%s out=%s\n", termutil.FormatBytes(res.TotalBytesIn), termutil.FormatBytes(res.TotalBytesOut))
		if len(res.SNIHits) > 0 {
			keys := make([]string, 0, len(res.SNIHits))
			for k := range res.SNIHits {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			parts := make([]string, 0, len(keys))
			for _, k := range keys {
				parts = append(parts, fmt.Sprintf("%s=%d", termutil.Sanitize(k), res.SNIHits[k]))
			}
			fmt.Printf("SNI Hits     : %s\n", strings.Join(parts, ", "))
		}
		if len(res.Items) == 0 {
			fmt.Println("No domain traffic recorded yet.")
			return 0
		}
		fmt.Printf("%-30s  %6s  %5s  %5s  %10s  %10s  %8s  %-11s  %s\n",
			"HOST", "REQS", "ERRS", "CAERR", "IN", "OUT", "AVG LAT", "SNI", "UPSTREAM")
		for _, it := range res.Items {
			fmt.Printf("%-30s  %6d  %5d  %5d  %10s  %10s  %6.1fms  %-11s  %s\n",
				termutil.Sanitize(it.Host),
				it.Requests,
				it.Errors,
				it.CATrustErrors,
				termutil.FormatBytes(it.BytesIn),
				termutil.FormatBytes(it.BytesOut),
				it.AvgLatencyMs,
				termutil.Sanitize(it.LastSNIMode),
				termutil.Sanitize(it.LastUpstreamIP))
		}
		return 0

	default:
		fmt.Fprintf(os.Stderr, "unknown proxy action: %s (use status|start|stop|restart|sni-mode|upstreams|sni-cache|stats)\n", termutil.Sanitize(action))
		return 2
	}
}

func printRedirectStatus(st client.RedirectStatus) {
	fmt.Printf("Supported : %v\nNeeded    : %v\nInstalled : %v\n", st.Supported, st.Needed, st.Installed)
	if st.LoopbackIP != "" || st.TargetPort > 0 {
		fmt.Printf("Target    : %s:%d\n", termutil.Sanitize(st.LoopbackIP), st.TargetPort)
	}
	if st.Command != "" {
		fmt.Printf("Command   : %s\n", termutil.Sanitize(st.Command))
	}
	if st.Detail != "" {
		fmt.Printf("Detail    : %s\n", termutil.Sanitize(st.Detail))
	}
}

func runRedirectCommand(ctx context.Context, cli *client.Client, args []string, asJSON bool) int {
	action := "status"
	var rest []string
	if len(args) > 0 {
		action = strings.ToLower(strings.TrimSpace(args[0]))
		rest = args[1:]
	}
	if len(rest) > 0 {
		fmt.Fprintf(os.Stderr, "unexpected redirect %s arguments: %v\n", termutil.Sanitize(action), rest)
		return 2
	}
	switch action {
	case "status":
		snap, err := cli.Snapshot(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "redirect status error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(snap.Redirect)
		} else {
			printRedirectStatus(snap.Redirect)
		}
		return 0
	case "install":
		st, err := cli.RedirectInstall(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "redirect install error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(st)
		} else {
			printRedirectStatus(st)
		}
		return 0
	case "remove", "uninstall":
		st, err := cli.RedirectRemove(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "redirect remove error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(st)
		} else {
			printRedirectStatus(st)
		}
		return 0
	default:
		fmt.Fprintf(os.Stderr, "unknown redirect action: %s (use status|install|remove)\n", termutil.Sanitize(action))
		return 2
	}
}

func runResolversCommand(ctx context.Context, cli *client.Client, args []string, asJSON bool) int {
	rest := args
	if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
		first := strings.ToLower(strings.TrimSpace(rest[0]))
		if first == "bench" || first == "benchmark" || first == "test" {
			rest = rest[1:]
		}
	}
	rfs := flag.NewFlagSet("resolvers bench", flag.ContinueOnError)
	domainFlag := rfs.String("domain", "", "Domain to benchmark across configured DNS resolvers")
	if err := rfs.Parse(rest); err != nil {
		return 2
	}
	domain := strings.TrimSpace(*domainFlag)
	if rfs.NArg() > 1 || (domain != "" && rfs.NArg() > 0) {
		fmt.Fprintf(os.Stderr, "unexpected resolvers arguments: %v\n", rfs.Args())
		return 2
	}
	if domain == "" && rfs.NArg() == 1 {
		domain = strings.TrimSpace(rfs.Arg(0))
	}
	if domain == "" {
		domain = "store.steampowered.com"
	}

	job, err := cli.StartResolverBench(ctx, domain)
	if err != nil {
		fmt.Fprintf(os.Stderr, "resolvers bench error: %s\n", termutil.Sanitize(err.Error()))
		return 1
	}
	final, err := cli.WaitJob(ctx, job.JobID, func(s client.JobSnapshot) {
		if !asJSON {
			fmt.Fprintf(os.Stderr, "[%s] %d/%d %s\n", termutil.Sanitize(s.Phase), s.Done, s.Total, termutil.Sanitize(s.Message))
		}
	})
	if err != nil || final.Status != "completed" {
		fmt.Fprintf(os.Stderr, "resolvers bench failed: %s\n", formatJobFailure(final, err))
		return 1
	}
	if asJSON {
		if final.Report != nil {
			printJSON(final.Report)
		} else {
			printJSON(final)
		}
		return 0
	}
	raw, _ := json.Marshal(final.Report)
	var list []client.ResolverNodeResult
	_ = json.Unmarshal(raw, &list)
	fmt.Printf("DNS Resolver Benchmark (%s)\n", termutil.Sanitize(domain))
	if len(list) == 0 {
		fmt.Println("No resolver results returned.")
		return 0
	}
	for _, r := range list {
		st := "OK"
		if !r.Success {
			st = "FAIL"
		}
		detail := strings.Join(r.IPs, ", ")
		if detail == "" {
			detail = r.Error
		}
		fmt.Printf("  [%-4s] %-20s %-6s %6.1fms  %s\n",
			st, termutil.Sanitize(r.Name), termutil.Sanitize(r.Type), r.LatencyMs, termutil.Sanitize(detail))
	}
	return 0
}

func runSchedulerCommand(ctx context.Context, cli *client.Client, args []string, asJSON bool) int {
	action := "status"
	var rest []string
	if len(args) > 0 {
		action = strings.ToLower(args[0])
		rest = args[1:]
	}
	switch action {
	case "status":
		if len(rest) > 0 {
			fmt.Fprintf(os.Stderr, "unexpected scheduler status arguments: %v\n", rest)
			return 2
		}
		snap, err := cli.Snapshot(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "scheduler status error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(snap.Scheduler)
			return 0
		}
		sc := snap.Scheduler
		fmt.Printf("Running  : %v\nIntervals: refresh=%ds health=%ds\nCounters : runs=%d healthChecks=%d\n",
			sc.Running, sc.RefreshIntervalSec, sc.HealthCheckSec, sc.RunCount, sc.HealthCount)
		if sc.LastError != "" {
			fmt.Printf("Error    : %s\n", termutil.Sanitize(sc.LastError))
		}
		return 0

	case "start":
		fs := flag.NewFlagSet("scheduler start", flag.ContinueOnError)
		refreshSec := fs.Int("refresh", 0, "Refresh interval in seconds (0 or 10-604800)")
		healthSec := fs.Int("health", 0, "Health check interval in seconds (0 or 10-604800)")
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		if fs.NArg() > 0 {
			fmt.Fprintf(os.Stderr, "unexpected scheduler start arguments: %v\n", fs.Args())
			return 2
		}
		visited := map[string]bool{}
		fs.Visit(func(f *flag.Flag) { visited[f.Name] = true })
		var rPtr, hPtr *int
		if visited["refresh"] {
			if *refreshSec != 0 && (*refreshSec < 10 || *refreshSec > 604800) {
				fmt.Fprintln(os.Stderr, "scheduler start error: --refresh must be 0 or between 10 and 604800 seconds")
				return 2
			}
			v := *refreshSec
			rPtr = &v
		}
		if visited["health"] {
			if *healthSec != 0 && (*healthSec < 10 || *healthSec > 604800) {
				fmt.Fprintln(os.Stderr, "scheduler start error: --health must be 0 or between 10 and 604800 seconds")
				return 2
			}
			v := *healthSec
			hPtr = &v
		}
		if rPtr != nil && hPtr != nil && *rPtr == 0 && *hPtr == 0 {
			fmt.Fprintln(os.Stderr, "scheduler start error: --refresh and --health cannot both be 0")
			return 2
		}
		st, err := cli.SchedulerStart(ctx, rPtr, hPtr)
		if err != nil {
			fmt.Fprintf(os.Stderr, "scheduler start error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(st)
		} else {
			fmt.Printf("Scheduler started: running=%v refresh=%ds health=%ds\n", st.Running, st.RefreshIntervalSec, st.HealthCheckSec)
		}
		return 0

	case "stop":
		if len(rest) > 0 {
			fmt.Fprintf(os.Stderr, "unexpected scheduler stop arguments: %v\n", rest)
			return 2
		}
		st, err := cli.SchedulerStop(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "scheduler stop error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(st)
		} else {
			fmt.Printf("Scheduler stopped: running=%v\n", st.Running)
		}
		return 0

	default:
		fmt.Fprintf(os.Stderr, "unknown scheduler action: %s (use status|start|stop)\n", termutil.Sanitize(action))
		return 2
	}
}

func isValidCDNProvider(id string) bool {
	switch id {
	case "cloudflare", "fastly", "cloudfront", "akamai", "gcore", "bunny", "google-gfe", "azure-frontdoor":
		return true
	default:
		return false
	}
}

func extractProviderFlag(args []string) (provider string, remaining []string, err error) {
	provider = "cloudflare"
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			remaining = append(remaining, args[i+1:]...)
			break
		}
		if a == "--provider" || a == "-provider" {
			if i+1 >= len(args) {
				return "", nil, fmt.Errorf("flag %s needs a provider ID (cloudflare|fastly|cloudfront|akamai|gcore|bunny)", a)
			}
			provider = strings.ToLower(strings.TrimSpace(args[i+1]))
			i++
			continue
		}
		if strings.HasPrefix(a, "--provider=") {
			provider = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(a, "--provider=")))
			continue
		}
		if strings.HasPrefix(a, "-provider=") {
			provider = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(a, "-provider=")))
			continue
		}
		remaining = append(remaining, a)
	}
	if !isValidCDNProvider(provider) {
		return "", nil, fmt.Errorf("unsupported CDN provider %q (use cloudflare|fastly|cloudfront|akamai|gcore|bunny)", provider)
	}
	return provider, remaining, nil
}

func currentCDNCustomIPsMap(snap client.Snapshot) map[string][]string {
	out := map[string][]string{}
	if len(snap.Cloudflare.Providers) > 0 {
		for _, p := range snap.Cloudflare.Providers {
			id := strings.ToLower(strings.TrimSpace(p.ID))
			if id != "" && len(p.CustomIPs) > 0 {
				out[id] = append([]string(nil), p.CustomIPs...)
			}
		}
		return out
	}
	if probeRaw, ok := snap.Config["probe"].(map[string]any); ok {
		if rawMap, ok := probeRaw["cdnCustomIPs"].(map[string]any); ok {
			for k, v := range rawMap {
				id := strings.ToLower(strings.TrimSpace(k))
				if arr, ok := v.([]any); ok && id != "" {
					var ips []string
					for _, x := range arr {
						if s, ok := x.(string); ok && strings.TrimSpace(s) != "" {
							ips = append(ips, strings.TrimSpace(s))
						}
					}
					if len(ips) > 0 {
						out[id] = ips
					}
				}
			}
		}
	}
	if len(snap.Cloudflare.CustomIPs) > 0 {
		out["cloudflare"] = append([]string(nil), snap.Cloudflare.CustomIPs...)
	}
	return out
}

func buildCDNCustomIPsPatch(snap client.Snapshot, provider string, ips []string) map[string]any {
	cdnMap := currentCDNCustomIPsMap(snap)
	if len(ips) > 0 {
		cdnMap[provider] = append([]string(nil), ips...)
	} else {
		delete(cdnMap, provider)
	}
	patch := map[string]any{
		"expectedVersion": snap.ConfigVersion,
		"cdnCustomIPs":    cdnMap,
	}
	if provider == "cloudflare" {
		if ips == nil {
			ips = []string{}
		}
		patch["cloudflareCustomIPs"] = ips
	}
	return patch
}

func providerCustomIPs(snap client.Snapshot, provider string) []string {
	for _, p := range snap.Cloudflare.Providers {
		if strings.EqualFold(strings.TrimSpace(p.ID), provider) {
			if p.CustomIPs == nil {
				return []string{}
			}
			return append([]string(nil), p.CustomIPs...)
		}
	}
	if m := currentCDNCustomIPsMap(snap); len(m[provider]) > 0 {
		return m[provider]
	}
	if provider == "cloudflare" && len(snap.Cloudflare.CustomIPs) > 0 {
		return append([]string(nil), snap.Cloudflare.CustomIPs...)
	}
	return []string{}
}

func runCloudflareCustomIPs(ctx context.Context, cli *client.Client, args []string, asJSON bool) int {
	provider, cleanArgs, perr := extractProviderFlag(args)
	if perr != nil {
		fmt.Fprintf(os.Stderr, "%v\n", perr)
		return 2
	}
	subAction := "list"
	var rest []string
	if len(cleanArgs) > 0 {
		subAction = strings.ToLower(cleanArgs[0])
		rest = cleanArgs[1:]
	}
	snap, err := cli.Snapshot(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "cdn custom-ips error: %s\n", termutil.Sanitize(err.Error()))
		return 1
	}
	switch subAction {
	case "list", "ls", "show":
		if len(rest) > 0 {
			fmt.Fprintf(os.Stderr, "unexpected custom-ips list arguments: %v\n", rest)
			return 2
		}
		ips := providerCustomIPs(snap, provider)
		if asJSON {
			printJSON(ips)
			return 0
		}
		if len(ips) == 0 {
			fmt.Printf("No custom %s IPs configured.\n", termutil.Sanitize(provider))
			return 0
		}
		for _, ip := range ips {
			fmt.Println(termutil.Sanitize(ip))
		}
		return 0

	case "set":
		if len(rest) == 0 {
			fmt.Fprintln(os.Stderr, "usage: nhctl cf custom [--provider cloudflare|fastly|cloudfront|akamai|gcore|bunny] set <ip1,ip2,...>")
			return 2
		}
		var ips []string
		for _, a := range rest {
			ips = append(ips, splitCSV(a)...)
		}
		if _, err := cli.PatchConfig(ctx, buildCDNCustomIPsPatch(snap, provider, ips)); err != nil {
			fmt.Fprintf(os.Stderr, "cdn custom-ips set error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		updated, err := cli.Snapshot(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "saved custom IPs, but failed to fetch status: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(updated.Cloudflare)
		} else {
			fmt.Printf("Saved %d custom %s IPs.\n", len(providerCustomIPs(updated, provider)), termutil.Sanitize(provider))
		}
		return 0

	case "clear":
		if len(rest) > 0 {
			fmt.Fprintf(os.Stderr, "unexpected custom-ips clear arguments: %v\n", rest)
			return 2
		}
		if _, err := cli.PatchConfig(ctx, buildCDNCustomIPsPatch(snap, provider, []string{})); err != nil {
			fmt.Fprintf(os.Stderr, "cdn custom-ips clear error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(map[string]any{"provider": provider, "customIps": []string{}})
		} else {
			fmt.Printf("Cleared custom %s IPs.\n", termutil.Sanitize(provider))
		}
		return 0

	default:
		fmt.Fprintf(os.Stderr, "unknown custom-ips action: %s (use list|set <ips>|clear with optional --provider <id>)\n", termutil.Sanitize(subAction))
		return 2
	}
}

func runCloudflareCommand(ctx context.Context, cli *client.Client, args []string, asJSON bool) int {
	action := "status"
	var rest []string
	if len(args) > 0 {
		action = strings.ToLower(args[0])
		rest = args[1:]
	}
	switch action {
	case "status":
		if len(rest) > 0 {
			fmt.Fprintf(os.Stderr, "unexpected cf status arguments: %v\n", rest)
			return 2
		}
		snap, err := cli.Snapshot(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "cf status error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(snap.Cloudflare)
			return 0
		}
		cf := snap.Cloudflare
		fmt.Printf("Enabled   : %v\nPool Size : %d\nSource    : %s\nOrigin    : %s\nCustom IPs: %s\n",
			cf.Enabled, cf.PoolSize, termutil.Sanitize(cf.Source), termutil.Sanitize(cf.Origin),
			termutil.Sanitize(strings.Join(cf.CustomIPs, ", ")))
		if len(cf.Providers) > 0 {
			fmt.Println("CDN Pools :")
			for _, p := range cf.Providers {
				origin := p.Origin
				if origin == "" {
					origin = "-"
				}
				updatedPart := ""
				if !p.UpdatedAt.IsZero() {
					updatedPart = " updated=" + p.UpdatedAt.UTC().Format("2006-01-02T15:04:05Z")
				}
				sourcePart := ""
				if p.Source != "" {
					sourcePart = " source=" + p.Source
				}
				customPart := ""
				if len(p.CustomIPs) > 0 {
					customPart = " custom=[" + strings.Join(p.CustomIPs, ", ") + "]"
				}
				errPart := ""
				if p.LastError != "" {
					errPart = " err=" + p.LastError
				}
				fmt.Printf("  - %-14s (%-10s) pool=%-4d origin=%-8s%s%s%s%s\n",
					termutil.Sanitize(p.Name), termutil.Sanitize(p.ID), p.PoolSize,
					termutil.Sanitize(origin), termutil.Sanitize(updatedPart),
					termutil.Sanitize(sourcePart), termutil.Sanitize(customPart), termutil.Sanitize(errPart))
			}
		}
		if cf.LastError != "" {
			fmt.Printf("Last Error: %s\n", termutil.Sanitize(cf.LastError))
		}
		return 0

	case "refresh":
		fs := flag.NewFlagSet("cf refresh", flag.ContinueOnError)
		provider := fs.String("provider", "", "Optional CDN provider ID (cloudflare|fastly|cloudfront|akamai|gcore|bunny; empty refreshes all)")
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		if fs.NArg() > 0 {
			fmt.Fprintf(os.Stderr, "unexpected cf refresh arguments: %v\n", fs.Args())
			return 2
		}
		pid := strings.ToLower(strings.TrimSpace(*provider))
		if pid != "" && !isValidCDNProvider(pid) {
			fmt.Fprintf(os.Stderr, "unsupported CDN provider %q (use cloudflare|fastly|cloudfront|akamai|gcore|bunny)\n", termutil.Sanitize(pid))
			return 2
		}
		st, err := cli.CloudflareRefreshProvider(ctx, pid)
		if err != nil {
			fmt.Fprintf(os.Stderr, "cf refresh error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(st)
		} else {
			fmt.Printf("Refreshed CDN pool: poolSize=%d origin=%s providers=%d\n", st.PoolSize, termutil.Sanitize(st.Origin), len(st.Providers))
		}
		return 0

	case "custom-ips", "custom", "ips":
		return runCloudflareCustomIPs(ctx, cli, rest, asJSON)

	default:
		fmt.Fprintf(os.Stderr, "unknown cf action: %s (use status|refresh|custom|custom-ips)\n", termutil.Sanitize(action))
		return 2
	}
}

func runIPUpdateCommand(ctx context.Context, cli *client.Client, args []string, asJSON bool) int {
	action := "status"
	var rest []string
	if len(args) > 0 {
		action = strings.ToLower(args[0])
		rest = args[1:]
	}
	switch action {
	case "status":
		if len(rest) > 0 {
			fmt.Fprintf(os.Stderr, "unexpected ip-update status arguments: %v\n", rest)
			return 2
		}
		st, err := cli.IPAutoUpdateStatus(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ip-update status error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(st)
		} else {
			fmt.Printf("Running        : %v (enabled=%v)\n", st.Running, st.Enabled)
			fmt.Printf("Schedule       : %d attempts per %ds (spacing=%ds, retryBackoff=%ds)\n",
				st.AttemptsPerInterval, st.IntervalSec, st.AttemptSpacingSec, st.RetryBackoffSec)
			fmt.Printf("Actions        : refreshCF=%v probe=%v apply=%v\n",
				st.RefreshCloudflarePool, st.ProbeOnUpdate, st.ApplyOnUpdate)
			fmt.Printf("Telemetry      : windowAttempts=%d totalAttempts=%d poolSize=%d\n",
				st.AttemptsInWindow, st.TotalAttempts, st.LastPoolSize)
			if st.LastError != "" {
				fmt.Printf("Last Error     : %s\n", termutil.Sanitize(st.LastError))
			}
		}
		return 0

	case "start":
		if len(rest) > 0 {
			fmt.Fprintf(os.Stderr, "unexpected ip-update start arguments: %v\n", rest)
			return 2
		}
		st, err := cli.IPAutoUpdateStart(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ip-update start error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(st)
		} else {
			fmt.Printf("IP auto-update started: running=%v interval=%ds attempts=%d\n", st.Running, st.IntervalSec, st.AttemptsPerInterval)
		}
		return 0

	case "stop":
		if len(rest) > 0 {
			fmt.Fprintf(os.Stderr, "unexpected ip-update stop arguments: %v\n", rest)
			return 2
		}
		st, err := cli.IPAutoUpdateStop(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ip-update stop error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(st)
		} else {
			fmt.Printf("IP auto-update stopped: running=%v\n", st.Running)
		}
		return 0

	case "run":
		if len(rest) > 0 {
			fmt.Fprintf(os.Stderr, "unexpected ip-update run arguments: %v\n", rest)
			return 2
		}
		st, err := cli.IPAutoUpdateRunNow(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ip-update run error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(st)
		} else {
			fmt.Printf("IP auto-update run complete: attempts=%d poolSize=%d\n", st.TotalAttempts, st.LastPoolSize)
		}
		if errMsg := strings.TrimSpace(st.LastError); errMsg != "" {
			fmt.Fprintf(os.Stderr, "ip-update run failed: %s\n", termutil.Sanitize(errMsg))
			return 1
		}
		return 0

	case "cf-ips":
		return runCloudflareCustomIPs(ctx, cli, rest, asJSON)

	case "config":
		snap, err := cli.Snapshot(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ip-update config error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		cur := snap.IPAutoUpdate
		fs := flag.NewFlagSet("ip-update config", flag.ContinueOnError)
		enFlag := fs.Bool("enabled", cur.Enabled, "Enable scheduled IP auto-update")
		interval := fs.Int("interval", cur.IntervalSec, "Interval window in seconds (60-604800)")
		attempts := fs.Int("attempts", cur.AttemptsPerInterval, "Scheduled attempts per interval (1-120)")
		backoff := fs.Int("retry-backoff", cur.RetryBackoffSec, "Retry backoff in seconds (0-3600)")
		refreshCFFlag := fs.Bool("refresh-cf", cur.RefreshCloudflarePool, "Refresh Cloudflare IP pool")
		probeFlag := fs.Bool("probe", cur.ProbeOnUpdate, "Probe enabled rules on update")
		applyFlag := fs.Bool("apply", cur.ApplyOnUpdate, "Apply optimal IPs on update")
		feedsStr := fs.String("feeds", "__keep__", "Comma-separated custom IP/CIDR feed URLs (empty to clear)")
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		if fs.NArg() > 0 {
			fmt.Fprintf(os.Stderr, "unexpected ip-update config arguments: %v\n", fs.Args())
			return 2
		}
		visited := map[string]bool{}
		fs.Visit(func(f *flag.Flag) { visited[f.Name] = true })
		if visited["interval"] && (*interval < 60 || *interval > 604800) {
			fmt.Fprintln(os.Stderr, "ip-update config error: --interval must be between 60 and 604800 seconds")
			return 2
		}
		if visited["attempts"] && (*attempts < 1 || *attempts > 120) {
			fmt.Fprintln(os.Stderr, "ip-update config error: --attempts must be between 1 and 120")
			return 2
		}
		if visited["retry-backoff"] && (*backoff < 0 || *backoff > 3600) {
			fmt.Fprintln(os.Stderr, "ip-update config error: --retry-backoff must be between 0 and 3600 seconds")
			return 2
		}
		enabledVal := cur.Enabled
		intervalVal := *interval
		attemptsVal := *attempts
		backoffVal := *backoff
		refreshCFVal := cur.RefreshCloudflarePool
		probeVal := cur.ProbeOnUpdate
		applyVal := cur.ApplyOnUpdate
		if visited["enabled"] {
			enabledVal = *enFlag
		}
		if visited["refresh-cf"] {
			refreshCFVal = *refreshCFFlag
		}
		if visited["probe"] {
			probeVal = *probeFlag
		}
		if visited["apply"] {
			applyVal = *applyFlag
		}
		next := client.IPAutoUpdatePatch{
			Enabled:               &enabledVal,
			IntervalSec:           &intervalVal,
			AttemptsPerInterval:   &attemptsVal,
			RetryBackoffSec:       &backoffVal,
			RefreshCloudflarePool: &refreshCFVal,
			ProbeOnUpdate:         &probeVal,
			ApplyOnUpdate:         &applyVal,
		}
		if *feedsStr != "__keep__" {
			feeds := splitCSV(*feedsStr)
			if feeds == nil {
				feeds = []string{}
			}
			next.CustomFeedURLs = &feeds
		}
		if _, err := cli.PatchConfig(ctx, map[string]any{
			"expectedVersion": snap.ConfigVersion,
			"ipAutoUpdate":    next,
		}); err != nil {
			fmt.Fprintf(os.Stderr, "ip-update config save error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		updated, err := cli.IPAutoUpdateStatus(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ip-update config saved, but failed to fetch updated status: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(updated)
		} else {
			fmt.Printf("IP auto-update config updated: enabled=%v interval=%ds attempts=%d backoff=%ds\n",
				updated.Enabled, updated.IntervalSec, updated.AttemptsPerInterval, updated.RetryBackoffSec)
		}
		return 0

	default:
		fmt.Fprintf(os.Stderr, "unknown ip-update action: %s (use status|start|stop|run|config|cf-ips)\n", termutil.Sanitize(action))
		return 2
	}
}

func printSpeedTestStatus(st client.SpeedTestScheduleStatus) {
	fmt.Printf("Running        : %v (enabled=%v)\n", st.Running, st.Enabled)
	fmt.Printf("Schedule       : interval=%ds applyOnSuccess=%v\n", st.IntervalSec, st.ApplyOnSuccess)
	fmt.Printf("Telemetry      : runs=%d avg=%.1f KB/s max=%.1f KB/s\n", st.RunCount, st.LastAvgKBps, st.LastMaxKBps)
	if !st.LastRunAt.IsZero() {
		fmt.Printf("Last Run       : %s\n", st.LastRunAt.UTC().Format("2006-01-02 15:04:05Z"))
	}
	if !st.NextRunAt.IsZero() {
		fmt.Printf("Next Run       : %s\n", st.NextRunAt.UTC().Format("2006-01-02 15:04:05Z"))
	}
	if st.LastError != "" {
		fmt.Printf("Last Error     : %s\n", termutil.Sanitize(st.LastError))
	}
}

func runSpeedTestCommand(ctx context.Context, cli *client.Client, args []string, asJSON bool) int {
	action := "status"
	var rest []string
	if len(args) > 0 {
		action = strings.ToLower(args[0])
		rest = args[1:]
	}
	switch action {
	case "status":
		if len(rest) > 0 {
			fmt.Fprintf(os.Stderr, "unexpected speed-test status arguments: %v\n", rest)
			return 2
		}
		st, err := cli.SpeedTestStatus(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "speed-test status error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(st)
		} else {
			printSpeedTestStatus(st)
		}
		return 0

	case "start":
		if len(rest) > 0 {
			fmt.Fprintf(os.Stderr, "unexpected speed-test start arguments: %v\n", rest)
			return 2
		}
		st, err := cli.SpeedTestStart(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "speed-test start error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(st)
		} else {
			printSpeedTestStatus(st)
		}
		return 0

	case "stop":
		if len(rest) > 0 {
			fmt.Fprintf(os.Stderr, "unexpected speed-test stop arguments: %v\n", rest)
			return 2
		}
		st, err := cli.SpeedTestStop(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "speed-test stop error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(st)
		} else {
			printSpeedTestStatus(st)
		}
		return 0

	case "run":
		if len(rest) > 0 {
			fmt.Fprintf(os.Stderr, "unexpected speed-test run arguments: %v\n", rest)
			return 2
		}
		job, err := cli.SpeedTestRun(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "speed-test run error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		final, err := cli.WaitJob(ctx, job.JobID, func(s client.JobSnapshot) {
			if !asJSON {
				fmt.Fprintf(os.Stderr, "[%s] %d/%d %s\n", termutil.Sanitize(s.Phase), s.Done, s.Total, termutil.Sanitize(s.Message))
			}
		})
		if err != nil || final.Status != "completed" {
			fmt.Fprintf(os.Stderr, "speed-test run failed: %s\n", formatJobFailure(final, err))
			return 1
		}
		if asJSON {
			if final.Report != nil {
				printJSON(final.Report)
			} else {
				printJSON(final)
			}
			return 0
		}
		raw, _ := json.Marshal(final.Report)
		var results []client.RuleProbeResult
		var appliedEntries, appliedDynamic int
		applied := false
		if json.Unmarshal(raw, &results) != nil {
			var outcome client.ApplyOutcome
			if json.Unmarshal(raw, &outcome) == nil && (len(outcome.Results) > 0 || outcome.Action != "") {
				results = outcome.Results
				appliedEntries, appliedDynamic = outcome.EntryCount, outcome.DynamicEntryCount
				applied = outcome.HostsCommitted
			}
		}
		if len(results) == 0 {
			printJSON(final.Report)
			return 0
		}
		var sumKBps, maxKBps float64
		tested := 0
		for _, r := range results {
			if r.SpeedKBps > 0 {
				sumKBps += r.SpeedKBps
				tested++
				if r.SpeedKBps > maxKBps {
					maxKBps = r.SpeedKBps
				}
			}
			fmt.Printf("  %-24s %-10s %-16s %6.1fms  %8.1f KB/s\n",
				termutil.Sanitize(r.RuleName),
				termutil.Sanitize(r.Status),
				termutil.Sanitize(r.SelectedIP),
				r.BestLatencyMs,
				r.SpeedKBps)
		}
		avgKBps := 0.0
		if tested > 0 {
			avgKBps = sumKBps / float64(tested)
		}
		if applied {
			fmt.Printf("Speed Test Summary: tested=%d avg=%.1f KB/s max=%.1f KB/s (applied=%d entries, dynamic=%d)\n", tested, avgKBps, maxKBps, appliedEntries, appliedDynamic)
		} else {
			fmt.Printf("Speed Test Summary: tested=%d avg=%.1f KB/s max=%.1f KB/s\n", tested, avgKBps, maxKBps)
		}
		return 0

	case "set", "config":
		fs := flag.NewFlagSet("speed-test set", flag.ContinueOnError)
		enFlag := fs.Bool("enabled", false, "Enable scheduled speed testing")
		interval := fs.Int("interval", -1, "Speed test interval in seconds (60-86400)")
		applyFlag := fs.Bool("apply", false, "Apply optimized hosts on success")
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		if fs.NArg() > 0 {
			fmt.Fprintf(os.Stderr, "unexpected speed-test set arguments: %v\n", fs.Args())
			return 2
		}
		visited := map[string]bool{}
		fs.Visit(func(f *flag.Flag) { visited[f.Name] = true })
		var patch client.SpeedTestSchedulePatch
		changed := false
		if visited["enabled"] {
			v := *enFlag
			patch.Enabled = &v
			changed = true
		}
		if visited["interval"] {
			if *interval < 60 || *interval > 86400 {
				fmt.Fprintln(os.Stderr, "speed-test set error: --interval must be between 60 and 86400 seconds")
				return 2
			}
			v := *interval
			patch.IntervalSec = &v
			changed = true
		}
		if visited["apply"] {
			v := *applyFlag
			patch.ApplyOnSuccess = &v
			changed = true
		}
		if !changed {
			fmt.Fprintln(os.Stderr, "usage: nhctl speed-test set [--enabled[=true|false]] [--interval <sec>] [--apply[=true|false]]")
			return 2
		}
		snap, err := cli.Snapshot(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "speed-test set error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if _, err := cli.PatchConfig(ctx, map[string]any{
			"expectedVersion":   snap.ConfigVersion,
			"speedTestSchedule": patch,
		}); err != nil {
			fmt.Fprintf(os.Stderr, "speed-test set save error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		updated, err := cli.SpeedTestStatus(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "speed-test settings saved, but failed to fetch status: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(updated)
		} else {
			printSpeedTestStatus(updated)
		}
		return 0

	default:
		fmt.Fprintf(os.Stderr, "unknown speed-test action: %s (use status|start|stop|run|set)\n", termutil.Sanitize(action))
		return 2
	}
}

func runCACommand(ctx context.Context, cli *client.Client, args []string, asJSON bool) int {
	action := "status"
	var rest []string
	if len(args) > 0 {
		action = strings.ToLower(args[0])
		rest = args[1:]
	}
	switch action {
	case "status":
		if len(rest) > 0 {
			fmt.Fprintf(os.Stderr, "unexpected ca status arguments: %v\n", rest)
			return 2
		}
		snap, err := cli.Snapshot(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ca status error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(snap.CA)
			return 0
		}
		fmt.Printf("Exists : %v (valid=%v, systemTrusted=%v, nssTrusted=%v, firefoxPolicy=%v)\n",
			snap.CA.Exists, snap.CA.Valid, snap.CA.SystemTrusted, snap.CA.NSSTrusted, snap.CA.FirefoxPolicyInstalled)
		if snap.CA.CertPath != "" {
			fmt.Printf("Cert   : %s\n", termutil.Sanitize(snap.CA.CertPath))
		}
		if snap.CA.BundlePath != "" {
			fmt.Printf("Bundle : %s\n", termutil.Sanitize(snap.CA.BundlePath))
		}
		if snap.CA.FirefoxPolicyPath != "" {
			fmt.Printf("Firefox: %s (installed=%v)\n", termutil.Sanitize(snap.CA.FirefoxPolicyPath), snap.CA.FirefoxPolicyInstalled)
		}
		if snap.CA.FingerprintSHA256 != "" {
			fmt.Printf("SHA256 : %s\n", termutil.Sanitize(snap.CA.FingerprintSHA256))
		}
		if !snap.CA.NotAfter.IsZero() {
			fmt.Printf("Expires: %s\n", snap.CA.NotAfter.Format("2006-01-02"))
		}
		return 0
	case "init":
		if len(rest) > 0 {
			fmt.Fprintf(os.Stderr, "unexpected ca init arguments: %v\n", rest)
			return 2
		}
		st, err := cli.CAInit(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ca init error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(st)
		} else {
			fmt.Printf("CA initialized: exists=%v valid=%v cert=%s\n", st.Exists, st.Valid, termutil.Sanitize(st.CertPath))
		}
		return 0
	case "install":
		if len(rest) > 0 {
			fmt.Fprintf(os.Stderr, "unexpected ca install arguments: %v\n", rest)
			return 2
		}
		st, err := cli.CAInstall(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ca install error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(st)
		} else {
			fmt.Printf("CA trust installed: systemTrusted=%v nssTrusted=%v\n", st.SystemTrusted, st.NSSTrusted)
		}
		return 0
	case "remove":
		if len(rest) > 0 {
			fmt.Fprintf(os.Stderr, "unexpected ca remove arguments: %v\n", rest)
			return 2
		}
		st, err := cli.CARemove(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ca remove error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(st)
		} else {
			fmt.Printf("CA trust removed: systemTrusted=%v nssTrusted=%v\n", st.SystemTrusted, st.NSSTrusted)
		}
		return 0
	case "rotate":
		fs := flag.NewFlagSet("ca rotate", flag.ContinueOnError)
		reinstall := fs.Bool("reinstall-trust", true, "Re-install trust store entry after rotating CA")
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		if fs.NArg() > 0 {
			fmt.Fprintf(os.Stderr, "unexpected ca rotate arguments: %v\n", fs.Args())
			return 2
		}
		st, err := cli.CARotate(ctx, *reinstall)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ca rotate error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(st)
		} else {
			fmt.Printf("CA rotated: valid=%v systemTrusted=%v sha256=%s\n", st.Valid, st.SystemTrusted, termutil.Sanitize(st.FingerprintSHA256))
		}
		return 0
	case "export":
		fs := flag.NewFlagSet("ca export", flag.ContinueOnError)
		var outPath string
		fs.StringVar(&outPath, "out", "", "Optional destination file path for Root CA PEM certificate")
		fs.StringVar(&outPath, "o", "", "Alias for --out")
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		if fs.NArg() > 0 {
			fmt.Fprintf(os.Stderr, "unexpected ca export arguments: %v\n", fs.Args())
			return 2
		}
		pemBytes, err := cli.DownloadCACert(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ca export error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		return writePEMOutput("ca export", "Root CA PEM", pemBytes, outPath, asJSON)

	case "bundle":
		fs := flag.NewFlagSet("ca bundle", flag.ContinueOnError)
		var outPath string
		fs.StringVar(&outPath, "out", "", "Optional destination file path for Core combined CA bundle PEM")
		fs.StringVar(&outPath, "o", "", "Alias for --out")
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		if fs.NArg() > 0 {
			fmt.Fprintf(os.Stderr, "unexpected ca bundle arguments: %v\n", fs.Args())
			return 2
		}
		pemBytes, err := cli.DownloadCABundle(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ca bundle error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		return writePEMOutput("ca bundle", "Combined CA bundle PEM", pemBytes, outPath, asJSON)

	case "firefox":
		sub := "policy"
		var subRest []string
		if len(rest) > 0 {
			sub = strings.ToLower(strings.TrimSpace(rest[0]))
			subRest = rest[1:]
		}
		if len(subRest) > 0 {
			fmt.Fprintf(os.Stderr, "unexpected ca firefox %s arguments: %v\n", termutil.Sanitize(sub), subRest)
			return 2
		}
		switch sub {
		case "policy", "show":
			res, err := cli.CAFirefoxPolicy(ctx)
			if err != nil {
				fmt.Fprintf(os.Stderr, "ca firefox policy error: %s\n", termutil.Sanitize(err.Error()))
				return 1
			}
			if asJSON {
				printJSON(res)
				return 0
			}
			if res.CertPath != "" {
				fmt.Printf("Cert Path  : %s\n", termutil.Sanitize(res.CertPath))
			}
			if len(res.Paths) > 0 {
				keys := make([]string, 0, len(res.Paths))
				for k := range res.Paths {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				for _, k := range keys {
					fmt.Printf("Policy (%-7s): %s\n", termutil.Sanitize(k), termutil.Sanitize(res.Paths[k]))
				}
			}
			if res.PolicyJSON != "" {
				fmt.Println(termutil.SanitizeMultiline(res.PolicyJSON))
			}
			return 0

		case "apply", "install":
			res, err := cli.ApplyFirefoxPolicy(ctx)
			if err != nil {
				fmt.Fprintf(os.Stderr, "ca firefox apply error: %s\n", termutil.Sanitize(err.Error()))
				return 1
			}
			if asJSON {
				printJSON(res)
				return 0
			}
			fmt.Printf("Firefox Policy: applied=%v installed=%v restartRequired=%v\n", res.Applied, res.Installed, res.RestartRequired)
			if res.Path != "" {
				fmt.Printf("Policy Path   : %s\n", termutil.Sanitize(res.Path))
			}
			if res.CertPath != "" {
				fmt.Printf("Cert Path     : %s\n", termutil.Sanitize(res.CertPath))
			}
			if res.Message != "" {
				fmt.Printf("Message       : %s\n", termutil.Sanitize(res.Message))
			}
			return 0

		case "remove", "uninstall":
			res, err := cli.RemoveFirefoxPolicy(ctx)
			if err != nil {
				fmt.Fprintf(os.Stderr, "ca firefox remove error: %s\n", termutil.Sanitize(err.Error()))
				return 1
			}
			if asJSON {
				printJSON(res)
				return 0
			}
			fmt.Printf("Firefox Policy: removed=%v installed=%v restartRequired=%v\n", res.Removed, res.Installed, res.RestartRequired)
			if res.Path != "" {
				fmt.Printf("Policy Path   : %s\n", termutil.Sanitize(res.Path))
			}
			if res.Message != "" {
				fmt.Printf("Message       : %s\n", termutil.Sanitize(res.Message))
			}
			return 0

		default:
			fmt.Fprintf(os.Stderr, "unknown ca firefox action: %s (use policy|apply|remove)\n", termutil.Sanitize(sub))
			return 2
		}

	case "git":
		sub := "status"
		var subRest []string
		if len(rest) > 0 {
			sub = strings.ToLower(strings.TrimSpace(rest[0]))
			subRest = rest[1:]
		}
		mgr := cliGitCAManager
		if mgr == nil {
			mgr = gitca.DefaultManager()
		}
		switch sub {
		case "status":
			if len(subRest) > 0 {
				fmt.Fprintf(os.Stderr, "unexpected ca git status arguments: %v\n", subRest)
				return 2
			}
			st := mgr.Status(ctx)
			if asJSON {
				printJSON(st)
				return 0
			}
			fmt.Printf("Git Available : %v", st.GitAvailable)
			if st.GitVersion != "" {
				fmt.Printf(" (%s)", termutil.Sanitize(st.GitVersion))
			}
			fmt.Println()
			fmt.Printf("sslBackend    : %s\n", termutil.Sanitize(emptyDash(st.SSLBackend)))
			fmt.Printf("sslCAInfo     : %s\n", termutil.Sanitize(emptyDash(st.SSLCAInfo)))
			if st.Managed {
				fmt.Printf("Managed by NH : true (mode=%s)\n", termutil.Sanitize(st.ManagedMode))
			} else {
				fmt.Println("Managed by NH : false")
			}
			if st.BundlePath != "" {
				fmt.Printf("User Bundle   : %s (exists=%v)\n", termutil.Sanitize(st.BundlePath), st.BundleExists)
			}
			if st.Error != "" {
				fmt.Fprintf(os.Stderr, "ca git status error: %s\n", termutil.Sanitize(st.Error))
				return 1
			}
			return 0

		case "apply":
			gfs := flag.NewFlagSet("ca git apply", flag.ContinueOnError)
			useBundle := gfs.Bool("bundle", false, "Use Core combined CA bundle PEM (http.sslCAInfo) instead of OS native backend")
			if err := gfs.Parse(subRest); err != nil {
				return 2
			}
			if gfs.NArg() > 0 {
				fmt.Fprintf(os.Stderr, "unexpected ca git apply arguments: %v\n", gfs.Args())
				return 2
			}
			res, err := mgr.Apply(ctx, cli.DownloadCABundle, gitca.ApplyOptions{UseBundle: *useBundle})
			if err != nil {
				fmt.Fprintf(os.Stderr, "ca git apply error: %s\n", termutil.Sanitize(err.Error()))
				return 1
			}
			if asJSON {
				printJSON(res)
				return 0
			}
			fmt.Printf("Git CA Trust  : applied=%v mode=%s\n", res.Applied, termutil.Sanitize(res.Mode))
			if res.SSLBackend != "" {
				fmt.Printf("sslBackend    : %s\n", termutil.Sanitize(res.SSLBackend))
			}
			if res.SSLCAInfo != "" {
				fmt.Printf("sslCAInfo     : %s\n", termutil.Sanitize(res.SSLCAInfo))
			}
			if res.Message != "" {
				fmt.Printf("Message       : %s\n", termutil.Sanitize(res.Message))
			}
			return 0

		case "remove", "uninstall":
			if len(subRest) > 0 {
				fmt.Fprintf(os.Stderr, "unexpected ca git remove arguments: %v\n", subRest)
				return 2
			}
			res, err := devca.RemoveGit(ctx, mgr)
			if err != nil {
				fmt.Fprintf(os.Stderr, "ca git remove error: %s\n", termutil.Sanitize(err.Error()))
				return 1
			}
			if asJSON {
				printJSON(res)
				return 0
			}
			fmt.Printf("Git CA Trust  : removed=%v\n", res.Removed)
			if res.Message != "" {
				fmt.Printf("Message       : %s\n", termutil.Sanitize(res.Message))
			}
			return 0

		default:
			fmt.Fprintf(os.Stderr, "unknown ca git action: %s (use status|apply|remove)\n", termutil.Sanitize(sub))
			return 2
		}

	case "devtools", "dev":
		sub := "status"
		var subRest []string
		if len(rest) > 0 {
			sub = strings.ToLower(strings.TrimSpace(rest[0]))
			subRest = rest[1:]
		}
		mgr := cliDevCAManager
		if mgr == nil {
			mgr = devca.DefaultManager()
		}
		parseToolArgs := func(raw []string) ([]string, error) {
			var flat []string
			for _, a := range raw {
				flat = append(flat, splitCSV(a)...)
			}
			return devca.NormalizeTools(flat)
		}
		toolNamesFromReport := func(items []devca.ToolStatus) string {
			names := make([]string, 0, len(items))
			for _, it := range items {
				names = append(names, it.Tool)
			}
			return strings.Join(names, ", ")
		}
		switch sub {
		case "status":
			tools, terr := parseToolArgs(subRest)
			if terr != nil {
				fmt.Fprintf(os.Stderr, "ca devtools status error: %s\n", termutil.Sanitize(terr.Error()))
				return 2
			}
			st, err := mgr.Status(ctx, tools)
			if err != nil {
				fmt.Fprintf(os.Stderr, "ca devtools status error: %s\n", termutil.Sanitize(err.Error()))
				return 1
			}
			if asJSON {
				printJSON(st)
				return 0
			}
			if st.BundlePath != "" {
				fmt.Printf("Bundle  : %s (exists=%v)\n", termutil.Sanitize(st.BundlePath), st.BundleExists)
			}
			if st.Platform != "" {
				fmt.Printf("Platform: %s\n", termutil.Sanitize(st.Platform))
			}
			fmt.Printf("%-8s  %-7s  %-28s  %s\n", "TOOL", "MANAGED", "VARS", "DETAIL")
			for _, it := range st.Tools {
				vars := strings.Join(it.EnvVars, ",")
				if vars == "" {
					vars = "-"
				}
				detail := it.Detail
				if it.Error != "" {
					detail = "ERR: " + it.Error
				}
				fmt.Printf("%-8s  %-7v  %-28s  %s\n",
					termutil.Sanitize(it.Tool), it.Managed, termutil.Sanitize(vars), termutil.Sanitize(detail))
			}
			return 0

		case "apply":
			dfs := flag.NewFlagSet("ca devtools apply", flag.ContinueOnError)
			useBundle := dfs.Bool("bundle", false, "For git, use combined CA bundle PEM (http.sslCAInfo) instead of OS native backend")
			if err := dfs.Parse(reorderBoolFlagsFirst(subRest, map[string]bool{"bundle": true})); err != nil {
				return 2
			}
			tools, terr := parseToolArgs(dfs.Args())
			if terr != nil {
				fmt.Fprintf(os.Stderr, "ca devtools apply error: %s\n", termutil.Sanitize(terr.Error()))
				return 2
			}
			res, err := mgr.Apply(ctx, tools, cli.DownloadCABundle, devca.ApplyOptions{UseBundleForGit: *useBundle})
			if err != nil {
				fmt.Fprintf(os.Stderr, "ca devtools apply error: %s\n", termutil.Sanitize(err.Error()))
				return 1
			}
			if asJSON {
				printJSON(res)
				return 0
			}
			fmt.Printf("Dev-Tool CA Apply: applied=%v tools=%s\n", res.Applied, termutil.Sanitize(toolNamesFromReport(res.Tools)))
			if res.BundlePath != "" {
				fmt.Printf("Bundle           : %s\n", termutil.Sanitize(res.BundlePath))
			}
			if res.Message != "" {
				fmt.Printf("Message          : %s\n", termutil.Sanitize(res.Message))
			}
			return 0

		case "remove", "uninstall":
			tools, terr := parseToolArgs(subRest)
			if terr != nil {
				fmt.Fprintf(os.Stderr, "ca devtools remove error: %s\n", termutil.Sanitize(terr.Error()))
				return 2
			}
			res, err := mgr.Remove(ctx, tools)
			if err != nil {
				fmt.Fprintf(os.Stderr, "ca devtools remove error: %s\n", termutil.Sanitize(err.Error()))
				return 1
			}
			if asJSON {
				printJSON(res)
				return 0
			}
			fmt.Printf("Dev-Tool CA Remove: removed=%v tools=%s\n", res.Removed, termutil.Sanitize(toolNamesFromReport(res.Tools)))
			if res.Message != "" {
				fmt.Printf("Message           : %s\n", termutil.Sanitize(res.Message))
			}
			return 0

		default:
			fmt.Fprintf(os.Stderr, "unknown ca devtools action: %s (use status|apply|remove [git|node|python|cargo|all])\n", termutil.Sanitize(sub))
			return 2
		}

	default:
		fmt.Fprintf(os.Stderr, "unknown ca action: %s (use status|init|install|remove|rotate|export|bundle|firefox|git|devtools)\n", termutil.Sanitize(action))
		return 2
	}
}

func emptyDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "(unset)"
	}
	return s
}

func writePEMOutput(cmdLabel, desc string, pemBytes []byte, outPath string, asJSON bool) int {
	dest := strings.TrimSpace(outPath)
	if dest == "" {
		writeRawOrSanitizedStdout(pemBytes)
		return 0
	}
	if info, lerr := os.Lstat(dest); lerr == nil && info.Mode()&os.ModeSymlink != 0 {
		fmt.Fprintf(os.Stderr, "%s error: refusing to overwrite symlink %s\n", cmdLabel, termutil.Sanitize(dest))
		return 1
	}
	absDest, aerr := filepath.Abs(dest)
	if aerr != nil {
		fmt.Fprintf(os.Stderr, "%s error: %s\n", cmdLabel, termutil.Sanitize(aerr.Error()))
		return 1
	}
	tmp, terr := os.CreateTemp(filepath.Dir(absDest), ".nh-ca-*.pem.tmp")
	if terr != nil {
		fmt.Fprintf(os.Stderr, "%s error: %s\n", cmdLabel, termutil.Sanitize(terr.Error()))
		return 1
	}
	tmpPath := tmp.Name()
	if _, werr := tmp.Write(pemBytes); werr != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		fmt.Fprintf(os.Stderr, "%s error: %s\n", cmdLabel, termutil.Sanitize(werr.Error()))
		return 1
	}
	_ = tmp.Chmod(0o644)
	if cerr := tmp.Close(); cerr != nil {
		_ = os.Remove(tmpPath)
		fmt.Fprintf(os.Stderr, "%s error: %s\n", cmdLabel, termutil.Sanitize(cerr.Error()))
		return 1
	}
	if rerr := os.Rename(tmpPath, absDest); rerr != nil {
		_ = os.Remove(tmpPath)
		fmt.Fprintf(os.Stderr, "%s error: %s\n", cmdLabel, termutil.Sanitize(rerr.Error()))
		return 1
	}
	if asJSON {
		printJSON(map[string]any{"exported": true, "path": absDest, "bytes": len(pemBytes)})
	} else {
		fmt.Printf("Exported %s to %s (%d B).\n", desc, termutil.Sanitize(absDest), len(pemBytes))
	}
	return 0
}

func runServiceCommand(ctx context.Context, g globalOpts, seen map[string]bool, subArgs []string) int {
	action := "status"
	var rest []string
	if len(subArgs) > 0 {
		action = strings.ToLower(subArgs[0])
		rest = subArgs[1:]
	}
	if len(rest) > 0 {
		fmt.Fprintf(os.Stderr, "unexpected service arguments: %v\n", rest)
		return 2
	}
	switch action {
	case "status":
		st := coremgr.StatusService(ctx)
		if g.asJSON {
			printJSON(st)
		} else {
			fmt.Printf("Core Service: installed=%v running=%v (%s/%s) %s\n",
				st.Installed, st.Running, termutil.Sanitize(st.Platform), termutil.Sanitize(st.Manager), termutil.Sanitize(st.Detail))
		}
		if st.Warning != "" {
			fmt.Fprintf(os.Stderr, "warning: %s\n", termutil.Sanitize(st.Warning))
		}
	case "install":
		svcDataDir := ""
		if seen["data-dir"] {
			svcDataDir = g.dataDir
		}
		svcIPC := ""
		if seen["core-ipc"] {
			svcIPC = g.coreIPC
		}
		st, err := coremgr.InstallService(ctx, coremgr.LaunchOptions{
			CoreBinary: g.coreBin,
			DataDir:    svcDataDir,
			ControlIPC: svcIPC,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "service install error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if g.asJSON {
			printJSON(st)
		} else {
			fmt.Printf("Core Service installed: unit=%s running=%v\n", termutil.Sanitize(st.UnitPath), st.Running)
		}
	case "uninstall", "remove":
		st, err := coremgr.UninstallService(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "service uninstall error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if g.asJSON {
			printJSON(st)
		} else {
			fmt.Printf("Core Service removed: installed=%v running=%v\n", st.Installed, st.Running)
		}
	default:
		fmt.Fprintf(os.Stderr, "unknown service action: %s (use status|install|uninstall)\n", termutil.Sanitize(action))
		return 2
	}
	return 0
}

func prepareWebUIServiceInstallOptions(g globalOpts, seen map[string]bool, rest []string) (coremgr.WebUIServiceOptions, int, error) {
	fs := flag.NewFlagSet("webui service install", flag.ContinueOnError)
	listenFlag := fs.String("listen", "", "Optional explicit listen address override for WebUI service (omit to use webui.json)")
	if err := fs.Parse(rest); err != nil {
		return coremgr.WebUIServiceOptions{}, 2, err
	}
	if fs.NArg() > 0 {
		return coremgr.WebUIServiceOptions{}, 2, fmt.Errorf("unexpected webui service install arguments: %v", fs.Args())
	}
	if seen["webui-auth"] && !g.webuiAuth {
		return coremgr.WebUIServiceOptions{}, 2, errors.New("--webui-auth=false is not allowed for webui service install; keep token authentication enabled")
	}

	listen := strings.TrimSpace(*listenFlag)
	if listen == "" && seen["webui-listen"] {
		listen = strings.TrimSpace(g.webuiListen)
	}
	allowLAN := seen["allow-lan"] && g.allowLAN
	trustProxy := seen["webui-trust-proxy"] && g.webuiTrustProxy
	tokenFile := ""
	if seen["webui-token-file"] {
		tokenFile = strings.TrimSpace(g.webuiTokenFile)
	}

	if listen != "" {
		if err := coremgr.ValidateWebUIServiceListen(listen, allowLAN); err != nil {
			return coremgr.WebUIServiceOptions{}, 2, err
		}
	}

	svcDataDir := ""
	targetDataDir := coremgr.DefaultSystemDataDir()
	if seen["data-dir"] {
		svcDataDir = strings.TrimSpace(g.dataDir)
		if svcDataDir != "" {
			targetDataDir = svcDataDir
		}
	}
	cfg, err := webui.LoadConfig(filepath.Join(targetDataDir, "webui.json"))
	if err != nil {
		return coremgr.WebUIServiceOptions{}, 2, fmt.Errorf("webui service config check failed: %w", err)
	}
	if listen != "" {
		cfg.Listen = listen
	}
	if allowLAN {
		cfg.AllowLAN = true
	}
	if trustProxy {
		cfg.TrustProxy = true
	}
	if tokenFile != "" {
		if !cfg.RequireAuth {
			return coremgr.WebUIServiceOptions{}, 2, errors.New("--webui-token-file requires requireAuth=true in webui.json")
		}
		tok, terr := readSecretFromFileOrEnv(tokenFile, "")
		if terr != nil {
			return coremgr.WebUIServiceOptions{}, 2, terr
		}
		cfg.Token = tok
	}
	if err := webui.ValidateConfig(cfg); err != nil {
		return coremgr.WebUIServiceOptions{}, 2, fmt.Errorf("webui service config check failed: %w", err)
	}

	return coremgr.WebUIServiceOptions{
		Listen:     listen,
		DataDir:    svcDataDir,
		AllowLAN:   allowLAN,
		TrustProxy: trustProxy,
		TokenFile:  tokenFile,
	}, 0, nil
}

func runWebUIServiceCommand(ctx context.Context, g globalOpts, seen map[string]bool, subArgs []string) int {
	action := "status"
	var rest []string
	if len(subArgs) > 0 && !strings.HasPrefix(subArgs[0], "-") {
		action = strings.ToLower(strings.TrimSpace(subArgs[0]))
		rest = subArgs[1:]
	} else {
		rest = subArgs
	}
	switch action {
	case "status":
		if len(rest) > 0 {
			fmt.Fprintf(os.Stderr, "unexpected webui service status arguments: %v\n", rest)
			return 2
		}
		st := coremgr.StatusWebUIService(ctx)
		if g.asJSON {
			printJSON(st)
		} else {
			fmt.Printf("WebUI Service: installed=%v running=%v (%s/%s) %s\n",
				st.Installed, st.Running, termutil.Sanitize(st.Platform), termutil.Sanitize(st.Manager), termutil.Sanitize(st.Detail))
		}
		return 0
	case "install":
		opts, code, err := prepareWebUIServiceInstallOptions(g, seen, rest)
		if err != nil {
			fmt.Fprintf(os.Stderr, "webui service install error: %s\n", termutil.Sanitize(err.Error()))
			return code
		}
		st, err := coremgr.InstallWebUIService(ctx, opts)
		if err != nil {
			fmt.Fprintf(os.Stderr, "webui service install error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if g.asJSON {
			printJSON(st)
		} else {
			fmt.Printf("WebUI Service installed: unit=%s running=%v\n", termutil.Sanitize(st.UnitPath), st.Running)
		}
		return 0
	case "uninstall", "remove":
		if len(rest) > 0 {
			fmt.Fprintf(os.Stderr, "unexpected webui service uninstall arguments: %v\n", rest)
			return 2
		}
		st, err := coremgr.UninstallWebUIService(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "webui service uninstall error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if g.asJSON {
			printJSON(st)
		} else {
			fmt.Printf("WebUI Service removed: installed=%v running=%v\n", st.Installed, st.Running)
		}
		return 0
	case "restart":
		if len(rest) > 0 {
			fmt.Fprintf(os.Stderr, "unexpected webui service restart arguments: %v\n", rest)
			return 2
		}
		st, err := coremgr.RestartWebUIService(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "webui service restart error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if g.asJSON {
			printJSON(st)
		} else {
			fmt.Printf("WebUI Service restarted: installed=%v running=%v\n", st.Installed, st.Running)
		}
		return 0
	default:
		fmt.Fprintf(os.Stderr, "unknown webui service action: %s (use status|install|uninstall|restart)\n", termutil.Sanitize(action))
		return 2
	}
}

func runCoreCommand(ctx context.Context, prov *client.Provider, g globalOpts, subArgs []string) int {
	cli := prov.Current()
	action := "status"
	var rest []string
	if len(subArgs) > 0 {
		action = strings.ToLower(strings.TrimSpace(subArgs[0]))
		rest = subArgs[1:]
	}
	if action == "update" {
		return runCoreUpdateCommand(ctx, cli, g, rest)
	}
	if action == "persist" {
		return runCorePersistCommand(ctx, prov, g, rest)
	}
	if len(rest) > 0 {
		fmt.Fprintf(os.Stderr, "unexpected core arguments: %v\n", rest)
		return 2
	}
	launchOpts := coremgr.LaunchOptions{
		CoreBinary: g.coreBin,
		DataDir:    g.dataDir,
		ControlIPC: g.coreIPC,
	}
	switch action {
	case "status":
		svc := coremgr.StatusService(ctx)
		snap, err := cli.Snapshot(ctx)
		running := err == nil
		if g.asJSON {
			out := map[string]any{
				"running":  running,
				"endpoint": cli.EndpointSummary(),
				"dataDir":  g.dataDir,
				"service":  svc,
			}
			if running {
				out["info"] = snap.Info
			} else if err != nil {
				out["error"] = err.Error()
			}
			printJSON(out)
			return 0
		}
		if running {
			fmt.Printf("Core     : running v%s (pid=%d, mode=%s, %s/%s)\n",
				termutil.Sanitize(snap.Info.Version), snap.Info.PID,
				termutil.Sanitize(snap.Info.Mode), termutil.Sanitize(snap.Info.OS), termutil.Sanitize(snap.Info.Arch))
			fmt.Printf("Endpoint : %s\n", termutil.Sanitize(cli.EndpointSummary()))
		} else {
			fmt.Printf("Core     : stopped / unreachable (%s)\n", termutil.Sanitize(cli.EndpointSummary()))
			if err != nil {
				fmt.Printf("Detail   : %s\n", termutil.Sanitize(err.Error()))
			}
		}
		fmt.Printf("Service  : installed=%v running=%v (%s/%s)\n",
			svc.Installed, svc.Running, termutil.Sanitize(svc.Platform), termutil.Sanitize(svc.Manager))
		return 0

	case "start":
		pid, err := coremgr.StartDetached(launchOpts)
		if err != nil {
			fmt.Fprintf(os.Stderr, "core start error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if g.asJSON {
			printJSON(map[string]any{
				"started": true,
				"pid":     pid,
				"dataDir": g.dataDir,
			})
		} else {
			fmt.Printf("Started networkhelper-core (PID %d)\n", pid)
		}

	case "stop":
		if err := cli.ShutdownCore(ctx); err != nil {
			fmt.Fprintf(os.Stderr, "core stop error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if g.asJSON {
			printJSON(map[string]any{"stopped": true})
		} else {
			fmt.Println("Shutdown signal sent to networkhelper-core.")
		}

	case "restart":
		stoppedPrev := false
		if err := cli.ShutdownCore(ctx); err == nil {
			stoppedPrev = true
			// Wait briefly for the previous instance to exit before spawning a replacement.
			deadline := time.Now().Add(3 * time.Second)
			for time.Now().Before(deadline) {
				if _, serr := cli.Snapshot(ctx); serr != nil {
					break
				}
				select {
				case <-ctx.Done():
					return 1
				case <-time.After(150 * time.Millisecond):
				}
			}
		}
		pid, err := coremgr.StartDetached(launchOpts)
		if err != nil {
			fmt.Fprintf(os.Stderr, "core restart error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if g.asJSON {
			printJSON(map[string]any{
				"restarted":       true,
				"stoppedPrevious": stoppedPrev,
				"pid":             pid,
				"dataDir":         g.dataDir,
			})
		} else {
			fmt.Printf("Restarted networkhelper-core (PID %d)\n", pid)
		}

	case "path":
		binPath, err := coremgr.FindCoreBinary(g.coreBin)
		if err != nil {
			fmt.Fprintf(os.Stderr, "core path error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if g.asJSON {
			printJSON(map[string]any{
				"path":    binPath,
				"dataDir": g.dataDir,
			})
		} else {
			fmt.Println(termutil.Sanitize(binPath))
		}

	default:
		fmt.Fprintf(os.Stderr, "unknown core action: %s (use status|start|stop|restart|persist|path|update)\n", termutil.Sanitize(action))
		return 2
	}
	return 0
}

func runCorePersistCommand(ctx context.Context, prov *client.Provider, g globalOpts, rest []string) int {
	if len(rest) > 1 {
		fmt.Fprintf(os.Stderr, "usage: nhctl core persist [status|on|off]\n")
		return 2
	}
	cfgPath := ""
	if strings.TrimSpace(g.dataDir) != "" {
		cfgPath = filepath.Join(g.dataDir, "webui.json")
	}
	cfg, err := webui.LoadConfig(cfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "core persist config error: %s\n", termutil.Sanitize(err.Error()))
		return 1
	}

	modeArg := "status"
	if len(rest) == 1 {
		modeArg = strings.ToLower(strings.TrimSpace(rest[0]))
	}
	startedPID := 0
	if modeArg != "status" {
		desired, perr := parseBoolStrict("core persist", modeArg)
		if perr != nil {
			fmt.Fprintf(os.Stderr, "%v (use status|on|off)\n", perr)
			return 2
		}
		// A CLI invocation owns only the process it started. Keep the durable
		// write in the same transition so a failed save restores the prior state.
		next := cfg
		next.PersistCore = desired
		commit := func() error {
			if cfgPath == "" {
				return nil
			}
			saved, err := webui.SaveCorePersistence(cfgPath, cfg, desired)
			if err == nil {
				next = saved
			}
			return err
		}
		if desired && strings.TrimSpace(g.coreURL) == "" {
			sess := coremgr.NewSessionController(coremgr.LaunchOptions{
				CoreBinary: g.coreBin, DataDir: g.dataDir, ControlIPC: g.coreIPC,
			}, false, cfg.PersistCore)
			hooks := coreSessionHooks(prov)
			if err := sess.SetPersistWithCommit(ctx, true, hooks, commit); err != nil {
				fmt.Fprintf(os.Stderr, "core persist error: %s\n", termutil.Sanitize(err.Error()))
				return 1
			}
			if current, alive := hooks.ProbeIdentity(ctx); alive && sess.Status(ctx, hooks).EffectiveMode == "detached" {
				startedPID = current.PID
			}
		} else if err := commit(); err != nil {
			fmt.Fprintf(os.Stderr, "core persist save error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		cfg = next
	}

	svc := coremgr.StatusService(ctx)
	snap, ierr := prov.Current().Snapshot(ctx)
	running := ierr == nil
	effectiveMode := "stopped"
	active := false
	if strings.TrimSpace(g.coreURL) != "" {
		effectiveMode = "remote"
		active = running
	} else if svc.Running || (running && strings.EqualFold(snap.Info.Mode, "service")) {
		effectiveMode = "service"
		active = true
	} else if running {
		if startedPID != 0 && startedPID == snap.Info.PID {
			effectiveMode = "detached"
			active = true
		} else {
			effectiveMode = "attached"
		}
	}

	if g.asJSON {
		out := map[string]any{
			"persistCore":      cfg.PersistCore,
			"active":           active,
			"effectiveMode":    effectiveMode,
			"coreRunning":      running,
			"serviceInstalled": svc.Installed,
			"serviceRunning":   svc.Running,
			"configPath":       cfgPath,
		}
		if startedPID > 0 {
			out["startedPid"] = startedPID
		}
		printJSON(out)
		return 0
	}
	fmt.Printf("Persist Core  : %v (%s, active=%v)\n", cfg.PersistCore, effectiveMode, active)
	if startedPID > 0 {
		fmt.Printf("Started Core  : PID %d (detached)\n", startedPID)
	}
	if cfgPath != "" {
		fmt.Printf("Config File   : %s\n", termutil.Sanitize(cfgPath))
	}
	return 0
}
