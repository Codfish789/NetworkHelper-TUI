//go:build windows

package coremgr

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"syscall"
)

const windowsTaskName = "NetworkHelper-Core"
const createNoWindow = 0x08000000
const detachedProcess = 0x00000008

func configureDetached(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow | detachedProcess,
	}
}

func runHidden(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func platformServiceStatus(ctx context.Context) ServiceStatus {
	st := ServiceStatus{
		Platform: "windows",
		Manager:  "windows-task",
		UnitPath: windowsTaskName,
	}
	out, err := runHidden(ctx, "schtasks", "/Query", "/TN", windowsTaskName, "/FO", "LIST")
	if err != nil {
		st.Installed = false
		st.Detail = "not installed"
		return st
	}
	st.Installed = true
	low := strings.ToLower(out)
	st.Running = strings.Contains(low, "running") || strings.Contains(out, "正在运行")
	st.Detail = "registered in Windows Task Scheduler (SYSTEM/highest privileges)"
	return st
}

func platformInstallService(ctx context.Context, opts LaunchOptions) error {
	if strings.Count(opts.CoreBinary, "%") >= 2 || strings.Count(opts.DataDir, "%") >= 2 {
		return fmt.Errorf("paths containing paired %% characters are rejected to prevent Windows environment variable expansion")
	}
	tr := fmt.Sprintf(`"%s" serve --mode service --data-dir "%s"`, opts.CoreBinary, opts.DataDir)
	if opts.ControlListen != "" {
		tr += fmt.Sprintf(` --control-listen "%s"`, opts.ControlListen)
	}
	if opts.ControlIPC != "" {
		tr += fmt.Sprintf(` --control-ipc "%s"`, opts.ControlIPC)
	}
	out, err := runHidden(ctx, "schtasks", "/Create", "/F", "/TN", windowsTaskName,
		"/SC", "ONSTART", "/RU", "SYSTEM", "/RL", "HIGHEST", "/TR", tr)
	if err != nil {
		return fmt.Errorf("schtasks create failed (Administrator privileges required): %w (%s)", err, strings.TrimSpace(out))
	}
	_, _ = runHidden(ctx, "schtasks", "/Run", "/TN", windowsTaskName)
	return nil
}

func platformUninstallService(ctx context.Context) error {
	_, _ = runHidden(ctx, "schtasks", "/End", "/TN", windowsTaskName)
	out, err := runHidden(ctx, "schtasks", "/Delete", "/F", "/TN", windowsTaskName)
	if err != nil {
		return fmt.Errorf("schtasks delete failed: %w (%s)", err, strings.TrimSpace(out))
	}
	return nil
}
