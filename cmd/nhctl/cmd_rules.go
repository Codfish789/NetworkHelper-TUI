package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/Codfish789/NetworkHelper-TUI/internal/client"
	"github.com/Codfish789/NetworkHelper-TUI/internal/safefs"
	"github.com/Codfish789/NetworkHelper-TUI/internal/termutil"
)

func splitCSV(raw string) []string {
	var out []string
	for _, p := range strings.Split(raw, ",") {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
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
		resp, err := cli.PatchRule(ctx, id, client.RulePatch{Enabled: &target})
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
		domains := fs.String("domains", "", "Comma-separated domains (required)")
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
		domList := splitCSV(*domains)
		if strings.TrimSpace(*id) == "" || len(domList) == 0 {
			fmt.Fprintln(os.Stderr, "usage: nhctl rules add --id <id> --domains <d1,d2> [--name ...] [--group Custom] [--resolve-domains <d1,d2>] [--static-ips <ip1,ip2>] [--port <n>] [--probe-url <url>] [--force-cloudflare] [--note ...] [--enabled=true|false]")
			return 2
		}
		rule := client.Rule{
			ID:              strings.TrimSpace(*id),
			Name:            strings.TrimSpace(*name),
			Group:           strings.TrimSpace(*group),
			Enabled:         *enabledFlag,
			Domains:         domList,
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
		fmt.Fprintf(os.Stderr, "unknown rules action: %s (use list|toggle|group|add|rm|reset|import|export)\n", termutil.Sanitize(action))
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
		printJSON(res)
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
		printJSON(res)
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
		printJSON(res)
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
		fmt.Fprintf(os.Stderr, "unknown sub action: %s (use list|add|toggle|preview|rm|sync|sync-all)\n", termutil.Sanitize(action))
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
