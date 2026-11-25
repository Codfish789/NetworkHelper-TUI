package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"github.com/Codfish789/NetworkHelper-TUI/internal/buildinfo"
	"github.com/Codfish789/NetworkHelper-TUI/internal/client"
	"github.com/Codfish789/NetworkHelper-TUI/internal/coremgr"
	"github.com/Codfish789/NetworkHelper-TUI/internal/i18n"
	"github.com/Codfish789/NetworkHelper-TUI/internal/tui"
	"github.com/Codfish789/NetworkHelper-TUI/internal/webui"
)

const maxSecretFileBytes = 16 * 1024

type globalOpts struct {
	coreURL        string
	coreIPC        string
	secretFile     string
	dataDir        string
	coreBin        string
	lang           string
	asJSON         bool
	webuiListen    string
	allowLAN       bool
	webuiAuth      bool
	webuiTokenFile string
	webuiTLSCert   string
	webuiTLSKey    string
}

var globalBoolFlags = map[string]bool{
	"json":       true,
	"allow-lan":  true,
	"webui-auth": true,
}

var globalValueFlags = map[string]bool{
	"core-url":         true,
	"core-ipc":         true,
	"secret-file":      true,
	"data-dir":         true,
	"core-bin":         true,
	"lang":             true,
	"webui-listen":     true,
	"webui-token-file": true,
	"webui-tls-cert":   true,
	"webui-tls-key":    true,
}

type parsedCLI struct {
	g                globalOpts
	seen             map[string]bool
	cmd              string
	subArgs          []string
	helpRequested    bool
	versionRequested bool
}

func main() {
	os.Exit(run(os.Args[1:]))
}

func readSecretFromFileOrEnv(path, envName string) (string, error) {
	if p := strings.TrimSpace(path); p != "" {
		info, err := os.Lstat(p)
		if err != nil {
			return "", fmt.Errorf("stat secret file %s: %w", p, err)
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return "", fmt.Errorf("secret file %s must be a regular non-symlink file", p)
		}
		f, err := os.Open(p)
		if err != nil {
			return "", fmt.Errorf("open secret file %s: %w", p, err)
		}
		defer f.Close()
		finfo, err := f.Stat()
		if err != nil {
			return "", fmt.Errorf("stat open secret file %s: %w", p, err)
		}
		if !finfo.Mode().IsRegular() {
			return "", fmt.Errorf("secret file %s must be a regular file", p)
		}
		if finfo.Size() > maxSecretFileBytes {
			return "", fmt.Errorf("secret file %s exceeds maximum size (%d bytes)", p, maxSecretFileBytes)
		}
		raw, err := io.ReadAll(io.LimitReader(f, maxSecretFileBytes+1))
		if err != nil {
			return "", fmt.Errorf("read secret file %s: %w", p, err)
		}
		if len(raw) > maxSecretFileBytes {
			return "", fmt.Errorf("secret file %s exceeds maximum size (%d bytes)", p, maxSecretFileBytes)
		}
		trimmed := strings.TrimSpace(string(raw))
		if trimmed == "" {
			return "", fmt.Errorf("secret file %s is empty", p)
		}
		if strings.ContainsAny(trimmed, "\r\n\x00") {
			return "", fmt.Errorf("secret file %s must be a single-line value without control characters", p)
		}
		return trimmed, nil
	}
	val := strings.TrimSpace(os.Getenv(envName))
	if strings.ContainsAny(val, "\r\n\x00") {
		return "", fmt.Errorf("environment variable %s must not contain newlines or NUL bytes", envName)
	}
	return val, nil
}

func parseBoolStrict(label, raw string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "true", "1", "yes", "on":
		return true, nil
	case "false", "0", "no", "off":
		return false, nil
	default:
		return false, fmt.Errorf("invalid boolean value %q for %s (use true|false)", raw, label)
	}
}

var subcommandValueFlags = map[string]bool{
	"hosts-optimize": true,
	"sni-guard":      true,
	"limit":          true,
	"id":             true,
	"name":           true,
	"url":            true,
	"interval":       true,
	"group-prefix":   true,
	"sha256":         true,
	"ed25519-pubkey": true,
	"signature":      true,
	"enabled":        true,
	"attempts":       true,
	"retry-backoff":  true,
	"refresh-cf":     true,
	"probe":          true,
	"apply":          true,
	"feeds":          true,
}

func parseDashFlag(arg string) (name string, hasEq bool, ok bool) {
	if len(arg) < 2 || arg[0] != '-' || arg == "--" {
		return "", false, false
	}
	var trimmed string
	if strings.HasPrefix(arg, "---") {
		return "", false, false
	}
	if strings.HasPrefix(arg, "--") {
		trimmed = arg[2:]
	} else {
		trimmed = arg[1:]
	}
	if trimmed == "" || trimmed[0] == '-' || trimmed[0] == '=' {
		return "", false, false
	}
	if eq := strings.IndexByte(trimmed, '='); eq >= 0 {
		return trimmed[:eq], true, true
	}
	return trimmed, false, true
}

func isKnownGlobalFlagToken(arg string) bool {
	name, _, ok := parseDashFlag(arg)
	if !ok {
		return false
	}
	return name == "h" || name == "help" || name == "v" || name == "version" || globalBoolFlags[name] || globalValueFlags[name]
}

func parseCLIArgs(args []string) (parsedCLI, error) {
	var out parsedCLI
	out.seen = map[string]bool{}

	var globalArgs []string
	var positional []string
	expectSubFlagValue := false

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if expectSubFlagValue {
			positional = append(positional, arg)
			expectSubFlagValue = false
			continue
		}
		if arg == "--" {
			if len(positional) > 0 {
				positional = append(positional, args[i:]...)
			} else {
				positional = append(positional, args[i+1:]...)
			}
			break
		}
		if strings.HasPrefix(arg, "---") {
			if len(positional) == 0 {
				return out, fmt.Errorf("bad flag syntax: %s", arg)
			}
			positional = append(positional, arg)
			continue
		}
		if name, hasEq, ok := parseDashFlag(arg); ok {
			if name == "h" || name == "help" {
				if hasEq {
					return out, fmt.Errorf("flag %s does not accept a value", arg)
				}
				out.helpRequested = true
				continue
			}
			if (name == "v" || name == "version") && len(positional) == 0 {
				if hasEq {
					return out, fmt.Errorf("flag %s does not accept a value", arg)
				}
				out.versionRequested = true
				continue
			}
			if globalBoolFlags[name] {
				globalArgs = append(globalArgs, arg)
				continue
			}
			if globalValueFlags[name] {
				globalArgs = append(globalArgs, arg)
				if !hasEq {
					if i+1 >= len(args) {
						return out, fmt.Errorf("flag needs an argument: %s", arg)
					}
					if isKnownGlobalFlagToken(args[i+1]) {
						return out, fmt.Errorf("flag %s needs an argument (got flag %q)", arg, args[i+1])
					}
					i++
					globalArgs = append(globalArgs, args[i])
				}
				continue
			}
			if len(positional) == 0 {
				// Unknown flag before any subcommand -> let FlagSet report error cleanly.
				globalArgs = append(globalArgs, arg)
				continue
			}
			if !hasEq && subcommandValueFlags[name] {
				expectSubFlagValue = true
			}
		}
		positional = append(positional, arg)
	}

	fs := flag.NewFlagSet("nhctl", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&out.g.coreURL, "core-url", os.Getenv("NETWORKHELPER_CORE_URL"), "NetworkHelper-Core HTTP URL")
	fs.StringVar(&out.g.coreIPC, "core-ipc", os.Getenv("NETWORKHELPER_CORE_IPC"), "NetworkHelper-Core Unix socket or Named Pipe path")
	fs.StringVar(&out.g.secretFile, "secret-file", "", "Read Core Control API Bearer secret from file (or set NETWORKHELPER_SECRET)")
	fs.StringVar(&out.g.dataDir, "data-dir", coremgr.DefaultDataDir(), "Core data directory for endpoint discovery & WebUI config")
	fs.StringVar(&out.g.coreBin, "core-bin", "", "Path to networkhelper-core binary")
	fs.StringVar(&out.g.lang, "lang", "auto", "UI language: auto | en-US | zh-CN | zh-TW | ja-JP")
	fs.BoolVar(&out.g.asJSON, "json", false, "Emit machine-readable JSON output")
	fs.StringVar(&out.g.webuiListen, "webui-listen", webui.DefaultListen, "Built-in WebUI listen address")
	fs.BoolVar(&out.g.allowLAN, "allow-lan", false, "Allow binding WebUI to non-loopback addresses (default false; requires --webui-auth)")
	fs.BoolVar(&out.g.webuiAuth, "webui-auth", false, "Require Bearer token authentication for WebUI (default false)")
	fs.StringVar(&out.g.webuiTokenFile, "webui-token-file", "", "Read custom static WebUI token from file (or set NETWORKHELPER_WEBUI_TOKEN)")
	fs.StringVar(&out.g.webuiTLSCert, "webui-tls-cert", "", "Optional TLS certificate PEM file for WebUI HTTPS")
	fs.StringVar(&out.g.webuiTLSKey, "webui-tls-key", "", "Optional TLS private key PEM file for WebUI HTTPS")

	if err := fs.Parse(globalArgs); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			out.helpRequested = true
		} else {
			return out, err
		}
	}
	fs.Visit(func(f *flag.Flag) { out.seen[f.Name] = true })

	out.cmd = "tui"
	if len(positional) > 0 {
		out.cmd = strings.ToLower(positional[0])
		out.subArgs = positional[1:]
	}
	return out, nil
}

func run(args []string) int {
	parsed, err := parseCLIArgs(args)
	if err != nil {
		fmt.Fprintf(os.Stderr, "flag error: %v\n", err)
		return 2
	}
	g := parsed.g
	seen := parsed.seen
	lang := i18n.Detect(g.lang)

	if parsed.helpRequested || parsed.cmd == "help" {
		printUsage(lang)
		return 0
	}
	if parsed.versionRequested || parsed.cmd == "version" {
		fmt.Printf("nhctl %s (protocol v%s, commit %s, built %s, %s/%s)\n",
			buildinfo.Version, buildinfo.ExpectedProtocolVersion, buildinfo.Commit, buildinfo.BuildDate, runtime.GOOS, runtime.GOARCH)
		return 0
	}

	coreSecret, err := readSecretFromFileOrEnv(g.secretFile, "NETWORKHELPER_SECRET")
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		return 2
	}

	cmd := parsed.cmd
	subArgs := parsed.subArgs

	webCfgPath := ""
	if strings.TrimSpace(g.dataDir) != "" {
		webCfgPath = filepath.Join(g.dataDir, "webui.json")
	}
	webCfg, webCfgErr := webui.LoadConfig(webCfgPath)
	if webCfgErr != nil {
		// Fail closed on corrupt/invalid webui.json when starting WebUI or TUI so auth is never silently downgraded.
		if cmd == "webui" || cmd == "ui" || cmd == "tui" || cmd == "i" {
			fmt.Fprintf(os.Stderr, "WebUI config error (%s): %v\n", webCfgPath, webCfgErr)
			return 2
		}
		webCfg = webui.DefaultConfig()
	}
	if seen["webui-listen"] {
		webCfg.Listen = g.webuiListen
	}
	if seen["allow-lan"] {
		webCfg.AllowLAN = g.allowLAN
	}
	if seen["webui-auth"] {
		webCfg.RequireAuth = g.webuiAuth
	}
	if seen["webui-tls-cert"] {
		webCfg.TLSCertFile = g.webuiTLSCert
	}
	if seen["webui-tls-key"] {
		webCfg.TLSKeyFile = g.webuiTLSKey
	}
	tokenProvided := seen["webui-token-file"] || strings.TrimSpace(os.Getenv("NETWORKHELPER_WEBUI_TOKEN")) != ""
	if tokenProvided {
		if seen["webui-auth"] && !g.webuiAuth {
			fmt.Fprintln(os.Stderr, "flag error: --webui-token-file / NETWORKHELPER_WEBUI_TOKEN cannot be combined with --webui-auth=false")
			return 2
		}
		if !webCfg.RequireAuth {
			fmt.Fprintln(os.Stderr, "flag error: --webui-token-file / NETWORKHELPER_WEBUI_TOKEN requires --webui-auth (or requireAuth: true in webui.json)")
			return 2
		}
		tok, terr := readSecretFromFileOrEnv(g.webuiTokenFile, "NETWORKHELPER_WEBUI_TOKEN")
		if terr != nil {
			fmt.Fprintf(os.Stderr, "%v\n", terr)
			return 2
		}
		if tok != "" {
			webCfg.Token = tok
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	prov := client.NewProvider(client.Config{
		HTTPURL:  g.coreURL,
		IPCPath:  g.coreIPC,
		Secret:   coreSecret,
		DataDir:  g.dataDir,
		Language: string(lang),
	})
	defer prov.Close()
	cli := prov.Current()

	switch cmd {
	case "tui", "i":
		if len(subArgs) > 0 {
			fmt.Fprintf(os.Stderr, "unexpected tui arguments: %v\n", subArgs)
			return 2
		}
		app := tui.New(tui.Options{
			ClientProvider:  prov,
			Lang:            lang,
			CoreBinary:      g.coreBin,
			DataDir:         g.dataDir,
			DataDirExplicit: seen["data-dir"],
			WebUIConfig:     &webCfg,
			WebUIConfigPath: webCfgPath,
		})
		if err := app.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
			fmt.Fprintf(os.Stderr, "TUI error: %v\n", err)
			return 1
		}
		return 0

	case "webui", "ui":
		if len(subArgs) > 0 {
			fmt.Fprintf(os.Stderr, "unexpected webui arguments: %v\n", subArgs)
			return 2
		}
		srv := webui.NewServer(webui.Options{
			Listen:         webCfg.Listen,
			AllowLAN:       webCfg.AllowLAN,
			RequireAuth:    webCfg.RequireAuth,
			Token:          webCfg.Token,
			TLSCertFile:    webCfg.TLSCertFile,
			TLSKeyFile:     webCfg.TLSKeyFile,
			ConfigPath:     webCfgPath,
			ClientProvider: prov.Current,
		})
		launchURL, err := srv.Start()
		if err != nil {
			fmt.Fprintf(os.Stderr, "WebUI error: %v\n", err)
			return 1
		}
		authDesc := "disabled (default)"
		if webCfg.RequireAuth {
			if webCfg.Token != "" {
				authDesc = "enabled (custom token)"
			} else {
				authDesc = "enabled (ephemeral session token)"
			}
		}
		bindDesc := "127.0.0.1 / loopback only (default)"
		if webCfg.AllowLAN {
			bindDesc = "LAN allowed"
		}
		fmt.Printf("NetworkHelper Built-in WebUI listening!\n")
		fmt.Printf("  Launch URL : %s\n", launchURL)
		fmt.Printf("  Bind Policy: %s\n", bindDesc)
		fmt.Printf("  Auth Mode  : %s\n", authDesc)
		if webCfgPath != "" {
			fmt.Printf("  Config File: %s\n", webCfgPath)
		}
		fmt.Printf("  Core Target: %s\n", prov.Current().EndpointSummary())
		fmt.Printf("  Press Ctrl+C to stop.\n")
		select {
		case <-ctx.Done():
			_ = srv.Stop()
			return 0
		case <-srv.Done():
			if serr := srv.Err(); serr != nil {
				fmt.Fprintf(os.Stderr, "WebUI listener exited unexpectedly: %v\n", serr)
				return 1
			}
			return 0
		}

	case "status":
		if len(subArgs) > 0 {
			fmt.Fprintf(os.Stderr, "unexpected status arguments: %v\n", subArgs)
			return 2
		}
		snap, err := cli.Snapshot(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "status error: %v\n", err)
			return 1
		}
		if g.asJSON {
			printJSON(snap)
			return 0
		}
		fmt.Printf("Core     : v%s (%s/%s, mode=%s, protocol v%s)\n", snap.Info.Version, snap.Info.OS, snap.Info.Arch, snap.Info.Mode, snap.Info.ProtocolVersion)
		fmt.Printf("Modes    : hostsOptimize=%v sniGuard=%v (effective=%s)\n", snap.Modes.HostsOptimize, snap.Modes.SNIGuard, snap.Modes.EffectiveMode)
		fmt.Printf("Hosts    : %s (mode=%s, entries=%d, writable=%v)\n", snap.Hosts.Path, snap.Hosts.Mode, snap.Hosts.EntryCount, snap.Hosts.Writable)
		fmt.Printf("Proxy    : running=%v listen=%s sni=%s\n", snap.Proxy.Running, snap.Proxy.Listen, snap.Proxy.SNIMode)
		fmt.Printf("Scheduler: running=%v runs=%d healthChecks=%d\n", snap.Scheduler.Running, snap.Scheduler.RunCount, snap.Scheduler.HealthCount)
		fmt.Printf("IP Update: running=%v (%d attempts/%ds, spacing=%ds, total=%d)\n",
			snap.IPAutoUpdate.Running, snap.IPAutoUpdate.AttemptsPerInterval, snap.IPAutoUpdate.IntervalSec, snap.IPAutoUpdate.AttemptSpacingSec, snap.IPAutoUpdate.TotalAttempts)
		fmt.Printf("Subs     : %d configured\n", len(snap.Subscriptions))
		return 0

	case "mode", "modes":
		snap, err := cli.Snapshot(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "mode error: %v\n", err)
			return 1
		}
		if len(subArgs) == 0 {
			if g.asJSON {
				printJSON(snap.Modes)
			} else {
				fmt.Printf("Effective Mode : %s\nHosts Optimize : %v\nSNI Guard      : %v\n",
					snap.Modes.EffectiveMode, snap.Modes.HostsOptimize, snap.Modes.SNIGuard)
			}
			return 0
		}
		mfs := flag.NewFlagSet("mode", flag.ContinueOnError)
		hoStr := mfs.String("hosts-optimize", "", "enable/disable Hosts Optimize (true|false)")
		sgStr := mfs.String("sni-guard", "", "enable/disable SNI Guard (true|false)")
		if err := mfs.Parse(subArgs); err != nil {
			return 2
		}
		if mfs.NArg() > 0 {
			fmt.Fprintf(os.Stderr, "unexpected mode arguments: %v\n", mfs.Args())
			return 2
		}
		patch := map[string]any{"expectedVersion": snap.ConfigVersion}
		if *hoStr != "" {
			v, berr := parseBoolStrict("--hosts-optimize", *hoStr)
			if berr != nil {
				fmt.Fprintf(os.Stderr, "%v\n", berr)
				return 2
			}
			patch["hostsOptimize"] = v
		}
		if *sgStr != "" {
			v, berr := parseBoolStrict("--sni-guard", *sgStr)
			if berr != nil {
				fmt.Fprintf(os.Stderr, "%v\n", berr)
				return 2
			}
			patch["sniGuard"] = v
		}
		if len(patch) == 1 {
			fmt.Fprintln(os.Stderr, "specify --hosts-optimize=true|false and/or --sni-guard=true|false")
			return 2
		}
		if _, err := cli.PatchConfig(ctx, patch); err != nil {
			fmt.Fprintf(os.Stderr, "mode update error: %v\n", err)
			return 1
		}
		updated, err := cli.Snapshot(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "mode saved, but failed to fetch updated snapshot: %v\n", err)
			return 1
		}
		if g.asJSON {
			printJSON(updated.Modes)
		} else {
			fmt.Printf("Updated Modes -> effective=%s (hostsOptimize=%v, sniGuard=%v)\n",
				updated.Modes.EffectiveMode, updated.Modes.HostsOptimize, updated.Modes.SNIGuard)
		}
		return 0

	case "doctor":
		if len(subArgs) > 0 {
			fmt.Fprintf(os.Stderr, "unexpected doctor arguments: %v\n", subArgs)
			return 2
		}
		rep, err := cli.Doctor(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "doctor error: %v\n", err)
			return 1
		}
		if g.asJSON {
			printJSON(rep)
		} else {
			for _, it := range rep.Items {
				fmt.Printf("[%-4s] %-22s %s\n", strings.ToUpper(it.Status), it.Name, it.Detail)
				if it.Hint != "" {
					fmt.Printf("       -> %s\n", it.Hint)
				}
			}
		}
		if rep.Problems > 0 {
			return 1
		}
		return 0

	case "test", "probe":
		ruleIDs, rerr := parsePositionalRuleIDs("probe", subArgs)
		if rerr != nil {
			fmt.Fprintf(os.Stderr, "%v\n", rerr)
			return 2
		}
		job, err := cli.StartProbe(ctx, ruleIDs, true, false)
		if err != nil {
			fmt.Fprintf(os.Stderr, "probe error: %v\n", err)
			return 1
		}
		final, err := cli.WaitJob(ctx, job.JobID, func(s client.JobSnapshot) {
			if !g.asJSON {
				fmt.Fprintf(os.Stderr, "[%s] %d/%d %s\n", s.Phase, s.Done, s.Total, s.Message)
			}
		})
		if err != nil || final.Status != "completed" {
			fmt.Fprintf(os.Stderr, "probe failed: %s\n", formatJobFailure(final, err))
			return 1
		}
		printJSON(final.Report)
		return 0

	case "apply":
		ruleIDs, rerr := parsePositionalRuleIDs("apply", subArgs)
		if rerr != nil {
			fmt.Fprintf(os.Stderr, "%v\n", rerr)
			return 2
		}
		job, err := cli.StartApply(ctx, ruleIDs, false, false)
		if err != nil {
			fmt.Fprintf(os.Stderr, "apply error: %v\n", err)
			return 1
		}
		final, err := cli.WaitJob(ctx, job.JobID, func(s client.JobSnapshot) {
			if !g.asJSON {
				fmt.Fprintf(os.Stderr, "[%s] %d/%d %s\n", s.Phase, s.Done, s.Total, s.Message)
			}
		})
		if err != nil || final.Status != "completed" {
			fmt.Fprintf(os.Stderr, "apply failed: %s\n", formatJobFailure(final, err))
			return 1
		}
		printJSON(final.Report)
		return 0

	case "restore":
		rfs := flag.NewFlagSet("restore", flag.ContinueOnError)
		fromBackupFlag := rfs.Bool("from-backup", false, "Restore hosts file from original backup")
		if err := rfs.Parse(subArgs); err != nil {
			return 2
		}
		fromBackup := *fromBackupFlag
		if rfs.NArg() == 1 && strings.EqualFold(rfs.Arg(0), "backup") {
			fromBackup = true
		} else if rfs.NArg() > 0 {
			fmt.Fprintf(os.Stderr, "unexpected restore arguments: %v\n", rfs.Args())
			return 2
		}
		out, err := cli.RestoreHosts(ctx, fromBackup)
		if err != nil {
			fmt.Fprintf(os.Stderr, "restore error: %v\n", err)
			return 1
		}
		printJSON(out)
		return 0

	case "backups", "backup":
		return runBackupsCommand(ctx, cli, subArgs, g.asJSON)

	case "audit":
		afs := flag.NewFlagSet("audit", flag.ContinueOnError)
		limit := afs.Int("limit", 50, "Maximum number of audit records to return")
		if err := afs.Parse(subArgs); err != nil {
			return 2
		}
		if afs.NArg() > 0 {
			fmt.Fprintf(os.Stderr, "unexpected audit arguments: %v\n", afs.Args())
			return 2
		}
		if *limit < 0 {
			fmt.Fprintln(os.Stderr, "audit error: --limit must be >= 0")
			return 2
		}
		entries, err := cli.AuditLogs(ctx, *limit)
		if err != nil {
			fmt.Fprintf(os.Stderr, "audit error: %v\n", err)
			return 1
		}
		if g.asJSON {
			printJSON(entries)
			return 0
		}
		if len(entries) == 0 {
			fmt.Println("No audit entries recorded.")
			return 0
		}
		for _, e := range entries {
			fmt.Printf("%s [%-8s] %-16s actor=%-8s %s\n", e.Timestamp.Format("2006-01-02 15:04:05"), e.Outcome, e.Action, e.Actor, e.Detail)
		}
		return 0

	case "sub", "subs", "subscription", "subscriptions":
		return runSubCommand(ctx, cli, subArgs, g.asJSON)

	case "ip-update", "ipupdate":
		return runIPUpdateCommand(ctx, cli, subArgs, g.asJSON)

	case "service":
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
			printJSON(st)
		case "install":
			svcDataDir := ""
			if seen["data-dir"] {
				svcDataDir = g.dataDir
			}
			st, err := coremgr.InstallService(ctx, coremgr.LaunchOptions{CoreBinary: g.coreBin, DataDir: svcDataDir})
			if err != nil {
				fmt.Fprintf(os.Stderr, "service install error: %v\n", err)
				return 1
			}
			printJSON(st)
		case "uninstall", "remove":
			st, err := coremgr.UninstallService(ctx)
			if err != nil {
				fmt.Fprintf(os.Stderr, "service uninstall error: %v\n", err)
				return 1
			}
			printJSON(st)
		default:
			fmt.Fprintf(os.Stderr, "unknown service action: %s (use status|install|uninstall)\n", action)
			return 2
		}
		return 0

	case "ca":
		return runCACommand(ctx, cli, subArgs, g.asJSON)

	case "core":
		action := "start"
		var rest []string
		if len(subArgs) > 0 {
			action = strings.ToLower(subArgs[0])
			rest = subArgs[1:]
		}
		if len(rest) > 0 {
			fmt.Fprintf(os.Stderr, "unexpected core arguments: %v\n", rest)
			return 2
		}
		switch action {
		case "start":
			pid, err := coremgr.StartDetached(coremgr.LaunchOptions{CoreBinary: g.coreBin, DataDir: g.dataDir})
			if err != nil {
				fmt.Fprintf(os.Stderr, "core start error: %v\n", err)
				return 1
			}
			fmt.Printf("Started networkhelper-core (PID %d)\n", pid)
		case "stop":
			if err := cli.ShutdownCore(ctx); err != nil {
				fmt.Fprintf(os.Stderr, "core stop error: %v\n", err)
				return 1
			}
			fmt.Println("Shutdown signal sent to networkhelper-core.")
		default:
			fmt.Fprintf(os.Stderr, "unknown core action: %s (use start|stop)\n", action)
			return 2
		}
		return 0

	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n", cmd)
		printUsage(lang)
		return 2
	}
}

func formatJobFailure(final client.JobSnapshot, err error) string {
	var parts []string
	if final.Status != "" {
		parts = append(parts, "status="+final.Status)
	}
	if final.Error != nil {
		parts = append(parts, final.Error.Error())
	} else if final.Message != "" {
		parts = append(parts, final.Message)
	}
	if err != nil {
		parts = append(parts, err.Error())
	}
	if len(parts) == 0 {
		return "unknown failure"
	}
	return strings.Join(parts, "; ")
}

func printJSON(v any) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func runBackupsCommand(ctx context.Context, cli *client.Client, args []string, asJSON bool) int {
	action := "list"
	var rest []string
	if len(args) > 0 {
		action = strings.ToLower(args[0])
		rest = args[1:]
	}
	switch action {
	case "list", "ls":
		if len(rest) > 0 {
			fmt.Fprintf(os.Stderr, "unexpected backups list arguments: %v\n", rest)
			return 2
		}
		list, err := cli.HostsBackups(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "backups list error: %v\n", err)
			return 1
		}
		if asJSON {
			printJSON(list)
			return 0
		}
		if len(list) == 0 {
			fmt.Println("No hosts backups available.")
			return 0
		}
		for _, b := range list {
			fmt.Printf("%-28s  %6d B  %s\n", b.ID, b.SizeBytes, b.CreatedAt.Format("2006-01-02 15:04:05"))
		}
		return 0
	case "restore":
		if len(rest) != 1 {
			fmt.Fprintln(os.Stderr, "usage: nhctl backups restore <backupId>")
			return 2
		}
		out, err := cli.RestoreBackupByID(ctx, rest[0])
		if err != nil {
			fmt.Fprintf(os.Stderr, "backups restore error: %v\n", err)
			return 1
		}
		printJSON(out)
		return 0
	default:
		fmt.Fprintf(os.Stderr, "unknown backups action: %s (use list|restore)\n", action)
		return 2
	}
}

func runSubCommand(ctx context.Context, cli *client.Client, args []string, asJSON bool) int {
	action := "list"
	var rest []string
	if len(args) > 0 {
		action = strings.ToLower(args[0])
		rest = args[1:]
	}
	switch action {
	case "list", "ls":
		if len(rest) > 0 {
			fmt.Fprintf(os.Stderr, "unexpected sub list arguments: %v\n", rest)
			return 2
		}
		resp, err := cli.ListSubscriptions(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "sub list error: %v\n", err)
			return 1
		}
		if asJSON {
			printJSON(resp)
			return 0
		}
		if len(resp.Subscriptions) == 0 {
			fmt.Println("No cloud subscriptions configured.")
			return 0
		}
		for _, s := range resp.Subscriptions {
			fmt.Printf("%-18s enabled=%-5v int=%-5ds autoApply=%-5v rules=%-3d %s\n",
				s.ID, s.Enabled, s.UpdateIntervalSec, s.AutoApply, s.RuleCount, s.URL)
		}
		return 0

	case "add", "upsert":
		fs := flag.NewFlagSet("sub add", flag.ContinueOnError)
		id := fs.String("id", "", "Subscription ID (required)")
		name := fs.String("name", "", "Display name")
		rawURL := fs.String("url", "", "Remote cloud pack URL (required)")
		interval := fs.Int("interval", 3600, "Update interval in seconds (0 = manual)")
		autoApply := fs.Bool("auto-apply", true, "Automatically apply pulled rules locally")
		enabled := fs.Bool("enabled", true, "Enable subscription")
		prefix := fs.String("group-prefix", "", "Optional group prefix for imported rules")
		sha := fs.String("sha256", "", "Optional pinned SHA-256 hex digest of remote pack")
		pubKey := fs.String("ed25519-pubkey", "", "Optional hex/base64 Ed25519 public key for signature verification")
		sig := fs.String("signature", "", "Optional hex/base64 Ed25519 signature")
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		if fs.NArg() > 0 {
			fmt.Fprintf(os.Stderr, "unexpected sub add arguments: %v\n", fs.Args())
			return 2
		}
		if strings.TrimSpace(*id) == "" || strings.TrimSpace(*rawURL) == "" {
			fmt.Fprintln(os.Stderr, "usage: nhctl sub add --id <id> --url <http(s)://...> [--name ...] [--interval 3600] [--auto-apply=true] [--group-prefix ...] [--sha256 ...]")
			return 2
		}
		resp, err := cli.UpsertSubscription(ctx, client.Subscription{
			ID:                *id,
			Name:              *name,
			URL:               *rawURL,
			Enabled:           *enabled,
			UpdateIntervalSec: *interval,
			AutoApply:         *autoApply,
			GroupPrefix:       *prefix,
			ExpectedSHA256:    *sha,
			Ed25519PublicKey:  *pubKey,
			Signature:         *sig,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "sub add error: %v\n", err)
			return 1
		}
		if asJSON {
			printJSON(resp)
		} else {
			fmt.Printf("Saved subscription %s (%d total).\n", *id, len(resp.Subscriptions))
		}
		return 0

	case "preview":
		if len(rest) != 1 {
			fmt.Fprintln(os.Stderr, "usage: nhctl sub preview <id>")
			return 2
		}
		res, err := cli.PreviewSubscription(ctx, rest[0])
		if err != nil {
			fmt.Fprintf(os.Stderr, "sub preview error: %v\n", err)
			return 1
		}
		printJSON(res)
		return 0

	case "rm", "del", "delete":
		fs := flag.NewFlagSet("sub rm", flag.ContinueOnError)
		keepRules := fs.Bool("keep-rules", false, "Keep previously imported rules after deleting subscription")
		if err := fs.Parse(reorderBoolFlagsFirst(rest, map[string]bool{"keep-rules": true})); err != nil {
			return 2
		}
		if fs.NArg() != 1 {
			fmt.Fprintln(os.Stderr, "usage: nhctl sub rm [--keep-rules] <id>")
			return 2
		}
		id := fs.Arg(0)
		resp, err := cli.DeleteSubscription(ctx, id, !*keepRules)
		if err != nil {
			fmt.Fprintf(os.Stderr, "sub rm error: %v\n", err)
			return 1
		}
		if asJSON {
			printJSON(resp)
		} else {
			fmt.Printf("Deleted subscription %s.\n", id)
		}
		return 0

	case "sync":
		fs := flag.NewFlagSet("sub sync", flag.ContinueOnError)
		force := fs.Bool("force", false, "Force re-pull ignoring ETag/hash")
		apply := fs.Bool("apply", false, "Apply pulled rules locally")
		if err := fs.Parse(reorderBoolFlagsFirst(rest, map[string]bool{"force": true, "apply": true})); err != nil {
			return 2
		}
		if fs.NArg() != 1 {
			fmt.Fprintln(os.Stderr, "usage: nhctl sub sync [--force] [--apply] <id>")
			return 2
		}
		res, err := cli.SyncSubscription(ctx, fs.Arg(0), client.SubscriptionSyncRequest{Force: *force, Apply: *apply})
		if err != nil {
			fmt.Fprintf(os.Stderr, "sub sync error: %v\n", err)
			return 1
		}
		printJSON(res)
		return 0

	case "sync-all":
		fs := flag.NewFlagSet("sub sync-all", flag.ContinueOnError)
		force := fs.Bool("force", false, "Force re-pull ignoring ETag/hash")
		apply := fs.Bool("apply", false, "Apply pulled rules locally")
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		if fs.NArg() > 0 {
			fmt.Fprintf(os.Stderr, "unexpected sub sync-all arguments: %v\n", fs.Args())
			return 2
		}
		res, err := cli.SyncAllSubscriptions(ctx, client.SubscriptionSyncRequest{Force: *force, Apply: *apply})
		if err != nil {
			fmt.Fprintf(os.Stderr, "sub sync-all error: %v\n", err)
			return 1
		}
		printJSON(res)
		return 0

	default:
		fmt.Fprintf(os.Stderr, "unknown sub action: %s (use list|add|preview|rm|sync|sync-all)\n", action)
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
			fmt.Fprintf(os.Stderr, "ip-update status error: %v\n", err)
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
				fmt.Printf("Last Error     : %s\n", st.LastError)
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
			fmt.Fprintf(os.Stderr, "ip-update start error: %v\n", err)
			return 1
		}
		printJSON(st)
		return 0

	case "stop":
		if len(rest) > 0 {
			fmt.Fprintf(os.Stderr, "unexpected ip-update stop arguments: %v\n", rest)
			return 2
		}
		st, err := cli.IPAutoUpdateStop(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ip-update stop error: %v\n", err)
			return 1
		}
		printJSON(st)
		return 0

	case "run":
		if len(rest) > 0 {
			fmt.Fprintf(os.Stderr, "unexpected ip-update run arguments: %v\n", rest)
			return 2
		}
		st, err := cli.IPAutoUpdateRunNow(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ip-update run error: %v\n", err)
			return 1
		}
		printJSON(st)
		return 0

	case "config":
		snap, err := cli.Snapshot(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ip-update config error: %v\n", err)
			return 1
		}
		cur := snap.IPAutoUpdate
		fs := flag.NewFlagSet("ip-update config", flag.ContinueOnError)
		enStr := fs.String("enabled", "", "Enable scheduled IP auto-update (true|false)")
		interval := fs.Int("interval", cur.IntervalSec, "Interval window in seconds")
		attempts := fs.Int("attempts", cur.AttemptsPerInterval, "Scheduled attempts per interval")
		backoff := fs.Int("retry-backoff", cur.RetryBackoffSec, "Retry backoff in seconds")
		refreshCF := fs.String("refresh-cf", "", "Refresh Cloudflare IP pool (true|false)")
		probeStr := fs.String("probe", "", "Probe enabled rules on update (true|false)")
		applyStr := fs.String("apply", "", "Apply optimal IPs on update (true|false)")
		feedsStr := fs.String("feeds", "__keep__", "Comma-separated custom IP/CIDR feed URLs (empty to clear)")
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		if fs.NArg() > 0 {
			fmt.Fprintf(os.Stderr, "unexpected ip-update config arguments: %v\n", fs.Args())
			return 2
		}
		next := client.IPAutoUpdateConfig{
			Enabled:               cur.Enabled,
			IntervalSec:           *interval,
			AttemptsPerInterval:   *attempts,
			RetryBackoffSec:       *backoff,
			RefreshCloudflarePool: cur.RefreshCloudflarePool,
			ProbeOnUpdate:         cur.ProbeOnUpdate,
			ApplyOnUpdate:         cur.ApplyOnUpdate,
			CustomFeedURLs:        cur.CustomFeedURLs,
		}
		if *enStr != "" {
			v, berr := parseBoolStrict("--enabled", *enStr)
			if berr != nil {
				fmt.Fprintf(os.Stderr, "%v\n", berr)
				return 2
			}
			next.Enabled = v
		}
		if *refreshCF != "" {
			v, berr := parseBoolStrict("--refresh-cf", *refreshCF)
			if berr != nil {
				fmt.Fprintf(os.Stderr, "%v\n", berr)
				return 2
			}
			next.RefreshCloudflarePool = v
		}
		if *probeStr != "" {
			v, berr := parseBoolStrict("--probe", *probeStr)
			if berr != nil {
				fmt.Fprintf(os.Stderr, "%v\n", berr)
				return 2
			}
			next.ProbeOnUpdate = v
		}
		if *applyStr != "" {
			v, berr := parseBoolStrict("--apply", *applyStr)
			if berr != nil {
				fmt.Fprintf(os.Stderr, "%v\n", berr)
				return 2
			}
			next.ApplyOnUpdate = v
		}
		if *feedsStr != "__keep__" {
			var urls []string
			for _, u := range strings.Split(*feedsStr, ",") {
				if t := strings.TrimSpace(u); t != "" {
					urls = append(urls, t)
				}
			}
			next.CustomFeedURLs = urls
		}
		if _, err := cli.PatchConfig(ctx, map[string]any{
			"expectedVersion": snap.ConfigVersion,
			"ipAutoUpdate":    next,
		}); err != nil {
			fmt.Fprintf(os.Stderr, "ip-update config save error: %v\n", err)
			return 1
		}
		updated, err := cli.IPAutoUpdateStatus(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ip-update config saved, but failed to fetch updated status: %v\n", err)
			return 1
		}
		printJSON(updated)
		return 0

	default:
		fmt.Fprintf(os.Stderr, "unknown ip-update action: %s (use status|start|stop|run|config)\n", action)
		return 2
	}
}

func parsePositionalRuleIDs(cmdName string, args []string) ([]string, error) {
	var ids []string
	afterDoubleDash := false
	for _, a := range args {
		if !afterDoubleDash {
			if a == "--" {
				afterDoubleDash = true
				continue
			}
			if strings.HasPrefix(a, "-") {
				return nil, fmt.Errorf("unknown %s flag: %s", cmdName, a)
			}
		}
		ids = append(ids, a)
	}
	return ids, nil
}

func reorderBoolFlagsFirst(args []string, boolFlags map[string]bool) []string {
	var flagsOut []string
	var posOut []string
	for i, a := range args {
		if a == "--" {
			posOut = append(posOut, args[i:]...)
			break
		}
		if name, _, ok := parseDashFlag(a); ok && boolFlags[name] {
			flagsOut = append(flagsOut, a)
			continue
		}
		posOut = append(posOut, a)
	}
	return append(flagsOut, posOut...)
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
			fmt.Fprintf(os.Stderr, "ca status error: %v\n", err)
			return 1
		}
		if asJSON {
			printJSON(snap.CA)
			return 0
		}
		fmt.Printf("Exists : %v (valid=%v, systemTrusted=%v, nssTrusted=%v)\n", snap.CA.Exists, snap.CA.Valid, snap.CA.SystemTrusted, snap.CA.NSSTrusted)
		if snap.CA.FingerprintSHA256 != "" {
			fmt.Printf("SHA256 : %s\n", snap.CA.FingerprintSHA256)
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
			fmt.Fprintf(os.Stderr, "ca init error: %v\n", err)
			return 1
		}
		printJSON(st)
		return 0
	case "install":
		if len(rest) > 0 {
			fmt.Fprintf(os.Stderr, "unexpected ca install arguments: %v\n", rest)
			return 2
		}
		st, err := cli.CAInstall(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ca install error: %v\n", err)
			return 1
		}
		printJSON(st)
		return 0
	case "remove":
		if len(rest) > 0 {
			fmt.Fprintf(os.Stderr, "unexpected ca remove arguments: %v\n", rest)
			return 2
		}
		st, err := cli.CARemove(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ca remove error: %v\n", err)
			return 1
		}
		printJSON(st)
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
			fmt.Fprintf(os.Stderr, "ca rotate error: %v\n", err)
			return 1
		}
		printJSON(st)
		return 0
	default:
		fmt.Fprintf(os.Stderr, "unknown ca action: %s (use status|init|install|remove|rotate)\n", action)
		return 2
	}
}

func printUsage(lang i18n.Lang) {
	fmt.Println(i18n.T(lang, "cli_usage"))
}
