package tui

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/Codfish789/NetworkHelper-TUI/internal/client"
	"github.com/Codfish789/NetworkHelper-TUI/internal/i18n"
	"github.com/Codfish789/NetworkHelper-TUI/internal/safefs"
	"github.com/Codfish789/NetworkHelper-TUI/internal/termutil"
)

func splitCSVTrimmed(raw string) []string {
	var out []string
	for _, d := range strings.Split(raw, ",") {
		if t := strings.TrimSpace(d); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func (a *App) menuRules(ctx context.Context) {
	for {
		resp, err := a.currentClient().ListRules(ctx)
		if err != nil {
			a.printOpFailed(err)
			return
		}
		fmt.Fprintf(a.out, "\n%s\n", i18n.T(a.lang, "rules_header", len(resp.Rules), resp.Version))
		for i, r := range resp.Rules {
			mark := "[ ]"
			if r.Enabled {
				mark = "[x]"
			}
			tag := ""
			if r.Builtin {
				tag = " [builtin]"
			}
			fmt.Fprintf(a.out, "  %2d) %s %-24s %-16s %s%s\n", i+1, mark,
				truncate(sanitizeTerminalText(r.ID), 24),
				truncate(sanitizeTerminalText(r.Group), 16),
				truncate(sanitizeTerminalText(strings.Join(r.Domains, ", ")), 34),
				tag)
		}
		fmt.Fprintln(a.out, "\n"+i18n.T(a.lang, "rules_cmds"))
		cmd, ok := a.prompt(ctx, "rules> ")
		if !ok || strings.EqualFold(cmd, "b") || cmd == "" {
			return
		}
		if idx, err := strconv.Atoi(cmd); err == nil && idx >= 1 && idx <= len(resp.Rules) {
			r := resp.Rules[idx-1]
			next := !r.Enabled
			if _, err := a.currentClient().PatchRule(ctx, r.ID, client.RulePatch{Enabled: &next, ExpectedVersion: &resp.Version}); err != nil {
				a.printOpFailed(err)
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "rules_toggle_ok", sanitizeTerminalText(r.ID), next))
			}
			continue
		}
		switch strings.ToLower(cmd) {
		case "+", "all-on", "on":
			res, err := a.currentClient().ToggleGroup(ctx, "*", true)
			if err != nil {
				a.printOpFailed(err)
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "rules_all_updated", a.onOffLabel(true), res.Changed, res.Total))
			}
		case "-", "all-off", "off":
			res, err := a.currentClient().ToggleGroup(ctx, "*", false)
			if err != nil {
				a.printOpFailed(err)
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "rules_all_updated", a.onOffLabel(false), res.Changed, res.Total))
			}
		case "g":
			for i, g := range resp.Groups {
				fmt.Fprintf(a.out, "  %2d) %-20s (%d/%d)\n", i+1, sanitizeTerminalText(g.Name), g.Enabled, g.Total)
			}
			line, ok := a.prompt(ctx, i18n.T(a.lang, "rules_group_prompt"))
			if !ok {
				return
			}
			if line == "" {
				continue
			}
			parts := strings.Fields(line)
			if len(parts) != 2 {
				continue
			}
			en, valid := parseBoolInput(parts[1])
			if !valid {
				fmt.Fprintf(a.out, "Invalid on/off value: %q\n", sanitizeTerminalText(parts[1]))
				continue
			}
			grpName := ""
			if parts[0] == "*" {
				grpName = "*"
			} else {
				gi, gerr := strconv.Atoi(parts[0])
				if gerr != nil || gi < 1 || gi > len(resp.Groups) {
					continue
				}
				grpName = resp.Groups[gi-1].Name
				if grpName == "*" {
					continue
				}
			}
			res, err := a.currentClient().ToggleGroup(ctx, grpName, en)
			if err != nil {
				a.printOpFailed(err)
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "rules_group_ok", sanitizeTerminalText(grpName), res.Changed, res.Total))
			}
		case "a":
			id, ok := a.prompt(ctx, i18n.T(a.lang, "rules_add_id"))
			if !ok {
				return
			}
			name, ok := a.prompt(ctx, i18n.T(a.lang, "rules_add_name"))
			if !ok {
				return
			}
			group, ok := a.prompt(ctx, i18n.T(a.lang, "rules_add_group"))
			if !ok {
				return
			}
			domsRaw, ok := a.prompt(ctx, i18n.T(a.lang, "rules_add_domains"))
			if !ok {
				return
			}
			staticIPsRaw, ok := a.prompt(ctx, i18n.T(a.lang, "rules_add_static_ips"))
			if !ok {
				return
			}
			note, ok := a.prompt(ctx, i18n.T(a.lang, "rules_add_note"))
			if !ok {
				return
			}
			resolveDomsRaw, ok := a.prompt(ctx, i18n.T(a.lang, "rules_add_resolve_domains"))
			if !ok {
				return
			}
			forceCFRaw, ok := a.prompt(ctx, i18n.T(a.lang, "rules_add_force_cf"))
			if !ok {
				return
			}
			probeURL, ok := a.prompt(ctx, i18n.T(a.lang, "rules_add_probe_url"))
			if !ok {
				return
			}
			portRaw, ok := a.prompt(ctx, i18n.T(a.lang, "rules_add_port"))
			if !ok {
				return
			}
			if id == "" || domsRaw == "" {
				continue
			}
			doms := client.SplitRulePatterns(domsRaw)
			if len(doms) == 0 {
				continue
			}
			forceCF := false
			if forceCFRaw != "" {
				if v, valid := parseBoolInput(forceCFRaw); valid {
					forceCF = v
				} else {
					fmt.Fprintf(a.out, "Invalid boolean for forceCloudflare: %q\n", sanitizeTerminalText(forceCFRaw))
					continue
				}
			}
			port := 0
			if portRaw != "" {
				p, perr := strconv.Atoi(strings.TrimSpace(portRaw))
				if perr != nil || p < 0 || p > 65535 {
					fmt.Fprintf(a.out, "Invalid port: %q (must be 0-65535)\n", sanitizeTerminalText(portRaw))
					continue
				}
				port = p
			}
			if _, err := a.currentClient().UpsertRule(ctx, client.Rule{
				ID:              id,
				Name:            name,
				Group:           group,
				Enabled:         true,
				Domains:         doms,
				ResolveDomains:  splitCSVTrimmed(resolveDomsRaw),
				StaticIPs:       splitCSVTrimmed(staticIPsRaw),
				Port:            port,
				ProbeURL:        strings.TrimSpace(probeURL),
				ForceCloudflare: forceCF,
				Note:            note,
			}); err != nil {
				a.printOpFailed(err)
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "rules_saved", sanitizeTerminalText(id)))
			}
		case "e":
			pick, ok := a.prompt(ctx, i18n.T(a.lang, "rules_edit_prompt"))
			if !ok {
				return
			}
			if pick == "" {
				continue
			}
			var target *client.Rule
			if idx, err := strconv.Atoi(pick); err == nil && idx >= 1 && idx <= len(resp.Rules) {
				target = &resp.Rules[idx-1]
			} else {
				for i := range resp.Rules {
					if resp.Rules[i].ID == pick {
						target = &resp.Rules[i]
						break
					}
				}
			}
			if target == nil {
				fmt.Fprintln(a.out, i18n.T(a.lang, "rules_not_found", sanitizeTerminalText(pick)))
				continue
			}
			nameIn, ok := a.prompt(ctx, fmt.Sprintf("%s [%s]: ", strings.TrimSuffix(strings.TrimSpace(i18n.T(a.lang, "rules_add_name")), ":"), sanitizeTerminalText(target.Name)))
			if !ok {
				return
			}
			groupIn, ok := a.prompt(ctx, fmt.Sprintf("%s [%s]: ", strings.TrimSuffix(strings.TrimSpace(i18n.T(a.lang, "rules_add_group")), ":"), sanitizeTerminalText(target.Group)))
			if !ok {
				return
			}
			domsIn, ok := a.prompt(ctx, fmt.Sprintf("%s [%s]: ", strings.TrimSuffix(strings.TrimSpace(i18n.T(a.lang, "rules_add_domains")), ":"), sanitizeTerminalText(strings.Join(target.Domains, ", "))))
			if !ok {
				return
			}
			staticIn, ok := a.prompt(ctx, fmt.Sprintf("%s [%s] ('-' clear): ", strings.TrimSuffix(strings.TrimSpace(i18n.T(a.lang, "rules_add_static_ips")), ":"), sanitizeTerminalText(strings.Join(target.StaticIPs, ", "))))
			if !ok {
				return
			}
			noteIn, ok := a.prompt(ctx, fmt.Sprintf("%s [%s] ('-' clear): ", strings.TrimSuffix(strings.TrimSpace(i18n.T(a.lang, "rules_add_note")), ":"), sanitizeTerminalText(target.Note)))
			if !ok {
				return
			}
			resolveIn, ok := a.prompt(ctx, fmt.Sprintf("%s [%s] ('-' clear): ", strings.TrimSuffix(strings.TrimSpace(i18n.T(a.lang, "rules_add_resolve_domains")), ":"), sanitizeTerminalText(strings.Join(target.ResolveDomains, ", "))))
			if !ok {
				return
			}
			forceCFIn, ok := a.prompt(ctx, fmt.Sprintf("%s [%v]: ", strings.TrimSuffix(strings.TrimSpace(i18n.T(a.lang, "rules_add_force_cf")), ":"), target.ForceCloudflare))
			if !ok {
				return
			}
			probeURLIn, ok := a.prompt(ctx, fmt.Sprintf("%s [%s] ('-' clear): ", strings.TrimSuffix(strings.TrimSpace(i18n.T(a.lang, "rules_add_probe_url")), ":"), sanitizeTerminalText(target.ProbeURL)))
			if !ok {
				return
			}
			portIn, ok := a.prompt(ctx, fmt.Sprintf("%s [%d] ('0' default): ", strings.TrimSuffix(strings.TrimSpace(i18n.T(a.lang, "rules_add_port")), ":"), target.Port))
			if !ok {
				return
			}
			// Blank keeps the current value, "-" explicitly clears optional
			// fields. Skip unchanged input even when a value was retyped.
			changedText := func(raw, old string) *string {
				if raw == "" {
					return nil
				}
				if raw == "-" {
					raw = ""
				}
				if raw == old {
					return nil
				}
				return &raw
			}
			changedList := func(raw string, old []string) *[]string {
				if raw == "" {
					return nil
				}
				next := []string{}
				if raw != "-" {
					next = splitCSVTrimmed(raw)
				}
				if slices.Equal(next, old) {
					return nil
				}
				return &next
			}
			patch := client.RulePatch{
				StaticIPs:      changedList(staticIn, target.StaticIPs),
				Note:           changedText(noteIn, target.Note),
				ResolveDomains: changedList(resolveIn, target.ResolveDomains),
				ProbeURL:       changedText(probeURLIn, target.ProbeURL),
			}
			if nameIn != "" && nameIn != target.Name {
				patch.Name = &nameIn
			}
			if groupIn != "" && groupIn != target.Group {
				patch.Group = &groupIn
			}
			if domains := client.SplitRulePatterns(domsIn); len(domains) > 0 && !slices.Equal(domains, target.Domains) {
				patch.Domains = &domains
			}
			if forceCFIn != "" {
				v, valid := parseBoolInput(forceCFIn)
				if !valid {
					fmt.Fprintf(a.out, "Invalid boolean for forceCloudflare: %q\n", sanitizeTerminalText(forceCFIn))
					continue
				}
				if v != target.ForceCloudflare {
					patch.ForceCloudflare = &v
				}
			}
			if portIn != "" {
				p, perr := strconv.Atoi(strings.TrimSpace(portIn))
				if perr != nil || p < 0 || p > 65535 {
					fmt.Fprintf(a.out, "Invalid port: %q (must be 0-65535)\n", sanitizeTerminalText(portIn))
					continue
				}
				if p != target.Port {
					patch.Port = &p
				}
			}
			if patch == (client.RulePatch{}) {
				continue
			}
			patch.ExpectedVersion = &resp.Version
			if _, err := a.currentClient().PatchRule(ctx, target.ID, patch); err != nil {
				a.printOpFailed(err)
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "rules_saved", sanitizeTerminalText(target.ID)))
			}
		case "tls":
			line, ok := a.prompt(ctx, i18n.T(a.lang, "rules_tls_prompt"))
			if !ok {
				return
			}
			parts := strings.Fields(line)
			if len(parts) != 2 {
				continue
			}
			idx, err := strconv.Atoi(parts[0])
			if err != nil || idx < 1 || idx > len(resp.Rules) {
				continue
			}
			current := resp.Rules[idx-1].TLSCheck
			patch := client.RulePatch{ExpectedVersion: &resp.Version}
			if strings.EqualFold(parts[1], "inherit") {
				if current == nil {
					continue
				}
				patch.ClearTLSCheck = true
			} else {
				check, valid := parseBoolInput(parts[1])
				if !valid || (current != nil && check == *current) {
					continue
				}
				patch.TLSCheck = &check
			}
			id := resp.Rules[idx-1].ID
			if _, err := a.currentClient().PatchRule(ctx, id, patch); err != nil {
				a.printOpFailed(err)
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "rules_saved", sanitizeTerminalText(id)))
			}
		case "r", "reset":
			pick, ok := a.prompt(ctx, i18n.T(a.lang, "rules_reset_prompt"))
			if !ok {
				return
			}
			pick = strings.TrimSpace(pick)
			if pick == "" {
				continue
			}
			if pick == "*" || strings.EqualFold(pick, "all") {
				if res, rerr := a.currentClient().ResetBuiltinRules(ctx); rerr != nil {
					a.printOpFailed(rerr)
				} else {
					fmt.Fprintln(a.out, i18n.T(a.lang, "rules_reset_all_ok", len(res.Rules)))
				}
				continue
			}
			targetID := pick
			if idx, ierr := strconv.Atoi(pick); ierr == nil && idx >= 1 && idx <= len(resp.Rules) {
				targetID = resp.Rules[idx-1].ID
			}
			if _, rerr := a.currentClient().ResetRule(ctx, targetID); rerr != nil {
				a.printOpFailed(rerr)
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "rules_reset_ok", sanitizeTerminalText(targetID)))
			}
		case "d":
			id, ok := a.prompt(ctx, i18n.T(a.lang, "rules_del_prompt"))
			if !ok {
				return
			}
			if id == "" {
				continue
			}
			if _, err := a.currentClient().DeleteRule(ctx, id); err != nil {
				a.printOpFailed(err)
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "rules_deleted", sanitizeTerminalText(id)))
			}
		case "i":
			src, ok := a.prompt(ctx, i18n.T(a.lang, "rules_import_prompt"))
			if !ok {
				return
			}
			if src == "" {
				continue
			}
			sha, ok := a.prompt(ctx, i18n.T(a.lang, "rules_import_sha256"))
			if !ok {
				return
			}
			pubKey, ok := a.prompt(ctx, i18n.T(a.lang, "rules_import_ed25519_pub"))
			if !ok {
				return
			}
			sig, ok := a.prompt(ctx, i18n.T(a.lang, "rules_import_ed25519_sig"))
			if !ok {
				return
			}
			overwriteStr, ok := a.prompt(ctx, i18n.T(a.lang, "rules_import_overwrite"))
			if !ok {
				return
			}
			req := client.RuleImportRequest{
				ExpectedSHA256:   sha,
				Ed25519PublicKey: pubKey,
				Signature:        sig,
				AllowOverwrite:   strings.EqualFold(overwriteStr, "y"),
			}
			if strings.HasPrefix(src, "http://") || strings.HasPrefix(src, "https://") {
				req.URL = src
			} else {
				raw, rerr := safefs.ReadBoundedRegularFile(src, maxRuleImportBytes)
				if rerr != nil {
					a.printOpFailed(rerr)
					continue
				}
				req.Content = string(raw)
			}
			res, ierr := a.currentClient().ImportRules(ctx, req)
			if ierr != nil {
				a.printOpFailed(ierr)
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "rules_imported", res.Imported, res.Total))
			}
		case "x":
			raw, err := a.currentClient().ExportRulesYAML(ctx)
			if err != nil {
				a.printOpFailed(err)
			} else {
				fmt.Fprintf(a.out, "\n%s\n", termutil.SanitizeMultiline(string(raw)))
			}
		}
	}
}

func (a *App) menuSubscriptions(ctx context.Context) {
	for {
		resp, err := a.currentClient().ListSubscriptions(ctx)
		if err != nil {
			a.printOpFailed(err)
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
				errInfo = " ERR=" + truncate(sanitizeTerminalText(s.LastError), 32)
			}
			fmt.Fprintf(a.out, "  %2d) %s %-18s rules=%-3d int=%ds autoApply=%v %s%s\n",
				i+1, mark,
				truncate(sanitizeTerminalText(s.ID), 18),
				s.RuleCount, s.UpdateIntervalSec, s.AutoApply,
				truncate(sanitizeTerminalText(s.URL), 34),
				errInfo)
		}
		fmt.Fprintln(a.out, "\n"+i18n.T(a.lang, "subs_cmds"))
		cmd, ok := a.prompt(ctx, "subs> ")
		if !ok || strings.EqualFold(cmd, "b") || cmd == "" {
			return
		}
		if idx, err := strconv.Atoi(cmd); err == nil && idx >= 1 && idx <= len(resp.Subscriptions) {
			s := resp.Subscriptions[idx-1]
			next := !s.Enabled
			if _, err := a.currentClient().PatchSubscription(ctx, s.ID, client.SubscriptionPatch{Enabled: &next}); err != nil {
				a.printOpFailed(err)
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "op_succeeded"))
			}
			continue
		}
		switch strings.ToLower(cmd) {
		case "a":
			id, ok := a.prompt(ctx, i18n.T(a.lang, "subs_add_id"))
			if !ok {
				return
			}
			name, ok := a.prompt(ctx, i18n.T(a.lang, "subs_add_name"))
			if !ok {
				return
			}
			rawURL, ok := a.prompt(ctx, i18n.T(a.lang, "subs_add_url"))
			if !ok {
				return
			}
			intStr, ok := a.prompt(ctx, i18n.T(a.lang, "subs_add_interval"))
			if !ok {
				return
			}
			autoStr, ok := a.prompt(ctx, i18n.T(a.lang, "subs_add_auto"))
			if !ok {
				return
			}
			prefix, ok := a.prompt(ctx, i18n.T(a.lang, "subs_add_prefix"))
			if !ok {
				return
			}
			sha, ok := a.prompt(ctx, i18n.T(a.lang, "subs_add_sha256"))
			if !ok {
				return
			}
			pubKey, ok := a.prompt(ctx, i18n.T(a.lang, "subs_add_ed25519_pub"))
			if !ok {
				return
			}
			sig, ok := a.prompt(ctx, i18n.T(a.lang, "subs_add_ed25519_sig"))
			if !ok {
				return
			}
			if id == "" || rawURL == "" {
				continue
			}
			interval := 3600
			if intStr != "" {
				if v, err := strconv.Atoi(intStr); err == nil && (v == 0 || (v >= 60 && v <= 2592000)) {
					interval = v
				} else {
					fmt.Fprintf(a.out, "Invalid interval %q (must be 0 or 60-2592000)\n", sanitizeTerminalText(intStr))
					continue
				}
			}
			autoApply := !strings.EqualFold(autoStr, "n")
			if _, err := a.currentClient().UpsertSubscription(ctx, client.Subscription{
				ID: id, Name: name, URL: rawURL, Enabled: true,
				UpdateIntervalSec: interval, AutoApply: autoApply, GroupPrefix: prefix,
				ExpectedSHA256: sha, Ed25519PublicKey: pubKey, Signature: sig,
			}); err != nil {
				a.printOpFailed(err)
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "subs_saved", sanitizeTerminalText(id)))
			}
		case "s":
			id, ok := a.prompt(ctx, i18n.T(a.lang, "subs_sync_id"))
			if !ok {
				return
			}
			if id == "" {
				continue
			}
			forceStr, ok := a.prompt(ctx, i18n.T(a.lang, "subs_sync_force"))
			if !ok {
				return
			}
			applyStr, ok := a.prompt(ctx, i18n.T(a.lang, "subs_sync_apply"))
			if !ok {
				return
			}
			res, err := a.currentClient().SyncSubscription(ctx, id, client.SubscriptionSyncRequest{
				Force: strings.EqualFold(forceStr, "y"),
				Apply: strings.EqualFold(applyStr, "y"),
			})
			if err != nil {
				a.printOpFailed(err)
			} else {
				fmt.Fprintf(a.out, "%s: changed=%v notModified=%v rules=%d applied=%v %s\n",
					sanitizeTerminalText(res.SubscriptionID), res.Changed, res.NotModified, res.RuleCount, res.Applied, sanitizeTerminalText(res.Error))
				if res.ApplyOutcome != nil && res.ApplyOutcome.Failed() {
					a.printApplyOutcome(*res.ApplyOutcome, "")
				}
			}
		case "x":
			results, err := a.currentClient().SyncAllSubscriptions(ctx, client.SubscriptionSyncRequest{})
			if err != nil {
				a.printOpFailed(err)
			} else {
				for _, r := range results {
					fmt.Fprintf(a.out, "  %-18s changed=%-5v rules=%-3d applied=%-5v %s\n",
						truncate(sanitizeTerminalText(r.SubscriptionID), 18), r.Changed, r.RuleCount, r.Applied, sanitizeTerminalText(r.Error))
					if r.ApplyOutcome != nil && r.ApplyOutcome.Failed() {
						a.printApplyOutcome(*r.ApplyOutcome, "")
					}
				}
			}
		case "p":
			id, ok := a.prompt(ctx, i18n.T(a.lang, "subs_sync_id"))
			if !ok {
				return
			}
			if id == "" {
				continue
			}
			prev, err := a.currentClient().PreviewSubscription(ctx, id)
			if err != nil {
				a.printOpFailed(err)
			} else {
				sigInfo := ""
				if prev.SignatureValid != nil {
					if *prev.SignatureValid {
						sigInfo = " sig=valid"
					} else {
						sigInfo = " sig=INVALID"
					}
				}
				fmt.Fprintf(a.out, "%s: sha256=%s incoming=%d (+%d ~%d -%d)%s\n",
					sanitizeTerminalText(prev.SubscriptionID), truncate(sanitizeTerminalText(prev.SHA256), 16), prev.IncomingRules,
					len(prev.AddedIDs), len(prev.UpdatedIDs), len(prev.RemovedIDs), sigInfo)
			}
		case "d":
			id, ok := a.prompt(ctx, i18n.T(a.lang, "subs_del_id"))
			if !ok {
				return
			}
			if id == "" {
				continue
			}
			keepStr, ok := a.prompt(ctx, i18n.T(a.lang, "subs_del_keep"))
			if !ok {
				return
			}
			if _, err := a.currentClient().DeleteSubscription(ctx, id, !strings.EqualFold(keepStr, "y")); err != nil {
				a.printOpFailed(err)
			} else {
				fmt.Fprintln(a.out, i18n.T(a.lang, "subs_deleted", sanitizeTerminalText(id)))
			}
		}
	}
}
