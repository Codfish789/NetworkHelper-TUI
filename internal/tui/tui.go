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

// App drives the interactive terminal UI controlling NetworkHelper-Core via API v1.
type App struct {
	in          *bufio.Scanner
	out         io.Writer
	cliMu       sync.RWMutex
	cli         *client.Client
	web         *webui.Server
	lang        i18n.Lang
	coreBin     string
	dataDir     string
	webuiListen string
}

// Options configures an interactive TUI session.
type Options struct {
	In              io.Reader
	Out             io.Writer
	Client          *client.Client
	Lang            i18n.Lang
	CoreBinary      string
	DataDir         string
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
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)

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

	app := &App{
		in:          sc,
		out:         out,
		cli:         opts.Client,
		lang:        opts.Lang,
		coreBin:     opts.CoreBinary,
		dataDir:     opts.DataDir,
		webuiListen: webCfg.Listen,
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

func (a *App) currentClient() *client.Client {
	a.cliMu.RLock()
	defer a.cliMu.RUnlock()
	return a.cli
}

func (a *App) setClient(c *client.Client) {
	a.cliMu.Lock()
	a.cli = c
	a.cliMu.Unlock()
}

// Run executes the main TUI menu loop until the user quits or input reaches EOF.
func (a *App) Run(ctx context.Context) error {
	defer func() { _ = a.web.Stop() }()

	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		snap, err := a.currentClient().Snapshot(ctx)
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
			a.lang = i18n.Next(a.lang)
			a.currentClient().SetLanguage(string(a.lang))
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
			fmt.Fprintln(a.out, i18n.T(a.lang, "unknown_choice", choice))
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
			fmt.Fprintf(a.out, "  %2d) %s %-24s %-16s %s\n", i+1, mark, truncate(r.ID, 24), truncate(r.Group, 16), truncate(strings.Join(r.Domains, ", "), 38))
		}
		fmt.Fprintln(a.out, "\n"+i18n.T(a.lang, "rules_cmds"))
		cmd, ok := a.prompt("rules> ")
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
			line, ok := a.prompt(i18n.T(a.lang, "rules_group_prompt"))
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
			res, err := a.currentClient().ToggleGroup(ctx, resp.Groups[gi-1].Name, en)
			if err != nil {
				fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "rules_group_ok", resp.Groups[gi-1].Name, res.Changed, res.Total))
			}
		case "a":
			id, _ := a.prompt(i18n.T(a.lang, "rules_add_id"))
			name, _ := a.prompt(i18n.T(a.lang, "rules_add_name"))
			group, _ := a.prompt(i18n.T(a.lang, "rules_add_group"))
			domsRaw, _ := a.prompt(i18n.T(a.lang, "rules_add_domains"))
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
			id, _ := a.prompt(i18n.T(a.lang, "rules_del_prompt"))
			if id == "" {
				continue
			}
			if _, err := a.currentClient().DeleteRule(ctx, id); err != nil {
				fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "rules_deleted", id))
			}
		case "i":
			src, _ := a.prompt(i18n.T(a.lang, "rules_import_prompt"))
			if src == "" {
				continue
			}
			var res client.RuleImportResponse
			var ierr error
			if strings.HasPrefix(src, "http://") || strings.HasPrefix(src, "https://") {
				res, ierr = a.currentClient().ImportRules(ctx, "", src)
			} else {
				raw, rerr := os.ReadFile(src)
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
		}
	}
}

func (a *App) runProbeOrPreview(ctx context.Context, withPreview bool) {
	freshStr, _ := a.prompt(i18n.T(a.lang, "probe_fresh_prompt"))
	fresh := strings.EqualFold(freshStr, "y")
	speedStr, _ := a.prompt(i18n.T(a.lang, "probe_speed_prompt"))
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
		fmt.Fprintf(a.out, "Job ended with status=%s (%s)\n", final.Status, final.Message)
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
	confirm, _ := a.prompt(i18n.T(a.lang, "confirm_commit"))
	if strings.EqualFold(confirm, "y") {
		out, err := a.currentClient().CommitPreview(ctx, plan.PlanID)
		if err != nil {
			fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
		} else {
			fmt.Fprintln(a.out, i18n.T(a.lang, "preview_committed", out.EntryCount, out.Flush.Status, out.Flush.Successes, out.Flush.Attempts))
		}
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
			truncate(r.RuleName, 24), r.Status, truncate(r.SelectedIP, 18), r.BestLatencyMs, truncate(r.Reason, 40))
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
	c, ok := a.prompt("scheduler> ")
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
	dom, _ := a.prompt(i18n.T(a.lang, "resolver_prompt"))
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
	raw, _ := json.Marshal(final.Report)
	var list []client.ResolverNodeResult
	_ = json.Unmarshal(raw, &list)
	fmt.Fprintf(a.out, "\n%s\n", i18n.T(a.lang, "resolver_header", dom))
	for _, r := range list {
		st := "OK"
		if !r.Success {
			st = "FAIL"
		}
		fmt.Fprintf(a.out, "  [%-4s] %-18s %-6s %6.1fms  %s\n", st, truncate(r.Name, 18), strings.ToUpper(r.Type), r.LatencyMs, truncate(strings.Join(r.IPs, ", ")+r.Error, 36))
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
	raw, _ := json.Marshal(final.Report)
	var rep client.HealthReport
	_ = json.Unmarshal(raw, &rep)
	fmt.Fprintf(a.out, "\n%s\n", i18n.T(a.lang, "health_header", rep.Healthy, rep.Total))
	for _, it := range rep.Items {
		st := "OK"
		if !it.Healthy {
			st = "BAD"
		}
		fmt.Fprintf(a.out, "  [%-3s] %-34s %-16s %6.1fms %s\n", st, truncate(it.Domain, 34), it.IP, it.LatencyMs, it.Error)
	}
}

func (a *App) menuRestore(ctx context.Context) {
	fmt.Fprintf(a.out, "\n%s\n", i18n.T(a.lang, "restore_menu"))
	c, ok := a.prompt("restore> ")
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
		pick, ok := a.prompt(i18n.T(a.lang, "backups_pick_prompt"))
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
	c, ok := a.prompt("proxy> ")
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
	c, ok := a.prompt("core> ")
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
			a.setClient(client.New(client.Config{DataDir: a.dataDir, Language: string(a.lang)}))
		}
	case "2":
		if err := a.currentClient().ShutdownCore(ctx); err != nil {
			fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
		} else {
			fmt.Fprintln(a.out, i18n.T(a.lang, "core_stopped"))
		}
	case "3":
		st, err := coremgr.InstallService(ctx, coremgr.LaunchOptions{CoreBinary: a.coreBin, DataDir: a.dataDir})
		if err != nil {
			fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
		} else {
			fmt.Fprintln(a.out, i18n.T(a.lang, "svc_installed", st.UnitPath, st.Running))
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
		fmt.Fprintf(a.out, "  [%-4s] %-22s %s\n", strings.ToUpper(it.Status), it.Name, it.Detail)
		if it.Hint != "" {
			fmt.Fprintf(a.out, "         -> %s\n", it.Hint)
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
		fmt.Fprintf(a.out, "  %s [%-5s] %s: %s\n", l.Timestamp.Format("15:04:05"), strings.ToUpper(l.Level), l.Component, l.Message)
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
		cmd, ok := a.prompt("subs> ")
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
			id, _ := a.prompt(i18n.T(a.lang, "subs_add_id"))
			name, _ := a.prompt(i18n.T(a.lang, "subs_add_name"))
			rawURL, _ := a.prompt(i18n.T(a.lang, "subs_add_url"))
			intStr, _ := a.prompt(i18n.T(a.lang, "subs_add_interval"))
			autoStr, _ := a.prompt(i18n.T(a.lang, "subs_add_auto"))
			prefix, _ := a.prompt(i18n.T(a.lang, "subs_add_prefix"))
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
			if _, err := a.currentClient().UpsertSubscription(ctx, client.Subscription{
				ID: id, Name: name, URL: rawURL, Enabled: true,
				UpdateIntervalSec: interval, AutoApply: autoApply, GroupPrefix: prefix,
			}); err != nil {
				fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "subs_saved", id))
			}
		case "s":
			id, _ := a.prompt(i18n.T(a.lang, "subs_sync_id"))
			if id == "" {
				continue
			}
			forceStr, _ := a.prompt(i18n.T(a.lang, "subs_sync_force"))
			applyStr, _ := a.prompt(i18n.T(a.lang, "subs_sync_apply"))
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
			id, _ := a.prompt(i18n.T(a.lang, "subs_sync_id"))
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
			id, _ := a.prompt(i18n.T(a.lang, "subs_del_id"))
			if id == "" {
				continue
			}
			keepStr, _ := a.prompt(i18n.T(a.lang, "subs_del_keep"))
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
		c, ok := a.prompt("ip-update> ")
		if !ok || strings.EqualFold(c, "b") || c == "" {
			return
		}
		switch c {
		case "1":
			enStr, _ := a.prompt(fmt.Sprintf("Enabled [%v] (true/false): ", st.Enabled))
			intStr, _ := a.prompt(fmt.Sprintf("Interval sec [%d]: ", st.IntervalSec))
			attStr, _ := a.prompt(fmt.Sprintf("Attempts/interval [%d]: ", st.AttemptsPerInterval))
			retStr, _ := a.prompt(fmt.Sprintf("Retry backoff sec [%d]: ", st.RetryBackoffSec))
			probeStr, _ := a.prompt(fmt.Sprintf("Probe on update [%v] (true/false): ", st.ProbeOnUpdate))
			applyStr, _ := a.prompt(fmt.Sprintf("Apply on update [%v] (true/false): ", st.ApplyOnUpdate))
			feedsStr, _ := a.prompt("Custom feed URLs (comma-separated, '-' clear): ")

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
		}
	}
}

func (a *App) menuWebUI() {
	on, u := a.web.Running()
	cfg := a.web.Config()
	fmt.Fprintf(a.out, "\n%s\n", i18n.T(a.lang, "webui_header", on))
	fmt.Fprintf(a.out, "  Listen : %s (allowLAN=%v, auth=%v, tokenSet=%v)\n",
		cfg.Listen, cfg.AllowLAN, cfg.RequireAuth, cfg.Token != "")
	if on {
		fmt.Fprintf(a.out, "  URL    : %s\n", u)
		fmt.Fprintln(a.out, i18n.T(a.lang, "webui_stop_menu"))
		c, _ := a.prompt("webui> ")
		switch c {
		case "1":
			_ = a.web.Stop()
			fmt.Fprintln(a.out, i18n.T(a.lang, "webui_stopped"))
		case "2":
			a.configureWebUI(cfg, true)
		}
		return
	}
	fmt.Fprintln(a.out, i18n.T(a.lang, "webui_start_menu"))
	c, _ := a.prompt("webui> ")
	switch c {
	case "1":
		launchURL, err := a.web.Start()
		if err != nil {
			fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
			return
		}
		fmt.Fprintln(a.out, i18n.T(a.lang, "webui_started", launchURL))
	case "2":
		a.configureWebUI(cfg, false)
	}
}

func (a *App) configureWebUI(cur webui.Config, running bool) {
	listenStr, _ := a.prompt(fmt.Sprintf("Listen address [%s]: ", cur.Listen))
	lanStr, _ := a.prompt(fmt.Sprintf("Allow LAN bind [%v] (true/false): ", cur.AllowLAN))
	authStr, _ := a.prompt(fmt.Sprintf("Require token auth [%v] (true/false): ", cur.RequireAuth))
	tokStr, _ := a.prompt("Custom static token (blank=keep, '-'=clear/ephemeral): ")

	next := cur
	if listenStr != "" {
		next.Listen = listenStr
	}
	if lanStr != "" {
		next.AllowLAN = strings.EqualFold(lanStr, "true") || lanStr == "1" || strings.EqualFold(lanStr, "y")
	}
	if authStr != "" {
		next.RequireAuth = strings.EqualFold(authStr, "true") || authStr == "1" || strings.EqualFold(authStr, "y")
	}
	if tokStr == "-" {
		next.Token = ""
	} else if tokStr != "" {
		next.Token = tokStr
	}
	if err := a.web.ApplyConfig(next); err != nil {
		fmt.Fprintln(a.out, i18n.T(a.lang, "op_failed", err))
		return
	}
	a.webuiListen = next.Listen
	fmt.Fprintln(a.out, i18n.T(a.lang, "webui_cfg_saved"))
	if running {
		fmt.Fprintln(a.out, i18n.T(a.lang, "webui_restart_hint"))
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
