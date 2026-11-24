//go:build darwin

package coremgr

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
)

const launchdPlistPath = "/Library/LaunchDaemons/org.networkhelper.core.plist"
const desktopPlistPath = "/Library/LaunchDaemons/org.networkhelper.service.plist"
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
	plist, err := BuildLaunchdPlist(opts.CoreBinary, opts.DataDir, opts.ControlListen, opts.ControlIPC)
	if err != nil {
		return err
	}
	if err := os.WriteFile(launchdPlistPath, []byte(plist), 0o644); err != nil {
		return fmt.Errorf("write %s (sudo required): %w", launchdPlistPath, err)
	}
	_, _ = exec.CommandContext(ctx, launchctlBin, "bootout", "system", launchdPlistPath).CombinedOutput()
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
