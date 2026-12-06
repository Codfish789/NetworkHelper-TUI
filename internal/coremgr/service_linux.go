//go:build linux

package coremgr

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

const systemdUnitPath = "/etc/systemd/system/networkhelper-core.service"
const desktopServiceUnitPath = "/etc/systemd/system/networkhelper-service.service"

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
	sysCtl, err := ResolveSystemBinary("systemctl")
	if err != nil {
		st.Detail = "systemctl not found"
		return st
	}
	out, err := exec.CommandContext(ctx, sysCtl, "is-active", "networkhelper-core.service").CombinedOutput()
	state := strings.TrimSpace(string(out))
	st.Running = err == nil && state == "active"
	st.Detail = state
	return st
}

func platformInstallService(ctx context.Context, opts LaunchOptions) error {
	if _, err := os.Stat(desktopServiceUnitPath); err == nil {
		return fmt.Errorf("desktop supervisor service (%s) is already installed; uninstall it first to avoid port conflicts", desktopServiceUnitPath)
	}
	sysCtl, err := ResolveSystemBinary("systemctl")
	if err != nil {
		return fmt.Errorf("systemd is required for Linux service installation")
	}
	if err := verifyAndHardenServiceDataDir(opts.DataDir); err != nil {
		return err
	}
	ipc := opts.ControlIPC
	if ipc == "" {
		ipc = "/run/networkhelper-core/core.sock"
	}
	unit, err := BuildSystemdUnit(opts.CoreBinary, opts.DataDir, opts.ControlListen, ipc)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(systemdUnitPath), ".networkhelper-core-*.service.tmp")
	if err != nil {
		return fmt.Errorf("create temp unit file (root/sudo required): %w", err)
	}
	tmpPath := tmp.Name()
	if _, err := tmp.WriteString(unit); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("chmod temp unit file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("sync temp unit file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, systemdUnitPath); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("install %s (root/sudo required): %w", systemdUnitPath, err)
	}
	if out, err := exec.CommandContext(ctx, sysCtl, "daemon-reload").CombinedOutput(); err != nil {
		return fmt.Errorf("systemctl daemon-reload: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	if out, err := exec.CommandContext(ctx, sysCtl, "enable", "networkhelper-core.service").CombinedOutput(); err != nil {
		return fmt.Errorf("systemctl enable: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	if out, err := exec.CommandContext(ctx, sysCtl, "restart", "networkhelper-core.service").CombinedOutput(); err != nil {
		return fmt.Errorf("systemctl restart: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func platformUninstallService(ctx context.Context) error {
	if sysCtl, err := ResolveSystemBinary("systemctl"); err == nil {
		_, _ = exec.CommandContext(ctx, sysCtl, "disable", "--now", "networkhelper-core.service").CombinedOutput()
	}
	if err := os.Remove(systemdUnitPath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove %s: %w", systemdUnitPath, err)
	}
	if sysCtl, err := ResolveSystemBinary("systemctl"); err == nil {
		_, _ = exec.CommandContext(ctx, sysCtl, "daemon-reload").CombinedOutput()
	}
	return nil
}
