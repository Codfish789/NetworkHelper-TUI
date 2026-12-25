//go:build darwin

package coremgr

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const launchdPlistPath = "/Library/LaunchDaemons/org.networkhelper.core.plist"
const desktopPlistPath = "/Library/LaunchDaemons/org.networkhelper.service.plist"
const webuiLaunchdLabel = "org.networkhelper.webui"
const webuiLaunchdPlistPath = "/Library/LaunchDaemons/" + webuiLaunchdLabel + ".plist"
const defaultDarwinCoreIPC = "/var/run/networkhelper-core/core.sock"
const launchctlBin = "/bin/launchctl"

func configureDetached(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

func configureManaged(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func bindManagedParentDeath(_ int) (func(), error) {
	return nil, nil
}

func platformServiceStatus(ctx context.Context) ServiceStatus {
	st := ServiceStatus{
		Platform: "darwin",
		Manager:  "launchd",
		UnitPath: launchdPlistPath,
	}
	if _, err := os.Stat(launchdPlistPath); err == nil {
		st.Installed = true
	}
	out, err := exec.CommandContext(ctx, launchctlBin, "print", "system/org.networkhelper.core").CombinedOutput()
	raw := string(out)
	st.Running = err == nil && strings.Contains(raw, "state = running")
	st.Detail = summarizeLaunchctlOutput(raw, err)
	return st
}

func summarizeLaunchctlOutput(raw string, err error) string {
	for _, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "state =") {
			return trimmed
		}
	}
	if err != nil {
		for _, line := range strings.Split(raw, "\n") {
			trimmed := strings.TrimSpace(line)
			if trimmed != "" {
				if len(trimmed) > 160 {
					return trimmed[:160]
				}
				return trimmed
			}
		}
		return "not loaded"
	}
	return "loaded"
}

func platformInstallService(ctx context.Context, opts LaunchOptions) error {
	if _, err := os.Stat(desktopPlistPath); err == nil {
		return fmt.Errorf("desktop supervisor LaunchDaemon (%s) is already installed; uninstall it first to avoid conflicts", desktopPlistPath)
	}
	if err := verifyAndHardenServiceDataDir(opts.DataDir); err != nil {
		return err
	}
	ipc := strings.TrimSpace(opts.ControlIPC)
	if ipc == "" {
		ipc = defaultDarwinCoreIPC
	}
	plist, err := BuildLaunchdPlist(opts.CoreBinary, opts.DataDir, opts.ControlListen, ipc)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(launchdPlistPath), ".org.networkhelper.core-*.plist.tmp")
	if err != nil {
		return fmt.Errorf("create temp plist (sudo required): %w", err)
	}
	tmpPath := tmp.Name()
	if _, err := tmp.WriteString(plist); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("chmod temp plist: %w", err)
	}
	if os.Geteuid() == 0 {
		if err := tmp.Chown(0, 0); err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
			return fmt.Errorf("chown temp plist to root:wheel: %w", err)
		}
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("sync temp plist: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, launchdPlistPath); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("install %s (sudo required): %w", launchdPlistPath, err)
	}

	_, _ = exec.CommandContext(ctx, launchctlBin, "bootout", "system", launchdPlistPath).CombinedOutput()
	// Wait up to 10s for launchd teardown before bootstrapping the updated plist.
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if _, perr := exec.CommandContext(ctx, launchctlBin, "print", "system/org.networkhelper.core").CombinedOutput(); perr != nil {
			break
		}
		time.Sleep(150 * time.Millisecond)
	}
	if out, err := exec.CommandContext(ctx, launchctlBin, "bootstrap", "system", launchdPlistPath).CombinedOutput(); err != nil {
		return fmt.Errorf("launchctl bootstrap: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func platformUninstallService(ctx context.Context) error {
	_, _ = exec.CommandContext(ctx, launchctlBin, "bootout", "system", launchdPlistPath).CombinedOutput()
	if err := os.Remove(launchdPlistPath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove %s: %w", launchdPlistPath, err)
	}
	return nil
}

func waitLaunchdUnloaded(ctx context.Context, label string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if _, perr := exec.CommandContext(ctx, launchctlBin, "print", "system/"+label).CombinedOutput(); perr != nil {
			return nil
		}
		timer := time.NewTimer(150 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	return fmt.Errorf("launchd service %s remained loaded after %s", label, timeout)
}

func platformStartService(ctx context.Context) error {
	if out, err := exec.CommandContext(ctx, launchctlBin, "bootstrap", "system", launchdPlistPath).CombinedOutput(); err != nil {
		if kout, kerr := exec.CommandContext(ctx, launchctlBin, "kickstart", "-k", "system/org.networkhelper.core").CombinedOutput(); kerr != nil {
			return fmt.Errorf("launchctl start: %w (%s; %s)", err, strings.TrimSpace(string(out)), strings.TrimSpace(string(kout)))
		}
	}
	return nil
}

func platformStopService(ctx context.Context) error {
	if out, err := exec.CommandContext(ctx, launchctlBin, "bootout", "system", launchdPlistPath).CombinedOutput(); err != nil {
		if _, perr := exec.CommandContext(ctx, launchctlBin, "print", "system/org.networkhelper.core").CombinedOutput(); perr != nil {
			return nil
		}
		return fmt.Errorf("launchctl bootout: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return waitLaunchdUnloaded(ctx, "org.networkhelper.core", 10*time.Second)
}

func platformWebUIServiceStatus(ctx context.Context) ServiceStatus {
	st := ServiceStatus{
		Platform: "darwin",
		Manager:  "launchd",
		UnitPath: webuiLaunchdPlistPath,
	}
	if _, err := os.Stat(webuiLaunchdPlistPath); err == nil {
		st.Installed = true
	}
	out, err := exec.CommandContext(ctx, launchctlBin, "print", "system/"+webuiLaunchdLabel).CombinedOutput()
	raw := string(out)
	st.Running = err == nil && strings.Contains(raw, "state = running")
	st.Detail = summarizeLaunchctlOutput(raw, err)
	return st
}

func platformInstallWebUIService(ctx context.Context, opts WebUIServiceOptions) error {
	if err := verifyAndHardenServiceDataDir(opts.DataDir); err != nil {
		return err
	}
	plist, err := BuildWebUILaunchdPlistWithOptions(opts)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(webuiLaunchdPlistPath), "."+webuiLaunchdLabel+"-*.plist.tmp")
	if err != nil {
		return fmt.Errorf("create temp plist (sudo required): %w", err)
	}
	tmpPath := tmp.Name()
	if _, err := tmp.WriteString(plist); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("chmod temp plist: %w", err)
	}
	if os.Geteuid() == 0 {
		if err := tmp.Chown(0, 0); err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
			return fmt.Errorf("chown temp plist to root:wheel: %w", err)
		}
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("sync temp plist: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, webuiLaunchdPlistPath); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("install %s (sudo required): %w", webuiLaunchdPlistPath, err)
	}
	_, _ = exec.CommandContext(ctx, launchctlBin, "bootout", "system", webuiLaunchdPlistPath).CombinedOutput()
	_ = waitLaunchdUnloaded(ctx, webuiLaunchdLabel, 10*time.Second)
	if out, err := exec.CommandContext(ctx, launchctlBin, "bootstrap", "system", webuiLaunchdPlistPath).CombinedOutput(); err != nil {
		return fmt.Errorf("launchctl bootstrap: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func platformUninstallWebUIService(ctx context.Context) error {
	_, _ = exec.CommandContext(ctx, launchctlBin, "bootout", "system", webuiLaunchdPlistPath).CombinedOutput()
	if err := os.Remove(webuiLaunchdPlistPath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove %s: %w", webuiLaunchdPlistPath, err)
	}
	return nil
}

func platformRestartWebUIService(ctx context.Context) error {
	if out, err := exec.CommandContext(ctx, launchctlBin, "kickstart", "-k", "system/"+webuiLaunchdLabel).CombinedOutput(); err == nil {
		return nil
	} else {
		_, _ = exec.CommandContext(ctx, launchctlBin, "bootout", "system", webuiLaunchdPlistPath).CombinedOutput()
		_ = waitLaunchdUnloaded(ctx, webuiLaunchdLabel, 10*time.Second)
		if bout, berr := exec.CommandContext(ctx, launchctlBin, "bootstrap", "system", webuiLaunchdPlistPath).CombinedOutput(); berr != nil {
			return fmt.Errorf("launchctl restart %s: %w (%s; %s)", webuiLaunchdLabel, berr, strings.TrimSpace(string(out)), strings.TrimSpace(string(bout)))
		}
	}
	return nil
}
