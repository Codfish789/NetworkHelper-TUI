//go:build windows

package coremgr

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const windowsTaskName = "NetworkHelper-Core"
const defaultWindowsCoreIPC = `\\.\pipe\networkhelper-core`
const createNoWindow = 0x08000000
const detachedProcess = 0x00000008

// Protected SDDL granting full control strictly to SYSTEM and local Administrators.
const windowsServiceDirSDDL = "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"
const windowsServiceFileSDDL = "D:P(A;;FA;;;SY)(A;;FA;;;BA)"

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

// ValidateWindowsTaskArg rejects quotes, control chars, trailing backslashes, and any % characters.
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
	if strings.Contains(val, "%") {
		return fmt.Errorf("%s cannot contain '%%' characters to prevent environment variable expansion", label)
	}
	return nil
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
      <Command>&quot;%s&quot;</Command>
      <Arguments>%s</Arguments>
    </Exec>
  </Actions>
</Task>
`, escapeXML(opts.CoreBinary), escapeXML(args)), nil
}

func createProtectedTaskXMLFile(dir, xmlDoc string) (string, error) {
	sd, err := windows.SecurityDescriptorFromString(windowsServiceFileSDDL)
	if err != nil {
		return "", fmt.Errorf("parse task XML SDDL: %w", err)
	}
	sa := &windows.SecurityAttributes{
		Length:             uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
		SecurityDescriptor: sd,
	}

	var rnd [12]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return "", fmt.Errorf("generate task XML filename: %w", err)
	}
	tmpPath := filepath.Join(dir, ".nh-task-"+hex.EncodeToString(rnd[:])+".xml")
	pathPtr, err := windows.UTF16PtrFromString(tmpPath)
	if err != nil {
		return "", err
	}

	h, err := windows.CreateFile(
		pathPtr,
		windows.GENERIC_WRITE,
		0,
		sa,
		windows.CREATE_NEW,
		windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT,
		0,
	)
	if err != nil {
		return "", fmt.Errorf("create protected task XML in %s: %w", dir, err)
	}

	f := os.NewFile(uintptr(h), tmpPath)
	if _, err := f.WriteString(xmlDoc); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return "", err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return "", err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	return tmpPath, nil
}

var (
	queryWindowsTaskStateFn = queryWindowsTaskState
	windowsTaskStopPollStep = 250 * time.Millisecond
)

func queryWindowsTaskState(ctx context.Context) (string, bool) {
	psBin, perr := ResolveSystemBinary("powershell")
	if perr != nil {
		return "", false
	}
	psOut, serr := runHidden(ctx, psBin, "-NoProfile", "-NonInteractive", "-Command",
		fmt.Sprintf("(Get-ScheduledTask -TaskName '%s' -ErrorAction SilentlyContinue).State", windowsTaskName))
	if serr != nil {
		return "", false
	}
	state := strings.TrimSpace(psOut)
	return state, state != ""
}

func waitWindowsTaskNotRunning(ctx context.Context, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		state, ok := queryWindowsTaskStateFn(ctx)
		if !ok || !strings.EqualFold(state, "Running") {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("previous %s task instance remained Running after %s", windowsTaskName, timeout)
		}
		step := windowsTaskStopPollStep
		if step <= 0 {
			step = 50 * time.Millisecond
		}
		timer := time.NewTimer(step)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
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
	if state, ok := queryWindowsTaskStateFn(ctx); ok {
		st.Running = strings.EqualFold(state, "Running")
		st.Detail = fmt.Sprintf("Windows Task Scheduler (%s)", state)
		return st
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
	if err := verifyAndHardenServiceDataDir(opts.DataDir); err != nil {
		return err
	}
	xmlDoc, err := BuildWindowsTaskXML(opts)
	if err != nil {
		return err
	}
	tmpPath, err := createProtectedTaskXMLFile(opts.DataDir, xmlDoc)
	if err != nil {
		return err
	}
	defer os.Remove(tmpPath)

	out, err := runHidden(ctx, schtasksBin, "/Create", "/F", "/TN", windowsTaskName, "/XML", tmpPath)
	if err != nil {
		return fmt.Errorf("schtasks create failed (Administrator privileges required): %w (%s)", err, strings.TrimSpace(out))
	}
	// Stop any running previous instance and wait until teardown finishes (up to 10s)
	// before starting the updated task definition so IgnoreNew does not leave stale Core running.
	_, _ = runHidden(ctx, schtasksBin, "/End", "/TN", windowsTaskName)
	if err := waitWindowsTaskNotRunning(ctx, 10*time.Second); err != nil {
		return err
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
