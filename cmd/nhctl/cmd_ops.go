package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Codfish789/NetworkHelper-TUI/internal/client"
	"github.com/Codfish789/NetworkHelper-TUI/internal/coremgr"
	"github.com/Codfish789/NetworkHelper-TUI/internal/safefs"
	"github.com/Codfish789/NetworkHelper-TUI/internal/termutil"
)

var (
	logsFollowRetryBase = 500 * time.Millisecond
	logsFollowRetryMax  = 10 * time.Second
)

func runStatusCommand(ctx context.Context, cli *client.Client, subArgs []string, asJSON bool) int {
	if len(subArgs) > 0 {
		fmt.Fprintf(os.Stderr, "unexpected status arguments: %v\n", subArgs)
		return 2
	}
	snap, err := cli.Snapshot(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "status error: %s\n", termutil.Sanitize(err.Error()))
		return 1
	}
	if asJSON {
		printJSON(snap)
		return 0
	}
	fmt.Printf("Core     : v%s (%s/%s, mode=%s, protocol v%s)\n",
		termutil.Sanitize(snap.Info.Version),
		termutil.Sanitize(snap.Info.OS),
		termutil.Sanitize(snap.Info.Arch),
		termutil.Sanitize(snap.Info.Mode),
		termutil.Sanitize(snap.Info.ProtocolVersion))
	fmt.Printf("Modes    : hostsOptimize=%v sniGuard=%v (effective=%s)\n",
		snap.Modes.HostsOptimize, snap.Modes.SNIGuard, termutil.Sanitize(snap.Modes.EffectiveMode))
	fmt.Printf("Hosts    : %s (mode=%s, entries=%d, writable=%v)\n",
		termutil.Sanitize(snap.Hosts.Path), termutil.Sanitize(snap.Hosts.Mode), snap.Hosts.EntryCount, snap.Hosts.Writable)
	restartTag := ""
	if snap.Proxy.RestartRequired {
		restartTag = " [restart required]"
	}
	fmt.Printf("Proxy    : running=%v listen=%s sni=%s%s\n",
		snap.Proxy.Running, termutil.Sanitize(snap.Proxy.Listen), termutil.Sanitize(snap.DisplayProxySNIMode()), restartTag)
	fmt.Printf("Scheduler: running=%v runs=%d healthChecks=%d\n", snap.Scheduler.Running, snap.Scheduler.RunCount, snap.Scheduler.HealthCount)
	fmt.Printf("IP Update: running=%v (%d attempts/%ds, spacing=%ds, total=%d)\n",
		snap.IPAutoUpdate.Running, snap.IPAutoUpdate.AttemptsPerInterval, snap.IPAutoUpdate.IntervalSec, snap.IPAutoUpdate.AttemptSpacingSec, snap.IPAutoUpdate.TotalAttempts)
	fmt.Printf("SpeedTest: running=%v enabled=%v interval=%ds runs=%d avg=%.1fKB/s max=%.1fKB/s\n",
		snap.SpeedTestSchedule.Running, snap.SpeedTestSchedule.Enabled, snap.SpeedTestSchedule.IntervalSec,
		snap.SpeedTestSchedule.RunCount, snap.SpeedTestSchedule.LastAvgKBps, snap.SpeedTestSchedule.LastMaxKBps)
	if snap.Logging.Level != "" || snap.Logging.RingCap > 0 {
		fileState := "off"
		if snap.Logging.FileEnabled {
			fileState = fmt.Sprintf("on (%s)", termutil.FormatBytes(snap.Logging.FileSize))
		}
		fmt.Printf("Logging  : level=%s file=%s ring=%d/%d\n",
			termutil.Sanitize(snap.Logging.Level), fileState, snap.Logging.RingCount, snap.Logging.RingCap)
	}
	fmt.Printf("Subs     : %d configured\n", len(snap.Subscriptions))
	return 0
}

func runModeCommand(ctx context.Context, cli *client.Client, subArgs []string, asJSON bool) int {
	snap, err := cli.Snapshot(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "mode error: %s\n", termutil.Sanitize(err.Error()))
		return 1
	}
	if len(subArgs) == 0 {
		if asJSON {
			printJSON(snap.Modes)
		} else {
			fmt.Printf("Effective Mode : %s\nHosts Optimize : %v\nSNI Guard      : %v\nProxy SNI Mode : %s\n",
				termutil.Sanitize(snap.Modes.EffectiveMode), snap.Modes.HostsOptimize, snap.Modes.SNIGuard, termutil.Sanitize(snap.DisplayProxySNIMode()))
		}
		return 0
	}
	mfs := flag.NewFlagSet("mode", flag.ContinueOnError)
	hoFlag := mfs.Bool("hosts-optimize", false, "enable/disable Hosts Optimize")
	sgFlag := mfs.Bool("sni-guard", false, "enable/disable SNI Guard")
	sniModeStr := mfs.String("proxy-sni-mode", "", "Proxy SNI mode (auto|real|random|empty|fragment|passthrough)")
	if err := mfs.Parse(subArgs); err != nil {
		return 2
	}
	if mfs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "unexpected mode arguments: %v\n", mfs.Args())
		return 2
	}
	visited := map[string]bool{}
	mfs.Visit(func(f *flag.Flag) { visited[f.Name] = true })
	patch := map[string]any{"expectedVersion": snap.ConfigVersion}
	if visited["hosts-optimize"] {
		patch["hostsOptimize"] = *hoFlag
	}
	if visited["sni-guard"] {
		patch["sniGuard"] = *sgFlag
	}
	if *sniModeStr != "" {
		m := strings.ToLower(strings.TrimSpace(*sniModeStr))
		if !isValidProxySNIMode(m) {
			fmt.Fprintf(os.Stderr, "invalid --proxy-sni-mode %q (use auto|real|random|empty|fragment|passthrough)\n", *sniModeStr)
			return 2
		}
		patch["proxySniMode"] = m
	}
	if len(patch) == 1 {
		fmt.Fprintln(os.Stderr, "specify --hosts-optimize[=true|false], --sni-guard[=true|false], and/or --proxy-sni-mode=auto|real|random|empty|fragment|passthrough")
		return 2
	}
	if _, err := cli.PatchConfig(ctx, patch); err != nil {
		fmt.Fprintf(os.Stderr, "mode update error: %s\n", termutil.Sanitize(err.Error()))
		return 1
	}
	updated, err := cli.Snapshot(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "mode saved, but failed to fetch updated snapshot: %s\n", termutil.Sanitize(err.Error()))
		return 1
	}
	if asJSON {
		printJSON(map[string]any{
			"modes":           updated.Modes,
			"proxySniMode":    updated.ConfiguredProxySNIMode(),
			"restartRequired": updated.Proxy.RestartRequired,
		})
	} else {
		fmt.Printf("Updated Modes -> effective=%s (hostsOptimize=%v, sniGuard=%v, proxySniMode=%s)\n",
			termutil.Sanitize(updated.Modes.EffectiveMode), updated.Modes.HostsOptimize, updated.Modes.SNIGuard, termutil.Sanitize(updated.DisplayProxySNIMode()))
		if updated.Proxy.RestartRequired {
			fmt.Println("Notice: Proxy restart required (`nhctl proxy restart`) for the new SNI mode to take effect.")
		}
	}
	return 0
}

func runDoctorCommand(ctx context.Context, cli *client.Client, subArgs []string, asJSON bool) int {
	if len(subArgs) > 0 {
		fmt.Fprintf(os.Stderr, "unexpected doctor arguments: %v\n", subArgs)
		return 2
	}
	rep, err := cli.Doctor(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "doctor error: %s\n", termutil.Sanitize(err.Error()))
		return 1
	}
	if asJSON {
		printJSON(rep)
	} else {
		for _, it := range rep.Items {
			fmt.Printf("[%-4s] %-22s %s\n", strings.ToUpper(termutil.Sanitize(it.Status)), termutil.Sanitize(it.Name), termutil.Sanitize(it.Detail))
			if it.Hint != "" {
				fmt.Printf("       -> %s\n", termutil.Sanitize(it.Hint))
			}
		}
	}
	if rep.Problems > 0 {
		return 1
	}
	return 0
}

func extractDiagnoseDomain(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.Contains(s, "://") {
		if u, err := url.Parse(s); err == nil && u.Hostname() != "" {
			s = u.Hostname()
		}
	} else {
		if idx := strings.IndexAny(s, "/?#"); idx >= 0 {
			s = s[:idx]
		}
		if colon := strings.LastIndexByte(s, ':'); colon > 0 && !strings.Contains(s, "]") {
			s = s[:colon]
		}
	}
	s = strings.Trim(strings.ToLower(strings.TrimSpace(s)), ".")
	return s
}

func runDiagnoseCommand(ctx context.Context, cli *client.Client, subArgs []string, asJSON bool) int {
	dfs := flag.NewFlagSet("diagnose", flag.ContinueOnError)
	fresh := dfs.Bool("fresh", false, "Bypass DNS cache and run fresh resolution")
	reordered := reorderBoolFlagsFirst(subArgs, map[string]bool{"fresh": true})
	if err := dfs.Parse(reordered); err != nil {
		return 2
	}
	if dfs.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: nhctl diagnose [--fresh] <domain>")
		return 2
	}
	domain := extractDiagnoseDomain(dfs.Arg(0))
	if domain == "" {
		fmt.Fprintln(os.Stderr, "usage: nhctl diagnose [--fresh] <domain>")
		return 2
	}
	rep, err := cli.DiagnoseDomain(ctx, client.DomainDiagnoseRequest{
		Domain: domain,
		Fresh:  *fresh,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "diagnose error: %s\n", termutil.Sanitize(err.Error()))
		return 1
	}
	if asJSON {
		printJSON(rep)
		return 0
	}
	fmt.Printf("Domain     : %s\n", termutil.Sanitize(rep.Domain))
	if rep.MatchedRuleID != "" || rep.MatchedRuleName != "" {
		fmt.Printf("Rule       : %s (%s)\n", termutil.Sanitize(rep.MatchedRuleName), termutil.Sanitize(rep.MatchedRuleID))
	}
	fmt.Printf("Modes      : effective=%s, sniMode=%s\n", termutil.Sanitize(rep.EffectiveMode), termutil.Sanitize(rep.EffectiveSNIMode))
	if rep.HostsMappedIP != "" {
		fmt.Printf("Hosts IP   : %s\n", termutil.Sanitize(rep.HostsMappedIP))
	}
	if len(rep.ResolvedIPs) > 0 {
		cleanIPs := make([]string, 0, len(rep.ResolvedIPs))
		for _, ip := range rep.ResolvedIPs {
			cleanIPs = append(cleanIPs, termutil.Sanitize(ip))
		}
		fmt.Printf("Resolved   : %s\n", strings.Join(cleanIPs, ", "))
	} else {
		fmt.Println("Resolved   : (none)")
	}
	if rep.SelectedIP != "" {
		if rep.TCPLatencyMs > 0 {
			fmt.Printf("Selected   : %s (TCP %.1fms)\n", termutil.Sanitize(rep.SelectedIP), rep.TCPLatencyMs)
		} else {
			fmt.Printf("Selected   : %s\n", termutil.Sanitize(rep.SelectedIP))
		}
	}
	if len(rep.Strategies) > 0 {
		fmt.Println("Strategies :")
		for _, st := range rep.Strategies {
			status := "FAIL"
			latStr := "     -"
			detail := ""
			if st.OK {
				status = "OK"
				latStr = fmt.Sprintf("%6.1fms", st.LatencyMs)
			} else {
				var parts []string
				if st.ErrorKind != "" {
					parts = append(parts, termutil.Sanitize(st.ErrorKind))
				}
				if st.Error != "" {
					parts = append(parts, termutil.Sanitize(st.Error))
				}
				detail = strings.Join(parts, ": ")
			}
			if detail != "" {
				fmt.Printf("  %-12s [%-4s] %8s  %s\n", termutil.Sanitize(st.Strategy), status, latStr, detail)
			} else {
				fmt.Printf("  %-12s [%-4s] %8s\n", termutil.Sanitize(st.Strategy), status, latStr)
			}
		}
	}
	if rep.HTTPStatus > 0 {
		fmt.Printf("HTTP       : %d\n", rep.HTTPStatus)
	}
	fmt.Printf("Verdict    : %s (%dms)\n", termutil.Sanitize(rep.Verdict), rep.DurationMs)
	if rep.RecommendedAction != "" && rep.RecommendedAction != "none" {
		fmt.Printf("Recommend  : %s\n", termutil.Sanitize(rep.RecommendedAction))
	}
	if rep.Summary != "" {
		fmt.Printf("Summary    : %s\n", termutil.Sanitize(rep.Summary))
	}
	return 0
}

func runHealthCommand(ctx context.Context, cli *client.Client, subArgs []string, asJSON bool) int {
	if len(subArgs) > 0 {
		fmt.Fprintf(os.Stderr, "unexpected health arguments: %v\n", subArgs)
		return 2
	}
	job, err := cli.StartHealthCheck(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "health error: %s\n", termutil.Sanitize(err.Error()))
		return 1
	}
	final, err := cli.WaitJob(ctx, job.JobID, func(s client.JobSnapshot) {
		if !asJSON {
			fmt.Fprintf(os.Stderr, "[%s] %d/%d %s\n", termutil.Sanitize(s.Phase), s.Done, s.Total, termutil.Sanitize(s.Message))
		}
	})
	if err != nil || final.Status != "completed" {
		fmt.Fprintf(os.Stderr, "health failed: %s\n", formatJobFailure(final, err))
		return 1
	}
	if asJSON {
		printJSON(final.Report)
	}
	raw, _ := json.Marshal(final.Report)
	var rep client.HealthReport
	_ = json.Unmarshal(raw, &rep)
	if !asJSON {
		fmt.Printf("Health: %d/%d healthy\n", rep.Healthy, rep.Total)
		for _, it := range rep.Items {
			st := "OK"
			if !it.Healthy {
				st = "BAD"
			}
			fmt.Printf("  [%-3s] %-34s %-16s %6.1fms %s\n", st, termutil.Sanitize(it.Domain), termutil.Sanitize(it.IP), it.LatencyMs, termutil.Sanitize(it.Error))
		}
	}
	if rep.Unhealthy > 0 {
		return 1
	}
	return 0
}

func isValidLogLevel(lvl string) bool {
	switch strings.ToLower(strings.TrimSpace(lvl)) {
	case "debug", "info", "warn", "error":
		return true
	default:
		return false
	}
}

func logLevelRank(lvl string) int {
	switch strings.ToLower(strings.TrimSpace(lvl)) {
	case "debug":
		return 0
	case "info":
		return 1
	case "warn":
		return 2
	case "error":
		return 3
	default:
		return 1
	}
}

func formatLogLine(l client.LogEntry, showFields bool) string {
	ts := "-"
	if !l.Timestamp.IsZero() {
		ts = l.Timestamp.Format("2006-01-02 15:04:05")
	}
	line := fmt.Sprintf("%s [%-5s] %s: %s",
		ts,
		strings.ToUpper(termutil.Sanitize(l.Level)),
		termutil.Sanitize(l.Component),
		termutil.Sanitize(l.Message))
	if showFields && len(l.Fields) > 0 {
		if formatted := termutil.FormatFields(l.Fields); formatted != "" {
			line += "  " + formatted
		}
	}
	return line
}

func matchesLogFilter(l client.LogEntry, exactLevel, minLevel, component, search string) bool {
	if exactLevel != "" && !strings.EqualFold(l.Level, exactLevel) {
		return false
	}
	if minLevel != "" && logLevelRank(l.Level) < logLevelRank(minLevel) {
		return false
	}
	if component != "" && !strings.EqualFold(l.Component, component) {
		return false
	}
	if search != "" {
		q := strings.ToLower(search)
		if !strings.Contains(strings.ToLower(l.Message), q) &&
			!strings.Contains(strings.ToLower(l.Component), q) &&
			!strings.Contains(strings.ToLower(l.Level), q) &&
			!strings.Contains(strings.ToLower(termutil.FormatFields(l.Fields)), q) {
			return false
		}
	}
	return true
}

func isPermanentLogsStreamError(err error, hasProvider bool) bool {
	if err == nil {
		return false
	}
	var apiErr *client.APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	if apiErr.Status == http.StatusUnauthorized && hasProvider {
		// Core may have restarted with a rotated secret; refreshing the provider can recover.
		return false
	}
	return apiErr.Status >= 400 && apiErr.Status < 500 && apiErr.Status != http.StatusTooManyRequests
}

func runLogsCommand(ctx context.Context, cli *client.Client, subArgs []string, asJSON bool) int {
	return runLogsCommandInternal(ctx, cli, nil, subArgs, asJSON)
}

func runLogsCommandWithProvider(ctx context.Context, prov *client.Provider, subArgs []string, asJSON bool) int {
	return runLogsCommandInternal(ctx, prov.Current(), prov, subArgs, asJSON)
}

func runLogsCommandInternal(ctx context.Context, cli *client.Client, prov *client.Provider, subArgs []string, asJSON bool) int {
	if len(subArgs) > 0 && !strings.HasPrefix(subArgs[0], "-") {
		action := strings.ToLower(strings.TrimSpace(subArgs[0]))
		rest := subArgs[1:]
		switch action {
		case "status":
			if len(rest) > 0 {
				fmt.Fprintf(os.Stderr, "unexpected logs status arguments: %v\n", rest)
				return 2
			}
			snap, err := cli.Snapshot(ctx)
			if err != nil {
				fmt.Fprintf(os.Stderr, "logs status error: %s\n", termutil.Sanitize(err.Error()))
				return 1
			}
			if asJSON {
				printJSON(snap.Logging)
				return 0
			}
			st := snap.Logging
			lvl := st.Level
			if lvl == "" {
				lvl = "info"
			}
			fmt.Printf("Level       : %s\n", termutil.Sanitize(lvl))
			if st.FileEnabled {
				pathPart := termutil.Sanitize(st.FilePath)
				if pathPart == "" {
					pathPart = "(default)"
				}
				fmt.Printf("File Logging: enabled (%s, %s, max %d MB x %d backups)\n",
					pathPart, termutil.FormatBytes(st.FileSize), st.MaxFileMB, st.MaxBackups)
			} else {
				if st.FilePath != "" {
					fmt.Printf("File Logging: disabled (%s)\n", termutil.Sanitize(st.FilePath))
				} else {
					fmt.Println("File Logging: disabled")
				}
			}
			fmt.Printf("Ring Buffer : %d / %d (total logged: %d)\n", st.RingCount, st.RingCap, st.TotalLogged)
			if len(st.Components) > 0 {
				cleanComps := make([]string, 0, len(st.Components))
				for _, c := range st.Components {
					if sc := termutil.Sanitize(c); sc != "" {
						cleanComps = append(cleanComps, sc)
					}
				}
				if len(cleanComps) > 0 {
					fmt.Printf("Components  : %s\n", strings.Join(cleanComps, ", "))
				}
			}
			if st.LastError != "" {
				fmt.Printf("Last Error  : %s\n", termutil.Sanitize(st.LastError))
			}
			return 0

		case "level":
			if len(rest) != 1 {
				fmt.Fprintln(os.Stderr, "usage: nhctl logs level <debug|info|warn|error>")
				return 2
			}
			lvl := strings.ToLower(strings.TrimSpace(rest[0]))
			if !isValidLogLevel(lvl) {
				fmt.Fprintf(os.Stderr, "invalid log level %q (use debug|info|warn|error)\n", termutil.Sanitize(rest[0]))
				return 2
			}
			snap, err := cli.Snapshot(ctx)
			if err != nil {
				fmt.Fprintf(os.Stderr, "logs level error: %s\n", termutil.Sanitize(err.Error()))
				return 1
			}
			if _, err := cli.PatchConfig(ctx, map[string]any{
				"expectedVersion": snap.ConfigVersion,
				"logLevel":        lvl,
			}); err != nil {
				fmt.Fprintf(os.Stderr, "logs level update error: %s\n", termutil.Sanitize(err.Error()))
				return 1
			}
			updated, uerr := cli.Snapshot(ctx)
			if asJSON {
				if uerr == nil {
					printJSON(updated.Logging)
				} else {
					printJSON(map[string]any{"level": lvl})
				}
				return 0
			}
			eff := lvl
			if uerr == nil && updated.Logging.Level != "" {
				eff = updated.Logging.Level
			}
			fmt.Printf("Core log level updated to %s\n", termutil.Sanitize(eff))
			return 0

		case "file":
			if len(rest) != 1 {
				fmt.Fprintln(os.Stderr, "usage: nhctl logs file <on|off>")
				return 2
			}
			enabled, berr := parseBoolStrict("logs file", rest[0])
			if berr != nil {
				fmt.Fprintf(os.Stderr, "usage: nhctl logs file <on|off> (%v)\n", berr)
				return 2
			}
			snap, err := cli.Snapshot(ctx)
			if err != nil {
				fmt.Fprintf(os.Stderr, "logs file error: %s\n", termutil.Sanitize(err.Error()))
				return 1
			}
			if _, err := cli.PatchConfig(ctx, map[string]any{
				"expectedVersion": snap.ConfigVersion,
				"logFileEnabled":  enabled,
			}); err != nil {
				fmt.Fprintf(os.Stderr, "logs file update error: %s\n", termutil.Sanitize(err.Error()))
				return 1
			}
			updated, uerr := cli.Snapshot(ctx)
			if asJSON {
				if uerr == nil {
					printJSON(updated.Logging)
				} else {
					printJSON(map[string]any{"fileEnabled": enabled})
				}
				return 0
			}
			if uerr == nil && updated.Logging.FilePath != "" {
				fmt.Printf("Core file logging updated: enabled=%v (%s, %s)\n",
					enabled, termutil.Sanitize(updated.Logging.FilePath), termutil.FormatBytes(updated.Logging.FileSize))
			} else {
				fmt.Printf("Core file logging updated: enabled=%v\n", enabled)
			}
			return 0

		case "clear":
			if len(rest) > 0 {
				fmt.Fprintf(os.Stderr, "unexpected logs clear arguments: %v\n", rest)
				return 2
			}
			if err := cli.ClearLogs(ctx); err != nil {
				fmt.Fprintf(os.Stderr, "logs clear error: %s\n", termutil.Sanitize(err.Error()))
				return 1
			}
			if asJSON {
				printJSON(map[string]any{"cleared": true})
			} else {
				fmt.Println("Cleared in-memory Core log buffer.")
			}
			return 0

		case "download":
			dfs := flag.NewFlagSet("logs download", flag.ContinueOnError)
			fileName := dfs.String("file", "", "Optional rotated log file name to download (default: active log file)")
			var outPath string
			dfs.StringVar(&outPath, "o", "", "Optional destination file path (writes to stdout if omitted)")
			dfs.StringVar(&outPath, "out", "", "Alias for -o")
			if err := dfs.Parse(rest); err != nil {
				return 2
			}
			if dfs.NArg() > 0 {
				fmt.Fprintf(os.Stderr, "unexpected logs download arguments: %v\n", dfs.Args())
				return 2
			}
			name := strings.TrimSpace(*fileName)
			raw, err := cli.DownloadLogFile(ctx, name)
			if err != nil {
				fmt.Fprintf(os.Stderr, "logs download error: %s\n", termutil.Sanitize(err.Error()))
				return 1
			}
			dest := strings.TrimSpace(outPath)
			if dest == "" {
				writeRawOrSanitizedStdout(raw)
				return 0
			}
			if info, lerr := os.Lstat(dest); lerr == nil && info.Mode()&os.ModeSymlink != 0 {
				fmt.Fprintf(os.Stderr, "logs download error: refusing to overwrite symlink %s\n", termutil.Sanitize(dest))
				return 1
			}
			absDest, aerr := filepath.Abs(dest)
			if aerr != nil {
				fmt.Fprintf(os.Stderr, "logs download error: %s\n", termutil.Sanitize(aerr.Error()))
				return 1
			}
			tmp, terr := os.CreateTemp(filepath.Dir(absDest), ".nh-log-*.tmp")
			if terr != nil {
				fmt.Fprintf(os.Stderr, "logs download error: %s\n", termutil.Sanitize(terr.Error()))
				return 1
			}
			tmpPath := tmp.Name()
			if _, werr := tmp.Write(raw); werr != nil {
				_ = tmp.Close()
				_ = os.Remove(tmpPath)
				fmt.Fprintf(os.Stderr, "logs download error: %s\n", termutil.Sanitize(werr.Error()))
				return 1
			}
			_ = tmp.Chmod(0o600)
			if cerr := tmp.Close(); cerr != nil {
				_ = os.Remove(tmpPath)
				fmt.Fprintf(os.Stderr, "logs download error: %s\n", termutil.Sanitize(cerr.Error()))
				return 1
			}
			if rerr := os.Rename(tmpPath, absDest); rerr != nil {
				_ = os.Remove(tmpPath)
				fmt.Fprintf(os.Stderr, "logs download error: %s\n", termutil.Sanitize(rerr.Error()))
				return 1
			}
			if asJSON {
				printJSON(map[string]any{
					"downloaded": true,
					"file":       name,
					"path":       absDest,
					"bytes":      len(raw),
				})
			} else {
				fmt.Printf("Downloaded Core log to %s (%d B).\n", termutil.Sanitize(absDest), len(raw))
			}
			return 0

		default:
			fmt.Fprintf(os.Stderr, "unknown logs action: %s (use status|level|file|clear|download or --level/--min-level/--component/--search/--limit/--fields/--follow)\n", termutil.Sanitize(action))
			return 2
		}
	}

	lfs := flag.NewFlagSet("logs", flag.ContinueOnError)
	level := lfs.String("level", "", "Exact log level filter (debug|info|warn|error)")
	minLevel := lfs.String("min-level", "", "Minimum log severity filter (debug|info|warn|error)")
	component := lfs.String("component", "", "Filter logs by Core component name")
	search := lfs.String("search", "", "Substring search across message, component, and structured fields")
	limit := lfs.Int("limit", 100, "Maximum log entries to return (0-2000)")
	showFields := lfs.Bool("fields", true, "Render structured key=value fields alongside log entries")
	var follow bool
	lfs.BoolVar(&follow, "follow", false, "Stream live log entries via SSE until interrupted")
	lfs.BoolVar(&follow, "f", false, "Shorthand for --follow")
	if err := lfs.Parse(subArgs); err != nil {
		return 2
	}
	if lfs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "unexpected logs arguments: %v\n", lfs.Args())
		return 2
	}
	lvl := strings.ToLower(strings.TrimSpace(*level))
	if lvl != "" && !isValidLogLevel(lvl) {
		fmt.Fprintf(os.Stderr, "invalid --level %q (use debug|info|warn|error)\n", termutil.Sanitize(*level))
		return 2
	}
	minLvl := strings.ToLower(strings.TrimSpace(*minLevel))
	if minLvl != "" && !isValidLogLevel(minLvl) {
		fmt.Fprintf(os.Stderr, "invalid --min-level %q (use debug|info|warn|error)\n", termutil.Sanitize(*minLevel))
		return 2
	}
	if *limit < 0 || *limit > 2000 {
		fmt.Fprintln(os.Stderr, "logs error: --limit must be between 0 and 2000")
		return 2
	}

	comp := strings.TrimSpace(*component)
	q := strings.TrimSpace(*search)

	var entries []client.LogEntry
	var lastSeq int64
	var knownInstanceID string
	if follow {
		if snap, serr := cli.Snapshot(ctx); serr == nil {
			knownInstanceID = strings.TrimSpace(snap.Info.InstanceID)
		}
	}
	if *limit > 0 || !follow {
		var err error
		entries, err = cli.LogsWithQuery(ctx, client.LogsQuery{
			Level:     lvl,
			MinLevel:  minLvl,
			Component: comp,
			Query:     q,
			Limit:     *limit,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "logs error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		for _, e := range entries {
			if e.Seq > lastSeq {
				lastSeq = e.Seq
			}
		}
		if follow && lastSeq == 0 && (lvl != "" || minLvl != "" || comp != "" || q != "") {
			// Anchor catch-up seq to Core's current log head when the initial filtered query matched nothing,
			// so entries emitted between the initial query and SSE subscribe are not dropped.
			if head, herr := cli.LogsWithQuery(ctx, client.LogsQuery{Limit: 1}); herr == nil {
				for _, e := range head {
					if e.Seq > lastSeq {
						lastSeq = e.Seq
					}
				}
			}
		}
	} else if follow && *limit == 0 {
		// Anchor silently to current log head without emitting historic lines.
		if head, herr := cli.LogsWithQuery(ctx, client.LogsQuery{Limit: 1}); herr == nil {
			for _, e := range head {
				if e.Seq > lastSeq {
					lastSeq = e.Seq
				}
			}
		}
	}

	if !follow {
		if asJSON {
			if entries == nil {
				entries = []client.LogEntry{}
			}
			printJSON(entries)
			return 0
		}
		if len(entries) == 0 {
			fmt.Println("No log entries available.")
			return 0
		}
		for _, l := range entries {
			fmt.Println(formatLogLine(l, *showFields))
		}
		return 0
	}

	// Stream mode (--follow / -f) with automatic reconnect & exponential backoff on EOF / Core restart.
	for _, l := range entries {
		if asJSON {
			printJSONLine(l)
		} else {
			fmt.Println(formatLogLine(l, *showFields))
		}
	}

	curCli := cli
	backoff := logsFollowRetryBase
	if backoff <= 0 {
		backoff = 500 * time.Millisecond
	}
	maxBackoff := logsFollowRetryMax
	if maxBackoff < backoff {
		maxBackoff = backoff
	}
	suppressUnanchored := *limit == 0

	for {
		if ctx.Err() != nil {
			return 0
		}
		startedAt := time.Now()
		delivered := false
		err := curCli.StreamLogEventsWithOptions(ctx, client.StreamLogsOptions{
			SinceSeq:           lastSeq,
			KnownInstanceID:    knownInstanceID,
			SuppressUnanchored: suppressUnanchored,
			OnState: func(seq int64, instID string) {
				lastSeq = seq
				if instID != "" {
					knownInstanceID = instID
				}
			},
		}, func(l client.LogEntry) {
			delivered = true
			if !matchesLogFilter(l, lvl, minLvl, comp, q) {
				return
			}
			if asJSON {
				printJSONLine(l)
			} else {
				fmt.Println(formatLogLine(l, *showFields))
			}
		})
		if ctx.Err() != nil {
			return 0
		}
		if isPermanentLogsStreamError(err, prov != nil) {
			fmt.Fprintf(os.Stderr, "logs follow error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if delivered || time.Since(startedAt) >= 5*time.Second {
			backoff = logsFollowRetryBase
			if backoff <= 0 {
				backoff = 500 * time.Millisecond
			}
		}
		reason := "stream closed"
		if err != nil {
			reason = termutil.Sanitize(err.Error())
		}
		fmt.Fprintf(os.Stderr, "logs stream disconnected (%s); reconnecting in %s...\n", reason, backoff)

		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return 0
		case <-timer.C:
		}
		if prov != nil {
			prov.Refresh()
			if nextCli := prov.Current(); nextCli != nil {
				curCli = nextCli
			}
		}
		backoff *= 2
		if backoff > maxBackoff {
			backoff = maxBackoff
		}
	}
}

func runSupportBundleCommand(ctx context.Context, cli *client.Client, subArgs []string) int {
	if len(subArgs) > 0 {
		fmt.Fprintf(os.Stderr, "unexpected support-bundle arguments: %v\n", subArgs)
		return 2
	}
	bundle, err := cli.SupportBundle(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "support-bundle error: %s\n", termutil.Sanitize(err.Error()))
		return 1
	}
	printJSON(bundle)
	return 0
}

func formatApplyOutcomeDetails(out client.ApplyOutcome) string {
	raw := out.OutcomeDetails()
	if len(raw) == 0 {
		return ""
	}
	parts := make([]string, 0, len(raw))
	for _, d := range raw {
		if s := termutil.Sanitize(d); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, "; ")
}

func reportApplyOutcomeExitCode(cmdLabel string, out client.ApplyOutcome) int {
	details := formatApplyOutcomeDetails(out)
	if !out.HostsCommitted {
		if details != "" {
			fmt.Fprintf(os.Stderr, "%s failed (hosts not committed): %s\n", cmdLabel, details)
		} else {
			fmt.Fprintf(os.Stderr, "%s failed (hosts not committed)\n", cmdLabel)
		}
		return 1
	}
	if !out.Success {
		if details != "" {
			fmt.Fprintf(os.Stderr, "%s partially failed (hosts committed, post-write error): %s\n", cmdLabel, details)
		} else {
			fmt.Fprintf(os.Stderr, "%s partially failed (hosts committed, success=false)\n", cmdLabel)
		}
		return 1
	}
	if details != "" {
		fmt.Fprintf(os.Stderr, "%s warning: %s\n", cmdLabel, details)
	}
	return 0
}

func runProbeOrApplyCommand(ctx context.Context, cli *client.Client, isApply bool, subArgs []string, asJSON bool) int {
	cmdName := "probe"
	defaultFresh := true
	if isApply {
		cmdName = "apply"
		defaultFresh = false
	}
	pfs := flag.NewFlagSet(cmdName, flag.ContinueOnError)
	fresh := pfs.Bool("fresh", defaultFresh, "Bypass reuse window and run fresh probe measurements")
	withSpeed := pfs.Bool("speed", false, "Include HTTP download speed measurement")
	boolFlags := map[string]bool{"fresh": true, "speed": true}
	var force *bool
	if isApply {
		force = pfs.Bool("force", false, "Bypass drastic-drop protection when applying hosts entries")
		boolFlags["force"] = true
	}
	reordered := reorderBoolFlagsFirst(subArgs, boolFlags)
	if err := pfs.Parse(reordered); err != nil {
		return 2
	}
	ruleIDs, rerr := parsePositionalRuleIDs(cmdName, pfs.Args())
	if rerr != nil {
		fmt.Fprintf(os.Stderr, "%v\n", rerr)
		return 2
	}
	var job client.JobSnapshot
	var err error
	if isApply {
		if force != nil && *force {
			job, err = cli.StartApplyWithRequest(ctx, client.ProbeJobRequest{
				RuleIDs:   ruleIDs,
				Fresh:     *fresh,
				WithSpeed: *withSpeed,
				Force:     true,
				Source:    "nhctl",
			})
		} else {
			job, err = cli.StartApply(ctx, ruleIDs, *fresh, *withSpeed)
		}
	} else {
		job, err = cli.StartProbe(ctx, ruleIDs, *fresh, *withSpeed)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s error: %s\n", cmdName, termutil.Sanitize(err.Error()))
		return 1
	}
	final, err := cli.WaitJob(ctx, job.JobID, func(s client.JobSnapshot) {
		if !asJSON {
			fmt.Fprintf(os.Stderr, "[%s] %d/%d %s\n", termutil.Sanitize(s.Phase), s.Done, s.Total, termutil.Sanitize(s.Message))
		}
	})
	if err != nil || final.Status != "completed" {
		fmt.Fprintf(os.Stderr, "%s failed: %s\n", cmdName, formatJobFailure(final, err))
		return 1
	}
	printJSON(final.Report)
	if isApply {
		if raw, merr := json.Marshal(final.Report); merr == nil {
			var out client.ApplyOutcome
			if uerr := json.Unmarshal(raw, &out); uerr == nil {
				return reportApplyOutcomeExitCode("apply", out)
			}
		}
		fmt.Fprintln(os.Stderr, "apply failed: invalid or missing apply outcome report")
		return 1
	}
	return 0
}

func runPreviewCommand(ctx context.Context, cli *client.Client, subArgs []string, asJSON bool) int {
	pfs := flag.NewFlagSet("preview", flag.ContinueOnError)
	fresh := pfs.Bool("fresh", false, "Bypass reuse window and run fresh probe measurements")
	withSpeed := pfs.Bool("speed", false, "Include HTTP download speed measurement")
	commit := pfs.Bool("commit", false, "Immediately commit the previewed hosts plan")
	reordered := reorderBoolFlagsFirst(subArgs, map[string]bool{
		"fresh":  true,
		"speed":  true,
		"commit": true,
	})
	if err := pfs.Parse(reordered); err != nil {
		return 2
	}
	ruleIDs, rerr := parsePositionalRuleIDs("preview", pfs.Args())
	if rerr != nil {
		fmt.Fprintf(os.Stderr, "%v\n", rerr)
		return 2
	}

	job, err := cli.StartPreview(ctx, ruleIDs, *fresh, *withSpeed)
	if err != nil {
		fmt.Fprintf(os.Stderr, "preview error: %s\n", termutil.Sanitize(err.Error()))
		return 1
	}
	final, err := cli.WaitJob(ctx, job.JobID, func(s client.JobSnapshot) {
		if !asJSON {
			fmt.Fprintf(os.Stderr, "[%s] %d/%d %s\n", termutil.Sanitize(s.Phase), s.Done, s.Total, termutil.Sanitize(s.Message))
		}
	})
	if err != nil || final.Status != "completed" {
		fmt.Fprintf(os.Stderr, "preview failed: %s\n", formatJobFailure(final, err))
		return 1
	}

	var plan client.ApplyPlan
	if raw, merr := json.Marshal(final.Report); merr == nil {
		_ = json.Unmarshal(raw, &plan)
	}

	if !*commit {
		if asJSON {
			if final.Report != nil {
				printJSON(final.Report)
			} else {
				printJSON(plan)
			}
			return 0
		}
		fmt.Printf("Preview Plan : %s (mode=%s, entries=%d)\n",
			termutil.Sanitize(plan.PlanID), termutil.Sanitize(plan.Mode), len(plan.Entries))
		fmt.Printf("Summary      : +%d added, ~%d replaced, -%d removed, =%d unchanged\n",
			plan.Summary.Added, plan.Summary.Replaced, plan.Summary.Removed, plan.Summary.Unchanged)
		for _, w := range plan.Warnings {
			if sw := termutil.Sanitize(w); sw != "" {
				fmt.Printf("Warning      : %s\n", sw)
			}
		}
		for _, ch := range plan.Changes {
			switch strings.ToLower(strings.TrimSpace(ch.Action)) {
			case "add":
				fmt.Printf("  + %-36s %s\n", termutil.Sanitize(ch.Domain), termutil.Sanitize(ch.NewIP))
			case "replace", "update":
				fmt.Printf("  ~ %-36s %s -> %s\n", termutil.Sanitize(ch.Domain), termutil.Sanitize(ch.OldIP), termutil.Sanitize(ch.NewIP))
			case "remove", "delete":
				fmt.Printf("  - %-36s %s\n", termutil.Sanitize(ch.Domain), termutil.Sanitize(ch.OldIP))
			default:
				fmt.Printf("  = %-36s %s\n", termutil.Sanitize(ch.Domain), termutil.Sanitize(ch.NewIP))
			}
		}
		return 0
	}

	if strings.TrimSpace(plan.PlanID) == "" {
		fmt.Fprintln(os.Stderr, "preview commit failed: preview report missing planId")
		return 1
	}
	out, err := cli.CommitPreview(ctx, plan.PlanID)
	if err != nil {
		fmt.Fprintf(os.Stderr, "preview commit error: %s\n", termutil.Sanitize(err.Error()))
		return 1
	}
	if asJSON {
		printJSON(out)
	} else {
		fmt.Printf("Committed preview plan %s (entries=%d, DNS flush=%s)\n",
			termutil.Sanitize(plan.PlanID), out.EntryCount, termutil.Sanitize(out.Flush.Status))
	}
	return reportApplyOutcomeExitCode("preview commit", out)
}

var supportedConfigSetKeys = []string{
	"proxyListen",
	"proxyHttpListen",
	"loopbackIP",
	"preferFamily",
	"refreshOnStartup",
	"logMaxFileMB",
	"logMaxBackups",
	"proxyResponseHeaderTimeoutSec",
	"dnsServerEnabled",
	"dnsServerListen",
}

func extractSafeCoreConfigValues(snap client.Snapshot) map[string]any {
	nestedString := func(section, key, fallback string) string {
		if sec, ok := snap.Config[section].(map[string]any); ok {
			if v, ok := sec[key].(string); ok && strings.TrimSpace(v) != "" {
				return strings.TrimSpace(v)
			}
		}
		return strings.TrimSpace(fallback)
	}
	nestedBool := func(section, key string, fallback bool) bool {
		if sec, ok := snap.Config[section].(map[string]any); ok {
			if v, ok := sec[key].(bool); ok {
				return v
			}
		}
		return fallback
	}
	nestedInt := func(section, key string, fallback int) int {
		if sec, ok := snap.Config[section].(map[string]any); ok {
			switch v := sec[key].(type) {
			case float64:
				return int(v)
			case int:
				return v
			case int64:
				return int(v)
			}
		}
		return fallback
	}

	return map[string]any{
		"proxyListen":                   nestedString("proxy", "listen", snap.Proxy.Listen),
		"proxyHttpListen":               nestedString("proxy", "httpListen", snap.Proxy.HTTPListen),
		"loopbackIP":                    nestedString("hosts", "loopbackIP", snap.Hosts.LoopbackIP),
		"preferFamily":                  nestedString("probe", "preferFamily", "dual"),
		"refreshOnStartup":              nestedBool("scheduler", "refreshOnStartup", snap.Scheduler.RefreshOnStartup),
		"logMaxFileMB":                  nestedInt("logging", "maxFileMB", snap.Logging.MaxFileMB),
		"logMaxBackups":                 nestedInt("logging", "maxBackups", snap.Logging.MaxBackups),
		"proxyResponseHeaderTimeoutSec": nestedInt("proxy", "responseHeaderTimeoutSec", 0),
		"dnsServerEnabled":              nestedBool("dnsServer", "enabled", snap.DNSServer.Enabled),
		"dnsServerListen":               nestedString("dnsServer", "listen", snap.DNSServer.Listen),
	}
}

func buildConfigSetPatch(rawKey, rawVal string) (canonicalKey string, parsedVal any, patchFields map[string]any, err error) {
	keyLow := strings.ToLower(strings.TrimSpace(rawKey))
	val := strings.TrimSpace(rawVal)
	switch keyLow {
	case "proxylisten":
		if verr := coremgr.ValidateLoopbackListen(val); verr != nil {
			return "", nil, nil, fmt.Errorf("invalid proxyListen %q: must be a valid loopback host:port (127.0.0.1, ::1, or localhost)", rawVal)
		}
		return "proxyListen", val, map[string]any{"proxyListen": val}, nil

	case "proxyhttplisten":
		switch strings.ToLower(val) {
		case "off", "none", "no", "disable", "disabled", "-":
			return "proxyHttpListen", "off", map[string]any{"proxyHttpListen": "off"}, nil
		}
		if verr := coremgr.ValidateLoopbackListen(val); verr != nil {
			return "", nil, nil, fmt.Errorf("invalid proxyHttpListen %q: use off or a valid loopback host:port (127.0.0.1, ::1, or localhost)", rawVal)
		}
		return "proxyHttpListen", val, map[string]any{"proxyHttpListen": val}, nil

	case "loopbackip":
		addr, perr := netip.ParseAddr(val)
		if perr != nil || !addr.IsLoopback() {
			return "", nil, nil, fmt.Errorf("invalid loopbackIP %q: must be a loopback IP (e.g. 127.0.0.1 or ::1)", rawVal)
		}
		norm := addr.String()
		return "loopbackIP", norm, map[string]any{"loopbackIP": norm}, nil

	case "preferfamily":
		fam := strings.ToLower(val)
		switch fam {
		case "dual", "ipv4", "ipv6", "ipv4_only", "ipv6_only":
		default:
			return "", nil, nil, fmt.Errorf("invalid preferFamily %q (use dual|ipv4|ipv6|ipv4_only|ipv6_only)", rawVal)
		}
		return "preferFamily", fam, map[string]any{"preferFamily": fam}, nil

	case "refreshonstartup":
		b, berr := parseBoolStrict("refreshOnStartup", val)
		if berr != nil {
			return "", nil, nil, berr
		}
		return "refreshOnStartup", b, map[string]any{"refreshOnStartup": b}, nil

	case "logmaxfilemb":
		n, perr := strconv.Atoi(val)
		if perr != nil || n < 0 || n > 100 {
			return "", nil, nil, fmt.Errorf("invalid logMaxFileMB %q (use 0 for default or 1-100)", rawVal)
		}
		return "logMaxFileMB", n, map[string]any{"logMaxFileMB": n}, nil

	case "logmaxbackups":
		n, perr := strconv.Atoi(val)
		if perr != nil || n < 0 || n > 20 {
			return "", nil, nil, fmt.Errorf("invalid logMaxBackups %q (use 0 for default or 1-20)", rawVal)
		}
		return "logMaxBackups", n, map[string]any{"logMaxBackups": n}, nil

	case "proxyresponseheadertimeoutsec":
		n, perr := strconv.Atoi(val)
		if perr != nil || n < 0 || n > 3600 {
			return "", nil, nil, fmt.Errorf("invalid proxyResponseHeaderTimeoutSec %q (use 0-3600)", rawVal)
		}
		return "proxyResponseHeaderTimeoutSec", n, map[string]any{"proxyResponseHeaderTimeoutSec": n}, nil

	case "dnsserverenabled":
		b, berr := parseBoolStrict("dnsServerEnabled", val)
		if berr != nil {
			return "", nil, nil, berr
		}
		return "dnsServerEnabled", b, map[string]any{"dnsServer": map[string]any{"enabled": b}}, nil

	case "dnsserverlisten":
		if verr := coremgr.ValidateLoopbackListen(val); verr != nil {
			return "", nil, nil, fmt.Errorf("invalid dnsServerListen %q: must be a valid loopback host:port (127.0.0.1, ::1, or localhost)", rawVal)
		}
		return "dnsServerListen", val, map[string]any{"dnsServer": map[string]any{"listen": val}}, nil

	default:
		return "", nil, nil, fmt.Errorf("unsupported config key %q (supported: %s)", rawKey, strings.Join(supportedConfigSetKeys, ", "))
	}
}

func runConfigCommand(ctx context.Context, cli *client.Client, args []string, asJSON bool) int {
	action := "show"
	var rest []string
	if len(args) > 0 {
		action = strings.ToLower(strings.TrimSpace(args[0]))
		rest = args[1:]
	}
	switch action {
	case "show", "get":
		if len(rest) > 0 {
			fmt.Fprintf(os.Stderr, "unexpected config show arguments: %v\n", rest)
			return 2
		}
		snap, err := cli.Snapshot(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "config show error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		vals := extractSafeCoreConfigValues(snap)
		if asJSON {
			out := map[string]any{
				"configVersion": snap.ConfigVersion,
				"config":        snap.Config,
			}
			for _, k := range supportedConfigSetKeys {
				out[k] = vals[k]
			}
			printJSON(out)
			return 0
		}
		fmt.Printf("Config Version : %d\n", snap.ConfigVersion)
		for _, k := range supportedConfigSetKeys {
			fmt.Printf("  %-30s = %v\n", k, termutil.Sanitize(fmt.Sprintf("%v", vals[k])))
		}
		return 0

	case "set":
		if len(rest) != 2 {
			fmt.Fprintf(os.Stderr, "usage: nhctl config set <key> <value>\n  keys: %s\n", strings.Join(supportedConfigSetKeys, ", "))
			return 2
		}
		canonKey, parsedVal, fields, berr := buildConfigSetPatch(rest[0], rest[1])
		if berr != nil {
			fmt.Fprintf(os.Stderr, "config set error: %s\n", termutil.Sanitize(berr.Error()))
			return 2
		}
		snap, err := cli.Snapshot(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "config set error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		patch := map[string]any{"expectedVersion": snap.ConfigVersion}
		for k, v := range fields {
			patch[k] = v
		}
		if _, err := cli.PatchConfig(ctx, patch); err != nil {
			fmt.Fprintf(os.Stderr, "config set save error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		updated, uerr := cli.Snapshot(ctx)
		if asJSON {
			out := map[string]any{
				"key":   canonKey,
				"value": parsedVal,
			}
			if uerr == nil {
				out["configVersion"] = updated.ConfigVersion
				out["value"] = extractSafeCoreConfigValues(updated)[canonKey]
			}
			printJSON(out)
			return 0
		}
		displayVal := parsedVal
		if uerr == nil {
			displayVal = extractSafeCoreConfigValues(updated)[canonKey]
		}
		fmt.Printf("Updated config %s = %v\n", canonKey, termutil.Sanitize(fmt.Sprintf("%v", displayVal)))
		return 0

	default:
		fmt.Fprintf(os.Stderr, "unknown config action: %s (use show|set)\n", termutil.Sanitize(action))
		return 2
	}
}

func runRestoreCommand(ctx context.Context, cli *client.Client, subArgs []string) int {
	rfs := flag.NewFlagSet("restore", flag.ContinueOnError)
	fromBackupFlag := rfs.Bool("from-backup", false, "Restore hosts file from original backup")
	initialFlag := rfs.Bool("initial", false, "Restore initial pre-NetworkHelper hosts snapshot")
	if err := rfs.Parse(reorderBoolFlagsFirst(subArgs, map[string]bool{"from-backup": true, "initial": true})); err != nil {
		return 2
	}
	fromBackup := *fromBackupFlag
	if rfs.NArg() == 1 && strings.EqualFold(rfs.Arg(0), "backup") {
		fromBackup = true
	} else if rfs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "unexpected restore arguments: %v\n", rfs.Args())
		return 2
	}
	var (
		out client.ApplyOutcome
		err error
	)
	if *initialFlag {
		out, err = cli.RestoreHostsWithOptions(ctx, client.RestoreRequest{
			FromBackup:     fromBackup,
			RestoreInitial: true,
		})
	} else {
		out, err = cli.RestoreHosts(ctx, fromBackup)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "restore error: %s\n", termutil.Sanitize(err.Error()))
		return 1
	}
	printJSON(out)
	return reportApplyOutcomeExitCode("restore", out)
}

func appendHostsRawLine(existing, ip, domain string) string {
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

func runHostsCommand(ctx context.Context, cli *client.Client, args []string, asJSON bool) int {
	action := "status"
	var rest []string
	if len(args) > 0 {
		action = strings.ToLower(args[0])
		rest = args[1:]
	}
	switch action {
	case "status":
		if len(rest) > 0 {
			fmt.Fprintf(os.Stderr, "unexpected hosts status arguments: %v\n", rest)
			return 2
		}
		snap, err := cli.Snapshot(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "hosts status error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(snap.Hosts)
			return 0
		}
		fmt.Printf("Path     : %s\nWritable : %v\nMode     : %s\nDigest   : %s\nEntries  : %d\n",
			termutil.Sanitize(snap.Hosts.Path), snap.Hosts.Writable, termutil.Sanitize(snap.Hosts.Mode),
			termutil.Sanitize(snap.Hosts.Digest), snap.Hosts.EntryCount)
		return 0

	case "raw":
		if len(rest) > 0 {
			fmt.Fprintf(os.Stderr, "unexpected hosts raw arguments: %v\n", rest)
			return 2
		}
		doc, err := cli.HostsRaw(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "hosts raw error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(doc)
			return 0
		}
		writeRawOrSanitizedStdout([]byte(doc.Content))
		return 0

	case "set-raw":
		fs := flag.NewFlagSet("hosts set-raw", flag.ContinueOnError)
		filePath := fs.String("file", "", "Local file path containing raw hosts content (required)")
		expectedDigest := fs.String("expected-digest", "", "Optional expected SHA-256 hosts digest for optimistic concurrency")
		createBackup := fs.Bool("backup", true, "Create automatic hosts backup before writing")
		flushDNS := fs.Bool("flush-dns", true, "Flush OS DNS cache after writing")
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		if fs.NArg() > 0 {
			fmt.Fprintf(os.Stderr, "unexpected hosts set-raw arguments: %v\n", fs.Args())
			return 2
		}
		fp := strings.TrimSpace(*filePath)
		if fp == "" {
			fmt.Fprintln(os.Stderr, "usage: nhctl hosts set-raw --file <path> [--expected-digest <hex>] [--backup=true] [--flush-dns=true]")
			return 2
		}
		raw, rerr := safefs.ReadBoundedRegularFile(fp, maxHostsRawFileBytes)
		if rerr != nil {
			fmt.Fprintf(os.Stderr, "hosts set-raw read error: %s\n", termutil.Sanitize(rerr.Error()))
			return 1
		}
		digest := strings.TrimSpace(*expectedDigest)
		if digest == "" {
			doc, derr := cli.HostsRaw(ctx)
			if derr != nil {
				fmt.Fprintf(os.Stderr, "hosts set-raw digest fetch error: %s\n", termutil.Sanitize(derr.Error()))
				return 1
			}
			digest = strings.TrimSpace(doc.Digest)
		}
		backupVal := *createBackup
		flushVal := *flushDNS
		out, err := cli.WriteHostsRaw(ctx, client.HostsRawWriteRequest{
			Content:        string(raw),
			ExpectedDigest: digest,
			CreateBackup:   &backupVal,
			FlushDNS:       &flushVal,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "hosts set-raw error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(out)
		} else if out.HostsCommitted {
			fmt.Printf("Saved raw hosts (%d B, entries=%d, DNS flush=%s)\n", len(raw), out.EntryCount, termutil.Sanitize(out.Flush.Status))
		}
		return reportApplyOutcomeExitCode("hosts set-raw", out)

	case "add":
		if len(rest) != 2 {
			fmt.Fprintln(os.Stderr, "usage: nhctl hosts add <ip> <domain>")
			return 2
		}
		ipStr := strings.TrimSpace(rest[0])
		domain := strings.TrimSpace(rest[1])
		addr, perr := netip.ParseAddr(ipStr)
		if perr != nil {
			fmt.Fprintf(os.Stderr, "invalid IP address %q\n", termutil.Sanitize(ipStr))
			return 2
		}
		if !client.IsValidHostsHostname(domain) {
			fmt.Fprintf(os.Stderr, "invalid domain %q\n", termutil.Sanitize(domain))
			return 2
		}
		doc, err := cli.HostsRaw(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "hosts add read error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		nextContent := appendHostsRawLine(doc.Content, addr.String(), domain)
		backupVal := true
		flushVal := true
		out, err := cli.WriteHostsRaw(ctx, client.HostsRawWriteRequest{
			Content:        nextContent,
			ExpectedDigest: doc.Digest,
			CreateBackup:   &backupVal,
			FlushDNS:       &flushVal,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "hosts add write error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(out)
		} else if out.HostsCommitted {
			fmt.Printf("Added manual hosts entry: %s %s (DNS flush=%s)\n", termutil.Sanitize(addr.String()), termutil.Sanitize(domain), termutil.Sanitize(out.Flush.Status))
		}
		return reportApplyOutcomeExitCode("hosts add", out)

	case "flush":
		if len(rest) > 0 {
			fmt.Fprintf(os.Stderr, "unexpected hosts flush arguments: %v\n", rest)
			return 2
		}
		res, err := cli.FlushHosts(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "hosts flush error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(res)
		} else {
			fmt.Printf("DNS flush: status=%s (attempts=%d, successes=%d)\n", termutil.Sanitize(res.Status), res.Attempts, res.Successes)
			if res.Error != "" {
				fmt.Fprintf(os.Stderr, "DNS flush error: %s\n", termutil.Sanitize(res.Error))
			}
		}
		if strings.EqualFold(strings.TrimSpace(res.Status), "failed") {
			return 1
		}
		return 0

	case "apply":
		return runProbeOrApplyCommand(ctx, cli, true, rest, asJSON)

	case "restore":
		return runRestoreCommand(ctx, cli, rest)

	case "backup", "backups":
		return runBackupsCommand(ctx, cli, rest, asJSON)

	default:
		fmt.Fprintf(os.Stderr, "unknown hosts action: %s (use status|raw|set-raw|add|flush|apply|restore|backup)\n", termutil.Sanitize(action))
		return 2
	}
}

func showHostsBackup(ctx context.Context, cli *client.Client, backupID string, asJSON bool) int {
	id := strings.TrimSpace(backupID)
	if id == "" {
		fmt.Fprintln(os.Stderr, "usage: nhctl backups show <backupId>")
		return 2
	}
	doc, err := cli.GetHostsBackup(ctx, id)
	if err != nil {
		fmt.Fprintf(os.Stderr, "backups show error: %s\n", termutil.Sanitize(err.Error()))
		return 1
	}
	if asJSON {
		printJSON(doc)
		return 0
	}
	writeRawOrSanitizedStdout([]byte(doc.Content))
	return 0
}

func runBackupsCommand(ctx context.Context, cli *client.Client, args []string, asJSON bool) int {
	action := "list"
	var rest []string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		action = strings.ToLower(args[0])
		rest = args[1:]
	} else {
		rest = args
	}
	switch action {
	case "list", "ls":
		if len(rest) > 0 {
			bfs := flag.NewFlagSet("backups", flag.ContinueOnError)
			showID := bfs.String("show", "", "Show raw content of a specific hosts backup ID")
			if err := bfs.Parse(rest); err != nil {
				return 2
			}
			if bfs.NArg() > 0 {
				fmt.Fprintf(os.Stderr, "unexpected backups list arguments: %v\n", bfs.Args())
				return 2
			}
			if strings.TrimSpace(*showID) != "" {
				return showHostsBackup(ctx, cli, *showID, asJSON)
			}
		}
		list, err := cli.HostsBackups(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "backups list error: %s\n", termutil.Sanitize(err.Error()))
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
			fmt.Printf("%-28s  %6d B  %s\n", termutil.Sanitize(b.ID), b.SizeBytes, b.CreatedAt.Format("2006-01-02 15:04:05"))
		}
		return 0
	case "show", "get":
		if len(rest) != 1 {
			fmt.Fprintln(os.Stderr, "usage: nhctl backups show <backupId>")
			return 2
		}
		return showHostsBackup(ctx, cli, rest[0], asJSON)
	case "restore":
		if len(rest) != 1 {
			fmt.Fprintln(os.Stderr, "usage: nhctl backups restore <backupId>")
			return 2
		}
		out, err := cli.RestoreBackupByID(ctx, rest[0])
		if err != nil {
			fmt.Fprintf(os.Stderr, "backups restore error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		printJSON(out)
		return reportApplyOutcomeExitCode("backups restore", out)
	default:
		fmt.Fprintf(os.Stderr, "unknown backups action: %s (use list|show|restore)\n", termutil.Sanitize(action))
		return 2
	}
}

func runAuditCommand(ctx context.Context, cli *client.Client, subArgs []string, asJSON bool) int {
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
		fmt.Fprintf(os.Stderr, "audit error: %s\n", termutil.Sanitize(err.Error()))
		return 1
	}
	if asJSON {
		printJSON(entries)
		return 0
	}
	if len(entries) == 0 {
		fmt.Println("No audit entries recorded.")
		return 0
	}
	for _, e := range entries {
		fmt.Printf("%s [%-8s] %-16s actor=%-8s %s\n",
			e.Timestamp.Format("2006-01-02 15:04:05"),
			termutil.Sanitize(e.Outcome),
			termutil.Sanitize(e.Action),
			termutil.Sanitize(e.Actor),
			termutil.Sanitize(e.Detail))
	}
	return 0
}

func runJobsCommand(ctx context.Context, cli *client.Client, subArgs []string, asJSON bool) int {
	jfs := flag.NewFlagSet("jobs", flag.ContinueOnError)
	jobID := jfs.String("id", "", "Inspect a specific job by ID")
	cancelID := jfs.String("cancel", "", "Cancel a running job by ID")
	if err := jfs.Parse(subArgs); err != nil {
		return 2
	}
	if jfs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "unexpected jobs arguments: %v\n", jfs.Args())
		return 2
	}
	if strings.TrimSpace(*jobID) != "" && strings.TrimSpace(*cancelID) != "" {
		fmt.Fprintln(os.Stderr, "jobs error: --id and --cancel are mutually exclusive")
		return 2
	}
	if cid := strings.TrimSpace(*cancelID); cid != "" {
		snap, err := cli.CancelJob(ctx, cid)
		if err != nil {
			fmt.Fprintf(os.Stderr, "jobs cancel error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		printJSON(snap)
		return 0
	}
	if id := strings.TrimSpace(*jobID); id != "" {
		snap, err := cli.GetJob(ctx, id)
		if err != nil {
			fmt.Fprintf(os.Stderr, "jobs get error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		printJSON(snap)
		return 0
	}
	jobs, err := cli.ListJobs(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "jobs list error: %s\n", termutil.Sanitize(err.Error()))
		return 1
	}
	if asJSON {
		printJSON(jobs)
		return 0
	}
	if len(jobs) == 0 {
		fmt.Println("No recent jobs.")
		return 0
	}
	for _, j := range jobs {
		fmt.Printf("%-24s [%-9s] %-10s %d/%d  %s\n",
			termutil.Sanitize(j.JobID),
			termutil.Sanitize(j.Status),
			termutil.Sanitize(j.Kind),
			j.Done, j.Total,
			termutil.Sanitize(j.Message))
	}
	return 0
}

func runMetricsCommand(ctx context.Context, cli *client.Client, subArgs []string) int {
	if len(subArgs) > 0 {
		fmt.Fprintf(os.Stderr, "unexpected metrics arguments: %v\n", subArgs)
		return 2
	}
	raw, err := cli.Metrics(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "metrics error: %s\n", termutil.Sanitize(err.Error()))
		return 1
	}
	writeRawOrSanitizedStdout([]byte(raw))
	return 0
}

func runDNSCommand(ctx context.Context, cli *client.Client, args []string, asJSON bool) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: nhctl dns <resolve <domain> [--fresh] | cache clear>")
		return 2
	}
	action := strings.ToLower(strings.TrimSpace(args[0]))
	rest := args[1:]
	switch action {
	case "resolve":
		dfs := flag.NewFlagSet("dns resolve", flag.ContinueOnError)
		fresh := dfs.Bool("fresh", false, "Bypass DNS cache")
		if err := dfs.Parse(reorderBoolFlagsFirst(rest, map[string]bool{"fresh": true})); err != nil {
			return 2
		}
		if dfs.NArg() != 1 || strings.TrimSpace(dfs.Arg(0)) == "" {
			fmt.Fprintln(os.Stderr, "usage: nhctl dns resolve <domain> [--fresh]")
			return 2
		}
		res, err := cli.ResolveDNS(ctx, dfs.Arg(0), *fresh)
		if err != nil {
			fmt.Fprintf(os.Stderr, "dns resolve error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(res)
			return 0
		}
		fmt.Printf("Domain   : %s\n", termutil.Sanitize(res.Domain))
		fmt.Printf("Duration : %d ms (systemFallback=%v)\n", res.DurationMs, res.SystemFallback)
		if len(res.IPs) == 0 {
			fmt.Println("IPs      : (none)")
		} else {
			fmt.Printf("IPs      : %s\n", termutil.Sanitize(strings.Join(res.IPs, ", ")))
		}
		return 0
	case "cache":
		if len(rest) != 1 || !strings.EqualFold(strings.TrimSpace(rest[0]), "clear") {
			fmt.Fprintln(os.Stderr, "usage: nhctl dns cache clear")
			return 2
		}
		if err := cli.ClearDNSCache(ctx); err != nil {
			fmt.Fprintf(os.Stderr, "dns cache clear error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(map[string]any{"cleared": true})
		} else {
			fmt.Println("DNS cache cleared.")
		}
		return 0
	default:
		fmt.Fprintf(os.Stderr, "unknown dns action: %s (use resolve|cache)\n", termutil.Sanitize(action))
		return 2
	}
}

func runStateCommand(ctx context.Context, cli *client.Client, args []string, asJSON bool) int {
	if len(args) == 0 || !strings.EqualFold(strings.TrimSpace(args[0]), "reset") {
		fmt.Fprintln(os.Stderr, "usage: nhctl state reset [--yes]")
		return 2
	}
	sfs := flag.NewFlagSet("state reset", flag.ContinueOnError)
	var yes bool
	sfs.BoolVar(&yes, "yes", false, "Confirm state reset without interactive prompt")
	sfs.BoolVar(&yes, "y", false, "Shorthand for --yes")
	if err := sfs.Parse(args[1:]); err != nil {
		return 2
	}
	if sfs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "unexpected state reset arguments: %v\n", sfs.Args())
		return 2
	}
	if !yes {
		if asJSON {
			fmt.Fprintln(os.Stderr, "state reset error: --yes is required when using --json")
			return 2
		}
		fmt.Print("Reset Core runtime state (state.json will be backed up and cleared)? [y/N]: ")
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		ans := strings.ToLower(strings.TrimSpace(line))
		if ans != "y" && ans != "yes" {
			fmt.Println("State reset canceled.")
			return 0
		}
	}
	res, err := cli.ResetState(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "state reset error: %s\n", termutil.Sanitize(err.Error()))
		return 1
	}
	if asJSON {
		printJSON(res)
		return 0
	}
	if res.BackupPath != "" {
		fmt.Printf("State reset complete (backup: %s).\n", termutil.Sanitize(res.BackupPath))
	} else {
		fmt.Println("State reset complete.")
	}
	return 0
}
