package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/Codfish789/NetworkHelper-TUI/internal/client"
	"github.com/Codfish789/NetworkHelper-TUI/internal/coremgr"
	"github.com/Codfish789/NetworkHelper-TUI/internal/devca"
	"github.com/Codfish789/NetworkHelper-TUI/internal/gitca"
	"github.com/Codfish789/NetworkHelper-TUI/internal/i18n"
	"github.com/Codfish789/NetworkHelper-TUI/internal/webui"
)

var (
	tuiWebUIStatusServiceFn    = coremgr.StatusWebUIService
	tuiWebUIInstallServiceFn   = coremgr.InstallWebUIService
	tuiWebUIUninstallServiceFn = coremgr.UninstallWebUIService
	tuiWebUIRestartServiceFn   = coremgr.RestartWebUIService
	tuiGitCAManager            = gitca.DefaultManager()
	tuiDevCAManager            = devca.DefaultManager()
)

func (a *App) menuScheduler(ctx context.Context) {
	for {
		snap, err := a.currentClient().Snapshot(ctx)
		if err != nil {
			a.printOpFailed(err)
			return
		}
		sc := snap.Scheduler
		st := snap.SpeedTestSchedule
		fmt.Fprintf(a.out, "\n%s\n", i18n.T(a.lang, "scheduler_header", sc.Running, sc.RefreshIntervalSec, sc.HealthCheckSec, sc.RunCount))
		fmt.Fprintf(a.out, "%s\n", i18n.T(a.lang, "speedtest_header", st.Running, st.Enabled, st.IntervalSec, st.ApplyOnSuccess, st.RunCount))
		fmt.Fprintf(a.out, "  Speed Stats    : avg=%.1f KB/s  max=%.1f KB/s", st.LastAvgKBps, st.LastMaxKBps)
		if !st.LastRunAt.IsZero() {
			fmt.Fprintf(a.out, "  last=%s", st.LastRunAt.UTC().Format("2006-01-02 15:04:05Z"))
		}
		if !st.NextRunAt.IsZero() {
			fmt.Fprintf(a.out, "  next=%s", st.NextRunAt.UTC().Format("2006-01-02 15:04:05Z"))
		}
		fmt.Fprintln(a.out)
		if st.LastError != "" {
			fmt.Fprintf(a.out, "  Speed Error    : %s\n", sanitizeTerminalText(st.LastError))
		}
		fmt.Fprintln(a.out, i18n.T(a.lang, "scheduler_menu"))
		fmt.Fprintln(a.out, i18n.T(a.lang, "speedtest_menu_1"))
		fmt.Fprintln(a.out, i18n.T(a.lang, "speedtest_menu_2"))
		c, ok := a.prompt(ctx, "scheduler> ")
		if !ok || strings.EqualFold(c, "b") || c == "" {
			return
		}
		switch c {
		case "1":
			if _, err := a.currentClient().SchedulerStart(ctx, nil, nil); err != nil {
				a.printOpFailed(err)
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "scheduler_started"))
			}
		case "2":
			if _, err := a.currentClient().SchedulerStop(ctx); err != nil {
				a.printOpFailed(err)
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "scheduler_stopped"))
			}
		case "3":
			enStr, ok := a.prompt(ctx, fmt.Sprintf("Enable scheduled speed test [%v] (true/false): ", st.Enabled))
			if !ok {
				return
			}
			intStr, ok := a.prompt(ctx, fmt.Sprintf("Interval seconds [%d] (60-86400): ", st.IntervalSec))
			if !ok {
				return
			}
			applyStr, ok := a.prompt(ctx, fmt.Sprintf("Apply hosts on success [%v] (true/false): ", st.ApplyOnSuccess))
			if !ok {
				return
			}
			patch := client.SpeedTestSchedulePatch{}
			changed := false
			if enStr != "" {
				v, valid := parseBoolInput(enStr)
				if !valid {
					fmt.Fprintf(a.out, "Invalid boolean for Enabled: %q\n", sanitizeTerminalText(enStr))
					continue
				}
				patch.Enabled = &v
				changed = true
			}
			if intStr != "" {
				v, perr := strconv.Atoi(intStr)
				if perr != nil || v < 60 || v > 86400 {
					fmt.Fprintf(a.out, "Invalid interval %q (must be 60-86400)\n", sanitizeTerminalText(intStr))
					continue
				}
				patch.IntervalSec = &v
				changed = true
			}
			if applyStr != "" {
				v, valid := parseBoolInput(applyStr)
				if !valid {
					fmt.Fprintf(a.out, "Invalid boolean for Apply on success: %q\n", sanitizeTerminalText(applyStr))
					continue
				}
				patch.ApplyOnSuccess = &v
				changed = true
			}
			if !changed {
				continue
			}
			if _, perr := a.currentClient().PatchConfig(ctx, map[string]any{
				"expectedVersion":   snap.ConfigVersion,
				"speedTestSchedule": patch,
			}); perr != nil {
				a.printOpFailed(perr)
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "speedtest_saved"))
			}
		case "4":
			if _, err := a.currentClient().SpeedTestStart(ctx); err != nil {
				a.printOpFailed(err)
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "speedtest_started"))
			}
		case "5":
			if _, err := a.currentClient().SpeedTestStop(ctx); err != nil {
				a.printOpFailed(err)
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "speedtest_stopped"))
			}
		case "6":
			job, jerr := a.currentClient().SpeedTestRun(ctx)
			if jerr != nil {
				a.printOpFailed(jerr)
				continue
			}
			fmt.Fprintln(a.out, i18n.T(a.lang, "probe_started", sanitizeTerminalText(job.Kind), sanitizeTerminalText(job.JobID)))
			final, werr := a.currentClient().WaitJob(ctx, job.JobID, func(s client.JobSnapshot) {
				fmt.Fprintf(a.out, "  [%s] %d/%d %s\n", sanitizeTerminalText(s.Phase), s.Done, s.Total, sanitizeTerminalText(s.Message))
			})
			if werr != nil {
				a.printOpFailed(werr)
				continue
			}
			if final.Status != "completed" {
				detail := final.Message
				if final.Error != nil {
					detail = final.Error.Error()
				}
				fmt.Fprintf(a.out, "Speed test ended with status=%s (%s)\n", sanitizeTerminalText(final.Status), sanitizeTerminalText(detail))
				continue
			}
			raw, _ := json.Marshal(final.Report)
			var results []client.RuleProbeResult
			if json.Unmarshal(raw, &results) != nil {
				var outcome client.ApplyOutcome
				if json.Unmarshal(raw, &outcome) == nil {
					results = outcome.Results
				}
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
			}
			avgKBps := 0.0
			if tested > 0 {
				avgKBps = sumKBps / float64(tested)
			}
			fmt.Fprintln(a.out, i18n.T(a.lang, "speedtest_completed", tested, avgKBps, maxKBps))
		}
	}
}

func (a *App) menuProxyAndCA(ctx context.Context) {
	snap, err := a.currentClient().Snapshot(ctx)
	if err != nil {
		a.printOpFailed(err)
		return
	}
	stopLocked := snap.Modes.SNIGuard && snap.Proxy.Running
	fmt.Fprintf(a.out, "\n%s\n", i18n.T(a.lang, "proxy_header", snap.Proxy.Running, sanitizeTerminalText(snap.Proxy.Listen), sanitizeTerminalText(snap.DisplayProxySNIMode())))
	if snap.Proxy.HTTPListenError != "" {
		fmt.Fprintf(a.out, "  [!] HTTP listen error: %s\n", sanitizeTerminalText(snap.Proxy.HTTPListenError))
	}
	if snap.Proxy.ForwardListen != "" || snap.Proxy.BlockQUIC || len(snap.Proxy.ExtraPorts) > 0 {
		var extras []string
		if snap.Proxy.ForwardListen != "" {
			extras = append(extras, fmt.Sprintf("forward=%s (conns=%d)", sanitizeTerminalText(snap.Proxy.ForwardListen), snap.Proxy.ForwardConns))
		}
		if len(snap.Proxy.ExtraPorts) > 0 {
			ps := make([]string, 0, len(snap.Proxy.ExtraPorts))
			for _, p := range snap.Proxy.ExtraPorts {
				ps = append(ps, strconv.Itoa(p))
			}
			extras = append(extras, "extraPorts="+strings.Join(ps, ","))
		}
		if snap.Proxy.BlockQUIC {
			extras = append(extras, fmt.Sprintf("blockQUIC=ON (blocked=%d)", snap.Proxy.QUICBlockedCount))
		}
		fmt.Fprintf(a.out, "  Extended   : %s\n", strings.Join(extras, "  "))
	}
	if snap.Proxy.ForwardListenError != "" {
		fmt.Fprintf(a.out, "  [!] Forward listen error: %s\n", sanitizeTerminalText(snap.Proxy.ForwardListenError))
	}
	if snap.Proxy.RestartRequired {
		fmt.Fprintln(a.out, "  [!] "+i18n.T(a.lang, "proxy_restart_notice"))
	}
	if stopLocked {
		fmt.Fprintln(a.out, "  [!] "+i18n.T(a.lang, "proxy_stop_locked_notice"))
	}
	fmt.Fprintln(a.out, i18n.T(a.lang, "ca_header", snap.CA.Exists, snap.CA.SystemTrusted, sanitizeTerminalText(snap.CA.CertPath)))
	ffPath := snap.CA.FirefoxPolicyPath
	if ffPath == "" {
		ffPath = "-"
	}
	bundlePath := snap.CA.BundlePath
	if bundlePath == "" {
		bundlePath = "-"
	}
	fmt.Fprintln(a.out, i18n.T(a.lang, "ca_phase4_line", snap.CA.FirefoxPolicyInstalled, sanitizeTerminalText(ffPath), sanitizeTerminalText(bundlePath)))
	if snap.Redirect.Supported {
		fmt.Fprintln(a.out, i18n.T(a.lang, "redirect_header", snap.Redirect.Installed, snap.Redirect.Needed, sanitizeTerminalText(snap.Redirect.LoopbackIP), snap.Redirect.TargetPort))
	} else {
		fmt.Fprintln(a.out, i18n.T(a.lang, "redirect_unsupported"))
	}
	if stopLocked {
		fmt.Fprintln(a.out, i18n.T(a.lang, "proxy_menu_1_locked"))
	} else {
		fmt.Fprintln(a.out, i18n.T(a.lang, "proxy_menu_1"))
	}
	fmt.Fprintln(a.out, i18n.T(a.lang, "proxy_menu_2"))
	if snap.Redirect.Supported {
		fmt.Fprintln(a.out, i18n.T(a.lang, "proxy_menu_3"))
	} else {
		fmt.Fprintln(a.out, i18n.T(a.lang, "proxy_menu_3_no_redirect"))
	}
	fmt.Fprintln(a.out, i18n.T(a.lang, "proxy_menu_4"))
	fmt.Fprintln(a.out, i18n.T(a.lang, "proxy_menu_5"))
	fmt.Fprintln(a.out, i18n.T(a.lang, "proxy_menu_6"))
	c, ok := a.prompt(ctx, "proxy> ")
	if !ok {
		return
	}
	switch strings.ToLower(c) {
	case "t":
		a.menuProxyStats(ctx)
		return
	case "f":
		res, ferr := a.currentClient().ApplyFirefoxPolicy(ctx)
		if ferr != nil {
			a.printOpFailed(ferr)
		} else {
			fmt.Fprintln(a.out, i18n.T(a.lang, "ca_firefox_applied", sanitizeTerminalText(res.Path), res.RestartRequired))
		}
		return
	case "x":
		res, rerr := a.currentClient().RemoveFirefoxPolicy(ctx)
		if rerr != nil {
			a.printOpFailed(rerr)
		} else {
			fmt.Fprintln(a.out, i18n.T(a.lang, "ca_firefox_removed", sanitizeTerminalText(res.Path)))
		}
		return
	case "g":
		a.menuGitCATrust(ctx)
		return
	case "v":
		a.menuDevToolsCATrust(ctx)
		return
	case "1":
		_, err = a.currentClient().ProxyStart(ctx)
	case "2":
		if stopLocked {
			fmt.Fprintln(a.out, "  [!] "+i18n.T(a.lang, "proxy_stop_locked_notice"))
			return
		}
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
		if !snap.Redirect.Supported {
			fmt.Fprintln(a.out, "  [!] "+i18n.T(a.lang, "redirect_unsupported_notice"))
			return
		}
		_, err = a.currentClient().RedirectInstall(ctx)
	case "8":
		if !snap.Redirect.Supported {
			fmt.Fprintln(a.out, "  [!] "+i18n.T(a.lang, "redirect_unsupported_notice"))
			return
		}
		_, err = a.currentClient().RedirectRemove(ctx)
	case "9":
		_, err = a.currentClient().CARotate(ctx, true)
	case "s":
		modeRaw, mok := a.prompt(ctx, i18n.T(a.lang, "proxy_sni_prompt"))
		if !mok || modeRaw == "" {
			return
		}
		mode := strings.ToLower(strings.TrimSpace(modeRaw))
		switch mode {
		case "auto", "real", "random", "empty", "fragment", "passthrough", "ech":
		default:
			fmt.Fprintf(a.out, "Invalid proxy SNI mode: %q (use auto|real|random|empty|fragment|passthrough|ech)\n", sanitizeTerminalText(modeRaw))
			return
		}
		if _, perr := a.currentClient().PatchConfig(ctx, map[string]any{
			"expectedVersion": snap.ConfigVersion,
			"proxySniMode":    mode,
		}); perr != nil {
			a.printOpFailed(perr)
			return
		}
		fmt.Fprintln(a.out, i18n.T(a.lang, "proxy_sni_saved", mode))
		if updated, uerr := a.currentClient().Snapshot(ctx); uerr == nil && updated.Proxy.RestartRequired {
			fmt.Fprintln(a.out, i18n.T(a.lang, "proxy_restart_notice"))
		}
		return
	default:
		return
	}
	if err != nil {
		a.printOpFailed(err)
	} else {
		fmt.Fprintln(a.out, i18n.T(a.lang, "op_succeeded"))
	}
}

func (a *App) persistModeLabel(effectiveMode string) string {
	switch effectiveMode {
	case "service":
		return i18n.T(a.lang, "core_persist_mode_service")
	case "detached":
		return i18n.T(a.lang, "core_persist_mode_detached")
	case "remote":
		return i18n.T(a.lang, "core_persist_mode_remote")
	case "stopped":
		return i18n.T(a.lang, "core_persist_mode_stopped")
	default:
		return i18n.T(a.lang, "core_persist_mode_session")
	}
}

func (a *App) formatCorePersistSummary(snap client.Snapshot, coreOnline bool) (bool, string) {
	if a.corePersistStatusFn != nil {
		if st := a.corePersistStatusFn(context.Background()); st != nil {
			a.persistCore = st.Enabled
			return st.Enabled || st.EffectiveMode == "service", a.persistModeLabel(st.EffectiveMode)
		}
	}
	if coreOnline && strings.EqualFold(strings.TrimSpace(snap.Info.Mode), "service") {
		return true, a.persistModeLabel("service")
	}
	if a.persistCore {
		if coreOnline {
			return true, a.persistModeLabel("detached")
		}
		return true, a.persistModeLabel("stopped")
	}
	if coreOnline {
		return false, a.persistModeLabel("session")
	}
	return false, a.persistModeLabel("stopped")
}

func (a *App) menuCoreAndService(ctx context.Context) {
	svc := coremgr.StatusService(ctx)
	persistOn := a.persistCore
	modeKey := "session"
	if a.corePersistStatusFn != nil {
		if st := a.corePersistStatusFn(ctx); st != nil {
			persistOn = st.Enabled
			a.persistCore = st.Enabled
			modeKey = st.EffectiveMode
		}
	} else if svc.Running {
		modeKey = "service"
	} else if persistOn {
		modeKey = "detached"
	}
	fmt.Fprintf(a.out, "\n%s\n", i18n.T(a.lang, "core_header", sanitizeTerminalText(svc.Platform), sanitizeTerminalText(svc.Manager)))
	fmt.Fprintln(a.out, i18n.T(a.lang, "core_svc_line", svc.Installed, svc.Running, sanitizeTerminalText(svc.Detail)))
	fmt.Fprintln(a.out, i18n.T(a.lang, "core_persist_line", a.onOffLabel(persistOn), a.persistModeLabel(modeKey)))
	fmt.Fprintln(a.out, i18n.T(a.lang, "core_menu_1"))
	fmt.Fprintln(a.out, i18n.T(a.lang, "core_menu_2"))
	fmt.Fprintln(a.out, i18n.T(a.lang, "core_menu_3", a.onOffLabel(persistOn)))
	fmt.Fprintln(a.out, i18n.T(a.lang, "core_menu_webui_svc"))
	fmt.Fprintln(a.out, i18n.T(a.lang, "core_menu_outbound"))
	c, ok := a.prompt(ctx, "core> ")
	if !ok {
		return
	}
	switch c {
	case "1":
		pid, err := coremgr.StartDetached(coremgr.LaunchOptions{CoreBinary: a.coreBin, DataDir: a.dataDir, ControlIPC: a.coreIPC})
		if err != nil {
			a.printOpFailed(err)
		} else {
			fmt.Fprintln(a.out, i18n.T(a.lang, "core_started", pid))
			a.refreshClient()
		}
	case "2":
		if err := a.currentClient().ShutdownCore(ctx); err != nil {
			a.printOpFailed(err)
		} else {
			fmt.Fprintln(a.out, i18n.T(a.lang, "core_stopped"))
		}
	case "3":
		svcDataDir := ""
		if a.dataDirExplicit {
			svcDataDir = a.dataDir
		}
		svcIPC := ""
		if a.coreIPCExplicit {
			svcIPC = a.coreIPC
		}
		st, err := coremgr.InstallService(ctx, coremgr.LaunchOptions{CoreBinary: a.coreBin, DataDir: svcDataDir, ControlIPC: svcIPC})
		if err != nil {
			a.printOpFailed(err)
		} else {
			fmt.Fprintln(a.out, i18n.T(a.lang, "svc_installed", sanitizeTerminalText(st.UnitPath), st.Running))
			a.refreshClient()
		}
	case "4":
		if _, err := coremgr.UninstallService(ctx); err != nil {
			a.printOpFailed(err)
		} else {
			fmt.Fprintln(a.out, i18n.T(a.lang, "svc_removed"))
		}
	case "5":
		next := !persistOn
		if a.webCfgPath != "" {
			cfg, err := webui.LoadConfig(a.webCfgPath)
			if err != nil {
				a.printOpFailed(err)
				return
			}
			cfg.PersistCore = next
			if err := webui.SaveConfig(a.webCfgPath, cfg); err != nil {
				a.printOpFailed(err)
				return
			}
		}
		a.persistCore = next
		a.web.SyncPersistCore(next)
		if a.onPersistCoreChange != nil {
			if err := a.onPersistCoreChange(ctx, next); err != nil {
				a.printOpFailed(err)
				return
			}
		}
		if next {
			fmt.Fprintln(a.out, i18n.T(a.lang, "core_persist_enabled"))
		} else {
			fmt.Fprintln(a.out, i18n.T(a.lang, "core_persist_disabled"))
		}
		a.refreshClient()
	case "6":
		a.menuWebUIService(ctx)
	case "7":
		a.menuOutboundInterface(ctx)
	}
}

func (a *App) menuOutboundInterface(ctx context.Context) {
	for {
		snap, err := a.currentClient().Snapshot(ctx)
		if err != nil {
			a.printOpFailed(err)
			return
		}
		resp, err := a.currentClient().ListNetworkInterfaces(ctx)
		if err != nil {
			a.printOpFailed(err)
			return
		}
		cur := strings.TrimSpace(resp.Configured)
		curDisp := "(OS default)"
		if cur != "" {
			curDisp = cur
		}
		fmt.Fprintf(a.out, "\n%s\n", i18n.T(a.lang, "outbound_header", sanitizeTerminalText(curDisp)))
		if len(resp.Interfaces) == 0 {
			fmt.Fprintln(a.out, i18n.T(a.lang, "outbound_empty"))
		} else {
			for i, nic := range resp.Interfaces {
				mark := " "
				if cur != "" && nic.Name == cur {
					mark = "*"
				}
				state := "DOWN"
				if nic.Up {
					state = "UP"
				}
				kind := "physical"
				if nic.Virtual {
					kind = "virtual"
				}
				addrs := append(append([]string(nil), nic.IPv4...), nic.IPv6...)
				addrStr := "-"
				if len(addrs) > 0 {
					addrStr = sanitizeTerminalText(strings.Join(addrs, ", "))
				}
				fmt.Fprintf(a.out, "  %s %2d) %-20s [%-4s, %-8s] %s\n", mark, i+1, sanitizeTerminalText(nic.Name), state, kind, addrStr)
			}
		}
		fmt.Fprintln(a.out, i18n.T(a.lang, "outbound_menu"))
		c, ok := a.prompt(ctx, "outbound> ")
		if !ok || strings.EqualFold(c, "b") || c == "" {
			return
		}
		low := strings.ToLower(strings.TrimSpace(c))
		if low == "r" {
			continue
		}
		var target string
		switch low {
		case "0", "off", "none", "default", "auto", "-":
			target = ""
		default:
			if idx, perr := strconv.Atoi(strings.TrimSpace(c)); perr == nil && idx >= 1 && idx <= len(resp.Interfaces) {
				target = resp.Interfaces[idx-1].Name
			} else {
				clean, verr := client.ValidateOutboundInterface(c)
				if verr != nil {
					a.printOpFailed(verr)
					continue
				}
				target = clean
			}
		}
		if _, perr := a.currentClient().PatchConfig(ctx, map[string]any{
			"expectedVersion":   snap.ConfigVersion,
			"outboundInterface": target,
		}); perr != nil {
			a.printOpFailed(perr)
			continue
		}
		if target == "" {
			fmt.Fprintln(a.out, i18n.T(a.lang, "outbound_cleared"))
		} else {
			fmt.Fprintln(a.out, i18n.T(a.lang, "outbound_saved", sanitizeTerminalText(target)))
		}
	}
}

func (a *App) menuDevToolsCATrust(ctx context.Context) {
	mgr := tuiDevCAManager
	if mgr == nil {
		mgr = devca.DefaultManager()
	}
	for {
		rep, err := mgr.Status(ctx, nil)
		if err != nil {
			a.printOpFailed(err)
			return
		}
		fmt.Fprintf(a.out, "\n%s\n", i18n.T(a.lang, "devca_header", sanitizeTerminalText(rep.Platform), rep.BundleExists))
		if rep.BundlePath != "" {
			fmt.Fprintf(a.out, "  Bundle : %s\n", sanitizeTerminalText(rep.BundlePath))
		}
		for _, it := range rep.Tools {
			vars := strings.Join(it.EnvVars, ", ")
			if vars == "" {
				vars = "git config"
			}
			detail := it.Detail
			if it.Error != "" {
				detail = "ERR: " + it.Error
			}
			fmt.Fprintf(a.out, "  - %-7s managed=%-5v  %-28s  %s\n",
				sanitizeTerminalText(it.Tool), it.Managed, sanitizeTerminalText(vars), sanitizeTerminalText(detail))
		}
		fmt.Fprintln(a.out, i18n.T(a.lang, "devca_menu"))
		c, ok := a.prompt(ctx, "devtools-ca> ")
		if !ok || strings.EqualFold(c, "b") || c == "" {
			return
		}
		switch strings.ToLower(strings.TrimSpace(c)) {
		case "1":
			res, aerr := mgr.Apply(ctx, nil, a.currentClient().DownloadCABundle, devca.ApplyOptions{})
			if aerr != nil {
				a.printOpFailed(aerr)
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "devca_applied", sanitizeTerminalText(res.Message)))
			}
		case "2":
			raw, tok := a.prompt(ctx, i18n.T(a.lang, "devca_tool_prompt"))
			if !tok || strings.TrimSpace(raw) == "" {
				continue
			}
			tools, terr := devca.NormalizeTools(splitCSVTrimmed(raw))
			if terr != nil {
				a.printOpFailed(terr)
				continue
			}
			res, aerr := mgr.Apply(ctx, tools, a.currentClient().DownloadCABundle, devca.ApplyOptions{})
			if aerr != nil {
				a.printOpFailed(aerr)
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "devca_applied", sanitizeTerminalText(res.Message)))
			}
		case "3":
			res, rerr := mgr.Remove(ctx, nil)
			if rerr != nil {
				a.printOpFailed(rerr)
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "devca_removed", sanitizeTerminalText(res.Message)))
			}
		case "4":
			raw, tok := a.prompt(ctx, i18n.T(a.lang, "devca_tool_prompt"))
			if !tok || strings.TrimSpace(raw) == "" {
				continue
			}
			tools, terr := devca.NormalizeTools(splitCSVTrimmed(raw))
			if terr != nil {
				a.printOpFailed(terr)
				continue
			}
			res, rerr := mgr.Remove(ctx, tools)
			if rerr != nil {
				a.printOpFailed(rerr)
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "devca_removed", sanitizeTerminalText(res.Message)))
			}
		case "r":
			continue
		}
	}
}

func (a *App) menuGitCATrust(ctx context.Context) {
	mgr := tuiGitCAManager
	if mgr == nil {
		mgr = gitca.DefaultManager()
	}
	for {
		st := mgr.Status(ctx)
		ver := st.GitVersion
		if ver == "" {
			ver = "-"
		}
		backend := st.SSLBackend
		if backend == "" {
			backend = "(unset)"
		}
		caInfo := st.SSLCAInfo
		if caInfo == "" {
			caInfo = "(unset)"
		}
		fmt.Fprintf(a.out, "\n%s\n", i18n.T(a.lang, "gitca_header", st.GitAvailable, sanitizeTerminalText(ver)))
		fmt.Fprintf(a.out, "  sslBackend : %s | sslCAInfo : %s\n", sanitizeTerminalText(backend), sanitizeTerminalText(caInfo))
		fmt.Fprintf(a.out, "  Managed    : %v (%s) | Bundle : %s (exists=%v)\n",
			st.Managed, sanitizeTerminalText(st.ManagedMode), sanitizeTerminalText(st.BundlePath), st.BundleExists)
		if st.Error != "" {
			fmt.Fprintf(a.out, "  Error      : %s\n", sanitizeTerminalText(st.Error))
		}
		fmt.Fprintln(a.out, i18n.T(a.lang, "gitca_menu"))
		c, ok := a.prompt(ctx, "git-ca> ")
		if !ok || strings.EqualFold(c, "b") || c == "" {
			return
		}
		switch strings.ToLower(strings.TrimSpace(c)) {
		case "1":
			res, err := mgr.Apply(ctx, a.currentClient().DownloadCABundle, gitca.ApplyOptions{})
			if err != nil {
				a.printOpFailed(err)
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "gitca_applied", sanitizeTerminalText(res.Mode), sanitizeTerminalText(res.Message)))
			}
		case "2":
			res, err := mgr.Apply(ctx, a.currentClient().DownloadCABundle, gitca.ApplyOptions{UseBundle: true})
			if err != nil {
				a.printOpFailed(err)
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "gitca_applied", sanitizeTerminalText(res.Mode), sanitizeTerminalText(res.Message)))
			}
		case "3":
			res, err := mgr.Remove(ctx)
			if err != nil {
				a.printOpFailed(err)
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "gitca_removed", sanitizeTerminalText(res.Message)))
			}
		case "r":
			continue
		}
	}
}

func (a *App) menuLocalDNS(ctx context.Context) {
	for {
		snap, err := a.currentClient().Snapshot(ctx)
		if err != nil {
			a.printOpFailed(err)
			return
		}
		ds := snap.DNSServer
		listen := ds.Listen
		if listen == "" {
			if cfgMap, ok := snap.Config["dnsServer"].(map[string]any); ok {
				if l, ok := cfgMap["listen"].(string); ok && strings.TrimSpace(l) != "" {
					listen = strings.TrimSpace(l)
				}
			}
		}
		if listen == "" {
			listen = "127.0.0.1:5353"
		}
		ifacesStr := "(none)"
		if len(ds.SystemDNSInterfaces) > 0 {
			clean := make([]string, 0, len(ds.SystemDNSInterfaces))
			for _, it := range ds.SystemDNSInterfaces {
				clean = append(clean, sanitizeTerminalText(it))
			}
			ifacesStr = strings.Join(clean, ", ")
		}
		privDoms := ds.PrivateDomains
		if len(privDoms) == 0 {
			if cfgMap, ok := snap.Config["dnsServer"].(map[string]any); ok {
				if arr, ok := cfgMap["privateDomains"].([]any); ok {
					for _, item := range arr {
						if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
							privDoms = append(privDoms, strings.TrimSpace(s))
						}
					}
				}
			}
		}
		domsStr := "(none)"
		if len(privDoms) > 0 {
			clean := make([]string, 0, len(privDoms))
			for _, d := range privDoms {
				clean = append(clean, sanitizeTerminalText(d))
			}
			domsStr = strings.Join(clean, ", ")
		}

		fmt.Fprintf(a.out, "\n%s\n", i18n.T(a.lang, "dns_header", ds.Running, ds.Enabled, sanitizeTerminalText(listen)))
		fmt.Fprintln(a.out, i18n.T(a.lang, "dns_stats_line", ds.Queries, ds.RuleHits, ds.HTTPSSuppressed))
		fmt.Fprintln(a.out, i18n.T(a.lang, "dns_sysdns_line", a.onOffLabel(ds.AutoConfigureSystemDNS), a.onOffLabel(ds.SystemDNSActive), ifacesStr))
		if ds.SystemDNSError != "" {
			fmt.Fprintf(a.out, "  System DNS Error : %s\n", sanitizeTerminalText(ds.SystemDNSError))
		}
		fmt.Fprintln(a.out, i18n.T(a.lang, "dns_private_line", a.onOffLabel(ds.AllowPrivateForward), ds.PrivateForwarded, domsStr))
		if ds.LastError != "" {
			fmt.Fprintf(a.out, "  Last Error : %s\n", sanitizeTerminalText(ds.LastError))
		}
		fmt.Fprintln(a.out, i18n.T(a.lang, "dns_menu", a.onOffLabel(!ds.Enabled)))
		fmt.Fprintln(a.out, i18n.T(a.lang, "dns_menu_2", a.onOffLabel(!ds.AutoConfigureSystemDNS)))
		fmt.Fprintln(a.out, i18n.T(a.lang, "dns_menu_3", a.onOffLabel(!ds.AllowPrivateForward)))
		c, ok := a.prompt(ctx, "dns> ")
		if !ok || strings.EqualFold(c, "b") || c == "" {
			return
		}
		switch strings.ToLower(strings.TrimSpace(c)) {
		case "1":
			next := !ds.Enabled
			if _, perr := a.currentClient().PatchConfig(ctx, map[string]any{
				"expectedVersion": snap.ConfigVersion,
				"dnsServer":       map[string]any{"enabled": next},
			}); perr != nil {
				a.printOpFailed(perr)
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "dns_toggled", a.onOffLabel(next)))
			}
		case "2":
			addrRaw, ok := a.prompt(ctx, i18n.T(a.lang, "dns_listen_prompt", sanitizeTerminalText(listen)))
			if !ok {
				return
			}
			addr := strings.TrimSpace(addrRaw)
			if addr == "" {
				continue
			}
			if verr := coremgr.ValidateLoopbackListen(addr); verr != nil {
				a.printOpFailed(verr)
				continue
			}
			if _, perr := a.currentClient().PatchConfig(ctx, map[string]any{
				"expectedVersion": snap.ConfigVersion,
				"dnsServer":       map[string]any{"listen": addr},
			}); perr != nil {
				a.printOpFailed(perr)
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "dns_listen_saved", sanitizeTerminalText(addr)))
			}
		case "3":
			next := !ds.AutoConfigureSystemDNS
			if next && !client.IsLoopbackPort53(listen) {
				fmt.Fprintln(a.out, "  [!] "+i18n.T(a.lang, "dns_sysdns_port53_required"))
				continue
			}
			if _, perr := a.currentClient().PatchConfig(ctx, map[string]any{
				"expectedVersion": snap.ConfigVersion,
				"dnsServer":       map[string]any{"autoConfigureSystemDns": next},
			}); perr != nil {
				a.printOpFailed(perr)
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "dns_sysdns_toggled", a.onOffLabel(next)))
			}
		case "4":
			res, aerr := a.currentClient().ApplySystemDNS(ctx)
			if aerr != nil {
				a.printOpFailed(aerr)
			} else if res.Error != "" {
				a.printOpFailed(fmt.Errorf("%s", res.Error))
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "dns_sysdns_applied", sanitizeTerminalText(strings.Join(res.Interfaces, ", "))))
			}
		case "5":
			res, rerr := a.currentClient().RestoreSystemDNS(ctx)
			if rerr != nil {
				a.printOpFailed(rerr)
			} else if res.Error != "" {
				a.printOpFailed(fmt.Errorf("%s", res.Error))
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "dns_sysdns_restored"))
			}
		case "6":
			next := !ds.AllowPrivateForward
			if _, perr := a.currentClient().PatchConfig(ctx, map[string]any{
				"expectedVersion": snap.ConfigVersion,
				"dnsServer":       map[string]any{"allowPrivateForward": next},
			}); perr != nil {
				a.printOpFailed(perr)
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "dns_private_toggled", a.onOffLabel(next)))
			}
		case "7":
			rawDoms, ok := a.prompt(ctx, i18n.T(a.lang, "dns_private_domains_prompt", domsStr))
			if !ok {
				return
			}
			trimmed := strings.TrimSpace(rawDoms)
			if trimmed == "" {
				continue
			}
			doms, derr := client.ParsePrivateDomains(trimmed)
			if derr != nil {
				a.printOpFailed(derr)
				continue
			}
			if _, perr := a.currentClient().PatchConfig(ctx, map[string]any{
				"expectedVersion": snap.ConfigVersion,
				"dnsServer":       map[string]any{"privateDomains": doms},
			}); perr != nil {
				a.printOpFailed(perr)
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "dns_private_domains_saved", len(doms)))
			}
		case "r":
			continue
		}
	}
}

func (a *App) menuModes(ctx context.Context) {
	snap, err := a.currentClient().Snapshot(ctx)
	if err != nil {
		a.printOpFailed(err)
		return
	}
	m := snap.Modes
	fmt.Fprintf(a.out, "\n%s\n", i18n.T(a.lang, "modes_header", sanitizeTerminalText(m.EffectiveMode)))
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
		a.printOpFailed(err)
	} else {
		fmt.Fprintln(a.out, i18n.T(a.lang, "modes_updated", a.onOffLabel(ho), a.onOffLabel(sg)))
	}
}

func (a *App) menuIPAutoUpdate(ctx context.Context) {
	for {
		snap, err := a.currentClient().Snapshot(ctx)
		if err != nil {
			a.printOpFailed(err)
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
		if len(snap.Cloudflare.Providers) > 0 {
			fmt.Fprintln(a.out, "  CDN Edge Pools :")
			for _, p := range snap.Cloudflare.Providers {
				origin := p.Origin
				if origin == "" {
					origin = "builtin"
				}
				srcPart := ""
				if p.Source != "" {
					srcPart = " src=" + truncate(p.Source, 42)
				}
				customStr := ""
				if len(p.CustomIPs) > 0 {
					customStr = " custom=" + strings.Join(p.CustomIPs, ", ")
				}
				errPart := ""
				if p.LastError != "" {
					errPart = " err=" + truncate(p.LastError, 32)
				}
				fmt.Fprintf(a.out, "    - %-14s (%-10s): pool=%-4d origin=%-7s%s%s%s\n",
					sanitizeTerminalText(p.Name), sanitizeTerminalText(p.ID), p.PoolSize,
					sanitizeTerminalText(origin), sanitizeTerminalText(srcPart),
					sanitizeTerminalText(customStr), sanitizeTerminalText(errPart))
			}
		} else if len(snap.Cloudflare.CustomIPs) > 0 {
			fmt.Fprintf(a.out, "  CF Custom IPs  : %s\n", sanitizeTerminalText(strings.Join(snap.Cloudflare.CustomIPs, ", ")))
		}
		if len(st.CustomFeedURLs) > 0 {
			fmt.Fprintf(a.out, "  Feeds          : %s\n", sanitizeTerminalText(strings.Join(st.CustomFeedURLs, ", ")))
		}
		if st.LastError != "" {
			fmt.Fprintf(a.out, "  Error          : %s\n", sanitizeTerminalText(st.LastError))
		}
		for _, ev := range st.RecentEvents {
			fmt.Fprintf(a.out, "    %s [%-7s] %s\n", ev.Timestamp.Format("15:04:05"), sanitizeTerminalText(ev.Kind), sanitizeTerminalText(ev.Message))
		}
		fmt.Fprintln(a.out, "\n"+i18n.T(a.lang, "ipup_menu_1"))
		fmt.Fprintln(a.out, i18n.T(a.lang, "ipup_menu_2"))
		fmt.Fprintln(a.out, i18n.T(a.lang, "ipup_menu_3"))
		fmt.Fprintln(a.out, i18n.T(a.lang, "ipup_menu_4"))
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
			intStr, ok := a.prompt(ctx, fmt.Sprintf("Interval sec [%d] (60-604800): ", st.IntervalSec))
			if !ok {
				return
			}
			attStr, ok := a.prompt(ctx, fmt.Sprintf("Attempts/interval [%d] (1-120): ", st.AttemptsPerInterval))
			if !ok {
				return
			}
			retStr, ok := a.prompt(ctx, fmt.Sprintf("Retry backoff sec [%d] (0-3600): ", st.RetryBackoffSec))
			if !ok {
				return
			}
			refreshCFStr, ok := a.prompt(ctx, fmt.Sprintf("Refresh CDN/CF pool [%v] (true/false): ", st.RefreshCloudflarePool))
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

			enabledVal := st.Enabled
			intervalVal := st.IntervalSec
			attemptsVal := st.AttemptsPerInterval
			backoffVal := st.RetryBackoffSec
			refreshCFVal := st.RefreshCloudflarePool
			probeVal := st.ProbeOnUpdate
			applyVal := st.ApplyOnUpdate
			next := client.IPAutoUpdatePatch{
				Enabled:               &enabledVal,
				IntervalSec:           &intervalVal,
				AttemptsPerInterval:   &attemptsVal,
				RetryBackoffSec:       &backoffVal,
				RefreshCloudflarePool: &refreshCFVal,
				ProbeOnUpdate:         &probeVal,
				ApplyOnUpdate:         &applyVal,
			}
			if enStr != "" {
				v, valid := parseBoolInput(enStr)
				if !valid {
					fmt.Fprintf(a.out, "Invalid boolean for Enabled: %q\n", sanitizeTerminalText(enStr))
					continue
				}
				enabledVal = v
			}
			if intStr != "" {
				v, err := strconv.Atoi(intStr)
				if err != nil || v < 60 || v > 604800 {
					fmt.Fprintf(a.out, "Invalid interval %q (must be 60-604800)\n", sanitizeTerminalText(intStr))
					continue
				}
				intervalVal = v
			}
			if attStr != "" {
				v, err := strconv.Atoi(attStr)
				if err != nil || v < 1 || v > 120 {
					fmt.Fprintf(a.out, "Invalid attempts/interval %q (must be 1-120)\n", sanitizeTerminalText(attStr))
					continue
				}
				attemptsVal = v
			}
			if retStr != "" {
				v, err := strconv.Atoi(retStr)
				if err != nil || v < 0 || v > 3600 {
					fmt.Fprintf(a.out, "Invalid retry backoff %q (must be 0-3600)\n", sanitizeTerminalText(retStr))
					continue
				}
				backoffVal = v
			}
			if refreshCFStr != "" {
				v, valid := parseBoolInput(refreshCFStr)
				if !valid {
					fmt.Fprintf(a.out, "Invalid boolean for Refresh CDN/CF pool: %q\n", sanitizeTerminalText(refreshCFStr))
					continue
				}
				refreshCFVal = v
			}
			if probeStr != "" {
				v, valid := parseBoolInput(probeStr)
				if !valid {
					fmt.Fprintf(a.out, "Invalid boolean for Probe on update: %q\n", sanitizeTerminalText(probeStr))
					continue
				}
				probeVal = v
			}
			if applyStr != "" {
				v, valid := parseBoolInput(applyStr)
				if !valid {
					fmt.Fprintf(a.out, "Invalid boolean for Apply on update: %q\n", sanitizeTerminalText(applyStr))
					continue
				}
				applyVal = v
			}
			if feedsStr == "-" {
				empty := []string{}
				next.CustomFeedURLs = &empty
			} else if feedsStr != "" {
				urls := []string{}
				for _, p := range strings.Split(feedsStr, ",") {
					if u := strings.TrimSpace(p); u != "" {
						urls = append(urls, u)
					}
				}
				next.CustomFeedURLs = &urls
			}
			if _, err := a.currentClient().PatchConfig(ctx, map[string]any{
				"expectedVersion": snap.ConfigVersion,
				"ipAutoUpdate":    next,
			}); err != nil {
				a.printOpFailed(err)
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "ipup_saved"))
			}
		case "2":
			res, err := a.currentClient().IPAutoUpdateRunNow(ctx)
			if err != nil {
				a.printOpFailed(err)
			} else {
				fmt.Fprintf(a.out, "#%d (pool=%d, err=%q)\n", res.TotalAttempts, res.LastPoolSize, sanitizeTerminalText(res.LastError))
			}
		case "3":
			if _, err := a.currentClient().IPAutoUpdateStart(ctx); err != nil {
				a.printOpFailed(err)
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "ipup_started"))
			}
		case "4":
			if _, err := a.currentClient().IPAutoUpdateStop(ctx); err != nil {
				a.printOpFailed(err)
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "ipup_stopped"))
			}
		case "5":
			cf, err := a.currentClient().CloudflareRefreshProvider(ctx, "")
			if err != nil {
				a.printOpFailed(err)
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "cdn_refresh_all_done", cf.PoolSize, len(cf.Providers)))
			}
		case "6":
			rawIPs, ok := a.prompt(ctx, i18n.T(a.lang, "cf_custom_ips_prompt"))
			if !ok {
				return
			}
			if rawIPs == "" {
				continue
			}
			ips := []string{}
			if rawIPs != "-" {
				ips = splitCSVTrimmed(rawIPs)
			}
			patch := buildTUICDNCustomIPsPatch(snap, "cloudflare", ips)
			if _, err := a.currentClient().PatchConfig(ctx, patch); err != nil {
				a.printOpFailed(err)
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "cf_custom_ips_saved", len(ips)))
			}
		case "7":
			provRaw, ok := a.prompt(ctx, i18n.T(a.lang, "cdn_provider_prompt"))
			if !ok {
				return
			}
			provider := strings.ToLower(strings.TrimSpace(provRaw))
			if provider == "" {
				provider = "cloudflare"
			}
			switch provider {
			case "cloudflare", "fastly", "cloudfront", "akamai", "gcore", "bunny", "google-gfe", "azure-frontdoor":
			default:
				if !isValidTUICustomProviderID(provider) {
					fmt.Fprintf(a.out, "Unsupported CDN provider: %q (use cloudflare|fastly|cloudfront|akamai|gcore|bunny|google-gfe|azure-frontdoor or lowercase custom ID)\n", sanitizeTerminalText(provRaw))
					continue
				}
			}
			rawIPs, ok := a.prompt(ctx, i18n.T(a.lang, "cdn_custom_ips_prompt", provider))
			if !ok {
				return
			}
			if rawIPs == "" {
				continue
			}
			ips := []string{}
			if rawIPs != "-" {
				ips = splitCSVTrimmed(rawIPs)
			}
			patch := buildTUICDNCustomIPsPatch(snap, provider, ips)
			if _, err := a.currentClient().PatchConfig(ctx, patch); err != nil {
				a.printOpFailed(err)
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "cdn_custom_ips_saved", provider, len(ips)))
			}
		case "8":
			provRaw, ok := a.prompt(ctx, i18n.T(a.lang, "cdn_refresh_provider_prompt"))
			if !ok {
				return
			}
			provider := strings.ToLower(strings.TrimSpace(provRaw))
			if provider != "" {
				switch provider {
				case "cloudflare", "fastly", "cloudfront", "akamai", "gcore", "bunny", "google-gfe", "azure-frontdoor":
				default:
					fmt.Fprintf(a.out, "Unsupported CDN provider: %q (use cloudflare|fastly|cloudfront|akamai|gcore|bunny|google-gfe|azure-frontdoor)\n", sanitizeTerminalText(provRaw))
					continue
				}
			}
			cf, rerr := a.currentClient().CloudflareRefreshProvider(ctx, provider)
			if rerr != nil {
				a.printOpFailed(rerr)
			} else if provider == "" {
				fmt.Fprintln(a.out, i18n.T(a.lang, "cdn_refresh_all_done", cf.PoolSize, len(cf.Providers)))
			} else {
				poolSize := cf.PoolSize
				origin := cf.Origin
				for _, p := range cf.Providers {
					if strings.EqualFold(p.ID, provider) {
						poolSize = p.PoolSize
						if p.Origin != "" {
							origin = p.Origin
						}
						break
					}
				}
				fmt.Fprintln(a.out, i18n.T(a.lang, "cdn_refresh_one_done", sanitizeTerminalText(provider), poolSize, sanitizeTerminalText(origin)))
			}
		}
	}
}

func buildTUICDNCustomIPsPatch(snap client.Snapshot, provider string, ips []string) map[string]any {
	cdnMap := map[string][]string{}
	if len(snap.Cloudflare.Providers) > 0 {
		for _, p := range snap.Cloudflare.Providers {
			id := strings.ToLower(strings.TrimSpace(p.ID))
			if id != "" && len(p.CustomIPs) > 0 {
				cdnMap[id] = append([]string(nil), p.CustomIPs...)
			}
		}
	} else if len(snap.Cloudflare.CustomIPs) > 0 {
		cdnMap["cloudflare"] = append([]string(nil), snap.Cloudflare.CustomIPs...)
	}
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

func isValidTUICustomProviderID(id string) bool {
	if len(id) < 2 || len(id) > 32 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		isAlphaNum := (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
		if i == 0 && !isAlphaNum {
			return false
		}
		if !isAlphaNum && c != '-' {
			return false
		}
	}
	return true
}

func (a *App) menuWebUI(ctx context.Context) {
	on, u := a.web.Running()
	cfg := a.web.Config()
	wsvc := tuiWebUIStatusServiceFn(ctx)
	fmt.Fprintf(a.out, "\n%s\n", i18n.T(a.lang, "webui_header", on))
	basePathDisp := "(root)"
	if cfg.BasePath != "" {
		basePathDisp = cfg.BasePath
	}
	fmt.Fprintf(a.out, "  Listen : %s (basePath=%s, allowLAN=%v, auth=%v, tokenSet=%v, tls=%v)\n",
		sanitizeTerminalText(cfg.Listen), sanitizeTerminalText(basePathDisp), cfg.AllowLAN, cfg.RequireAuth, cfg.Token != "", cfg.TLSCertFile != "" && cfg.TLSKeyFile != "")
	fmt.Fprintln(a.out, i18n.T(a.lang, "webui_svc_line", wsvc.Installed, wsvc.Running, sanitizeTerminalText(wsvc.Detail)))
	if on {
		fmt.Fprintf(a.out, "  URL    : %s\n", sanitizeTerminalText(redactLaunchURL(u)))
		fmt.Fprintln(a.out, i18n.T(a.lang, "webui_stop_menu"))
		hasToken := strings.Contains(u, "#token=") || a.web.SessionToken() != ""
		if hasToken {
			fmt.Fprintln(a.out, i18n.T(a.lang, "webui_reveal_menu"))
		}
		fmt.Fprintln(a.out, i18n.T(a.lang, "webui_svc_opt"))
		c, ok := a.prompt(ctx, "webui> ")
		if !ok {
			return
		}
		switch strings.ToLower(strings.TrimSpace(c)) {
		case "1":
			_ = a.web.Stop()
			fmt.Fprintln(a.out, i18n.T(a.lang, "webui_stopped"))
		case "2":
			a.configureWebUI(ctx, cfg, true)
		case "3":
			if hasToken {
				fmt.Fprintf(a.out, "  %s\n", i18n.T(a.lang, "webui_revealed_url", sanitizeTerminalText(u)))
				if !strings.Contains(u, "#token=") {
					if tok := a.web.SessionToken(); tok != "" {
						fmt.Fprintf(a.out, "  %s\n", i18n.T(a.lang, "webui_revealed_token", sanitizeTerminalText(tok)))
					}
				}
			}
		case "s":
			a.menuWebUIService(ctx)
		}
		return
	}
	fmt.Fprintln(a.out, i18n.T(a.lang, "webui_start_menu"))
	fmt.Fprintln(a.out, i18n.T(a.lang, "webui_svc_opt"))
	c, ok := a.prompt(ctx, "webui> ")
	if !ok {
		return
	}
	switch strings.ToLower(strings.TrimSpace(c)) {
	case "1":
		launchURL, err := a.web.Start()
		if err != nil {
			a.printOpFailed(err)
			return
		}
		fmt.Fprintln(a.out, i18n.T(a.lang, "webui_started", sanitizeTerminalText(launchURL)))
	case "2":
		a.configureWebUI(ctx, cfg, false)
	case "s":
		a.menuWebUIService(ctx)
	}
}

func (a *App) menuWebUIService(ctx context.Context) {
	for {
		svc := tuiWebUIStatusServiceFn(ctx)
		fmt.Fprintf(a.out, "\n%s\n", i18n.T(a.lang, "webui_svc_header", sanitizeTerminalText(svc.Platform), sanitizeTerminalText(svc.Manager)))
		fmt.Fprintln(a.out, i18n.T(a.lang, "webui_svc_line", svc.Installed, svc.Running, sanitizeTerminalText(svc.Detail)))
		if svc.UnitPath != "" {
			fmt.Fprintf(a.out, "  Unit Path : %s\n", sanitizeTerminalText(svc.UnitPath))
		}
		fmt.Fprintln(a.out, i18n.T(a.lang, "webui_svc_menu"))
		c, ok := a.prompt(ctx, "webui-service> ")
		if !ok || strings.EqualFold(c, "b") || c == "" {
			return
		}
		switch strings.ToLower(strings.TrimSpace(c)) {
		case "1":
			opts := coremgr.WebUIServiceOptions{}
			if a.dataDirExplicit {
				opts.DataDir = a.dataDir
			}
			st, err := tuiWebUIInstallServiceFn(ctx, opts)
			if err != nil {
				a.printOpFailed(err)
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "webui_svc_installed", sanitizeTerminalText(st.UnitPath), st.Running))
			}
		case "2":
			if _, err := tuiWebUIUninstallServiceFn(ctx); err != nil {
				a.printOpFailed(err)
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "webui_svc_removed"))
			}
		case "3":
			if _, err := tuiWebUIRestartServiceFn(ctx); err != nil {
				a.printOpFailed(err)
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "webui_svc_restarted"))
			}
		case "r":
			continue
		}
	}
}

func (a *App) configureWebUI(ctx context.Context, cur webui.Config, running bool) {
	listenStr, ok := a.prompt(ctx, fmt.Sprintf("Listen address [%s]: ", sanitizeTerminalText(cur.Listen)))
	if !ok {
		return
	}
	basePathDisp := cur.BasePath
	if basePathDisp == "" {
		basePathDisp = "(root)"
	}
	basePathStr, ok := a.prompt(ctx, fmt.Sprintf("Base Path [%s] (e.g. /nh, blank=keep, '-' or 'off'=clear): ", sanitizeTerminalText(basePathDisp)))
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
	tokStr, ok := a.promptSecret(ctx, "Custom static token >=16 chars (blank=keep, '-'=clear/ephemeral): ")
	if !ok {
		return
	}
	certStr, ok := a.prompt(ctx, fmt.Sprintf("TLS certificate PEM path [%s] (blank=keep, '-'=clear): ", sanitizeTerminalText(cur.TLSCertFile)))
	if !ok {
		return
	}
	keyStr, ok := a.prompt(ctx, fmt.Sprintf("TLS private key PEM path [%s] (blank=keep, '-'=clear): ", sanitizeTerminalText(cur.TLSKeyFile)))
	if !ok {
		return
	}

	next := cur
	if listenStr != "" {
		next.Listen = listenStr
	}
	if basePathStr != "" {
		switch strings.ToLower(strings.TrimSpace(basePathStr)) {
		case "-", "off", "none", "root":
			next.BasePath = ""
		default:
			bp, berr := webui.ValidateBasePath(basePathStr)
			if berr != nil {
				a.printOpFailed(berr)
				return
			}
			next.BasePath = bp
		}
	}
	if lanStr != "" {
		v, valid := parseBoolInput(lanStr)
		if !valid {
			fmt.Fprintf(a.out, "Invalid boolean for Allow LAN: %q\n", sanitizeTerminalText(lanStr))
			return
		}
		next.AllowLAN = v
	}
	if authStr != "" {
		v, valid := parseBoolInput(authStr)
		if !valid {
			fmt.Fprintf(a.out, "Invalid boolean for Require token auth: %q\n", sanitizeTerminalText(authStr))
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
		a.printOpFailed(err)
		return
	}
	fmt.Fprintln(a.out, i18n.T(a.lang, "webui_cfg_saved"))
	if running {
		fmt.Fprintln(a.out, i18n.T(a.lang, "webui_restart_hint"))
	}
}
