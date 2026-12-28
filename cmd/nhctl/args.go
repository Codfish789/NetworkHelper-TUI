package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/Codfish789/NetworkHelper-TUI/internal/coremgr"
	"github.com/Codfish789/NetworkHelper-TUI/internal/webui"
)

type globalOpts struct {
	coreURL              string
	allowInsecureCoreURL bool
	coreIPC              string
	secretFile           string
	dataDir              string
	coreBin              string
	lang                 string
	timeout              time.Duration
	asJSON               bool
	webuiListen          string
	webuiBasePath        string
	allowLAN             bool
	webuiTrustProxy      bool
	webuiAuth            bool
	webuiTokenFile       string
	webuiTLSCert         string
	webuiTLSKey          string
}

var globalBoolFlags = map[string]bool{
	"json":                    true,
	"allow-lan":               true,
	"webui-trust-proxy":       true,
	"webui-auth":              true,
	"allow-insecure-core-url": true,
}

var globalValueFlags = map[string]bool{
	"core-url":         true,
	"core-ipc":         true,
	"secret-file":      true,
	"data-dir":         true,
	"core-bin":         true,
	"lang":             true,
	"timeout":          true,
	"webui-listen":     true,
	"webui-base-path":  true,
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

func canonicalCommandName(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "modes":
		return "mode"
	case "subs", "subscription", "subscriptions":
		return "sub"
	case "ipupdate":
		return "ip-update"
	case "speedtest":
		return "speed-test"
	case "host":
		return "hosts"
	case "backup":
		return "backups"
	case "rule":
		return "rules"
	case "sched":
		return "scheduler"
	case "log":
		return "logs"
	case "cloudflare":
		return "cf"
	case "probe":
		return "test"
	case "ui":
		return "webui"
	case "i":
		return "tui"
	case "updates":
		return "update"
	case "resolver":
		return "resolvers"
	case "job":
		return "jobs"
	case "diag":
		return "diagnose"
	case "alert":
		return "alerts"
	case "network", "iface", "interfaces":
		return "net"
	default:
		return strings.ToLower(strings.TrimSpace(raw))
	}
}

// subcommandValueFlagsByScope lists flags that consume a separate space-delimited argument
// scoped strictly by (canonicalCommand, subcommand). Boolean flags (such as --apply on sub sync-all)
// are omitted so subsequent global flags like --json are never swallowed.
var subcommandValueFlagsByScope = map[[2]string]map[string]bool{
	{"mode", ""}: {
		"proxy-sni-mode": true,
		"sni-mode":       true,
	},
	{"audit", ""}: {
		"limit": true,
	},
	{"history", ""}: {
		"limit": true,
	},
	{"alerts", "set"}: {
		"enabled":    true,
		"provider":   true,
		"url":        true,
		"token-file": true,
		"chat-id":    true,
		"events":     true,
		"cooldown":   true,
	},
	{"proxy", "stats"}: {
		"limit": true,
	},
	{"logs", ""}: {
		"level":     true,
		"min-level": true,
		"component": true,
		"search":    true,
		"limit":     true,
	},
	{"logs", "download"}: {
		"file": true,
		"o":    true,
		"out":  true,
	},
	{"resolvers", ""}: {
		"domain": true,
	},
	{"resolvers", "bench"}: {
		"domain": true,
	},
	{"sub", "add"}: {
		"id":             true,
		"name":           true,
		"url":            true,
		"interval":       true,
		"group-prefix":   true,
		"sha256":         true,
		"ed25519-pubkey": true,
		"signature":      true,
	},
	{"sub", "upsert"}: {
		"id":             true,
		"name":           true,
		"url":            true,
		"interval":       true,
		"group-prefix":   true,
		"sha256":         true,
		"ed25519-pubkey": true,
		"signature":      true,
	},
	{"sub", "edit"}: {
		"name":           true,
		"url":            true,
		"interval":       true,
		"auto-apply":     true,
		"group-prefix":   true,
		"enabled":        true,
		"sha256":         true,
		"ed25519-pubkey": true,
		"signature":      true,
	},
	{"sub", "patch"}: {
		"name":           true,
		"url":            true,
		"interval":       true,
		"auto-apply":     true,
		"group-prefix":   true,
		"enabled":        true,
		"sha256":         true,
		"ed25519-pubkey": true,
		"signature":      true,
	},
	{"ip-update", "config"}: {
		"interval":      true,
		"attempts":      true,
		"retry-backoff": true,
		"feeds":         true,
	},
	{"rules", "add"}: {
		"id":              true,
		"name":            true,
		"group":           true,
		"domains":         true,
		"exclude":         true,
		"resolve-domains": true,
		"static-ips":      true,
		"port":            true,
		"probe-url":       true,
		"note":            true,
	},
	{"rules", "upsert"}: {
		"id":              true,
		"name":            true,
		"group":           true,
		"domains":         true,
		"exclude":         true,
		"resolve-domains": true,
		"static-ips":      true,
		"port":            true,
		"probe-url":       true,
		"note":            true,
	},
	{"rules", "patch"}: {
		"name":             true,
		"group":            true,
		"domains":          true,
		"resolve-domains":  true,
		"static-ips":       true,
		"port":             true,
		"probe-url":        true,
		"note":             true,
		"enabled":          true,
		"force-cloudflare": true,
		"sni-mode":         true,
		"mode":             true,
		"prefer-family":    true,
		"cdn-provider":     true,
		"custom-sni":       true,
		"exclude":          true,
		"tls-check":        true,
		"expected-version": true,
	},
	{"rules", "edit"}: {
		"name":             true,
		"group":            true,
		"domains":          true,
		"resolve-domains":  true,
		"static-ips":       true,
		"port":             true,
		"probe-url":        true,
		"note":             true,
		"enabled":          true,
		"force-cloudflare": true,
		"sni-mode":         true,
		"mode":             true,
		"prefer-family":    true,
		"cdn-provider":     true,
		"custom-sni":       true,
		"exclude":          true,
		"tls-check":        true,
		"expected-version": true,
	},
	{"rules", "import"}: {
		"file":           true,
		"url":            true,
		"sha256":         true,
		"ed25519-pubkey": true,
		"signature":      true,
	},
	{"scheduler", "start"}: {
		"refresh": true,
		"health":  true,
	},
	{"cf", "refresh"}: {
		"provider": true,
	},
	{"cf", "custom"}: {
		"provider": true,
	},
	{"cf", "custom-ips"}: {
		"provider": true,
	},
	{"cf", "ips"}: {
		"provider": true,
	},
	{"ip-update", "cf-ips"}: {
		"provider": true,
	},
	{"hosts", "set-raw"}: {
		"file":            true,
		"expected-digest": true,
	},
	{"speed-test", "set"}: {
		"interval": true,
	},
	{"speed-test", "config"}: {
		"interval": true,
	},
	{"jobs", ""}: {
		"id":     true,
		"cancel": true,
	},
	{"ca", "export"}: {
		"o":   true,
		"out": true,
	},
	{"ca", "bundle"}: {
		"o":   true,
		"out": true,
	},
	{"backups", ""}: {
		"show": true,
	},
	{"hosts", "backups"}: {
		"show": true,
	},
	{"hosts", "backup"}: {
		"show": true,
	},
	{"update", "apply"}: {
		"pubkey": true,
	},
	{"core", "update"}: {
		"pubkey": true,
	},
	{"webui", "service"}: {
		"listen": true,
	},
	{"webui", "config"}: {
		"listen":             true,
		"base-path":          true,
		"allow-lan":          true,
		"auth":               true,
		"trust-proxy":        true,
		"persist-core":       true,
		"auto-check-updates": true,
		"tls-cert":           true,
		"tls-key":            true,
	},
	{"webui", "tls-init"}: {
		"out-dir": true,
		"hosts":   true,
	},
}

func subcommandExpectsValue(positional []string, flagName string) bool {
	if len(positional) == 0 {
		return false
	}
	cmd := canonicalCommandName(positional[0])
	subcmd := ""
	if len(positional) >= 2 && !strings.HasPrefix(positional[1], "-") {
		subcmd = strings.ToLower(strings.TrimSpace(positional[1]))
	}
	if m, ok := subcommandValueFlagsByScope[[2]string{cmd, subcmd}]; ok && m[flagName] {
		return true
	}
	if subcmd != "" {
		if m, ok := subcommandValueFlagsByScope[[2]string{cmd, ""}]; ok && m[flagName] {
			return true
		}
	}
	return false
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
			if globalBoolFlags[name] && !subcommandExpectsValue(positional, name) {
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
			if !hasEq && subcommandExpectsValue(positional, name) {
				expectSubFlagValue = true
			}
		}
		positional = append(positional, arg)
	}

	allowInsecureDefault := false
	if env := strings.TrimSpace(os.Getenv("NETWORKHELPER_ALLOW_INSECURE_CORE_URL")); env != "" {
		if v, err := parseBoolStrict("NETWORKHELPER_ALLOW_INSECURE_CORE_URL", env); err == nil {
			allowInsecureDefault = v
		}
	}

	fs := flag.NewFlagSet("nhctl", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&out.g.coreURL, "core-url", os.Getenv("NETWORKHELPER_CORE_URL"), "NetworkHelper-Core HTTP(S) origin URL")
	fs.BoolVar(&out.g.allowInsecureCoreURL, "allow-insecure-core-url", allowInsecureDefault, "Allow cleartext non-loopback http:// --core-url")
	fs.StringVar(&out.g.coreIPC, "core-ipc", os.Getenv("NETWORKHELPER_CORE_IPC"), "NetworkHelper-Core Unix socket or Named Pipe path")
	fs.StringVar(&out.g.secretFile, "secret-file", "", "Read Core Control API Bearer secret from file (or set NETWORKHELPER_SECRET)")
	fs.StringVar(&out.g.dataDir, "data-dir", coremgr.DefaultDataDir(), "Core data directory for endpoint discovery & WebUI config")
	fs.StringVar(&out.g.coreBin, "core-bin", "", "Path to networkhelper-core binary")
	fs.StringVar(&out.g.lang, "lang", "auto", "UI language: auto | en-US | zh-CN | zh-TW | ja-JP")
	fs.DurationVar(&out.g.timeout, "timeout", 30*time.Second, "Default per-request API timeout (e.g. 30s, 2m)")
	fs.BoolVar(&out.g.asJSON, "json", false, "Emit machine-readable JSON output")
	fs.StringVar(&out.g.webuiListen, "webui-listen", webui.DefaultListen, "Built-in WebUI listen address")
	fs.StringVar(&out.g.webuiBasePath, "webui-base-path", "", "Optional sub-path prefix for WebUI behind a reverse proxy (e.g. /nh)")
	fs.BoolVar(&out.g.allowLAN, "allow-lan", false, "Allow binding WebUI to non-loopback addresses (default false; requires --webui-auth)")
	fs.BoolVar(&out.g.webuiTrustProxy, "webui-trust-proxy", false, "Trust X-Forwarded-Proto and X-Forwarded-For strictly from loopback reverse proxies (default false)")
	fs.BoolVar(&out.g.webuiAuth, "webui-auth", true, "Require Bearer token authentication for WebUI (default true)")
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
