package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/Codfish789/NetworkHelper-TUI/internal/buildinfo"
	"github.com/Codfish789/NetworkHelper-TUI/internal/client"
	"github.com/Codfish789/NetworkHelper-TUI/internal/i18n"
	"github.com/Codfish789/NetworkHelper-TUI/internal/safefs"
	"github.com/Codfish789/NetworkHelper-TUI/internal/termutil"
	"github.com/Codfish789/NetworkHelper-TUI/internal/tui"
	"github.com/Codfish789/NetworkHelper-TUI/internal/webui"
)

const (
	maxSecretFileBytes   = 16 * 1024
	maxRuleImportBytes   = 2 * 1024 * 1024
	maxHostsRawFileBytes = 4 * 1024 * 1024
)

func main() {
	os.Exit(run(os.Args[1:]))
}

var stdoutIsTerminalFn = func() bool {
	return termutil.IsTerminal(os.Stdout)
}

func writeRawOrSanitizedStdout(raw []byte) {
	if stdoutIsTerminalFn() {
		_, _ = os.Stdout.WriteString(termutil.SanitizeMultiline(string(raw)))
		return
	}
	_, _ = os.Stdout.Write(raw)
}

func readSecretFromFileOrEnv(path, envName string) (string, error) {
	if p := strings.TrimSpace(path); p != "" {
		raw, err := safefs.ReadBoundedPrivateFile(p, maxSecretFileBytes)
		if err != nil {
			return "", fmt.Errorf("read secret file %s: %w", p, err)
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

func isWebUIOrTUICommand(cmd string, subArgs []string) bool {
	switch cmd {
	case "webui", "ui":
		if len(subArgs) > 0 {
			switch strings.ToLower(strings.TrimSpace(subArgs[0])) {
			case "service", "config", "tls-init":
				return false
			}
		}
		return true
	case "tui", "i":
		return true
	default:
		return false
	}
}

func loadWebUIConfigs(g globalOpts, seen map[string]bool) (persisted webui.Config, effective webui.Config, cfgPath string, err error) {
	if strings.TrimSpace(g.dataDir) != "" {
		cfgPath = filepath.Join(g.dataDir, "webui.json")
	}
	persisted, err = webui.LoadConfig(cfgPath)
	if err != nil {
		return webui.DefaultConfig(), webui.DefaultConfig(), cfgPath, fmt.Errorf("WebUI config error (%s): %w", cfgPath, err)
	}
	effective = persisted
	if seen["webui-listen"] {
		effective.Listen = g.webuiListen
	}
	if seen["webui-base-path"] {
		bp, berr := webui.ValidateBasePath(g.webuiBasePath)
		if berr != nil {
			return persisted, effective, cfgPath, fmt.Errorf("flag error: invalid --webui-base-path %q: %w", g.webuiBasePath, berr)
		}
		effective.BasePath = bp
	}
	if seen["allow-lan"] {
		effective.AllowLAN = g.allowLAN
	}
	if seen["webui-trust-proxy"] {
		effective.TrustProxy = g.webuiTrustProxy
	}
	if seen["webui-auth"] {
		effective.RequireAuth = g.webuiAuth
	}
	if seen["webui-tls-cert"] {
		effective.TLSCertFile = g.webuiTLSCert
	}
	if seen["webui-tls-key"] {
		effective.TLSKeyFile = g.webuiTLSKey
		if keyPath := strings.TrimSpace(g.webuiTLSKey); keyPath != "" {
			if kerr := safefs.CheckPrivateFile(keyPath); kerr != nil {
				return persisted, effective, cfgPath, fmt.Errorf("WebUI TLS key file %s: %w", keyPath, kerr)
			}
		}
	}
	tokenProvided := seen["webui-token-file"] || strings.TrimSpace(os.Getenv("NETWORKHELPER_WEBUI_TOKEN")) != ""
	if tokenProvided {
		if seen["webui-auth"] && !g.webuiAuth {
			return persisted, effective, cfgPath, errors.New("flag error: --webui-token-file / NETWORKHELPER_WEBUI_TOKEN cannot be combined with --webui-auth=false")
		}
		if !effective.RequireAuth {
			return persisted, effective, cfgPath, errors.New("flag error: --webui-token-file / NETWORKHELPER_WEBUI_TOKEN requires --webui-auth (or requireAuth: true in webui.json)")
		}
		tok, terr := readSecretFromFileOrEnv(g.webuiTokenFile, "NETWORKHELPER_WEBUI_TOKEN")
		if terr != nil {
			return persisted, effective, cfgPath, terr
		}
		if tok != "" {
			effective.Token = tok
		}
	}
	return persisted, effective, cfgPath, nil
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
		if g.asJSON {
			printJSON(map[string]any{
				"version":         buildinfo.Version,
				"protocolVersion": buildinfo.ExpectedProtocolVersion,
				"commit":          buildinfo.Commit,
				"buildDate":       buildinfo.BuildDate,
				"os":              runtime.GOOS,
				"arch":            runtime.GOARCH,
			})
			return 0
		}
		fmt.Printf("nhctl %s (protocol v%s, commit %s, built %s, %s/%s)\n",
			buildinfo.Version, buildinfo.ExpectedProtocolVersion, buildinfo.Commit, buildinfo.BuildDate, runtime.GOOS, runtime.GOARCH)
		return 0
	}

	if parsed.cmd == "completion" {
		return runCompletionCommand(parsed.subArgs)
	}

	if g.timeout <= 0 {
		fmt.Fprintf(os.Stderr, "flag error: --timeout must be > 0 (got %s)\n", g.timeout)
		return 2
	}

	if strings.TrimSpace(g.coreURL) != "" {
		canonicalURL, uerr := client.ValidateCoreURL(g.coreURL, g.allowInsecureCoreURL)
		if uerr != nil {
			fmt.Fprintf(os.Stderr, "flag error: %v\n", uerr)
			return 2
		}
		g.coreURL = canonicalURL
	}

	coreSecret, err := readSecretFromFileOrEnv(g.secretFile, "NETWORKHELPER_SECRET")
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		return 2
	}

	cmd := parsed.cmd
	subArgs := parsed.subArgs

	var persistedWebCfg, effectiveWebCfg webui.Config
	var webCfgPath string
	if isWebUIOrTUICommand(cmd, subArgs) {
		var werr error
		persistedWebCfg, effectiveWebCfg, webCfgPath, werr = loadWebUIConfigs(g, seen)
		if werr != nil {
			fmt.Fprintf(os.Stderr, "%v\n", werr)
			return 2
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	prov := client.NewProvider(client.Config{
		HTTPURL:                 g.coreURL,
		IPCPath:                 g.coreIPC,
		Secret:                  coreSecret,
		DataDir:                 g.dataDir,
		Language:                string(lang),
		Timeout:                 g.timeout,
		AllowInsecureRemoteHTTP: g.allowInsecureCoreURL,
	})
	defer prov.Close()
	cli := prov.Current()

	switch cmd {
	case "tui", "i":
		if len(subArgs) > 0 {
			fmt.Fprintf(os.Stderr, "unexpected tui arguments: %v\n", subArgs)
			return 2
		}
		sess, hooks, onPersistChange, persistStatusFn := initCoreSession(ctx, prov, g, seen["core-url"], persistedWebCfg.PersistCore)
		defer sess.OnSessionExit(context.Background(), hooks)
		app := tui.New(tui.Options{
			ClientProvider:       prov,
			Lang:                 lang,
			CoreBinary:           g.coreBin,
			CoreIPC:              g.coreIPC,
			CoreIPCExplicit:      seen["core-ipc"],
			DataDir:              g.dataDir,
			DataDirExplicit:      seen["data-dir"],
			PersistCore:          persistedWebCfg.PersistCore,
			OnPersistCoreCommit:  onPersistChange,
			CorePersistStatusFn:  persistStatusFn,
			WebUIConfig:          &effectiveWebCfg,
			WebUIPersistedConfig: &persistedWebCfg,
			WebUIConfigPath:      webCfgPath,
		})
		if err := app.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
			fmt.Fprintf(os.Stderr, "TUI error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		return 0

	case "webui", "ui":
		if len(subArgs) > 0 {
			switch strings.ToLower(strings.TrimSpace(subArgs[0])) {
			case "service":
				return runWebUIServiceCommand(ctx, g, seen, subArgs[1:])
			case "config":
				return runWebUIConfigCommand(g, subArgs[1:])
			case "tls-init":
				return runWebUITLSInitCommand(g, subArgs[1:])
			default:
				fmt.Fprintf(os.Stderr, "unexpected webui arguments: %v\n", subArgs)
				return 2
			}
		}
		sess, hooks, onPersistChange, persistStatusFn := initCoreSession(ctx, prov, g, seen["core-url"], persistedWebCfg.PersistCore)
		defer sess.OnSessionExit(context.Background(), hooks)
		return runWebUICommand(ctx, prov, g, persistedWebCfg, effectiveWebCfg, webCfgPath, onPersistChange, persistStatusFn, subArgs)

	case "status":
		return runStatusCommand(ctx, cli, subArgs, g.asJSON)

	case "mode", "modes":
		return runModeCommand(ctx, cli, subArgs, g.asJSON)

	case "doctor":
		return runDoctorCommand(ctx, cli, subArgs, g.asJSON)

	case "diagnose", "diag":
		return runDiagnoseCommand(ctx, cli, subArgs, g.asJSON)

	case "history":
		return runHistoryCommand(ctx, cli, subArgs, g.asJSON)

	case "alerts", "alert":
		return runAlertsCommand(ctx, cli, subArgs, g.asJSON)

	case "health":
		return runHealthCommand(ctx, cli, subArgs, g.asJSON)

	case "logs", "log":
		return runLogsCommandWithProvider(ctx, prov, subArgs, g.asJSON)

	case "support-bundle":
		return runSupportBundleCommand(ctx, cli, subArgs)

	case "test", "probe":
		return runProbeOrApplyCommand(ctx, cli, false, subArgs, g.asJSON)

	case "preview":
		return runPreviewCommand(ctx, cli, subArgs, g.asJSON)

	case "apply":
		return runProbeOrApplyCommand(ctx, cli, true, subArgs, g.asJSON)

	case "config":
		return runConfigCommand(ctx, cli, subArgs, g.asJSON)

	case "restore":
		return runRestoreCommand(ctx, cli, subArgs, g.asJSON)

	case "hosts", "host":
		return runHostsCommand(ctx, cli, subArgs, g.asJSON)

	case "backups", "backup":
		return runBackupsCommand(ctx, cli, subArgs, g.asJSON)

	case "audit":
		return runAuditCommand(ctx, cli, subArgs, g.asJSON)

	case "rules", "rule":
		return runRulesCommand(ctx, cli, subArgs, g.asJSON)

	case "sub", "subs", "subscription", "subscriptions":
		return runSubCommand(ctx, cli, subArgs, g.asJSON)

	case "proxy":
		return runProxyCommand(ctx, cli, subArgs, g.asJSON)

	case "redirect":
		return runRedirectCommand(ctx, cli, subArgs, g.asJSON)

	case "resolvers", "resolver":
		return runResolversCommand(ctx, cli, subArgs, g.asJSON)

	case "dns":
		return runDNSCommand(ctx, cli, subArgs, g.asJSON)

	case "net", "network", "iface", "interfaces":
		return runNetCommand(ctx, cli, subArgs, g.asJSON)

	case "jobs", "job":
		return runJobsCommand(ctx, cli, subArgs, g.asJSON)

	case "metrics":
		return runMetricsCommand(ctx, cli, subArgs)

	case "state":
		return runStateCommand(ctx, cli, subArgs, g.asJSON)

	case "scheduler", "sched":
		return runSchedulerCommand(ctx, cli, subArgs, g.asJSON)

	case "cf", "cloudflare":
		return runCloudflareCommand(ctx, cli, subArgs, g.asJSON)

	case "ip-update", "ipupdate":
		return runIPUpdateCommand(ctx, cli, subArgs, g.asJSON)

	case "speed-test", "speedtest":
		return runSpeedTestCommand(ctx, cli, subArgs, g.asJSON)

	case "ca":
		return runCACommand(ctx, cli, subArgs, g.asJSON)

	case "service":
		return runServiceCommand(ctx, g, seen, subArgs)

	case "core":
		return runCoreCommand(ctx, prov, g, subArgs)

	case "update", "updates":
		return runUpdateCommand(ctx, subArgs, g.asJSON)

	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n", termutil.Sanitize(cmd))
		printUsage(lang)
		return 2
	}
}

func formatJobFailure(final client.JobSnapshot, err error) string {
	var parts []string
	if final.Status != "" {
		parts = append(parts, "status="+termutil.Sanitize(final.Status))
	}
	if final.Error != nil {
		parts = append(parts, termutil.Sanitize(final.Error.Error()))
	} else if final.Message != "" {
		parts = append(parts, termutil.Sanitize(final.Message))
	}
	if err != nil {
		parts = append(parts, termutil.Sanitize(err.Error()))
	}
	if len(parts) == 0 {
		return "unknown failure"
	}
	return strings.Join(parts, "; ")
}

func escapeTerminalUnsafeJSON(raw []byte) []byte {
	var out bytes.Buffer
	out.Grow(len(raw))
	for i := 0; i < len(raw); {
		if raw[i] < 0x7f {
			out.WriteByte(raw[i])
			i++
			continue
		}
		r, size := utf8.DecodeRune(raw[i:])
		if r == 0x7f ||
			(r >= 0x80 && r <= 0x9f) ||
			(r >= 0x202a && r <= 0x202e) ||
			(r >= 0x2066 && r <= 0x2069) {
			fmt.Fprintf(&out, "\\u%04x", r)
		} else {
			out.Write(raw[i : i+size])
		}
		i += size
	}
	return out.Bytes()
}

func printJSON(v any) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return
	}
	_, _ = os.Stdout.Write(escapeTerminalUnsafeJSON(buf.Bytes()))
}

func printJSONLine(v any) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	if err := enc.Encode(v); err != nil {
		return
	}
	_, _ = os.Stdout.Write(escapeTerminalUnsafeJSON(buf.Bytes()))
}

func printUsage(lang i18n.Lang) {
	fmt.Println(i18n.T(lang, "cli_usage"))
}
