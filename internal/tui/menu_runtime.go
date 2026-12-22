package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/Codfish789/NetworkHelper-TUI/internal/client"
	"github.com/Codfish789/NetworkHelper-TUI/internal/coremgr"
	"github.com/Codfish789/NetworkHelper-TUI/internal/i18n"
	"github.com/Codfish789/NetworkHelper-TUI/internal/webui"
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
	if snap.Proxy.RestartRequired {
		fmt.Fprintln(a.out, "  [!] "+i18n.T(a.lang, "proxy_restart_notice"))
	}
	if stopLocked {
		fmt.Fprintln(a.out, "  [!] "+i18n.T(a.lang, "proxy_stop_locked_notice"))
	}
	fmt.Fprintln(a.out, i18n.T(a.lang, "ca_header", snap.CA.Exists, snap.CA.SystemTrusted, sanitizeTerminalText(snap.CA.CertPath)))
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
	c, ok := a.prompt(ctx, "proxy> ")
	if !ok {
		return
	}
	switch strings.ToLower(c) {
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
		case "auto", "real", "random", "empty", "fragment", "passthrough":
		default:
			fmt.Fprintf(a.out, "Invalid proxy SNI mode: %q (use auto|real|random|empty|fragment|passthrough)\n", sanitizeTerminalText(modeRaw))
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
			case "cloudflare", "fastly", "cloudfront", "akamai", "gcore", "bunny":
			default:
				fmt.Fprintf(a.out, "Unsupported CDN provider: %q (use cloudflare|fastly|cloudfront|akamai|gcore|bunny)\n", sanitizeTerminalText(provRaw))
				continue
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
				case "cloudflare", "fastly", "cloudfront", "akamai", "gcore", "bunny":
				default:
					fmt.Fprintf(a.out, "Unsupported CDN provider: %q (use cloudflare|fastly|cloudfront|akamai|gcore|bunny)\n", sanitizeTerminalText(provRaw))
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

func (a *App) menuWebUI(ctx context.Context) {
	on, u := a.web.Running()
	cfg := a.web.Config()
	fmt.Fprintf(a.out, "\n%s\n", i18n.T(a.lang, "webui_header", on))
	fmt.Fprintf(a.out, "  Listen : %s (allowLAN=%v, auth=%v, tokenSet=%v, tls=%v)\n",
		sanitizeTerminalText(cfg.Listen), cfg.AllowLAN, cfg.RequireAuth, cfg.Token != "", cfg.TLSCertFile != "" && cfg.TLSKeyFile != "")
	if on {
		fmt.Fprintf(a.out, "  URL    : %s\n", sanitizeTerminalText(redactLaunchURL(u)))
		fmt.Fprintln(a.out, i18n.T(a.lang, "webui_stop_menu"))
		hasToken := strings.Contains(u, "#token=") || a.web.SessionToken() != ""
		if hasToken {
			fmt.Fprintln(a.out, i18n.T(a.lang, "webui_reveal_menu"))
		}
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
		case "3":
			if hasToken {
				fmt.Fprintf(a.out, "  %s\n", i18n.T(a.lang, "webui_revealed_url", sanitizeTerminalText(u)))
				if !strings.Contains(u, "#token=") {
					if tok := a.web.SessionToken(); tok != "" {
						fmt.Fprintf(a.out, "  %s\n", i18n.T(a.lang, "webui_revealed_token", sanitizeTerminalText(tok)))
					}
				}
			}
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
			a.printOpFailed(err)
			return
		}
		fmt.Fprintln(a.out, i18n.T(a.lang, "webui_started", sanitizeTerminalText(launchURL)))
	case "2":
		a.configureWebUI(ctx, cfg, false)
	}
}

func (a *App) configureWebUI(ctx context.Context, cur webui.Config, running bool) {
	listenStr, ok := a.prompt(ctx, fmt.Sprintf("Listen address [%s]: ", sanitizeTerminalText(cur.Listen)))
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
