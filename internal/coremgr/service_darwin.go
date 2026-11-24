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
const defaultDarwinCoreIPC = "/var/run/networkhelper-core/core.sock"
const launchctlBin = "/bin/launchctl"

func configureDetached(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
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
	st.Running = err == nil && strings.Contains(string(out), "state = running")
	st.Detail = strings.TrimSpace(string(out))
	return st
}

func platformInstallService(ctx context.Context, opts LaunchOptions) error {
	if _, err := os.Stat(desktopPlistPath); err == nil {
		return fmt.Errorf("desktop supervisor LaunchDaemon (%s) is already installed; uninstall it first to avoid conflicts", desktopPlistPath)
	}
	if err := os.MkdirAll(opts.DataDir, 0o700); err != nil {
		return fmt.Errorf("create service dataDir %s: %w", opts.DataDir, err)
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
	_ = tmp.Chmod(0o644)
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, launchdPlistPath); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("install %s (sudo required): %w", launchdPlistPath, err)
	}

	_, _ = exec.CommandContext(ctx, launchctlBin, "bootout", "system", launchdPlistPath).CombinedOutput()
	// Wait briefly for launchd teardown before bootstrapping the updated plist.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, perr := exec.CommandContext(ctx, launchctlBin, "print", "system/org.networkhelper.core").CombinedOutput(); perr != nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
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
