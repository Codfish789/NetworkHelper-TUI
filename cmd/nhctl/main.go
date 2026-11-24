package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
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

func main() {
	os.Exit(run(os.Args[1:]))
}

func readSecretFromFileOrEnv(path, envName string) (string, error) {
	if p := strings.TrimSpace(path); p != "" {
		raw, err := os.ReadFile(p)
		if err != nil {
			return "", fmt.Errorf("read secret file %s: %w", p, err)
		}
		return strings.TrimSpace(string(raw)), nil
	}
	return strings.TrimSpace(os.Getenv(envName)), nil
}

func run(args []string) int {
	// Parse global flags that may precede the subcommand, or default to interactive TUI.
	var g globalOpts
	fs := flag.NewFlagSet("nhctl", flag.ContinueOnError)
	fs.StringVar(&g.coreURL, "core-url", os.Getenv("NETWORKHELPER_CORE_URL"), "NetworkHelper-Core HTTP URL")
	fs.StringVar(&g.coreIPC, "core-ipc", os.Getenv("NETWORKHELPER_CORE_IPC"), "NetworkHelper-Core Unix socket or Named Pipe path")
	fs.StringVar(&g.secretFile, "secret-file", "", "Read Core Control API Bearer secret from file (or set NETWORKHELPER_SECRET)")
	fs.StringVar(&g.dataDir, "data-dir", coremgr.DefaultDataDir(), "Core data directory for endpoint discovery & WebUI config")
	fs.StringVar(&g.coreBin, "core-bin", "", "Path to networkhelper-core binary")
	fs.StringVar(&g.lang, "lang", "auto", "UI language: auto | en-US | zh-CN | zh-TW | ja-JP")
	fs.BoolVar(&g.asJSON, "json", false, "Emit machine-readable JSON output")
	fs.StringVar(&g.webuiListen, "webui-listen", webui.DefaultListen, "Built-in WebUI listen address")
	fs.BoolVar(&g.allowLAN, "allow-lan", false, "Allow binding WebUI to non-loopback addresses (default false)")
	fs.BoolVar(&g.webuiAuth, "webui-auth", false, "Require Bearer token authentication for WebUI (default false)")
	fs.StringVar(&g.webuiTokenFile, "webui-token-file", "", "Read custom static WebUI token from file (or set NETWORKHELPER_WEBUI_TOKEN)")
	fs.StringVar(&g.webuiTLSCert, "webui-tls-cert", "", "Optional TLS certificate PEM file for WebUI HTTPS")
	fs.StringVar(&g.webuiTLSKey, "webui-tls-key", "", "Optional TLS private key PEM file for WebUI HTTPS")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	seen := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { seen[f.Name] = true })

	coreSecret, err := readSecretFromFileOrEnv(g.secretFile, "NETWORKHELPER_SECRET")
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		return 2
	}

	webCfgPath := ""
	if strings.TrimSpace(g.dataDir) != "" {
		webCfgPath = filepath.Join(g.dataDir, "webui.json")
	}
	webCfg, err := webui.LoadConfig(webCfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "warning: ignoring invalid WebUI config (%v); using defaults\n", err)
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
	if seen["webui-token-file"] || strings.TrimSpace(os.Getenv("NETWORKHELPER_WEBUI_TOKEN")) != "" {
		tok, terr := readSecretFromFileOrEnv(g.webuiTokenFile, "NETWORKHELPER_WEBUI_TOKEN")
		if terr != nil {
			fmt.Fprintf(os.Stderr, "%v\n", terr)
			return 2
		}
		if tok != "" {
			webCfg.Token = tok
		}
	}

	lang := i18n.Detect(g.lang)
	rest := fs.Args()
	cmd := "tui"
	var subArgs []string
	if len(rest) > 0 {
		cmd = strings.ToLower(rest[0])
		subArgs = rest[1:]
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cli := client.New(client.Config{
		HTTPURL:  g.coreURL,
		IPCPath:  g.coreIPC,
		Secret:   coreSecret,
		DataDir:  g.dataDir,
		Language: string(lang),
	})

	switch cmd {
	case "tui", "i":
		app := tui.New(tui.Options{
			Client:          cli,
			Lang:            lang,
			CoreBinary:      g.coreBin,
			DataDir:         g.dataDir,
			WebUIConfig:     &webCfg,
			WebUIConfigPath: webCfgPath,
		})
		if err := app.Run(ctx); err != nil {
			fmt.Fprintf(os.Stderr, "TUI error: %v\n", err)
			return 1
		}
		return 0

	case "webui", "ui":
		srv := webui.NewServer(webui.Options{
			Listen:      webCfg.Listen,
			AllowLAN:    webCfg.AllowLAN,
			RequireAuth: webCfg.RequireAuth,
			Token:       webCfg.Token,
			TLSCertFile: webCfg.TLSCertFile,
			TLSKeyFile:  webCfg.TLSKeyFile,
			ConfigPath:  webCfgPath,
			Client:      cli,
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
		fmt.Printf("  Core Target: %s\n", cli.EndpointSummary())
		fmt.Printf("  Press Ctrl+C to stop.\n")
		<-ctx.Done()
		_ = srv.Stop()
		return 0

	case "status":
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
		patch := map[string]any{"expectedVersion": snap.ConfigVersion}
		if *hoStr != "" {
			patch["hostsOptimize"] = strings.EqualFold(*hoStr, "true") || *hoStr == "1"
		}
		if *sgStr != "" {
			patch["sniGuard"] = strings.EqualFold(*sgStr, "true") || *sgStr == "1"
		}
		if len(patch) == 1 {
			fmt.Fprintln(os.Stderr, "specify --hosts-optimize=true|false and/or --sni-guard=true|false")
			return 2
		}
		if _, err := cli.PatchConfig(ctx, patch); err != nil {
			fmt.Fprintf(os.Stderr, "mode update error: %v\n", err)
			return 1
		}
		updated, _ := cli.Snapshot(ctx)
		if g.asJSON {
			printJSON(updated.Modes)
		} else {
			fmt.Printf("Updated Modes -> effective=%s (hostsOptimize=%v, sniGuard=%v)\n",
				updated.Modes.EffectiveMode, updated.Modes.HostsOptimize, updated.Modes.SNIGuard)
		}
		return 0

	case "doctor":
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
		job, err := cli.StartProbe(ctx, subArgs, true, false)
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
			fmt.Fprintf(os.Stderr, "probe failed: status=%s err=%v\n", final.Status, err)
			return 1
		}
		printJSON(final.Report)
		return 0

	case "apply":
		job, err := cli.StartApply(ctx, subArgs, false, false)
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
			fmt.Fprintf(os.Stderr, "apply failed: status=%s err=%v\n", final.Status, err)
			return 1
		}
		printJSON(final.Report)
		return 0

	case "restore":
		fromBackup := len(subArgs) > 0 && (subArgs[0] == "--from-backup" || subArgs[0] == "backup")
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
		if len(subArgs) > 0 {
			action = strings.ToLower(subArgs[0])
		}
		switch action {
		case "status":
			st := coremgr.StatusService(ctx)
			printJSON(st)
		case "install":
			st, err := coremgr.InstallService(ctx, coremgr.LaunchOptions{CoreBinary: g.coreBin, DataDir: g.dataDir})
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

	case "core":
		action := "start"
		if len(subArgs) > 0 {
			action = strings.ToLower(subArgs[0])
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

	case "version", "-v", "--version":
		fmt.Printf("nhctl %s (protocol v%s, commit %s, built %s, %s/%s)\n",
			buildinfo.Version, buildinfo.ExpectedProtocolVersion, buildinfo.Commit, buildinfo.BuildDate, runtime.GOOS, runtime.GOARCH)
		return 0

	case "help", "-h", "--help":
		printUsage(lang)
		return 0

	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n", cmd)
		printUsage(lang)
		return 2
	}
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
		if len(rest) == 0 {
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
		if len(rest) == 0 {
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
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		if fs.NArg() == 0 {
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
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		if fs.NArg() == 0 {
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
		st, err := cli.IPAutoUpdateStart(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ip-update start error: %v\n", err)
			return 1
		}
		printJSON(st)
		return 0

	case "stop":
		st, err := cli.IPAutoUpdateStop(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ip-update stop error: %v\n", err)
			return 1
		}
		printJSON(st)
		return 0

	case "run":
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
			next.Enabled = strings.EqualFold(*enStr, "true") || *enStr == "1"
		}
		if *refreshCF != "" {
			next.RefreshCloudflarePool = strings.EqualFold(*refreshCF, "true") || *refreshCF == "1"
		}
		if *probeStr != "" {
			next.ProbeOnUpdate = strings.EqualFold(*probeStr, "true") || *probeStr == "1"
		}
		if *applyStr != "" {
			next.ApplyOnUpdate = strings.EqualFold(*applyStr, "true") || *applyStr == "1"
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
		updated, _ := cli.IPAutoUpdateStatus(ctx)
		printJSON(updated)
		return 0

	default:
		fmt.Fprintf(os.Stderr, "unknown ip-update action: %s (use status|start|stop|run|config)\n", action)
		return 2
	}
}

func printUsage(lang i18n.Lang) {
	fmt.Println(i18n.T(lang, "cli_usage"))
}
