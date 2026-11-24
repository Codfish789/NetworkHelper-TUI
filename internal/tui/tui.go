package tui

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Codfish789/NetworkHelper-TUI/internal/buildinfo"
	"github.com/Codfish789/NetworkHelper-TUI/internal/client"
	"github.com/Codfish789/NetworkHelper-TUI/internal/coremgr"
	"github.com/Codfish789/NetworkHelper-TUI/internal/i18n"
	"github.com/Codfish789/NetworkHelper-TUI/internal/webui"
)

// App drives the interactive terminal UI controlling NetworkHelper-Core via API v1.
type App struct {
	in          *bufio.Scanner
	out         io.Writer
	cli         *client.Client
	web         *webui.Server
	lang        i18n.Lang
	coreBin     string
	dataDir     string
	webuiListen string
}

// Options configures an interactive TUI session.
type Options struct {
	In          io.Reader
	Out         io.Writer
	Client      *client.Client
	Lang        i18n.Lang
	CoreBinary  string
	DataDir     string
	WebUIListen string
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
	webListen := opts.WebUIListen
	if webListen == "" {
		webListen = "127.0.0.1:35567"
	}
	return &App{
		in:          bufio.NewScanner(in),
		out:         out,
		cli:         opts.Client,
		web:         webui.NewServer(webui.Options{Listen: webListen, Client: opts.Client}),
		lang:        opts.Lang,
		coreBin:     opts.CoreBinary,
		dataDir:     opts.DataDir,
		webuiListen: webListen,
	}
}

// Run executes the main TUI menu loop until the user quits or input reaches EOF.
func (a *App) Run(ctx context.Context) error {
	defer func() { _ = a.web.Stop() }()

	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		snap, err := a.cli.Snapshot(ctx)
		a.renderDashboard(snap, err)

		choice, ok := a.prompt(i18n.T(a.lang, "prompt_choice"))
		if !ok {
			return nil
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
		case "w":
			a.menuWebUI()
		case "g":
			if a.lang == i18n.EN {
				a.lang = i18n.ZH
			} else {
				a.lang = i18n.EN
			}
		case "r", "":
			continue
		case "q", "quit", "exit":
			return nil
		default:
			fmt.Fprintf(a.out, "Unknown choice: %s\n", choice)
		}
	}
}

func (a *App) renderDashboard(snap client.Snapshot, err error) {
	line := strings.Repeat("═", 68)
	sep := strings.Repeat("─", 68)
	fmt.Fprintf(a.out, "\n%s\n  %s %s\n%s\n", line, i18n.T(a.lang, "title"), buildinfo.Version, line)

	if err != nil {
		fmt.Fprintf(a.out, "  %-16s: %s (%s)\n", i18n.T(a.lang, "core_status"), i18n.T(a.lang, "disconnected"), a.cli.EndpointSummary())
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
		resp, err := a.cli.ListRules(ctx)
		if err != nil {
			fmt.Fprintf(a.out, "Error listing rules: %v\n", err)
			return
		}
		fmt.Fprintf(a.out, "\n--- Rules (%d total, v%d) ---\n", len(resp.Rules), resp.Version)
		for i, r := range resp.Rules {
			mark := "[ ]"
			if r.Enabled {
				mark = "[x]"
			}
			fmt.Fprintf(a.out, "  %2d) %s %-24s %-16s %s\n", i+1, mark, truncate(r.ID, 24), truncate(r.Group, 16), truncate(strings.Join(r.Domains, ", "), 38))
		}
		fmt.Fprintln(a.out, "\nCommands: <num> toggle | g) group batch on/off | a) add rule | d) delete rule | i) import pack | b) back")
		cmd, ok := a.prompt("rules> ")
		if !ok || strings.EqualFold(cmd, "b") || cmd == "" {
			return
		}
		if idx, err := strconv.Atoi(cmd); err == nil && idx >= 1 && idx <= len(resp.Rules) {
			r := resp.Rules[idx-1]
			next := !r.Enabled
			if _, err := a.cli.PatchRule(ctx, r.ID, client.RulePatch{Enabled: &next}); err != nil {
				fmt.Fprintf(a.out, "Toggle failed: %v\n", err)
			} else {
				fmt.Fprintf(a.out, "Rule %s -> enabled=%v\n", r.ID, next)
			}
			continue
		}
		switch strings.ToLower(cmd) {
		case "g":
			for i, g := range resp.Groups {
				fmt.Fprintf(a.out, "  %2d) %-20s (%d/%d enabled)\n", i+1, g.Name, g.Enabled, g.Total)
			}
			line, ok := a.prompt("Enter '<group-num> on|off'> ")
			if !ok || line == "" {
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
			en := strings.EqualFold(parts[1], "on") || parts[1] == "1" || strings.EqualFold(parts[1], "true")
			res, err := a.cli.ToggleGroup(ctx, resp.Groups[gi-1].Name, en)
			if err != nil {
				fmt.Fprintf(a.out, "Group toggle failed: %v\n", err)
			} else {
				fmt.Fprintf(a.out, "Group %s updated (%d/%d changed)\n", resp.Groups[gi-1].Name, res.Changed, res.Total)
			}
		case "a":
			id, _ := a.prompt("Rule ID (kebab-case): ")
			name, _ := a.prompt("Display name: ")
			group, _ := a.prompt("Group (default Custom): ")
			domsRaw, _ := a.prompt("Domains (comma-separated): ")
			if id == "" || domsRaw == "" {
				continue
			}
			var doms []string
			for _, d := range strings.Split(domsRaw, ",") {
				if t := strings.TrimSpace(d); t != "" {
					doms = append(doms, t)
				}
			}
			if _, err := a.cli.UpsertRule(ctx, client.Rule{
				ID: id, Name: name, Group: group, Enabled: true, Domains: doms,
			}); err != nil {
				fmt.Fprintf(a.out, "Add rule failed: %v\n", err)
			} else {
				fmt.Fprintf(a.out, "Rule %s saved.\n", id)
			}
		case "d":
			id, _ := a.prompt("Rule ID to delete: ")
			if id == "" {
				continue
			}
			if _, err := a.cli.DeleteRule(ctx, id); err != nil {
				fmt.Fprintf(a.out, "Delete failed: %v\n", err)
			} else {
				fmt.Fprintf(a.out, "Rule %s deleted.\n", id)
			}
		case "i":
			src, _ := a.prompt("Local YAML/JSON file path or HTTP(S) URL: ")
			if src == "" {
				continue
			}
			var res client.RuleImportResponse
			var ierr error
			if strings.HasPrefix(src, "http://") || strings.HasPrefix(src, "https://") {
				res, ierr = a.cli.ImportRules(ctx, "", src)
			} else {
				raw, rerr := os.ReadFile(src)
				if rerr != nil {
					fmt.Fprintf(a.out, "Read file failed: %v\n", rerr)
					continue
				}
				res, ierr = a.cli.ImportRules(ctx, string(raw), "")
			}
			if ierr != nil {
				fmt.Fprintf(a.out, "Import failed: %v\n", ierr)
			} else {
				fmt.Fprintf(a.out, "Imported %d rules (total %d).\n", res.Imported, res.Total)
			}
		}
	}
}

func (a *App) runProbeOrPreview(ctx context.Context, withPreview bool) {
	freshStr, _ := a.prompt("Force fresh measurement (bypass reuse window)? (y/N): ")
	fresh := strings.EqualFold(freshStr, "y")
	speedStr, _ := a.prompt("Include HTTP download speed test? (y/N): ")
	withSpeed := strings.EqualFold(speedStr, "y")

	var job client.JobSnapshot
	var err error
	if withPreview {
		job, err = a.cli.StartPreview(ctx, nil, fresh, withSpeed)
	} else {
		job, err = a.cli.StartProbe(ctx, nil, fresh, withSpeed)
	}
	if err != nil {
		fmt.Fprintf(a.out, "Failed to start job: %v\n", err)
		return
	}
	fmt.Fprintf(a.out, "Started %s (%s)...\n", job.Kind, job.JobID)
	final, err := a.cli.WaitJob(ctx, job.JobID, func(s client.JobSnapshot) {
		fmt.Fprintf(a.out, "  [%s] %d/%d %s\n", s.Phase, s.Done, s.Total, s.Message)
	})
	if err != nil {
		fmt.Fprintf(a.out, "Job error: %v\n", err)
		return
	}
	if final.Status != "completed" {
		fmt.Fprintf(a.out, "Job ended with status=%s (%s)\n", final.Status, final.Message)
		return
	}
	if !withPreview {
		fmt.Fprintln(a.out, "Probe completed! View option 4 for detailed results.")
		return
	}

	raw, _ := json.Marshal(final.Report)
	var plan client.ApplyPlan
	if json.Unmarshal(raw, &plan) != nil || plan.PlanID == "" {
		fmt.Fprintln(a.out, "Preview finished but returned empty plan.")
		return
	}
	fmt.Fprintf(a.out, "\nPreview Plan %s (expires %s)\n", plan.PlanID, plan.ExpiresAt.Format(time.RFC3339))
	fmt.Fprintf(a.out, "Summary: +%d added, ~%d replaced, -%d removed, =%d unchanged\n",
		plan.Summary.Added, plan.Summary.Replaced, plan.Summary.Removed, plan.Summary.Unchanged)
	for _, ch := range plan.Changes {
		if ch.Action == "unchanged" {
			continue
		}
		fmt.Fprintf(a.out, "  [%-7s] %-36s %s -> %s\n", ch.Action, truncate(ch.Domain, 36), ch.OldIP, ch.NewIP)
	}
	confirm, _ := a.prompt(i18n.T(a.lang, "confirm_commit"))
	if strings.EqualFold(confirm, "y") {
		out, err := a.cli.CommitPreview(ctx, plan.PlanID)
		if err != nil {
			fmt.Fprintf(a.out, "Commit failed: %v\n", err)
		} else {
			fmt.Fprintf(a.out, "Committed %d entries! DNS flush=%s (%d/%d)\n", out.EntryCount, out.Flush.Status, out.Flush.Successes, out.Flush.Attempts)
		}
	}
}

func (a *App) showLastResults(ctx context.Context) {
	snap, err := a.cli.Snapshot(ctx)
	if err != nil {
		fmt.Fprintf(a.out, "Error: %v\n", err)
		return
	}
	fmt.Fprintf(a.out, "\n--- Latest Probe Results (%d rules) ---\n", len(snap.LastResults))
	for _, r := range snap.LastResults {
		fmt.Fprintf(a.out, "  %-24s %-11s %-18s %6.1fms  %s\n",
			truncate(r.RuleName, 24), r.Status, truncate(r.SelectedIP, 18), r.BestLatencyMs, truncate(r.Reason, 40))
	}
}

func (a *App) menuScheduler(ctx context.Context) {
	snap, err := a.cli.Snapshot(ctx)
	if err != nil {
		fmt.Fprintf(a.out, "Error: %v\n", err)
		return
	}
	sc := snap.Scheduler
	fmt.Fprintf(a.out, "\n--- Scheduler (running=%v, refresh=%ds, health=%ds, runs=%d) ---\n",
		sc.Running, sc.RefreshIntervalSec, sc.HealthCheckSec, sc.RunCount)
	fmt.Fprintln(a.out, "  1) Start Scheduler   2) Stop Scheduler   b) Back")
	c, ok := a.prompt("scheduler> ")
	if !ok {
		return
	}
	switch c {
	case "1":
		if _, err := a.cli.SchedulerStart(ctx, nil, nil); err != nil {
			fmt.Fprintf(a.out, "Start failed: %v\n", err)
		} else {
			fmt.Fprintln(a.out, "Scheduler started.")
		}
	case "2":
		if _, err := a.cli.SchedulerStop(ctx); err != nil {
			fmt.Fprintf(a.out, "Stop failed: %v\n", err)
		} else {
			fmt.Fprintln(a.out, "Scheduler stopped.")
		}
	}
}

func (a *App) runResolverBench(ctx context.Context) {
	dom, _ := a.prompt("Domain to benchmark (default store.steampowered.com): ")
	if dom == "" {
		dom = "store.steampowered.com"
	}
	job, err := a.cli.StartResolverBench(ctx, dom)
	if err != nil {
		fmt.Fprintf(a.out, "Error: %v\n", err)
		return
	}
	final, err := a.cli.WaitJob(ctx, job.JobID, nil)
	if err != nil {
		fmt.Fprintf(a.out, "Error: %v\n", err)
		return
	}
	raw, _ := json.Marshal(final.Report)
	var list []client.ResolverNodeResult
	_ = json.Unmarshal(raw, &list)
	fmt.Fprintf(a.out, "\n--- DNS Resolver Benchmark (%s) ---\n", dom)
	for _, r := range list {
		st := "OK"
		if !r.Success {
			st = "FAIL"
		}
		fmt.Fprintf(a.out, "  [%-4s] %-18s %-6s %6.1fms  %s\n", st, truncate(r.Name, 18), strings.ToUpper(r.Type), r.LatencyMs, truncate(strings.Join(r.IPs, ", ")+r.Error, 36))
	}
}

func (a *App) runHealthCheck(ctx context.Context) {
	job, err := a.cli.StartHealthCheck(ctx)
	if err != nil {
		fmt.Fprintf(a.out, "Error: %v\n", err)
		return
	}
	final, err := a.cli.WaitJob(ctx, job.JobID, nil)
	if err != nil {
		fmt.Fprintf(a.out, "Error: %v\n", err)
		return
	}
	raw, _ := json.Marshal(final.Report)
	var rep client.HealthReport
	_ = json.Unmarshal(raw, &rep)
	fmt.Fprintf(a.out, "\n--- Health Check (%d/%d healthy) ---\n", rep.Healthy, rep.Total)
	for _, it := range rep.Items {
		st := "OK"
		if !it.Healthy {
			st = "BAD"
		}
		fmt.Fprintf(a.out, "  [%-3s] %-34s %-16s %6.1fms %s\n", st, truncate(it.Domain, 34), it.IP, it.LatencyMs, it.Error)
	}
}

func (a *App) menuRestore(ctx context.Context) {
	fmt.Fprintln(a.out, "\n  1) Remove managed hosts block (recommended)\n  2) Restore latest full hosts backup\n  b) Cancel")
	c, ok := a.prompt("restore> ")
	if !ok {
		return
	}
	if c == "1" || c == "2" {
		out, err := a.cli.RestoreHosts(ctx, c == "2")
		if err != nil {
			fmt.Fprintf(a.out, "Restore failed: %v\n", err)
		} else {
			fmt.Fprintf(a.out, "Restored hosts cleanly (DNS flush=%s)\n", out.Flush.Status)
		}
	}
}

func (a *App) menuProxyAndCA(ctx context.Context) {
	snap, err := a.cli.Snapshot(ctx)
	if err != nil {
		fmt.Fprintf(a.out, "Error: %v\n", err)
		return
	}
	fmt.Fprintf(a.out, "\n--- Local Proxy (running=%v, listen=%s, SNI=%s) ---\n", snap.Proxy.Running, snap.Proxy.Listen, snap.Proxy.SNIMode)
	fmt.Fprintf(a.out, "--- Local Root CA (exists=%v, trusted=%v) %s ---\n", snap.CA.Exists, snap.CA.SystemTrusted, snap.CA.CertPath)
	fmt.Fprintln(a.out, "  1) Start Proxy   2) Stop Proxy   3) Restart Proxy")
	fmt.Fprintln(a.out, "  4) Init Root CA  5) Install CA Trust  6) Remove CA Trust")
	fmt.Fprintln(a.out, "  7) Install Linux 443 Redirect  8) Remove Redirect  b) Back")
	c, ok := a.prompt("proxy> ")
	if !ok {
		return
	}
	switch c {
	case "1":
		_, err = a.cli.ProxyStart(ctx)
	case "2":
		_, err = a.cli.ProxyStop(ctx)
	case "3":
		_, err = a.cli.ProxyRestart(ctx)
	case "4":
		_, err = a.cli.CAInit(ctx)
	case "5":
		_, err = a.cli.CAInstall(ctx)
	case "6":
		_, err = a.cli.CARemove(ctx)
	case "7":
		_, err = a.cli.RedirectInstall(ctx)
	case "8":
		_, err = a.cli.RedirectRemove(ctx)
	default:
		return
	}
	if err != nil {
		fmt.Fprintf(a.out, "Operation failed: %v\n", err)
	} else {
		fmt.Fprintln(a.out, "Operation succeeded.")
	}
}

func (a *App) menuCoreAndService(ctx context.Context) {
	svc := coremgr.StatusService(ctx)
	fmt.Fprintf(a.out, "\n--- Core Daemon & OS Service (%s / %s) ---\n", svc.Platform, svc.Manager)
	fmt.Fprintf(a.out, "  OS Service Installed : %v (running=%v) %s\n", svc.Installed, svc.Running, svc.Detail)
	fmt.Fprintln(a.out, "  1) Start detached Core daemon   2) Stop connected Core daemon")
	fmt.Fprintln(a.out, "  3) Install OS Service           4) Uninstall OS Service   b) Back")
	c, ok := a.prompt("core> ")
	if !ok {
		return
	}
	switch c {
	case "1":
		pid, err := coremgr.StartDetached(coremgr.LaunchOptions{CoreBinary: a.coreBin, DataDir: a.dataDir})
		if err != nil {
			fmt.Fprintf(a.out, "Start Core failed: %v\n", err)
		} else {
			fmt.Fprintf(a.out, "Started NetworkHelper-Core (PID %d)\n", pid)
			a.cli = client.New(client.Config{DataDir: a.dataDir})
		}
	case "2":
		if err := a.cli.ShutdownCore(ctx); err != nil {
			fmt.Fprintf(a.out, "Shutdown Core failed: %v\n", err)
		} else {
			fmt.Fprintln(a.out, "Shutdown signal sent to Core.")
		}
	case "3":
		st, err := coremgr.InstallService(ctx, coremgr.LaunchOptions{CoreBinary: a.coreBin, DataDir: a.dataDir})
		if err != nil {
			fmt.Fprintf(a.out, "Service install failed: %v\n", err)
		} else {
			fmt.Fprintf(a.out, "OS service installed (%s, running=%v)\n", st.UnitPath, st.Running)
		}
	case "4":
		if _, err := coremgr.UninstallService(ctx); err != nil {
			fmt.Fprintf(a.out, "Service uninstall failed: %v\n", err)
		} else {
			fmt.Fprintln(a.out, "OS service removed.")
		}
	}
}

func (a *App) showDoctor(ctx context.Context) {
	rep, err := a.cli.Doctor(ctx)
	if err != nil {
		fmt.Fprintf(a.out, "Doctor error: %v\n", err)
		return
	}
	fmt.Fprintf(a.out, "\n--- System Doctor (problems=%d, warnings=%d) ---\n", rep.Problems, rep.Warnings)
	for _, it := range rep.Items {
		fmt.Fprintf(a.out, "  [%-4s] %-22s %s\n", strings.ToUpper(it.Status), it.Name, it.Detail)
		if it.Hint != "" {
			fmt.Fprintf(a.out, "         -> %s\n", it.Hint)
		}
	}
}

func (a *App) showLogs(ctx context.Context) {
	list, err := a.cli.Logs(ctx, "", 30)
	if err != nil {
		fmt.Fprintf(a.out, "Logs error: %v\n", err)
		return
	}
	fmt.Fprintf(a.out, "\n--- Recent Core Logs (%d) ---\n", len(list))
	for _, l := range list {
		fmt.Fprintf(a.out, "  %s [%-5s] %s: %s\n", l.Timestamp.Format("15:04:05"), strings.ToUpper(l.Level), l.Component, l.Message)
	}
}

func (a *App) menuModes(ctx context.Context) {
	snap, err := a.cli.Snapshot(ctx)
	if err != nil {
		fmt.Fprintf(a.out, "Error: %v\n", err)
		return
	}
	m := snap.Modes
	fmt.Fprintf(a.out, "\n--- Operating Modes (effective=%s) ---\n", m.EffectiveMode)
	fmt.Fprintf(a.out, "  Hosts Optimize : [%s] (optimize fastest IP routing)\n", onOff(m.HostsOptimize))
	fmt.Fprintf(a.out, "  SNI Guard      : [%s] (anti-SNI blocking via local proxy)\n", onOff(m.SNIGuard))
	fmt.Fprintln(a.out, "  1) Toggle Hosts Optimize     2) Toggle SNI Guard")
	fmt.Fprintln(a.out, "  3) Hosts Optimize Only       4) SNI Guard Only")
	fmt.Fprintln(a.out, "  5) Both (Optimize + Guard)   b) Back")
	c, ok := a.prompt("modes> ")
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
	if _, err := a.cli.PatchConfig(ctx, map[string]any{
		"expectedVersion": snap.ConfigVersion,
		"hostsOptimize":   ho,
		"sniGuard":        sg,
	}); err != nil {
		fmt.Fprintf(a.out, "Update modes failed: %v\n", err)
	} else {
		fmt.Fprintf(a.out, "Modes updated: Hosts Optimize=%s, SNI Guard=%s\n", onOff(ho), onOff(sg))
	}
}

func onOff(v bool) string {
	if v {
		return "ON"
	}
	return "OFF"
}

func (a *App) menuSubscriptions(ctx context.Context) {
	for {
		resp, err := a.cli.ListSubscriptions(ctx)
		if err != nil {
			fmt.Fprintf(a.out, "Error listing subscriptions: %v\n", err)
			return
		}
		fmt.Fprintf(a.out, "\n--- Cloud Subscriptions (%d total, v%d) ---\n", len(resp.Subscriptions), resp.Version)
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
		fmt.Fprintln(a.out, "\nCommands: <num> toggle | a) add/update | s) sync one | x) sync all | d) delete | b) back")
		cmd, ok := a.prompt("subs> ")
		if !ok || strings.EqualFold(cmd, "b") || cmd == "" {
			return
		}
		if idx, err := strconv.Atoi(cmd); err == nil && idx >= 1 && idx <= len(resp.Subscriptions) {
			s := resp.Subscriptions[idx-1]
			next := !s.Enabled
			if _, err := a.cli.PatchSubscription(ctx, s.ID, client.SubscriptionPatch{Enabled: &next}); err != nil {
				fmt.Fprintf(a.out, "Toggle failed: %v\n", err)
			} else {
				fmt.Fprintf(a.out, "Subscription %s -> enabled=%v\n", s.ID, next)
			}
			continue
		}
		switch strings.ToLower(cmd) {
		case "a":
			id, _ := a.prompt("Subscription ID (kebab-case): ")
			name, _ := a.prompt("Display name: ")
			rawURL, _ := a.prompt("Cloud configuration URL (http/https): ")
			intStr, _ := a.prompt("Update interval seconds (default 3600, 0=manual): ")
			autoStr, _ := a.prompt("Auto-apply pulled cloud rules locally? (Y/n): ")
			prefix, _ := a.prompt("Optional group prefix (leave blank for none): ")
			if id == "" || rawURL == "" {
				continue
			}
			interval := 3600
			if intStr != "" {
				if v, err := strconv.Atoi(intStr); err == nil && v >= 0 {
					interval = v
				}
			}
			autoApply := !strings.EqualFold(autoStr, "n")
			if _, err := a.cli.UpsertSubscription(ctx, client.Subscription{
				ID: id, Name: name, URL: rawURL, Enabled: true,
				UpdateIntervalSec: interval, AutoApply: autoApply, GroupPrefix: prefix,
			}); err != nil {
				fmt.Fprintf(a.out, "Save subscription failed: %v\n", err)
			} else {
				fmt.Fprintf(a.out, "Subscription %s saved.\n", id)
			}
		case "s":
			id, _ := a.prompt("Subscription ID to sync: ")
			if id == "" {
				continue
			}
			forceStr, _ := a.prompt("Force pull (ignore ETag)? (y/N): ")
			applyStr, _ := a.prompt("Apply locally now? (y/N): ")
			res, err := a.cli.SyncSubscription(ctx, id, client.SubscriptionSyncRequest{
				Force: strings.EqualFold(forceStr, "y"),
				Apply: strings.EqualFold(applyStr, "y"),
			})
			if err != nil {
				fmt.Fprintf(a.out, "Sync failed: %v\n", err)
			} else {
				fmt.Fprintf(a.out, "Synced %s: changed=%v notModified=%v rules=%d applied=%v %s\n",
					res.SubscriptionID, res.Changed, res.NotModified, res.RuleCount, res.Applied, res.Error)
			}
		case "x":
			results, err := a.cli.SyncAllSubscriptions(ctx, client.SubscriptionSyncRequest{})
			if err != nil {
				fmt.Fprintf(a.out, "Sync all failed: %v\n", err)
			} else {
				for _, r := range results {
					fmt.Fprintf(a.out, "  %-18s changed=%-5v rules=%-3d applied=%-5v %s\n",
						truncate(r.SubscriptionID, 18), r.Changed, r.RuleCount, r.Applied, r.Error)
				}
			}
		case "d":
			id, _ := a.prompt("Subscription ID to delete: ")
			if id == "" {
				continue
			}
			keepStr, _ := a.prompt("Keep imported rules? (y/N): ")
			if _, err := a.cli.DeleteSubscription(ctx, id, !strings.EqualFold(keepStr, "y")); err != nil {
				fmt.Fprintf(a.out, "Delete failed: %v\n", err)
			} else {
				fmt.Fprintf(a.out, "Subscription %s deleted.\n", id)
			}
		}
	}
}

func (a *App) menuIPAutoUpdate(ctx context.Context) {
	for {
		snap, err := a.cli.Snapshot(ctx)
		if err != nil {
			fmt.Fprintf(a.out, "Error: %v\n", err)
			return
		}
		st := snap.IPAutoUpdate
		fmt.Fprintf(a.out, "\n--- Scheduled IP-List Auto-Update (running=%v, enabled=%v) ---\n", st.Running, st.Enabled)
		fmt.Fprintf(a.out, "  Window         : %d attempts per %ds (spacing=%ds, retryBackoff=%ds)\n",
			st.AttemptsPerInterval, st.IntervalSec, st.AttemptSpacingSec, st.RetryBackoffSec)
		fmt.Fprintf(a.out, "  Actions        : refreshCloudflare=%v  probeOnUpdate=%v  applyOnUpdate=%v\n",
			st.RefreshCloudflarePool, st.ProbeOnUpdate, st.ApplyOnUpdate)
		fmt.Fprintf(a.out, "  Telemetry      : windowAttempts=%d  totalAttempts=%d  poolSize=%d\n",
			st.AttemptsInWindow, st.TotalAttempts, st.LastPoolSize)
		if len(st.CustomFeedURLs) > 0 {
			fmt.Fprintf(a.out, "  Custom Feeds   : %s\n", strings.Join(st.CustomFeedURLs, ", "))
		}
		if st.LastError != "" {
			fmt.Fprintf(a.out, "  Last Error     : %s\n", st.LastError)
		}
		for _, ev := range st.RecentEvents {
			fmt.Fprintf(a.out, "    %s [%-7s] %s\n", ev.Timestamp.Format("15:04:05"), ev.Kind, ev.Message)
		}
		fmt.Fprintln(a.out, "\n  1) Configure interval & attempts   2) Run Update Attempt Now")
		fmt.Fprintln(a.out, "  3) Start                           4) Stop   b) Back")
		c, ok := a.prompt("ip-update> ")
		if !ok || strings.EqualFold(c, "b") || c == "" {
			return
		}
		switch c {
		case "1":
			enStr, _ := a.prompt(fmt.Sprintf("Enabled [%v] (true/false, Enter=keep): ", st.Enabled))
			intStr, _ := a.prompt(fmt.Sprintf("Interval seconds [%d]: ", st.IntervalSec))
			attStr, _ := a.prompt(fmt.Sprintf("Attempts per interval [%d]: ", st.AttemptsPerInterval))
			retStr, _ := a.prompt(fmt.Sprintf("Retry backoff seconds [%d]: ", st.RetryBackoffSec))
			probeStr, _ := a.prompt(fmt.Sprintf("Probe rules on update [%v] (true/false): ", st.ProbeOnUpdate))
			applyStr, _ := a.prompt(fmt.Sprintf("Apply optimal IPs on update [%v] (true/false): ", st.ApplyOnUpdate))
			feedsStr, _ := a.prompt("Custom IP/CIDR feed URLs (comma-separated, '-' to clear, Enter=keep): ")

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
				next.Enabled = strings.EqualFold(enStr, "true") || enStr == "1" || strings.EqualFold(enStr, "y")
			}
			if v, err := strconv.Atoi(intStr); err == nil && v > 0 {
				next.IntervalSec = v
			}
			if v, err := strconv.Atoi(attStr); err == nil && v > 0 {
				next.AttemptsPerInterval = v
			}
			if v, err := strconv.Atoi(retStr); err == nil && v > 0 {
				next.RetryBackoffSec = v
			}
			if probeStr != "" {
				next.ProbeOnUpdate = strings.EqualFold(probeStr, "true") || probeStr == "1" || strings.EqualFold(probeStr, "y")
			}
			if applyStr != "" {
				next.ApplyOnUpdate = strings.EqualFold(applyStr, "true") || applyStr == "1" || strings.EqualFold(applyStr, "y")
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
			if _, err := a.cli.PatchConfig(ctx, map[string]any{
				"expectedVersion": snap.ConfigVersion,
				"ipAutoUpdate":    next,
			}); err != nil {
				fmt.Fprintf(a.out, "Update failed: %v\n", err)
			} else {
				fmt.Fprintln(a.out, "IP Auto-Update configuration saved.")
			}
		case "2":
			res, err := a.cli.IPAutoUpdateRunNow(ctx)
			if err != nil {
				fmt.Fprintf(a.out, "Run failed: %v\n", err)
			} else {
				fmt.Fprintf(a.out, "Completed attempt #%d (pool=%d, err=%q)\n", res.TotalAttempts, res.LastPoolSize, res.LastError)
			}
		case "3":
			if _, err := a.cli.IPAutoUpdateStart(ctx); err != nil {
				fmt.Fprintf(a.out, "Start failed: %v\n", err)
			} else {
				fmt.Fprintln(a.out, "IP Auto-Update started.")
			}
		case "4":
			if _, err := a.cli.IPAutoUpdateStop(ctx); err != nil {
				fmt.Fprintf(a.out, "Stop failed: %v\n", err)
			} else {
				fmt.Fprintln(a.out, "IP Auto-Update stopped.")
			}
		}
	}
}

func (a *App) menuWebUI() {
	on, u := a.web.Running()
	fmt.Fprintf(a.out, "\n--- Built-in WebUI (running=%v) ---\n", on)
	if on {
		fmt.Fprintf(a.out, "  Launch URL: %s\n", u)
		fmt.Fprintln(a.out, "  1) Stop WebUI   b) Back")
		c, _ := a.prompt("webui> ")
		if c == "1" {
			_ = a.web.Stop()
			fmt.Fprintln(a.out, "Built-in WebUI stopped.")
		}
		return
	}
	fmt.Fprintln(a.out, "  1) Start Built-in WebUI (loopback only)   b) Back")
	c, _ := a.prompt("webui> ")
	if c == "1" {
		launchURL, err := a.web.Start()
		if err != nil {
			fmt.Fprintf(a.out, "Start WebUI failed: %v\n", err)
			return
		}
		fmt.Fprintf(a.out, "Built-in WebUI started!\n  Open: %s\n  (Remote SSH tunnel: ssh -L 35567:127.0.0.1:35567 user@host)\n", launchURL)
	}
}

func (a *App) prompt(label string) (string, bool) {
	fmt.Fprint(a.out, label)
	if !a.in.Scan() {
		return "", false
	}
	return strings.TrimSpace(a.in.Text()), true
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
