package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/Codfish789/NetworkHelper-TUI/internal/buildinfo"
	"github.com/Codfish789/NetworkHelper-TUI/internal/termutil"
	"github.com/Codfish789/NetworkHelper-TUI/internal/updater"
)

var (
	updaterCheckFn = updater.CheckLatest
	updaterApplyFn = updater.ApplyChecked
)

func runUpdateCommand(ctx context.Context, args []string, asJSON bool) int {
	action := "check"
	var rest []string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		action = strings.ToLower(strings.TrimSpace(args[0]))
		rest = args[1:]
	} else {
		rest = args
	}

	switch action {
	case "check":
		if len(rest) > 0 {
			fmt.Fprintf(os.Stderr, "unexpected update check arguments: %v\n", rest)
			return 2
		}
		res, err := updaterCheckFn(ctx, buildinfo.Version)
		if err != nil {
			fmt.Fprintf(os.Stderr, "update check error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(res)
			return 0
		}
		fmt.Printf("Current : v%s\n", termutil.Sanitize(res.CurrentVersion))
		if res.NoReleaseYet {
			fmt.Println("Latest  : (no stable release published yet)")
			fmt.Println("Status  : No stable release available yet")
			return 0
		}
		fmt.Printf("Latest  : v%s\n", termutil.Sanitize(res.LatestVersion))
		if res.UpdateAvailable {
			fmt.Println("Status  : Update available (run `nhctl update apply` to install)")
		} else {
			fmt.Println("Status  : Up to date")
		}
		if res.AssetName != "" {
			fmt.Printf("Asset   : %s\n", termutil.Sanitize(res.AssetName))
		}
		shaState := "unavailable"
		if res.SHA256Available {
			shaState = "available (SHA256SUMS.txt)"
		}
		fmt.Printf("SHA-256 : %s\n", shaState)
		if res.ReleaseURL != "" {
			fmt.Printf("Release : %s\n", termutil.Sanitize(res.ReleaseURL))
		}
		return 0

	case "apply":
		fs := flag.NewFlagSet("update apply", flag.ContinueOnError)
		var yes bool
		fs.BoolVar(&yes, "yes", false, "Confirm self-update without interactive prompt")
		fs.BoolVar(&yes, "y", false, "Shorthand for --yes")
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		if fs.NArg() > 0 {
			fmt.Fprintf(os.Stderr, "unexpected update apply arguments: %v\n", fs.Args())
			return 2
		}

		check, err := updaterCheckFn(ctx, buildinfo.Version)
		if err != nil {
			fmt.Fprintf(os.Stderr, "update apply check error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if check.NoReleaseYet {
			out := updater.ApplyResult{
				PreviousVersion: check.CurrentVersion,
				NoReleaseYet:    true,
				Message:         "no stable release published yet",
			}
			if asJSON {
				printJSON(out)
			} else {
				fmt.Printf("nhctl v%s: no stable release published yet.\n", termutil.Sanitize(check.CurrentVersion))
			}
			return 0
		}
		if !check.UpdateAvailable {
			out := updater.ApplyResult{
				PreviousVersion: check.CurrentVersion,
				UpdatedVersion:  check.LatestVersion,
				ReleaseURL:      check.ReleaseURL,
				Message:         "already up to date",
			}
			if asJSON {
				printJSON(out)
			} else {
				fmt.Printf("nhctl v%s is already up to date (latest: v%s).\n",
					termutil.Sanitize(check.CurrentVersion), termutil.Sanitize(check.LatestVersion))
			}
			return 0
		}

		if !yes {
			if asJSON {
				fmt.Fprintln(os.Stderr, "update apply error: --yes is required when using --json")
				return 2
			}
			fmt.Printf("Update nhctl v%s -> v%s (%s, SHA-256 verified)? [y/N]: ",
				termutil.Sanitize(check.CurrentVersion),
				termutil.Sanitize(check.LatestVersion),
				termutil.Sanitize(check.AssetName))
			line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
			ans := strings.ToLower(strings.TrimSpace(line))
			if ans != "y" && ans != "yes" {
				fmt.Println("Update canceled.")
				return 0
			}
		}

		res, err := updaterApplyFn(ctx, check, updater.ApplyOptions{
			CurrentVersion: buildinfo.Version,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "update apply error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if asJSON {
			printJSON(res)
			return 0
		}
		if !res.Updated {
			fmt.Println(termutil.Sanitize(res.Message))
			return 0
		}
		fmt.Printf("Updated : nhctl v%s -> v%s\n", termutil.Sanitize(res.PreviousVersion), termutil.Sanitize(res.UpdatedVersion))
		if res.ExecutablePath != "" {
			fmt.Printf("Binary  : %s\n", termutil.Sanitize(res.ExecutablePath))
		}
		if res.SHA256 != "" {
			fmt.Printf("SHA-256 : %s\n", termutil.Sanitize(res.SHA256))
		}
		if res.ReleaseURL != "" {
			fmt.Printf("Release : %s\n", termutil.Sanitize(res.ReleaseURL))
		}
		return 0

	default:
		fmt.Fprintf(os.Stderr, "unknown update action: %s (use check|apply)\n", termutil.Sanitize(action))
		return 2
	}
}
