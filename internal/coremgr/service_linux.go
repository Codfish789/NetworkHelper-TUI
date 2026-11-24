//go:build linux

package coremgr

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
)

const systemdUnitPath = "/etc/systemd/system/networkhelper-core.service"

func configureDetached(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

func platformServiceStatus(ctx context.Context) ServiceStatus {
	st := ServiceStatus{
		Platform: "linux",
		Manager:  "systemd",
		UnitPath: systemdUnitPath,
	}
	if _, err := os.Stat(systemdUnitPath); err == nil {
		st.Installed = true
	}
	if _, err := exec.LookPath("systemctl"); err != nil {
		st.Detail = "systemctl not found"
		return st
	}
	out, err := exec.CommandContext(ctx, "systemctl", "is-active", "networkhelper-core.service").CombinedOutput()
	state := strings.TrimSpace(string(out))
	st.Running = err == nil && state == "active"
	st.Detail = state
	return st
}

func platformInstallService(ctx context.Context, opts LaunchOptions) error {
	if _, err := exec.LookPath("systemctl"); err != nil {
		return fmt.Errorf("systemd is required for Linux service installation")
	}
	ipc := opts.ControlIPC
	if ipc == "" {
		ipc = "/run/networkhelper-core/core.sock"
	}
	unit := BuildSystemdUnit(opts.CoreBinary, opts.DataDir, opts.ControlListen, ipc)
	if err := os.WriteFile(systemdUnitPath, []byte(unit), 0o644); err != nil {
		return fmt.Errorf("write %s (root/sudo required): %w", systemdUnitPath, err)
	}
	if out, err := exec.CommandContext(ctx, "systemctl", "daemon-reload").CombinedOutput(); err != nil {
		return fmt.Errorf("systemctl daemon-reload: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	if out, err := exec.CommandContext(ctx, "systemctl", "enable", "--now", "networkhelper-core.service").CombinedOutput(); err != nil {
		return fmt.Errorf("systemctl enable --now: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func platformUninstallService(ctx context.Context) error {
	_, _ = exec.CommandContext(ctx, "systemctl", "disable", "--now", "networkhelper-core.service").CombinedOutput()
	if err := os.Remove(systemdUnitPath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove %s: %w", systemdUnitPath, err)
	}
	_, _ = exec.CommandContext(ctx, "systemctl", "daemon-reload").CombinedOutput()
	return nil
}
