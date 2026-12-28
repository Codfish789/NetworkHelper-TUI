package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Codfish789/NetworkHelper-TUI/internal/buildinfo"
	"github.com/Codfish789/NetworkHelper-TUI/internal/client"
	"github.com/Codfish789/NetworkHelper-TUI/internal/coremgr"
	"github.com/Codfish789/NetworkHelper-TUI/internal/i18n"
	"github.com/Codfish789/NetworkHelper-TUI/internal/termutil"
	"github.com/Codfish789/NetworkHelper-TUI/internal/updater"
)

var (
	tuiCheckUpdateFn       = updater.CheckLatest
	tuiApplyUpdateFn       = updater.ApplyChecked
	tuiCheckCoreUpdateFn   = updater.CheckLatestCore
	tuiApplyCoreUpdateFn   = updater.ApplyCoreChecked
	tuiCoreStatusServiceFn = coremgr.StatusService
	tuiCoreStopServiceFn   = coremgr.StopService
	tuiCoreStartServiceFn  = coremgr.StartService
	tuiCoreStartDetachedFn = coremgr.StartDetached
	tuiCoreFindBinaryFn    = coremgr.FindCoreBinary
	tuiCoreFindSvcBinaryFn = coremgr.FindCoreBinaryForService
	tuiRunCoreVersionCmdFn = func(ctx context.Context, bin string) ([]byte, error) {
		return exec.CommandContext(ctx, bin, "version").CombinedOutput()
	}
)

func (a *App) detectCoreVersion(ctx context.Context) (version string, running bool, err error) {
	if snap, serr := a.currentClient().Snapshot(ctx); serr == nil && strings.TrimSpace(snap.Info.Version) != "" {
		return strings.TrimSpace(snap.Info.Version), true, nil
	}
	bin, ferr := tuiCoreFindBinaryFn(a.coreBin)
	if ferr != nil {
		return "", false, fmt.Errorf("cannot determine current Core version (Core unreachable and %w)", ferr)
	}
	vctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, oerr := tuiRunCoreVersionCmdFn(vctx, bin)
	if oerr != nil {
		return "", false, fmt.Errorf("cannot determine current Core version from %s: %w", bin, oerr)
	}
	for _, tok := range strings.Fields(string(out)) {
		clean := strings.Trim(tok, ",;()[]{}")
		if sv, perr := updater.ParseSemVer(clean); perr == nil {
			return sv.String(), false, nil
		}
	}
	return "", false, fmt.Errorf("could not parse SemVer from %s version output", bin)
}

func formatTUIApplyOutcomeDetails(out client.ApplyOutcome) string {
	raw := out.OutcomeDetails()
	if len(raw) == 0 {
		return ""
	}
	parts := make([]string, 0, len(raw))
	for _, d := range raw {
		if s := sanitizeTerminalText(d); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, "; ")
}

func (a *App) printApplyOutcome(out client.ApplyOutcome, okLine string) {
	details := formatTUIApplyOutcomeDetails(out)
	if !out.HostsCommitted {
		if details != "" {
			a.printOpFailed(fmt.Errorf("hosts not committed: %s", details))
		} else {
			a.printOpFailed(fmt.Errorf("hosts not committed"))
		}
		return
	}
	fmt.Fprintln(a.out, okLine)
	if !out.Success || out.PartialSuccess {
		if details != "" {
			fmt.Fprintf(a.out, "WARNING: hosts committed with errors: %s\n", details)
		} else {
			fmt.Fprintln(a.out, "WARNING: hosts committed, but operation reported partial failure.")
		}
	} else if details != "" {
		fmt.Fprintf(a.out, "WARNING: %s\n", details)
	}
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
		a.printOpFailed(err)
		return
	}
	fmt.Fprintln(a.out, i18n.T(a.lang, "probe_started", sanitizeTerminalText(job.Kind), sanitizeTerminalText(job.JobID)))
	final, err := a.currentClient().WaitJob(ctx, job.JobID, func(s client.JobSnapshot) {
		fmt.Fprintf(a.out, "  [%s] %d/%d %s\n", sanitizeTerminalText(s.Phase), s.Done, s.Total, sanitizeTerminalText(s.Message))
	})
	if err != nil {
		a.printOpFailed(err)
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
	if !withPreview {
		fmt.Fprintln(a.out, i18n.T(a.lang, "probe_completed"))
		return
	}

	raw, _ := json.Marshal(final.Report)
	var plan client.ApplyPlan
	if json.Unmarshal(raw, &plan) != nil || plan.PlanID == "" {
		return
	}
	fmt.Fprintf(a.out, "\n%s\n", i18n.T(a.lang, "preview_header", sanitizeTerminalText(plan.PlanID), plan.ExpiresAt.Format(time.RFC3339)))
	fmt.Fprintln(a.out, i18n.T(a.lang, "preview_summary", plan.Summary.Added, plan.Summary.Replaced, plan.Summary.Removed, plan.Summary.Unchanged))
	if plan.SkippedNoCandidate > 0 || len(plan.SkippedRules) > 0 {
		cnt := plan.SkippedNoCandidate
		if cnt <= 0 {
			cnt = len(plan.SkippedRules)
		}
		sanitized := make([]string, 0, len(plan.SkippedRules))
		for _, r := range plan.SkippedRules {
			if s := sanitizeTerminalText(strings.TrimSpace(r)); s != "" {
				sanitized = append(sanitized, s)
			}
		}
		if len(sanitized) > 0 {
			fmt.Fprintf(a.out, "  [!] %s: %s\n", i18n.T(a.lang, "preview_skipped", cnt), strings.Join(sanitized, ", "))
		} else {
			fmt.Fprintf(a.out, "  [!] %s\n", i18n.T(a.lang, "preview_skipped", cnt))
		}
	}
	for _, w := range plan.Warnings {
		if s := sanitizeTerminalText(strings.TrimSpace(w)); s != "" {
			fmt.Fprintf(a.out, "  [!] %s\n", s)
		}
	}
	for _, ch := range plan.Changes {
		if ch.Action == "unchanged" {
			continue
		}
		fmt.Fprintf(a.out, "  [%-7s] %-36s %s -> %s\n",
			sanitizeTerminalText(ch.Action),
			truncate(sanitizeTerminalText(ch.Domain), 36),
			sanitizeTerminalText(ch.OldIP),
			sanitizeTerminalText(ch.NewIP))
	}
	confirm, ok := a.prompt(ctx, i18n.T(a.lang, "confirm_commit"))
	if !ok {
		return
	}
	if strings.EqualFold(confirm, "y") {
		out, err := a.currentClient().CommitPreview(ctx, plan.PlanID)
		if err != nil {
			a.printOpFailed(err)
		} else {
			a.printApplyOutcome(out, i18n.T(a.lang, "preview_committed", out.EntryCount, out.DynamicEntryCount, sanitizeTerminalText(out.Flush.Status), out.Flush.Successes, out.Flush.Attempts))
		}
	} else {
		fmt.Fprintln(a.out, i18n.T(a.lang, "canceled"))
	}
}

func (a *App) showLastResults(ctx context.Context) {
	snap, err := a.currentClient().Snapshot(ctx)
	if err != nil {
		a.printOpFailed(err)
		return
	}
	fmt.Fprintf(a.out, "\n%s\n", i18n.T(a.lang, "results_header", len(snap.LastResults)))
	for _, r := range snap.LastResults {
		fmt.Fprintf(a.out, "  %-24s %-11s %-18s %6.1fms  %s\n",
			truncate(sanitizeTerminalText(r.RuleName), 24),
			sanitizeTerminalText(r.Status),
			truncate(sanitizeTerminalText(r.SelectedIP), 18),
			r.BestLatencyMs,
			truncate(sanitizeTerminalText(r.Reason), 40))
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
		a.printOpFailed(err)
		return
	}
	final, err := a.currentClient().WaitJob(ctx, job.JobID, nil)
	if err != nil {
		a.printOpFailed(err)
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
		a.printOpFailed(err)
		return
	}
	final, err := a.currentClient().WaitJob(ctx, job.JobID, nil)
	if err != nil {
		a.printOpFailed(err)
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
			a.printOpFailed(err)
		} else {
			a.printApplyOutcome(out, i18n.T(a.lang, "restore_done", sanitizeTerminalText(out.Flush.Status)))
		}
	case "3":
		backups, err := a.currentClient().HostsBackups(ctx)
		if err != nil {
			a.printOpFailed(err)
			return
		}
		if len(backups) == 0 {
			fmt.Fprintln(a.out, i18n.T(a.lang, "backups_empty"))
			return
		}
		for i, b := range backups {
			fmt.Fprintf(a.out, "  %2d) %-28s %6d B  %s\n", i+1, sanitizeTerminalText(b.ID), b.SizeBytes, b.CreatedAt.Format(time.RFC3339))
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
			a.printOpFailed(err)
		} else {
			a.printApplyOutcome(out, i18n.T(a.lang, "restore_done", sanitizeTerminalText(out.Flush.Status)))
		}
	case "4":
		a.menuHostsManual(ctx)
	}
}

func appendTUIHostsLine(existing, ip, domain string) string {
	lineSep := "\n"
	if strings.Contains(existing, "\r\n") {
		lineSep = "\r\n"
	}
	var b strings.Builder
	b.WriteString(existing)
	if existing != "" && !strings.HasSuffix(existing, "\n") {
		b.WriteString(lineSep)
	}
	b.WriteString(ip)
	b.WriteByte(' ')
	b.WriteString(domain)
	b.WriteString(lineSep)
	return b.String()
}

func (a *App) menuHostsManual(ctx context.Context) {
	for {
		doc, err := a.currentClient().HostsRaw(ctx)
		if err != nil {
			a.printOpFailed(err)
			return
		}
		digestShort := doc.Digest
		if len(digestShort) > 12 {
			digestShort = digestShort[:12]
		}
		fmt.Fprintf(a.out, "\n%s\n", i18n.T(a.lang, "hosts_raw_header", sanitizeTerminalText(doc.Path), doc.Writable, doc.SizeBytes))
		if digestShort != "" {
			fmt.Fprintf(a.out, "  Digest : %s\n", sanitizeTerminalText(digestShort))
		}
		fmt.Fprintln(a.out, i18n.T(a.lang, "hosts_raw_menu"))
		c, ok := a.prompt(ctx, "hosts> ")
		if !ok || strings.EqualFold(c, "b") || c == "" {
			return
		}
		switch c {
		case "1":
			fmt.Fprintln(a.out, strings.Repeat("─", 60))
			if doc.Content == "" {
				fmt.Fprintln(a.out, "  (empty)")
			} else {
				lines := strings.Split(strings.ReplaceAll(doc.Content, "\r\n", "\n"), "\n")
				for i, line := range lines {
					if i == len(lines)-1 && line == "" {
						continue
					}
					fmt.Fprintf(a.out, "%4d | %s\n", i+1, sanitizeTerminalText(line))
				}
			}
			fmt.Fprintln(a.out, strings.Repeat("─", 60))
		case "2":
			ipRaw, ok := a.prompt(ctx, i18n.T(a.lang, "hosts_add_ip_prompt"))
			if !ok {
				return
			}
			ipStr := strings.TrimSpace(ipRaw)
			if ipStr == "" {
				continue
			}
			addr, perr := netip.ParseAddr(ipStr)
			if perr != nil {
				fmt.Fprintf(a.out, "Invalid IP address: %q\n", sanitizeTerminalText(ipStr))
				continue
			}
			domRaw, ok := a.prompt(ctx, i18n.T(a.lang, "hosts_add_domain_prompt"))
			if !ok {
				return
			}
			domain := strings.TrimSpace(domRaw)
			if !client.IsValidHostsHostname(domain) {
				fmt.Fprintf(a.out, "Invalid domain: %q\n", sanitizeTerminalText(domRaw))
				continue
			}
			nextContent := appendTUIHostsLine(doc.Content, addr.String(), domain)
			backupVal := true
			flushVal := true
			out, werr := a.currentClient().WriteHostsRaw(ctx, client.HostsRawWriteRequest{
				Content:        nextContent,
				ExpectedDigest: doc.Digest,
				CreateBackup:   &backupVal,
				FlushDNS:       &flushVal,
			})
			if werr != nil {
				a.printOpFailed(werr)
			} else {
				a.printApplyOutcome(out, i18n.T(a.lang, "hosts_raw_saved", sanitizeTerminalText(addr.String()), sanitizeTerminalText(domain), sanitizeTerminalText(out.Flush.Status)))
			}
		}
	}
}

func (a *App) showDoctor(ctx context.Context) {
	rep, err := a.currentClient().Doctor(ctx)
	if err != nil {
		a.printOpFailed(err)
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
	var levelFilter, componentFilter, searchFilter string
	const pageLimit = 40

	for {
		snap, snapErr := a.currentClient().Snapshot(ctx)
		list, err := a.currentClient().LogsWithQuery(ctx, client.LogsQuery{
			Level:     levelFilter,
			Component: componentFilter,
			Query:     searchFilter,
			Limit:     pageLimit,
		})
		if err != nil {
			a.printOpFailed(err)
			return
		}

		fmt.Fprintf(a.out, "\n%s\n", i18n.T(a.lang, "logs_header", len(list)))
		if snapErr == nil {
			st := snap.Logging
			lvl := st.Level
			if lvl == "" {
				lvl = "info"
			}
			fileDetail := a.onOffLabel(st.FileEnabled)
			if st.FileEnabled {
				fp := sanitizeTerminalText(st.FilePath)
				if fp != "" {
					fileDetail = fmt.Sprintf("%s (%s, %s)", fileDetail, fp, termutil.FormatBytes(st.FileSize))
				} else {
					fileDetail = fmt.Sprintf("%s (%s)", fileDetail, termutil.FormatBytes(st.FileSize))
				}
			}
			fmt.Fprintln(a.out, i18n.T(a.lang, "logs_status_line",
				sanitizeTerminalText(lvl), fileDetail, st.RingCount, st.RingCap, st.TotalLogged))
			if len(st.Components) > 0 {
				comps := make([]string, 0, len(st.Components))
				for _, comp := range st.Components {
					if sc := sanitizeTerminalText(comp); sc != "" {
						comps = append(comps, sc)
					}
				}
				if len(comps) > 0 {
					fmt.Fprintf(a.out, "  Components : %s\n", strings.Join(comps, ", "))
				}
			}
			if st.LastError != "" {
				fmt.Fprintf(a.out, "  Log Error  : %s\n", sanitizeTerminalText(st.LastError))
			}
		}
		if levelFilter != "" || componentFilter != "" || searchFilter != "" {
			var active []string
			if levelFilter != "" {
				active = append(active, "level="+sanitizeTerminalText(levelFilter))
			}
			if componentFilter != "" {
				active = append(active, "component="+sanitizeTerminalText(componentFilter))
			}
			if searchFilter != "" {
				active = append(active, "search="+sanitizeTerminalText(searchFilter))
			}
			fmt.Fprintf(a.out, "  Filters    : %s\n", strings.Join(active, "  "))
		}

		if len(list) == 0 {
			fmt.Fprintln(a.out, "  "+i18n.T(a.lang, "logs_empty"))
		} else {
			for _, l := range list {
				ts := "-"
				if !l.Timestamp.IsZero() {
					ts = l.Timestamp.Format("15:04:05")
				}
				fieldsStr := ""
				if len(l.Fields) > 0 {
					if f := termutil.FormatFields(l.Fields); f != "" {
						fieldsStr = "  " + f
					}
				}
				fmt.Fprintf(a.out, "  %s [%-5s] %s: %s%s\n",
					ts,
					strings.ToUpper(sanitizeTerminalText(l.Level)),
					sanitizeTerminalText(l.Component),
					sanitizeTerminalText(l.Message),
					fieldsStr)
			}
		}

		nextFileLabel := a.onOffLabel(!snap.Logging.FileEnabled)
		fmt.Fprintln(a.out, "\n"+i18n.T(a.lang, "logs_menu_1"))
		fmt.Fprintln(a.out, i18n.T(a.lang, "logs_menu_2", nextFileLabel))

		c, ok := a.prompt(ctx, "logs> ")
		if !ok || strings.EqualFold(c, "b") || c == "" {
			return
		}
		switch strings.ToLower(strings.TrimSpace(c)) {
		case "1":
			lvlIn, ok := a.prompt(ctx, i18n.T(a.lang, "logs_filter_level_prompt", levelFilter))
			if !ok {
				return
			}
			if lvlIn == "-" {
				levelFilter = ""
			} else if lvlIn != "" {
				lvlNorm := strings.ToLower(strings.TrimSpace(lvlIn))
				switch lvlNorm {
				case "debug", "info", "warn", "error":
					levelFilter = lvlNorm
				default:
					fmt.Fprintf(a.out, "Invalid log level: %q (use debug|info|warn|error)\n", sanitizeTerminalText(lvlIn))
					continue
				}
			}
			compIn, ok := a.prompt(ctx, i18n.T(a.lang, "logs_filter_comp_prompt", componentFilter))
			if !ok {
				return
			}
			if compIn == "-" {
				componentFilter = ""
			} else if compIn != "" {
				componentFilter = strings.TrimSpace(compIn)
			}
			searchIn, ok := a.prompt(ctx, i18n.T(a.lang, "logs_filter_search_prompt", searchFilter))
			if !ok {
				return
			}
			if searchIn == "-" {
				searchFilter = ""
			} else if searchIn != "" {
				searchFilter = strings.TrimSpace(searchIn)
			}

		case "2":
			lvlRaw, ok := a.prompt(ctx, i18n.T(a.lang, "logs_level_prompt"))
			if !ok {
				return
			}
			lvl := strings.ToLower(strings.TrimSpace(lvlRaw))
			if lvl == "" {
				continue
			}
			switch lvl {
			case "debug", "info", "warn", "error":
			default:
				fmt.Fprintf(a.out, "Invalid log level: %q (use debug|info|warn|error)\n", sanitizeTerminalText(lvlRaw))
				continue
			}
			patch := map[string]any{"logLevel": lvl}
			if snapErr == nil && snap.ConfigVersion > 0 {
				patch["expectedVersion"] = snap.ConfigVersion
			}
			if _, perr := a.currentClient().PatchConfig(ctx, patch); perr != nil {
				a.printOpFailed(perr)
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "logs_level_saved", lvl))
			}

		case "3":
			if snapErr != nil {
				var serr error
				snap, serr = a.currentClient().Snapshot(ctx)
				if serr != nil {
					a.printOpFailed(serr)
					continue
				}
				snapErr = nil
			}
			nextFile := !snap.Logging.FileEnabled
			patch := map[string]any{"logFileEnabled": nextFile}
			if snap.ConfigVersion > 0 {
				patch["expectedVersion"] = snap.ConfigVersion
			}
			if _, perr := a.currentClient().PatchConfig(ctx, patch); perr != nil {
				a.printOpFailed(perr)
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "logs_file_saved", a.onOffLabel(nextFile)))
			}

		case "4":
			if cerr := a.currentClient().ClearLogs(ctx); cerr != nil {
				a.printOpFailed(cerr)
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "logs_cleared"))
			}

		case "r":
			continue
		}
	}
}

func (a *App) showAuditLogs(ctx context.Context) {
	entries, err := a.currentClient().AuditLogs(ctx, 30)
	if err != nil {
		a.printOpFailed(err)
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

func (a *App) menuProxyStats(ctx context.Context) {
	for {
		stats, err := a.currentClient().ProxyStats(ctx, 30)
		if err != nil {
			a.printOpFailed(err)
			return
		}
		var totalSNIHits int64
		for _, v := range stats.SNIHits {
			totalSNIHits += v
		}
		fmt.Fprintf(a.out, "\n%s\n", i18n.T(a.lang, "traffic_header",
			len(stats.Items),
			termutil.FormatBytes(stats.TotalBytesIn),
			termutil.FormatBytes(stats.TotalBytesOut),
			totalSNIHits))
		if len(stats.Items) == 0 {
			fmt.Fprintln(a.out, "  "+i18n.T(a.lang, "traffic_empty"))
		} else {
			fmt.Fprintf(a.out, "  %-30s %6s %5s %5s %10s %7s %-11s %s\n",
				"HOST", "REQS", "ERRS", "CA", "BYTES", "LAT", "SNI", "UPSTREAM")
			for _, d := range stats.Items {
				lat := "-"
				if d.AvgLatencyMs > 0 {
					lat = fmt.Sprintf("%.1fms", d.AvgLatencyMs)
				}
				fmt.Fprintf(a.out, "  %-30s %6d %5d %5d %10s %7s %-11s %s\n",
					truncate(sanitizeTerminalText(d.Host), 30),
					d.Requests,
					d.Errors,
					d.CATrustErrors,
					termutil.FormatBytes(d.BytesIn+d.BytesOut),
					lat,
					truncate(sanitizeTerminalText(d.LastSNIMode), 11),
					truncate(sanitizeTerminalText(d.LastUpstreamIP), 22))
			}
		}
		fmt.Fprintln(a.out, i18n.T(a.lang, "traffic_menu"))
		c, ok := a.prompt(ctx, "traffic> ")
		if !ok || strings.EqualFold(c, "b") || c == "" {
			return
		}
		switch strings.ToLower(strings.TrimSpace(c)) {
		case "c":
			if err := a.currentClient().ResetProxyStats(ctx); err != nil {
				a.printOpFailed(err)
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "traffic_reset_done"))
			}
		case "r":
			continue
		}
	}
}

func (a *App) menuAlerts(ctx context.Context) {
	for {
		snap, err := a.currentClient().Snapshot(ctx)
		if err != nil {
			a.printOpFailed(err)
			return
		}
		al := snap.Alerts
		prov := sanitizeTerminalText(al.Provider)
		if prov == "" {
			prov = "webhook"
		}
		urlLabel := i18n.T(a.lang, "off")
		if al.URLConfigured {
			urlLabel = i18n.T(a.lang, "on")
		}
		tokLabel := i18n.T(a.lang, "off")
		if al.TokenConfigured {
			tokLabel = i18n.T(a.lang, "on")
		}
		fmt.Fprintf(a.out, "\n%s\n", i18n.T(a.lang, "alerts_header", al.Enabled, prov))
		fmt.Fprintln(a.out, i18n.T(a.lang, "alerts_stats_line", urlLabel, tokLabel, al.SentCount, al.FailedCount))
		if !al.LastSentAt.IsZero() {
			fmt.Fprintf(a.out, "  Last Sent : %s\n", al.LastSentAt.UTC().Format(time.RFC3339))
		}
		if al.LastError != "" {
			fmt.Fprintf(a.out, "  Last Error: %s\n", sanitizeTerminalText(al.LastError))
		}
		nextToggle := a.onOffLabel(!al.Enabled)
		fmt.Fprintln(a.out, i18n.T(a.lang, "alerts_menu", nextToggle))
		c, ok := a.prompt(ctx, "alerts> ")
		if !ok || strings.EqualFold(c, "b") || c == "" {
			return
		}
		switch strings.ToLower(strings.TrimSpace(c)) {
		case "1":
			res, terr := a.currentClient().TestAlerts(ctx)
			if terr != nil {
				a.printOpFailed(terr)
			} else if res.Sent {
				p := sanitizeTerminalText(res.Provider)
				if p == "" {
					p = prov
				}
				fmt.Fprintln(a.out, i18n.T(a.lang, "alerts_test_ok", p, res.StatusCode))
			} else {
				p := sanitizeTerminalText(res.Provider)
				if p == "" {
					p = prov
				}
				fmt.Fprintln(a.out, i18n.T(a.lang, "alerts_test_fail", p, sanitizeTerminalText(res.Error)))
			}
		case "2":
			next := !al.Enabled
			patch := map[string]any{
				"expectedVersion": snap.ConfigVersion,
				"alerts": map[string]any{
					"enabled": next,
				},
			}
			if _, perr := a.currentClient().PatchConfig(ctx, patch); perr != nil {
				a.printOpFailed(perr)
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "alerts_toggled", a.onOffLabel(next)))
			}
		case "r":
			continue
		}
	}
}

func (a *App) menuUpdate(ctx context.Context) {
	for {
		fmt.Fprintf(a.out, "\n%s\n", i18n.T(a.lang, "update_header"))
		fmt.Fprintln(a.out, i18n.T(a.lang, "update_menu"))
		c, ok := a.prompt(ctx, "update> ")
		if !ok || strings.EqualFold(c, "b") || c == "" {
			return
		}
		switch strings.TrimSpace(c) {
		case "1":
			res, err := tuiCheckUpdateFn(ctx, buildinfo.Version)
			if err != nil {
				a.printOpFailed(err)
			} else if res.NoReleaseYet {
				fmt.Fprintln(a.out, i18n.T(a.lang, "update_none", "nhctl", sanitizeTerminalText(res.CurrentVersion)))
			} else if res.UpdateAvailable {
				fmt.Fprintln(a.out, i18n.T(a.lang, "update_available", "nhctl", sanitizeTerminalText(res.CurrentVersion), sanitizeTerminalText(res.LatestVersion)))
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "update_uptodate", "nhctl", sanitizeTerminalText(res.CurrentVersion)))
			}
		case "2":
			check, err := tuiCheckUpdateFn(ctx, buildinfo.Version)
			if err != nil {
				a.printOpFailed(err)
				continue
			}
			if check.NoReleaseYet {
				fmt.Fprintln(a.out, i18n.T(a.lang, "update_none", "nhctl", sanitizeTerminalText(check.CurrentVersion)))
				continue
			}
			if !check.UpdateAvailable {
				fmt.Fprintln(a.out, i18n.T(a.lang, "update_uptodate", "nhctl", sanitizeTerminalText(check.CurrentVersion)))
				continue
			}
			ans, ok := a.prompt(ctx, i18n.T(a.lang, "update_confirm", "nhctl", sanitizeTerminalText(check.CurrentVersion), sanitizeTerminalText(check.LatestVersion)))
			if !ok || !strings.EqualFold(strings.TrimSpace(ans), "y") {
				fmt.Fprintln(a.out, i18n.T(a.lang, "canceled"))
				continue
			}
			res, aerr := tuiApplyUpdateFn(ctx, check, updater.ApplyOptions{CurrentVersion: buildinfo.Version})
			if aerr != nil {
				a.printOpFailed(aerr)
			} else {
				fmt.Fprintln(a.out, sanitizeTerminalText(res.Message))
			}
		case "3":
			curVer, _, err := a.detectCoreVersion(ctx)
			if err != nil {
				a.printOpFailed(err)
				continue
			}
			res, err := tuiCheckCoreUpdateFn(ctx, curVer)
			if err != nil {
				a.printOpFailed(err)
			} else if res.NoReleaseYet {
				fmt.Fprintln(a.out, i18n.T(a.lang, "update_none", "networkhelper-core", sanitizeTerminalText(res.CurrentVersion)))
			} else if res.UpdateAvailable {
				fmt.Fprintln(a.out, i18n.T(a.lang, "update_available", "networkhelper-core", sanitizeTerminalText(res.CurrentVersion), sanitizeTerminalText(res.LatestVersion)))
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "update_uptodate", "networkhelper-core", sanitizeTerminalText(res.CurrentVersion)))
			}
		case "4":
			curVer, wasRunning, err := a.detectCoreVersion(ctx)
			if err != nil {
				a.printOpFailed(err)
				continue
			}
			svc := tuiCoreStatusServiceFn(ctx)
			wasSvc := svc.Installed && svc.Running
			var targetBin string
			if wasSvc {
				targetBin, err = tuiCoreFindSvcBinaryFn(a.coreBin)
			} else {
				targetBin, err = tuiCoreFindBinaryFn(a.coreBin)
			}
			if err != nil {
				a.printOpFailed(err)
				continue
			}
			check, err := tuiCheckCoreUpdateFn(ctx, curVer)
			if err != nil {
				a.printOpFailed(err)
				continue
			}
			if check.NoReleaseYet {
				fmt.Fprintln(a.out, i18n.T(a.lang, "update_none", "networkhelper-core", sanitizeTerminalText(check.CurrentVersion)))
				continue
			}
			if !check.UpdateAvailable {
				fmt.Fprintln(a.out, i18n.T(a.lang, "update_uptodate", "networkhelper-core", sanitizeTerminalText(check.CurrentVersion)))
				continue
			}
			ans, ok := a.prompt(ctx, i18n.T(a.lang, "update_confirm", "networkhelper-core", sanitizeTerminalText(check.CurrentVersion), sanitizeTerminalText(check.LatestVersion)))
			if !ok || !strings.EqualFold(strings.TrimSpace(ans), "y") {
				fmt.Fprintln(a.out, i18n.T(a.lang, "canceled"))
				continue
			}
			var backupPath string
			coreStopped := false
			cleanupBackup := func() {
				if backupPath != "" {
					_ = os.Remove(backupPath)
					backupPath = ""
				}
			}
			restart := func() error {
				if wasSvc {
					return tuiCoreStartServiceFn(ctx)
				}
				if wasRunning {
					_, rerr := tuiCoreStartDetachedFn(coremgr.LaunchOptions{
						CoreBinary: targetBin,
						DataDir:    a.dataDir,
						ControlIPC: a.coreIPC,
					})
					return rerr
				}
				return nil
			}
			beforeReplace := func(stopCtx context.Context) error {
				if bp, berr := backupBinaryFileToTemp(targetBin); berr == nil {
					backupPath = bp
				} else {
					return fmt.Errorf("backup %s: %w", targetBin, berr)
				}
				if wasSvc {
					if serr := tuiCoreStopServiceFn(stopCtx); serr != nil {
						return serr
					}
					coreStopped = true
					return nil
				}
				if wasRunning {
					_ = a.currentClient().ShutdownCore(stopCtx)
					coreStopped = true
					t := time.NewTimer(500 * time.Millisecond)
					select {
					case <-stopCtx.Done():
						t.Stop()
						return stopCtx.Err()
					case <-t.C:
					}
				}
				return nil
			}
			res, aerr := tuiApplyCoreUpdateFn(ctx, check, updater.ApplyOptions{
				CurrentVersion:   curVer,
				TargetExecutable: targetBin,
				BeforeReplace:    beforeReplace,
			})
			if aerr != nil {
				if coreStopped {
					if backupPath != "" {
						_ = restoreBinaryFileFromTemp(backupPath, targetBin)
						backupPath = ""
					}
					_ = restart()
				}
				cleanupBackup()
				a.printOpFailed(aerr)
				continue
			}
			if res.Updated && coreStopped {
				if rerr := restart(); rerr != nil {
					if backupPath != "" {
						_ = restoreBinaryFileFromTemp(backupPath, targetBin)
						backupPath = ""
						_ = restart()
					}
					cleanupBackup()
					a.printOpFailed(fmt.Errorf("restart failed (rolled back): %w", rerr))
					continue
				}
			}
			cleanupBackup()
			fmt.Fprintln(a.out, sanitizeTerminalText(res.Message))
		}
	}
}

func (a *App) showSupportBundle(ctx context.Context) {
	bundle, err := a.currentClient().SupportBundle(ctx)
	if err != nil {
		a.printOpFailed(err)
		return
	}
	raw, err := json.MarshalIndent(bundle, "", "  ")
	if err != nil {
		a.printOpFailed(err)
		return
	}
	dest, ok := a.prompt(ctx, i18n.T(a.lang, "bundle_save_prompt"))
	if !ok {
		return
	}
	dest = strings.TrimSpace(dest)
	if dest == "" {
		fmt.Fprintf(a.out, "\n%s\n", termutil.SanitizeMultiline(string(raw)))
		return
	}
	if info, lerr := os.Lstat(dest); lerr == nil && info.Mode()&os.ModeSymlink != 0 {
		a.printOpFailed(fmt.Errorf("refusing to overwrite symlink %s", dest))
		return
	}
	absDest, err := filepath.Abs(dest)
	if err != nil {
		a.printOpFailed(err)
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(absDest), ".nh-bundle-*.json.tmp")
	if err != nil {
		a.printOpFailed(err)
		return
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(append(raw, '\n')); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		a.printOpFailed(err)
		return
	}
	_ = tmp.Chmod(0o600)
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		a.printOpFailed(err)
		return
	}
	if err := os.Rename(tmpPath, absDest); err != nil {
		_ = os.Remove(tmpPath)
		a.printOpFailed(err)
		return
	}
	fmt.Fprintln(a.out, i18n.T(a.lang, "bundle_saved", sanitizeTerminalText(absDest), len(raw)))
}

func backupBinaryFileToTemp(src string) (string, error) {
	info, err := os.Stat(src)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return "", err
	}
	in, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(src), ".networkhelper-core-backup-*.tmp")
	if err != nil {
		return "", err
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}
	if _, err := io.Copy(tmp, in); err != nil {
		cleanup()
		return "", err
	}
	_ = tmp.Chmod(info.Mode().Perm())
	if err := tmp.Sync(); err != nil {
		cleanup()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	return tmpPath, nil
}

func restoreBinaryFileFromTemp(backupPath, targetPath string) error {
	if strings.TrimSpace(backupPath) == "" {
		return nil
	}
	if err := os.Rename(backupPath, targetPath); err == nil {
		return nil
	}
	_ = os.Remove(targetPath)
	if err := os.Rename(backupPath, targetPath); err == nil {
		return nil
	}
	raw, err := os.ReadFile(backupPath)
	if err != nil {
		return err
	}
	if err := os.WriteFile(targetPath, raw, 0o755); err != nil {
		return err
	}
	_ = os.Remove(backupPath)
	return nil
}
