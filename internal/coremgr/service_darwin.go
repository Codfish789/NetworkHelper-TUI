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
	out, err := exec.CommandContext(ctx, "launchctl", "list", "org.networkhelper.core").CombinedOutput()
	st.Running = err == nil && strings.Contains(string(out), "PID")
	st.Detail = strings.TrimSpace(string(out))
	return st
}

func platformInstallService(ctx context.Context, opts LaunchOptions) error {
	plist := BuildLaunchdPlist(opts.CoreBinary, opts.DataDir, opts.ControlListen, opts.ControlIPC)
	if err := os.WriteFile(launchdPlistPath, []byte(plist), 0o644); err != nil {
		return fmt.Errorf("write %s (sudo required): %w", launchdPlistPath, err)
	}
	if out, err := exec.CommandContext(ctx, "launchctl", "load", "-w", launchdPlistPath).CombinedOutput(); err != nil {
		return fmt.Errorf("launchctl load: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func platformUninstallService(ctx context.Context) error {
	_, _ = exec.CommandContext(ctx, "launchctl", "unload", "-w", launchdPlistPath).CombinedOutput()
	if err := os.Remove(launchdPlistPath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove %s: %w", launchdPlistPath, err)
	}
	return nil
}
