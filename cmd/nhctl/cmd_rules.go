package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/Codfish789/NetworkHelper-TUI/internal/client"
	"github.com/Codfish789/NetworkHelper-TUI/internal/safefs"
	"github.com/Codfish789/NetworkHelper-TUI/internal/termutil"
)

var customRuleCDNProviderRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,31}$`)

func extractLeadingIDAndFlags(rest []string) (id string, flagArgs []string) {
	if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
		return strings.TrimSpace(rest[0]), rest[1:]
	}
	return "", rest
}

func splitCSV(raw string) []string {
	var out []string
	for _, p := range strings.Split(raw, ",") {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func validateRuleDomainPatterns(flagLabel string, rawList []string) ([]string, error) {
	out := make([]string, 0, len(rawList))
	for _, raw := range rawList {
		norm, err := client.ValidateRuleDomainPattern(raw)
		if err != nil {
			return nil, fmt.Errorf("invalid %s pattern %q: %w", flagLabel, raw, err)
		}
		out = append(out, norm)
	}
	return out, nil
}

func runRulesCommand(ctx context.Context, cli *client.Client, args []string, asJSON bool) int {
	action := "list"
	var rest []string
	if len(args) > 0 {
		action = strings.ToLower(args[0])
		rest = args[1:]
	}
	switch action {
	case "list", "ls":
		if len(rest) > 0 {
			fmt.Fprintf(os.Stderr, "unexpected rules list arguments: %v\n", rest)
			return 2
		}
		resp, err := cli.ListRules(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "rules list error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(resp)
			return 0
		}
		if len(resp.Rules) == 0 {
			fmt.Println("No rules configured.")
			return 0
		}
		for _, r := range resp.Rules {
			mark := "[ ]"
			if r.Enabled {
				mark = "[x]"
			}
			fmt.Printf("%s %-24s %-16s %s\n", mark,
				termutil.Sanitize(r.ID),
				termutil.Sanitize(r.Group),
				termutil.Sanitize(strings.Join(r.Domains, ", ")))
		}
		return 0

	case "toggle":
		if len(rest) < 1 || len(rest) > 2 {
			fmt.Fprintln(os.Stderr, "usage: nhctl rules toggle <id> [true|false]")
			return 2
		}
		id := rest[0]
		var target bool
		var expected *int64
		if len(rest) == 2 {
			v, berr := parseBoolStrict("enabled", rest[1])
			if berr != nil {
				fmt.Fprintf(os.Stderr, "%v\n", berr)
				return 2
			}
			target = v
		} else {
			cur, err := cli.ListRules(ctx)
			if err != nil {
				fmt.Fprintf(os.Stderr, "rules toggle error: %s\n", termutil.Sanitize(err.Error()))
				return 1
			}
			expected = &cur.Version
			found := false
			for _, r := range cur.Rules {
				if r.ID == id {
					target = !r.Enabled
					found = true
					break
				}
			}
			if !found {
				fmt.Fprintf(os.Stderr, "rule %q not found\n", termutil.Sanitize(id))
				return 1
			}
		}
		resp, err := cli.PatchRule(ctx, id, client.RulePatch{Enabled: &target, ExpectedVersion: expected})
		if err != nil {
			fmt.Fprintf(os.Stderr, "rules toggle error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(resp)
		} else {
			fmt.Printf("Rule %s -> enabled=%v (v%d)\n", termutil.Sanitize(id), target, resp.Version)
		}
		return 0

	case "group":
		if len(rest) != 2 {
			fmt.Fprintln(os.Stderr, "usage: nhctl rules group <groupName|*> <on|off>  (use \"*\" to toggle all rules atomically)")
			return 2
		}
		en, berr := parseBoolStrict("group enabled", rest[1])
		if berr != nil {
			fmt.Fprintf(os.Stderr, "%v\n", berr)
			return 2
		}
		res, err := cli.ToggleGroup(ctx, rest[0], en)
		if err != nil {
			fmt.Fprintf(os.Stderr, "rules group error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(res)
		} else {
			fmt.Printf("Group %s updated (%d/%d changed)\n", termutil.Sanitize(rest[0]), res.Changed, res.Total)
		}
		return 0

	case "add", "upsert":
		fs := flag.NewFlagSet("rules add", flag.ContinueOnError)
		id := fs.String("id", "", "Rule ID (required)")
		name := fs.String("name", "", "Display name")
		group := fs.String("group", "Custom", "Rule group")
		domains := fs.String("domains", "", "Comma-separated domain patterns (exact, *.example.com, cdn-*.example.com, or re:<expr>) (required)")
		exclude := fs.String("exclude", "", "Comma-separated excluded domain patterns")
		resolveDomains := fs.String("resolve-domains", "", "Comma-separated optional resolve domains")
		staticIPs := fs.String("static-ips", "", "Comma-separated optional static candidate IPs")
		port := fs.Int("port", 0, "Optional probe port")
		probeURL := fs.String("probe-url", "", "Optional probe URL")
		note := fs.String("note", "", "Optional note")
		enabledFlag := fs.Bool("enabled", true, "Enable rule")
		forceCFFlag := fs.Bool("force-cloudflare", false, "Force Cloudflare edge pool")
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		if fs.NArg() > 0 {
			fmt.Fprintf(os.Stderr, "unexpected rules add arguments: %v\n", fs.Args())
			return 2
		}
		domList := client.SplitRulePatterns(*domains)
		if strings.TrimSpace(*id) == "" || len(domList) == 0 {
			fmt.Fprintln(os.Stderr, "usage: nhctl rules add --id <id> --domains <d1,d2> [--name ...] [--group Custom] [--exclude <d1,d2>] [--resolve-domains <d1,d2>] [--static-ips <ip1,ip2>] [--port <n>] [--probe-url <url>] [--force-cloudflare] [--note ...] [--enabled=true|false]")
			return 2
		}
		validDoms, derr := validateRuleDomainPatterns("--domains", domList)
		if derr != nil {
			fmt.Fprintf(os.Stderr, "rules add error: %s\n", termutil.Sanitize(derr.Error()))
			return 2
		}
		var validExcl []string
		if rawExcl := client.SplitRulePatterns(*exclude); len(rawExcl) > 0 {
			var eerr error
			validExcl, eerr = validateRuleDomainPatterns("--exclude", rawExcl)
			if eerr != nil {
				fmt.Fprintf(os.Stderr, "rules add error: %s\n", termutil.Sanitize(eerr.Error()))
				return 2
			}
		}
		rule := client.Rule{
			ID:              strings.TrimSpace(*id),
			Name:            strings.TrimSpace(*name),
			Group:           strings.TrimSpace(*group),
			Enabled:         *enabledFlag,
			Domains:         validDoms,
			ExcludeDomains:  validExcl,
			ResolveDomains:  splitCSV(*resolveDomains),
			StaticIPs:       splitCSV(*staticIPs),
			Port:            *port,
			ProbeURL:        strings.TrimSpace(*probeURL),
			ForceCloudflare: *forceCFFlag,
			Note:            strings.TrimSpace(*note),
		}
		resp, err := cli.UpsertRule(ctx, rule)
		if err != nil {
			fmt.Fprintf(os.Stderr, "rules add error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(resp)
		} else {
			fmt.Printf("Saved rule %s (%d total, v%d).\n", termutil.Sanitize(rule.ID), len(resp.Rules), resp.Version)
		}
		return 0

	case "patch", "edit":
		leadID, flagArgs := extractLeadingIDAndFlags(rest)
		fs := flag.NewFlagSet("rules patch", flag.ContinueOnError)
		name := fs.String("name", "", "Display name")
		group := fs.String("group", "", "Rule group")
		domains := fs.String("domains", "", "Comma-separated domains")
		resolveDomains := fs.String("resolve-domains", "", "Comma-separated resolve domains ('-' to clear)")
		staticIPs := fs.String("static-ips", "", "Comma-separated static IPs ('-' to clear)")
		port := fs.Int("port", -1, "Probe port (0-65535)")
		probeURL := fs.String("probe-url", "", "Probe URL ('-' to clear)")
		note := fs.String("note", "", "Note ('-' to clear)")
		enabledStr := fs.String("enabled", "", "Enable/disable rule (true|false)")
		forceCFStr := fs.String("force-cloudflare", "", "Force Cloudflare pool (true|false)")
		sniMode := fs.String("sni-mode", "", "SNI mode override (auto|real|random|empty|fragment|passthrough|ech, '-' to clear)")
		mode := fs.String("mode", "", "Mode override (hosts_optimize|sni_guard|combined, '-' to clear)")
		preferFamily := fs.String("prefer-family", "", "IP family override (dual|ipv4|ipv6|ipv4_only|ipv6_only, '-' to clear)")
		cdnProvider := fs.String("cdn-provider", "", "CDN provider override ('-' to clear)")
		customSNI := fs.String("custom-sni", "", "Custom SNI hostname ('-' to clear)")
		exclude := fs.String("exclude", "", "Comma-separated excluded domains ('-' to clear)")
		tlsCheckStr := fs.String("tls-check", "", "Override TLS check (true|false|inherit)")
		expectedVersion := fs.Int64("expected-version", 0, "Reject edits against a different rules version")
		if err := fs.Parse(flagArgs); err != nil {
			return 2
		}
		id := leadID
		if id == "" && fs.NArg() == 1 {
			id = strings.TrimSpace(fs.Arg(0))
		} else if (id != "" && fs.NArg() > 0) || (id == "" && fs.NArg() != 1) {
			fmt.Fprintln(os.Stderr, "usage: nhctl rules patch <id> [--sni-mode M] [--mode M] [--prefer-family F] [--cdn-provider P] [--custom-sni S] [--exclude DOMAINS] [--tls-check true|false|inherit] [--expected-version N] [--port N]")
			return 2
		}
		visited := map[string]bool{}
		fs.Visit(func(f *flag.Flag) { visited[f.Name] = true })
		var patch client.RulePatch
		if visited["expected-version"] {
			if *expectedVersion < 0 {
				fmt.Fprintln(os.Stderr, "--expected-version must be non-negative")
				return 2
			}
			patch.ExpectedVersion = expectedVersion
		}
		changed := false
		if visited["name"] {
			v := strings.TrimSpace(*name)
			patch.Name = &v
			changed = true
		}
		if visited["group"] {
			v := strings.TrimSpace(*group)
			patch.Group = &v
			changed = true
		}
		if visited["domains"] {
			d := client.SplitRulePatterns(*domains)
			if len(d) == 0 {
				fmt.Fprintln(os.Stderr, "rules patch error: --domains must contain at least one domain")
				return 2
			}
			validDoms, derr := validateRuleDomainPatterns("--domains", d)
			if derr != nil {
				fmt.Fprintf(os.Stderr, "rules patch error: %s\n", termutil.Sanitize(derr.Error()))
				return 2
			}
			patch.Domains = &validDoms
			changed = true
		}
		if visited["resolve-domains"] {
			var list []string
			if strings.TrimSpace(*resolveDomains) != "-" {
				list = splitCSV(*resolveDomains)
			}
			if list == nil {
				list = []string{}
			}
			patch.ResolveDomains = &list
			changed = true
		}
		if visited["static-ips"] {
			var list []string
			if strings.TrimSpace(*staticIPs) != "-" {
				list = splitCSV(*staticIPs)
			}
			if list == nil {
				list = []string{}
			}
			patch.StaticIPs = &list
			changed = true
		}
		if visited["port"] {
			if *port < 0 || *port > 65535 {
				fmt.Fprintf(os.Stderr, "rules patch error: --port must be between 0 and 65535 (got %d)\n", *port)
				return 2
			}
			v := *port
			patch.Port = &v
			changed = true
		}
		if visited["probe-url"] {
			v := strings.TrimSpace(*probeURL)
			if v == "-" {
				v = ""
			}
			patch.ProbeURL = &v
			changed = true
		}
		if visited["note"] {
			v := strings.TrimSpace(*note)
			if v == "-" {
				v = ""
			}
			patch.Note = &v
			changed = true
		}
		if visited["enabled"] {
			b, berr := parseBoolStrict("enabled", *enabledStr)
			if berr != nil {
				fmt.Fprintf(os.Stderr, "rules patch error: %v\n", berr)
				return 2
			}
			patch.Enabled = &b
			changed = true
		}
		if visited["force-cloudflare"] {
			b, berr := parseBoolStrict("force-cloudflare", *forceCFStr)
			if berr != nil {
				fmt.Fprintf(os.Stderr, "rules patch error: %v\n", berr)
				return 2
			}
			patch.ForceCloudflare = &b
			changed = true
		}
		if visited["sni-mode"] {
			v := strings.ToLower(strings.TrimSpace(*sniMode))
			if v == "-" {
				v = ""
			}
			if v != "" && !isValidProxySNIMode(v) {
				fmt.Fprintf(os.Stderr, "rules patch error: invalid --sni-mode %q (use auto|real|random|empty|fragment|passthrough|ech or '-')\n", *sniMode)
				return 2
			}
			patch.SNIMode = &v
			changed = true
		}
		if visited["mode"] {
			v := strings.ToLower(strings.TrimSpace(*mode))
			if v == "-" {
				v = ""
			}
			switch v {
			case "", "hosts_optimize", "sni_guard", "combined":
			default:
				fmt.Fprintf(os.Stderr, "rules patch error: invalid --mode %q (use hosts_optimize|sni_guard|combined or '-')\n", *mode)
				return 2
			}
			patch.Mode = &v
			changed = true
		}
		if visited["prefer-family"] {
			v := strings.ToLower(strings.TrimSpace(*preferFamily))
			if v == "-" {
				v = ""
			}
			switch v {
			case "", "dual", "ipv4", "ipv6", "ipv4_only", "ipv6_only":
			default:
				fmt.Fprintf(os.Stderr, "rules patch error: invalid --prefer-family %q (use dual|ipv4|ipv6|ipv4_only|ipv6_only or '-')\n", *preferFamily)
				return 2
			}
			patch.PreferFamily = &v
			changed = true
		}
		if visited["cdn-provider"] {
			v := strings.ToLower(strings.TrimSpace(*cdnProvider))
			if v == "-" {
				v = ""
			}
			if v != "" && !customRuleCDNProviderRe.MatchString(v) {
				fmt.Fprintf(os.Stderr, "rules patch error: invalid --cdn-provider %q\n", *cdnProvider)
				return 2
			}
			patch.CDNProvider = &v
			changed = true
		}
		if visited["custom-sni"] {
			v := strings.TrimSpace(*customSNI)
			if v == "-" {
				v = ""
			}
			patch.CustomSNI = &v
			changed = true
		}
		if visited["exclude"] {
			var list []string
			if strings.TrimSpace(*exclude) != "-" {
				rawList := client.SplitRulePatterns(*exclude)
				validExcl, eerr := validateRuleDomainPatterns("--exclude", rawList)
				if eerr != nil {
					fmt.Fprintf(os.Stderr, "rules patch error: %s\n", termutil.Sanitize(eerr.Error()))
					return 2
				}
				list = validExcl
			}
			if list == nil {
				list = []string{}
			}
			patch.ExcludeDomains = &list
			changed = true
		}
		if visited["tls-check"] {
			if strings.EqualFold(strings.TrimSpace(*tlsCheckStr), "inherit") || strings.TrimSpace(*tlsCheckStr) == "-" {
				patch.ClearTLSCheck = true
			} else {
				b, berr := parseBoolStrict("tls-check", *tlsCheckStr)
				if berr != nil {
					fmt.Fprintln(os.Stderr, "--tls-check must be true, false or inherit")
					return 2
				}
				patch.TLSCheck = &b
			}
			changed = true
		}
		if !changed {
			fmt.Fprintln(os.Stderr, "rules patch error: specify at least one field flag to update")
			return 2
		}
		resp, err := cli.PatchRule(ctx, id, patch)
		if err != nil {
			fmt.Fprintf(os.Stderr, "rules patch error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(resp)
		} else {
			fmt.Printf("Updated rule %s (v%d).\n", termutil.Sanitize(id), resp.Version)
		}
		return 0

	case "reset":
		fs := flag.NewFlagSet("rules reset", flag.ContinueOnError)
		resetAll := fs.Bool("all", false, "Reset all built-in rules to defaults")
		if err := fs.Parse(reorderBoolFlagsFirst(rest, map[string]bool{"all": true})); err != nil {
			return 2
		}
		if *resetAll {
			if fs.NArg() > 0 {
				fmt.Fprintln(os.Stderr, "usage: nhctl rules reset <id|--all>")
				return 2
			}
			resp, err := cli.ResetBuiltinRules(ctx)
			if err != nil {
				fmt.Fprintf(os.Stderr, "rules reset error: %s\n", termutil.Sanitize(err.Error()))
				return 1
			}
			if asJSON {
				printJSON(resp)
			} else {
				fmt.Printf("Reset all built-in rules (%d total, v%d).\n", len(resp.Rules), resp.Version)
			}
			return 0
		}
		if fs.NArg() != 1 || strings.TrimSpace(fs.Arg(0)) == "" {
			fmt.Fprintln(os.Stderr, "usage: nhctl rules reset <id|--all>")
			return 2
		}
		id := strings.TrimSpace(fs.Arg(0))
		resp, err := cli.ResetRule(ctx, id)
		if err != nil {
			fmt.Fprintf(os.Stderr, "rules reset error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(resp)
		} else {
			fmt.Printf("Reset built-in rule %s (%d total, v%d).\n", termutil.Sanitize(id), len(resp.Rules), resp.Version)
		}
		return 0

	case "rm", "del", "delete":
		if len(rest) != 1 {
			fmt.Fprintln(os.Stderr, "usage: nhctl rules rm <id>")
			return 2
		}
		resp, err := cli.DeleteRule(ctx, rest[0])
		if err != nil {
			fmt.Fprintf(os.Stderr, "rules rm error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(resp)
		} else {
			fmt.Printf("Deleted rule %s (%d remaining).\n", termutil.Sanitize(rest[0]), len(resp.Rules))
		}
		return 0

	case "import":
		fs := flag.NewFlagSet("rules import", flag.ContinueOnError)
		filePath := fs.String("file", "", "Local YAML/JSON rule pack file path")
		rawURL := fs.String("url", "", "Remote HTTP(S) YAML/JSON rule pack URL")
		sha := fs.String("sha256", "", "Optional pinned SHA-256 hex digest of rule pack")
		pubKey := fs.String("ed25519-pubkey", "", "Optional hex/base64 Ed25519 public key for signature verification")
		sig := fs.String("signature", "", "Optional hex/base64 Ed25519 signature")
		allowOverwrite := fs.Bool("allow-overwrite", false, "Allow overwriting existing rules with the same ID")
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		if fs.NArg() > 0 {
			fmt.Fprintf(os.Stderr, "unexpected rules import arguments: %v\n", fs.Args())
			return 2
		}
		if (strings.TrimSpace(*filePath) == "") == (strings.TrimSpace(*rawURL) == "") {
			fmt.Fprintln(os.Stderr, "usage: nhctl rules import --file <path> | --url <http(s)://...> [--sha256 ...] [--ed25519-pubkey ...] [--signature ...] [--allow-overwrite]")
			return 2
		}
		req := client.RuleImportRequest{
			ExpectedSHA256:   strings.TrimSpace(*sha),
			Ed25519PublicKey: strings.TrimSpace(*pubKey),
			Signature:        strings.TrimSpace(*sig),
			AllowOverwrite:   *allowOverwrite,
		}
		if strings.TrimSpace(*filePath) != "" {
			raw, rerr := safefs.ReadBoundedRegularFile(strings.TrimSpace(*filePath), maxRuleImportBytes)
			if rerr != nil {
				fmt.Fprintf(os.Stderr, "rules import read error: %s\n", termutil.Sanitize(rerr.Error()))
				return 1
			}
			req.Content = string(raw)
		} else {
			req.URL = strings.TrimSpace(*rawURL)
		}
		res, err := cli.ImportRules(ctx, req)
		if err != nil {
			fmt.Fprintf(os.Stderr, "rules import error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(res)
		} else {
			fmt.Printf("Imported %d rules (%d total, v%d).\n", res.Imported, res.Total, res.Version)
		}
		return 0

	case "export":
		if len(rest) > 0 {
			fmt.Fprintf(os.Stderr, "unexpected rules export arguments: %v\n", rest)
			return 2
		}
		raw, err := cli.ExportRulesYAML(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "rules export error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		writeRawOrSanitizedStdout(raw)
		return 0

	default:
		fmt.Fprintf(os.Stderr, "unknown rules action: %s (use list|toggle|group|add|patch|rm|reset|import|export)\n", termutil.Sanitize(action))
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
		if len(rest) > 0 {
			fmt.Fprintf(os.Stderr, "unexpected sub list arguments: %v\n", rest)
			return 2
		}
		resp, err := cli.ListSubscriptions(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "sub list error: %s\n", termutil.Sanitize(err.Error()))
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
			errPart := ""
			if s.LastError != "" {
				errPart = " ERR=" + termutil.Sanitize(s.LastError)
			}
			fmt.Printf("%-18s enabled=%-5v int=%-5ds autoApply=%-5v rules=%-3d %s%s\n",
				termutil.Sanitize(s.ID), s.Enabled, s.UpdateIntervalSec, s.AutoApply, s.RuleCount, termutil.Sanitize(s.URL), errPart)
		}
		return 0

	case "add", "upsert":
		fs := flag.NewFlagSet("sub add", flag.ContinueOnError)
		id := fs.String("id", "", "Subscription ID (required)")
		name := fs.String("name", "", "Display name")
		rawURL := fs.String("url", "", "Remote cloud pack URL (required)")
		interval := fs.Int("interval", 3600, "Update interval in seconds (0 = manual, or 60-2592000)")
		autoApply := fs.Bool("auto-apply", true, "Automatically apply pulled rules locally")
		enabled := fs.Bool("enabled", true, "Enable subscription")
		prefix := fs.String("group-prefix", "", "Optional group prefix for imported rules")
		sha := fs.String("sha256", "", "Optional pinned SHA-256 hex digest of remote pack")
		pubKey := fs.String("ed25519-pubkey", "", "Optional hex/base64 Ed25519 public key for signature verification")
		sig := fs.String("signature", "", "Optional hex/base64 Ed25519 signature")
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		if fs.NArg() > 0 {
			fmt.Fprintf(os.Stderr, "unexpected sub add arguments: %v\n", fs.Args())
			return 2
		}
		if strings.TrimSpace(*id) == "" || strings.TrimSpace(*rawURL) == "" {
			fmt.Fprintln(os.Stderr, "usage: nhctl sub add --id <id> --url <http(s)://...> [--name ...] [--interval 3600] [--auto-apply=true] [--group-prefix ...] [--sha256 ...]")
			return 2
		}
		if *interval != 0 && (*interval < 60 || *interval > 2592000) {
			fmt.Fprintln(os.Stderr, "sub add error: --interval must be 0 or between 60 and 2592000 seconds")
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
			fmt.Fprintf(os.Stderr, "sub add error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(resp)
		} else {
			fmt.Printf("Saved subscription %s (%d total).\n", termutil.Sanitize(*id), len(resp.Subscriptions))
		}
		return 0

	case "edit", "patch":
		leadID, flagArgs := extractLeadingIDAndFlags(rest)
		fs := flag.NewFlagSet("sub edit", flag.ContinueOnError)
		name := fs.String("name", "", "Display name")
		rawURL := fs.String("url", "", "Remote cloud pack URL")
		interval := fs.Int("interval", -1, "Update interval in seconds (0 = manual, or 60-2592000)")
		autoApplyStr := fs.String("auto-apply", "", "Auto-apply pulled rules (true|false)")
		enabledStr := fs.String("enabled", "", "Enable/disable subscription (true|false)")
		prefix := fs.String("group-prefix", "", "Group prefix ('-' to clear)")
		sha := fs.String("sha256", "", "Expected SHA-256 ('-' to clear)")
		pubKey := fs.String("ed25519-pubkey", "", "Ed25519 public key ('-' to clear)")
		sig := fs.String("signature", "", "Ed25519 signature ('-' to clear)")
		if err := fs.Parse(flagArgs); err != nil {
			return 2
		}
		id := leadID
		if id == "" && fs.NArg() == 1 {
			id = strings.TrimSpace(fs.Arg(0))
		} else if (id != "" && fs.NArg() > 0) || (id == "" && fs.NArg() != 1) {
			fmt.Fprintln(os.Stderr, "usage: nhctl sub edit <id> [--name NAME] [--url URL] [--interval SEC] [--auto-apply true|false] [--group-prefix PFX]")
			return 2
		}
		visited := map[string]bool{}
		fs.Visit(func(f *flag.Flag) { visited[f.Name] = true })
		var patch client.SubscriptionPatch
		changed := false
		if visited["name"] {
			v := strings.TrimSpace(*name)
			patch.Name = &v
			changed = true
		}
		if visited["url"] {
			v := strings.TrimSpace(*rawURL)
			if v == "" {
				fmt.Fprintln(os.Stderr, "sub edit error: --url must not be empty")
				return 2
			}
			patch.URL = &v
			changed = true
		}
		if visited["interval"] {
			if *interval != 0 && (*interval < 60 || *interval > 2592000) {
				fmt.Fprintln(os.Stderr, "sub edit error: --interval must be 0 or between 60 and 2592000 seconds")
				return 2
			}
			v := *interval
			patch.UpdateIntervalSec = &v
			changed = true
		}
		if visited["auto-apply"] {
			b, berr := parseBoolStrict("auto-apply", *autoApplyStr)
			if berr != nil {
				fmt.Fprintf(os.Stderr, "sub edit error: %v\n", berr)
				return 2
			}
			patch.AutoApply = &b
			changed = true
		}
		if visited["enabled"] {
			b, berr := parseBoolStrict("enabled", *enabledStr)
			if berr != nil {
				fmt.Fprintf(os.Stderr, "sub edit error: %v\n", berr)
				return 2
			}
			patch.Enabled = &b
			changed = true
		}
		if visited["group-prefix"] {
			v := strings.TrimSpace(*prefix)
			if v == "-" {
				v = ""
			}
			patch.GroupPrefix = &v
			changed = true
		}
		if visited["sha256"] {
			v := strings.TrimSpace(*sha)
			if v == "-" {
				v = ""
			}
			patch.ExpectedSHA256 = &v
			changed = true
		}
		if visited["ed25519-pubkey"] {
			v := strings.TrimSpace(*pubKey)
			if v == "-" {
				v = ""
			}
			patch.Ed25519PublicKey = &v
			changed = true
		}
		if visited["signature"] {
			v := strings.TrimSpace(*sig)
			if v == "-" {
				v = ""
			}
			patch.Signature = &v
			changed = true
		}
		if !changed {
			fmt.Fprintln(os.Stderr, "sub edit error: specify at least one flag to update")
			return 2
		}
		resp, err := cli.PatchSubscription(ctx, id, patch)
		if err != nil {
			fmt.Fprintf(os.Stderr, "sub edit error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(resp)
		} else {
			fmt.Printf("Updated subscription %s (v%d).\n", termutil.Sanitize(id), resp.Version)
		}
		return 0

	case "preview":
		if len(rest) != 1 {
			fmt.Fprintln(os.Stderr, "usage: nhctl sub preview <id>")
			return 2
		}
		res, err := cli.PreviewSubscription(ctx, rest[0])
		if err != nil {
			fmt.Fprintf(os.Stderr, "sub preview error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(res)
		} else {
			sigStr := ""
			if res.SignatureValid != nil {
				if *res.SignatureValid {
					sigStr = ", signature=valid"
				} else {
					sigStr = ", signature=INVALID"
				}
			}
			fmt.Printf("Subscription %s preview: incoming=%d (+%d ~%d -%d), customIPs=%d, sha256=%s%s\n",
				termutil.Sanitize(res.SubscriptionID), res.IncomingRules,
				len(res.AddedIDs), len(res.UpdatedIDs), len(res.RemovedIDs),
				res.CustomIPsCount, termutil.Sanitize(res.SHA256), sigStr)
		}
		return 0

	case "rm", "del", "delete":
		fs := flag.NewFlagSet("sub rm", flag.ContinueOnError)
		keepRules := fs.Bool("keep-rules", false, "Keep previously imported rules after deleting subscription")
		if err := fs.Parse(reorderBoolFlagsFirst(rest, map[string]bool{"keep-rules": true})); err != nil {
			return 2
		}
		if fs.NArg() != 1 {
			fmt.Fprintln(os.Stderr, "usage: nhctl sub rm [--keep-rules] <id>")
			return 2
		}
		id := fs.Arg(0)
		resp, err := cli.DeleteSubscription(ctx, id, !*keepRules)
		if err != nil {
			fmt.Fprintf(os.Stderr, "sub rm error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(resp)
		} else {
			fmt.Printf("Deleted subscription %s.\n", termutil.Sanitize(id))
		}
		return 0

	case "toggle":
		if len(rest) < 1 || len(rest) > 2 {
			fmt.Fprintln(os.Stderr, "usage: nhctl sub toggle <id> [on|off]")
			return 2
		}
		id := strings.TrimSpace(rest[0])
		if id == "" {
			fmt.Fprintln(os.Stderr, "usage: nhctl sub toggle <id> [on|off]")
			return 2
		}
		var desired bool
		if len(rest) == 2 {
			v, perr := parseBoolStrict("sub toggle", rest[1])
			if perr != nil {
				fmt.Fprintf(os.Stderr, "%v (use on|off)\n", perr)
				return 2
			}
			desired = v
		} else {
			cur, lerr := cli.ListSubscriptions(ctx)
			if lerr != nil {
				fmt.Fprintf(os.Stderr, "sub toggle error: %s\n", termutil.Sanitize(lerr.Error()))
				return 1
			}
			found := false
			for _, s := range cur.Subscriptions {
				if s.ID == id {
					desired = !s.Enabled
					found = true
					break
				}
			}
			if !found {
				fmt.Fprintf(os.Stderr, "sub toggle error: subscription %q not found\n", termutil.Sanitize(id))
				return 1
			}
		}
		res, err := cli.PatchSubscription(ctx, id, client.SubscriptionPatch{Enabled: &desired})
		if err != nil {
			fmt.Fprintf(os.Stderr, "sub toggle error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(res)
		} else {
			fmt.Printf("Subscription %s -> enabled=%v\n", termutil.Sanitize(id), desired)
		}
		return 0

	case "sync":
		fs := flag.NewFlagSet("sub sync", flag.ContinueOnError)
		force := fs.Bool("force", false, "Force re-pull ignoring ETag/hash")
		apply := fs.Bool("apply", false, "Apply pulled rules locally")
		if err := fs.Parse(reorderBoolFlagsFirst(rest, map[string]bool{"force": true, "apply": true})); err != nil {
			return 2
		}
		if fs.NArg() != 1 {
			fmt.Fprintln(os.Stderr, "usage: nhctl sub sync [--force] [--apply] <id>")
			return 2
		}
		res, err := cli.SyncSubscription(ctx, fs.Arg(0), client.SubscriptionSyncRequest{Force: *force, Apply: *apply})
		if err != nil {
			fmt.Fprintf(os.Stderr, "sub sync error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(res)
		} else {
			fmt.Printf("Subscription %s synced: changed=%v notModified=%v rules=%d applied=%v\n",
				termutil.Sanitize(res.SubscriptionID), res.Changed, res.NotModified, res.RuleCount, res.Applied)
		}
		if reason := subscriptionSyncFailureReason(res); reason != "" {
			id := strings.TrimSpace(res.SubscriptionID)
			if id == "" {
				id = fs.Arg(0)
			}
			fmt.Fprintf(os.Stderr, "sub sync failed (%s): %s\n", termutil.Sanitize(id), reason)
			return 1
		}
		return 0

	case "sync-all":
		fs := flag.NewFlagSet("sub sync-all", flag.ContinueOnError)
		force := fs.Bool("force", false, "Force re-pull ignoring ETag/hash")
		apply := fs.Bool("apply", false, "Apply pulled rules locally")
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		if fs.NArg() > 0 {
			fmt.Fprintf(os.Stderr, "unexpected sub sync-all arguments: %v\n", fs.Args())
			return 2
		}
		res, err := cli.SyncAllSubscriptions(ctx, client.SubscriptionSyncRequest{Force: *force, Apply: *apply})
		if err != nil {
			fmt.Fprintf(os.Stderr, "sub sync-all error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(res)
		} else if len(res) == 0 {
			fmt.Println("No enabled subscriptions to sync.")
		} else {
			for _, item := range res {
				fmt.Printf("  %-20s changed=%-5v notModified=%-5v rules=%-3d applied=%-5v\n",
					termutil.Sanitize(item.SubscriptionID), item.Changed, item.NotModified, item.RuleCount, item.Applied)
			}
		}
		failed := false
		for _, item := range res {
			if reason := subscriptionSyncFailureReason(item); reason != "" {
				failed = true
				fmt.Fprintf(os.Stderr, "sub sync-all failed (%s): %s\n", termutil.Sanitize(item.SubscriptionID), reason)
			}
		}
		if failed {
			return 1
		}
		return 0

	default:
		fmt.Fprintf(os.Stderr, "unknown sub action: %s (use list|add|edit|toggle|preview|rm|sync|sync-all)\n", termutil.Sanitize(action))
		return 2
	}
}

func subscriptionSyncFailureReason(res client.SubscriptionSyncResult) string {
	var parts []string
	if errMsg := strings.TrimSpace(res.Error); errMsg != "" {
		parts = append(parts, termutil.Sanitize(errMsg))
	}
	if res.ApplyOutcome != nil && res.ApplyOutcome.Failed() {
		label := "apply partially failed (hosts committed)"
		if !res.ApplyOutcome.HostsCommitted {
			label = "apply failed (hosts not committed)"
		}
		if details := formatApplyOutcomeDetails(*res.ApplyOutcome); details != "" {
			parts = append(parts, label+": "+details)
		} else {
			parts = append(parts, label)
		}
	}
	return strings.Join(parts, "; ")
}
