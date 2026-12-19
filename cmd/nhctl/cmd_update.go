package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/Codfish789/NetworkHelper-TUI/internal/buildinfo"
	"github.com/Codfish789/NetworkHelper-TUI/internal/client"
	"github.com/Codfish789/NetworkHelper-TUI/internal/coremgr"
	"github.com/Codfish789/NetworkHelper-TUI/internal/termutil"
	"github.com/Codfish789/NetworkHelper-TUI/internal/updater"
)

var (
	updaterCheckFn         = updater.CheckLatest
	updaterApplyFn         = updater.ApplyChecked
	coreUpdaterCheckFn     = updater.CheckLatestCore
	coreUpdaterApplyFn     = updater.ApplyCoreChecked
	coreMgrStatusServiceFn = coremgr.StatusService
	coreMgrStopServiceFn   = coremgr.StopService
	coreMgrStartServiceFn  = coremgr.StartService
	coreMgrStartDetachedFn = coremgr.StartDetached
	coreMgrFindBinaryFn    = coremgr.FindCoreBinary
	coreMgrFindSvcBinaryFn = coremgr.FindCoreBinaryForService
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
		sigState := "unavailable"
		if res.SignatureAvailable {
			sigState = "available (SHA256SUMS.txt.sig)"
		}
		fmt.Printf("Ed25519 : %s\n", sigState)
		if res.ReleaseURL != "" {
			fmt.Printf("Release : %s\n", termutil.Sanitize(res.ReleaseURL))
		}
		return 0

	case "apply":
		fs := flag.NewFlagSet("update apply", flag.ContinueOnError)
		var yes bool
		var pubKey string
		fs.BoolVar(&yes, "yes", false, "Confirm self-update without interactive prompt")
		fs.BoolVar(&yes, "y", false, "Shorthand for --yes")
		fs.StringVar(&pubKey, "pubkey", "", "Optional Ed25519 public key (hex, base64, or PKIX PEM) for SHA256SUMS.txt.sig verification")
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
			PublicKey:      pubKey,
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
		if res.SignatureVerified {
			fmt.Println("Ed25519 : verified")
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

func detectCoreVersion(ctx context.Context, cli *client.Client, explicitBin string) (version string, running bool, err error) {
	if cli != nil {
		if snap, serr := cli.Snapshot(ctx); serr == nil && strings.TrimSpace(snap.Info.Version) != "" {
			return strings.TrimSpace(snap.Info.Version), true, nil
		}
	}
	bin, ferr := coreMgrFindBinaryFn(explicitBin)
	if ferr != nil {
		return "", false, fmt.Errorf("cannot determine current Core version (Core unreachable and %w)", ferr)
	}
	vctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, oerr := exec.CommandContext(vctx, bin, "version").CombinedOutput()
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

func backupBinaryFile(src string) (string, error) {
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

func restoreBinaryBackup(backupPath, targetPath string) error {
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

func runCoreUpdateCommand(ctx context.Context, cli *client.Client, g globalOpts, args []string) int {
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
			fmt.Fprintf(os.Stderr, "unexpected core update check arguments: %v\n", rest)
			return 2
		}
		curVer, _, err := detectCoreVersion(ctx, cli, g.coreBin)
		if err != nil {
			fmt.Fprintf(os.Stderr, "core update check error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		res, err := coreUpdaterCheckFn(ctx, curVer)
		if err != nil {
			fmt.Fprintf(os.Stderr, "core update check error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if g.asJSON {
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
			fmt.Println("Status  : Update available (run `nhctl core update apply` to install)")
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
		sigState := "unavailable"
		if res.SignatureAvailable {
			sigState = "available (SHA256SUMS.txt.sig)"
		}
		fmt.Printf("Ed25519 : %s\n", sigState)
		if res.ReleaseURL != "" {
			fmt.Printf("Release : %s\n", termutil.Sanitize(res.ReleaseURL))
		}
		return 0

	case "apply":
		fs := flag.NewFlagSet("core update apply", flag.ContinueOnError)
		var yes bool
		var pubKey string
		fs.BoolVar(&yes, "yes", false, "Confirm Core binary update without interactive prompt")
		fs.BoolVar(&yes, "y", false, "Shorthand for --yes")
		fs.StringVar(&pubKey, "pubkey", "", "Optional Ed25519 public key (hex, base64, or PKIX PEM) for SHA256SUMS.txt.sig verification")
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		if fs.NArg() > 0 {
			fmt.Fprintf(os.Stderr, "unexpected core update apply arguments: %v\n", fs.Args())
			return 2
		}

		curVer, wasRunning, err := detectCoreVersion(ctx, cli, g.coreBin)
		if err != nil {
			fmt.Fprintf(os.Stderr, "core update apply error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		svcStatus := coreMgrStatusServiceFn(ctx)
		wasServiceRunning := svcStatus.Installed && svcStatus.Running
		var targetBin string
		if wasServiceRunning {
			targetBin, err = coreMgrFindSvcBinaryFn(g.coreBin)
		} else {
			targetBin, err = coreMgrFindBinaryFn(g.coreBin)
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "core update apply error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}

		check, err := coreUpdaterCheckFn(ctx, curVer)
		if err != nil {
			fmt.Fprintf(os.Stderr, "core update apply check error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}
		if check.NoReleaseYet {
			out := updater.ApplyResult{
				PreviousVersion: check.CurrentVersion,
				NoReleaseYet:    true,
				Message:         "no stable release published yet",
			}
			if g.asJSON {
				printJSON(out)
			} else {
				fmt.Printf("networkhelper-core v%s: no stable release published yet.\n", termutil.Sanitize(check.CurrentVersion))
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
			if g.asJSON {
				printJSON(out)
			} else {
				fmt.Printf("networkhelper-core v%s is already up to date (latest: v%s).\n",
					termutil.Sanitize(check.CurrentVersion), termutil.Sanitize(check.LatestVersion))
			}
			return 0
		}

		if !yes {
			if g.asJSON {
				fmt.Fprintln(os.Stderr, "core update apply error: --yes is required when using --json")
				return 2
			}
			fmt.Printf("Update networkhelper-core v%s -> v%s at %s (%s, SHA-256 verified)? [y/N]: ",
				termutil.Sanitize(check.CurrentVersion),
				termutil.Sanitize(check.LatestVersion),
				termutil.Sanitize(targetBin),
				termutil.Sanitize(check.AssetName))
			line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
			ans := strings.ToLower(strings.TrimSpace(line))
			if ans != "y" && ans != "yes" {
				fmt.Println("Update canceled.")
				return 0
			}
		}

		var backupPath string
		coreStopped := false
		defer func() {
			if backupPath != "" {
				_ = os.Remove(backupPath)
			}
		}()

		restartCore := func() error {
			if wasServiceRunning {
				return coreMgrStartServiceFn(ctx)
			}
			if wasRunning {
				_, serr := coreMgrStartDetachedFn(coremgr.LaunchOptions{
					CoreBinary: targetBin,
					DataDir:    g.dataDir,
					ControlIPC: g.coreIPC,
				})
				return serr
			}
			return nil
		}

		// Keep Core running while downloading and cryptographically verifying the release
		// (so GitHub acceleration/SNI proxy stays online), and stop it only right before swap.
		beforeReplace := func(stopCtx context.Context) error {
			bp, berr := backupBinaryFile(targetBin)
			if berr != nil {
				return fmt.Errorf("backup %s: %w", targetBin, berr)
			}
			backupPath = bp
			if wasServiceRunning {
				if serr := coreMgrStopServiceFn(stopCtx); serr != nil {
					return fmt.Errorf("stop service: %w", serr)
				}
				coreStopped = true
				return nil
			}
			if wasRunning && cli != nil {
				_ = cli.ShutdownCore(stopCtx)
				coreStopped = true
				timer := time.NewTimer(500 * time.Millisecond)
				select {
				case <-stopCtx.Done():
					timer.Stop()
					return stopCtx.Err()
				case <-timer.C:
				}
			}
			return nil
		}

		res, err := coreUpdaterApplyFn(ctx, check, updater.ApplyOptions{
			CurrentVersion:   curVer,
			TargetExecutable: targetBin,
			PublicKey:        pubKey,
			BeforeReplace:    beforeReplace,
		})
		if err != nil {
			if coreStopped {
				if rberr := restoreBinaryBackup(backupPath, targetBin); rberr != nil {
					fmt.Fprintf(os.Stderr, "core update rollback warning: %s\n", termutil.Sanitize(rberr.Error()))
				} else {
					backupPath = ""
				}
				if rerr := restartCore(); rerr != nil {
					fmt.Fprintf(os.Stderr, "core update restart warning after failure: %s\n", termutil.Sanitize(rerr.Error()))
				}
			}
			fmt.Fprintf(os.Stderr, "core update apply error: %s\n", termutil.Sanitize(err.Error()))
			return 1
		}

		if res.Updated && coreStopped {
			if rerr := restartCore(); rerr != nil {
				if rberr := restoreBinaryBackup(backupPath, targetBin); rberr != nil {
					fmt.Fprintf(os.Stderr, "core update rollback error: %s\n", termutil.Sanitize(rberr.Error()))
				} else {
					backupPath = ""
					_ = restartCore()
				}
				fmt.Fprintf(os.Stderr, "core update restart error (rolled back): %s\n", termutil.Sanitize(rerr.Error()))
				return 1
			}
		}

		if g.asJSON {
			printJSON(res)
			return 0
		}
		if !res.Updated {
			fmt.Println(termutil.Sanitize(res.Message))
			return 0
		}
		fmt.Printf("Updated : networkhelper-core v%s -> v%s\n", termutil.Sanitize(res.PreviousVersion), termutil.Sanitize(res.UpdatedVersion))
		if res.ExecutablePath != "" {
			fmt.Printf("Binary  : %s\n", termutil.Sanitize(res.ExecutablePath))
		}
		if res.SHA256 != "" {
			fmt.Printf("SHA-256 : %s\n", termutil.Sanitize(res.SHA256))
		}
		if res.SignatureVerified {
			fmt.Println("Ed25519 : verified")
		}
		if wasServiceRunning {
			fmt.Println("Service : restarted")
		} else if wasRunning {
			fmt.Println("Core    : restarted")
		}
		return 0

	default:
		fmt.Fprintf(os.Stderr, "unknown core update action: %s (use check|apply)\n", termutil.Sanitize(action))
		return 2
	}
}
