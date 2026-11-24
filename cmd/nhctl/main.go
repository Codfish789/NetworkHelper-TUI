package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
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
	coreURL     string
	coreIPC     string
	secret      string
	dataDir     string
	coreBin     string
	lang        string
	asJSON      bool
	webuiListen string
	allowLAN    bool
}

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	// Parse global flags that may precede the subcommand, or default to interactive TUI.
	var g globalOpts
	fs := flag.NewFlagSet("nhctl", flag.ContinueOnError)
	fs.StringVar(&g.coreURL, "core-url", os.Getenv("NETWORKHELPER_CORE_URL"), "NetworkHelper-Core HTTP URL")
	fs.StringVar(&g.coreIPC, "core-ipc", os.Getenv("NETWORKHELPER_CORE_IPC"), "NetworkHelper-Core Unix socket or Named Pipe path")
	fs.StringVar(&g.secret, "secret", os.Getenv("NETWORKHELPER_SECRET"), "NetworkHelper-Core Bearer secret")
	fs.StringVar(&g.dataDir, "data-dir", coremgr.DefaultDataDir(), "Core data directory for endpoint auto-discovery")
	fs.StringVar(&g.coreBin, "core-bin", "", "Path to networkhelper-core binary")
	fs.StringVar(&g.lang, "lang", "auto", "UI language: auto | en-US | zh-CN")
	fs.BoolVar(&g.asJSON, "json", false, "Emit machine-readable JSON output")
	fs.StringVar(&g.webuiListen, "webui-listen", "127.0.0.1:35567", "Built-in WebUI listen address")
	fs.BoolVar(&g.allowLAN, "allow-lan", false, "Allow binding WebUI to non-loopback address (not recommended; prefer SSH tunnel)")
	if err := fs.Parse(args); err != nil {
		return 2
	}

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
		HTTPURL: g.coreURL,
		IPCPath: g.coreIPC,
		Secret:  g.secret,
		DataDir: g.dataDir,
	})

	switch cmd {
	case "tui", "i":
		app := tui.New(tui.Options{
			Client:      cli,
			Lang:        i18n.Detect(g.lang),
			CoreBinary:  g.coreBin,
			DataDir:     g.dataDir,
			WebUIListen: g.webuiListen,
		})
		if err := app.Run(ctx); err != nil {
			fmt.Fprintf(os.Stderr, "TUI error: %v\n", err)
			return 1
		}
		return 0

	case "webui", "ui":
		srv := webui.NewServer(webui.Options{
			Listen:   g.webuiListen,
			AllowLAN: g.allowLAN,
			Client:   cli,
		})
		launchURL, err := srv.Start()
		if err != nil {
			fmt.Fprintf(os.Stderr, "WebUI error: %v\n", err)
			return 1
		}
		fmt.Printf("NetworkHelper Built-in WebUI listening!\n")
		fmt.Printf("  Launch URL : %s\n", launchURL)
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
		printUsage()
		return 0

	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n", cmd)
		printUsage()
		return 2
	}
}

func printJSON(v any) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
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
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		if strings.TrimSpace(*id) == "" || strings.TrimSpace(*rawURL) == "" {
			fmt.Fprintln(os.Stderr, "usage: nhctl sub add --id <id> --url <http(s)://...> [--name ...] [--interval 3600] [--auto-apply=true] [--group-prefix ...]")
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
		fmt.Fprintf(os.Stderr, "unknown sub action: %s (use list|add|rm|sync|sync-all)\n", action)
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

func printUsage() {
	fmt.Println(`NetworkHelper-TUI (nhctl) — Cross-platform CLI, Interactive TUI & Built-in WebUI for NetworkHelper-Core

Usage:
  nhctl [global flags] [command] [args]

Commands:
  tui (default)           Launch interactive terminal menu controlling NetworkHelper-Core
  webui                   Start built-in loopback SPA WebUI proxying to NetworkHelper-Core
  status                  Display connected Core, modes, hosts, proxy, and scheduler status
  mode                    Inspect or switch Hosts Optimize and SNI Guard modes
  doctor                  Run read-only diagnostics on Core
  test [ruleIds...]       Probe latency without modifying hosts
  apply [ruleIds...]      Probe and apply optimized hosts entries
  restore [--from-backup] Restore hosts (remove managed block or full backup)
  sub list|add|rm|sync|sync-all     Manage remote cloud subscription acceleration sources
  ip-update status|start|stop|run|config  Configure & run scheduled IP-list auto-update
  core start|stop         Launch or gracefully stop background NetworkHelper-Core daemon
  service status|install|uninstall  Manage OS startup service (systemd / launchd / Windows Task)
  version                 Print nhctl version and supported protocol version

Global Flags:
  --core-url URL          Explicit Core HTTP endpoint (auto-discovered via core-endpoint.json if omitted)
  --core-ipc PATH         Explicit Unix socket or Windows Named Pipe path
  --secret TOKEN          Core Control API Bearer secret
  --data-dir PATH         Core data directory for endpoint discovery & service management
  --core-bin PATH         Explicit path to networkhelper-core executable
  --webui-listen ADDR     Loopback listen address for built-in WebUI (default 127.0.0.1:35567)
  --lang auto|en-US|zh-CN Terminal UI language
  --json                  Machine-readable JSON output`)
}
