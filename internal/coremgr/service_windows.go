//go:build windows

package coremgr

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
)

const windowsTaskName = "NetworkHelper-Core"
const defaultWindowsCoreIPC = `\\.\pipe\networkhelper-core`
const createNoWindow = 0x08000000
const detachedProcess = 0x00000008

func configureDetached(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow | detachedProcess,
	}
}

func runHidden(ctx context.Context, binPath string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, binPath, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// ValidateWindowsTaskArg rejects quotes, control chars, trailing backslashes, and paired % expansion tokens.
func ValidateWindowsTaskArg(label, val string) error {
	if err := ValidateServiceArg(label, val); err != nil {
		return err
	}
	if strings.Contains(val, `"`) {
		return fmt.Errorf("%s cannot contain double-quote characters", label)
	}
	if strings.HasSuffix(val, `\`) {
		return fmt.Errorf("%s cannot end with a trailing backslash", label)
	}
	if strings.Count(val, "%") >= 2 {
		return fmt.Errorf("%s containing paired %% characters is rejected to prevent environment variable expansion", label)
	}
	return nil
}

// BuildWindowsTaskAction validates all arguments and builds a safe Windows Task Scheduler command string.
func BuildWindowsTaskAction(opts LaunchOptions) (string, error) {
	for _, pair := range [][2]string{
		{"coreBinary", opts.CoreBinary},
		{"dataDir", opts.DataDir},
		{"controlListen", opts.ControlListen},
		{"controlIPC", opts.ControlIPC},
	} {
		if pair[1] == "" {
			continue
		}
		if err := ValidateWindowsTaskArg(pair[0], pair[1]); err != nil {
			return "", err
		}
	}
	tr := fmt.Sprintf(`"%s" serve --mode service --data-dir "%s"`, opts.CoreBinary, opts.DataDir)
	if opts.ControlListen != "" {
		tr += fmt.Sprintf(` --control-listen "%s"`, opts.ControlListen)
	}
	if opts.ControlIPC != "" {
		tr += fmt.Sprintf(` --control-ipc "%s"`, opts.ControlIPC)
	}
	return tr, nil
}

// BuildWindowsTaskXML generates a hardened Windows Task Scheduler 1.2 XML definition with
// unlimited runtime (PT0S), battery operation enabled, and automatic failure restart.
func BuildWindowsTaskXML(opts LaunchOptions) (string, error) {
	ipc := strings.TrimSpace(opts.ControlIPC)
	if ipc == "" {
		ipc = defaultWindowsCoreIPC
	}
	opts.ControlIPC = ipc
	for _, pair := range [][2]string{
		{"coreBinary", opts.CoreBinary},
		{"dataDir", opts.DataDir},
		{"controlListen", opts.ControlListen},
		{"controlIPC", opts.ControlIPC},
	} {
		if pair[1] == "" {
			continue
		}
		if err := ValidateWindowsTaskArg(pair[0], pair[1]); err != nil {
			return "", err
		}
	}
	args := fmt.Sprintf(`serve --mode service --data-dir "%s"`, opts.DataDir)
	if opts.ControlListen != "" {
		args += fmt.Sprintf(` --control-listen "%s"`, opts.ControlListen)
	}
	args += fmt.Sprintf(` --control-ipc "%s"`, opts.ControlIPC)

	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo>
    <Description>NetworkHelper-Core Headless Network Acceleration Daemon</Description>
  </RegistrationInfo>
  <Triggers>
    <BootTrigger>
      <Enabled>true</Enabled>
    </BootTrigger>
  </Triggers>
  <Principals>
    <Principal id="Author">
      <UserId>S-1-5-18</UserId>
      <RunLevel>HighestAvailable</RunLevel>
    </Principal>
  </Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <AllowHardTerminate>true</AllowHardTerminate>
    <StartWhenAvailable>true</StartWhenAvailable>
    <RunOnlyIfNetworkAvailable>false</RunOnlyIfNetworkAvailable>
    <AllowStartOnDemand>true</AllowStartOnDemand>
    <Enabled>true</Enabled>
    <Hidden>true</Hidden>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
    <RestartOnFailure>
      <Interval>PT1M</Interval>
      <Count>999</Count>
    </RestartOnFailure>
  </Settings>
  <Actions Context="Author">
    <Exec>
      <Command>%s</Command>
      <Arguments>%s</Arguments>
    </Exec>
  </Actions>
</Task>
`, escapeXML(opts.CoreBinary), escapeXML(args)), nil
}

func platformServiceStatus(ctx context.Context) ServiceStatus {
	st := ServiceStatus{
		Platform: "windows",
		Manager:  "windows-task",
		UnitPath: windowsTaskName,
	}
	schtasksBin, err := ResolveSystemBinary("schtasks")
	if err != nil {
		st.Detail = err.Error()
		return st
	}
	if _, qerr := runHidden(ctx, schtasksBin, "/Query", "/TN", windowsTaskName, "/XML"); qerr != nil {
		st.Installed = false
		st.Detail = "not installed"
		return st
	}
	st.Installed = true
	// Query locale-invariant Task Scheduler enum state via PowerShell Get-ScheduledTask (works on all Windows OS locales).
	if psBin, perr := ResolveSystemBinary("powershell"); perr == nil {
		psOut, serr := runHidden(ctx, psBin, "-NoProfile", "-NonInteractive", "-Command",
			fmt.Sprintf("(Get-ScheduledTask -TaskName '%s' -ErrorAction SilentlyContinue).State", windowsTaskName))
		if serr == nil {
			state := strings.TrimSpace(psOut)
			st.Running = strings.EqualFold(state, "Running")
			if state != "" {
				st.Detail = fmt.Sprintf("Windows Task Scheduler (%s)", state)
				return st
			}
		}
	}
	st.Detail = "registered in Windows Task Scheduler (SYSTEM/highest privileges)"
	return st
}

func platformInstallService(ctx context.Context, opts LaunchOptions) error {
	// Detect if Desktop's NetworkHelperService is already registered in SCM to avoid conflicts.
	if scBin, err := ResolveSystemBinary("sc"); err == nil {
		if _, qerr := runHidden(ctx, scBin, "query", "NetworkHelperService"); qerr == nil {
			return fmt.Errorf("NetworkHelperService (Desktop SYSTEM service) is already installed; uninstall it first to avoid conflicts")
		}
	}
	schtasksBin, err := ResolveSystemBinary("schtasks")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(opts.DataDir, 0o700); err != nil {
		return fmt.Errorf("create service dataDir %s: %w", opts.DataDir, err)
	}
	xmlDoc, err := BuildWindowsTaskXML(opts)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp("", "nh-task-*.xml")
	if err != nil {
		return fmt.Errorf("create temp task XML: %w", err)
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if _, err := tmp.WriteString(xmlDoc); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}

	out, err := runHidden(ctx, schtasksBin, "/Create", "/F", "/TN", windowsTaskName, "/XML", tmpPath)
	if err != nil {
		return fmt.Errorf("schtasks create failed (Administrator privileges required): %w (%s)", err, strings.TrimSpace(out))
	}
	if runOut, rerr := runHidden(ctx, schtasksBin, "/Run", "/TN", windowsTaskName); rerr != nil {
		return fmt.Errorf("schtasks run failed: %w (%s)", rerr, strings.TrimSpace(runOut))
	}
	return nil
}

func platformUninstallService(ctx context.Context) error {
	schtasksBin, err := ResolveSystemBinary("schtasks")
	if err != nil {
		return err
	}
	_, _ = runHidden(ctx, schtasksBin, "/End", "/TN", windowsTaskName)
	out, err := runHidden(ctx, schtasksBin, "/Delete", "/F", "/TN", windowsTaskName)
	if err != nil {
		return fmt.Errorf("schtasks delete failed: %w (%s)", err, strings.TrimSpace(out))
	}
	return nil
}
