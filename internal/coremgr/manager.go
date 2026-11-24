package coremgr

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// ServiceStatus describes the OS-managed NetworkHelper-Core background service state.
type ServiceStatus struct {
	Platform   string `json:"platform"`
	Manager    string `json:"manager"` // systemd | launchd | windows-task
	Installed  bool   `json:"installed"`
	Running    bool   `json:"running"`
	CoreBinary string `json:"coreBinary,omitempty"`
	DataDir    string `json:"dataDir,omitempty"`
	UnitPath   string `json:"unitPath,omitempty"`
	Detail     string `json:"detail,omitempty"`
}

// LaunchOptions specifies how to launch or register NetworkHelper-Core.
type LaunchOptions struct {
	CoreBinary    string
	DataDir       string
	ControlListen string
	ControlIPC    string
}

// FindCoreBinary locates networkhelper-core beside nhctl, in sibling repo paths, or in PATH.
func FindCoreBinary(explicit string) (string, error) {
	if strings.TrimSpace(explicit) != "" {
		abs, err := filepath.Abs(explicit)
		if err != nil {
			return "", err
		}
		if info, err := os.Stat(abs); err == nil && !info.IsDir() {
			return abs, nil
		}
		return "", fmt.Errorf("specified core binary not found: %s", abs)
	}

	binName := "networkhelper-core"
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}

	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		for _, cand := range []string{
			filepath.Join(dir, binName),
			filepath.Join(dir, "..", "NetworkHelper-Core", "bin", binName),
			filepath.Join(dir, "..", "..", "NetworkHelper-Core", "bin", binName),
		} {
			if abs, err := filepath.Abs(cand); err == nil {
				if info, serr := os.Stat(abs); serr == nil && !info.IsDir() {
					return abs, nil
				}
			}
		}
	}

	if found, err := exec.LookPath(binName); err == nil {
		return found, nil
	}
	return "", fmt.Errorf("could not locate %s (pass --core-bin or place it in PATH)", binName)
}

// DefaultDataDir returns the standard runtime data directory for NetworkHelper-Core.
func DefaultDataDir() string {
	if env := strings.TrimSpace(os.Getenv("NETWORKHELPER_DATA_DIR")); env != "" {
		return env
	}
	if base, err := os.UserConfigDir(); err == nil {
		return filepath.Join(base, "networkhelper-core")
	}
	return filepath.Join(".", "data")
}

// StartDetached spawns networkhelper-core in the background and waits briefly for it to initialize.
func StartDetached(opts LaunchOptions) (int, error) {
	bin, err := FindCoreBinary(opts.CoreBinary)
	if err != nil {
		return 0, err
	}
	dataDir := opts.DataDir
	if dataDir == "" {
		dataDir = DefaultDataDir()
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return 0, fmt.Errorf("create dataDir: %w", err)
	}

	args := []string{"serve", "--data-dir", dataDir}
	if strings.TrimSpace(opts.ControlListen) != "" {
		args = append(args, "--control-listen", opts.ControlListen)
	}
	if strings.TrimSpace(opts.ControlIPC) != "" {
		args = append(args, "--control-ipc", opts.ControlIPC)
	}

	logPath := filepath.Join(dataDir, "core-daemon.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return 0, fmt.Errorf("open core log: %w", err)
	}

	cmd := exec.Command(bin, args...)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	configureDetached(cmd)

	if err := cmd.Start(); err != nil {
		_ = logFile.Close()
		return 0, fmt.Errorf("start %s: %w", bin, err)
	}
	pid := cmd.Process.Pid
	_ = logFile.Close()
	_ = cmd.Process.Release()

	// Brief settle period so core-endpoint.json can be written.
	time.Sleep(450 * time.Millisecond)
	return pid, nil
}

// StatusService queries the OS service manager state.
func StatusService(ctx context.Context) ServiceStatus {
	return platformServiceStatus(ctx)
}

// InstallService registers and enables NetworkHelper-Core as an OS startup service.
func InstallService(ctx context.Context, opts LaunchOptions) (ServiceStatus, error) {
	bin, err := FindCoreBinary(opts.CoreBinary)
	if err != nil {
		return StatusService(ctx), err
	}
	opts.CoreBinary = bin
	if opts.DataDir == "" {
		opts.DataDir = DefaultDataDir()
	}
	absData, err := filepath.Abs(opts.DataDir)
	if err != nil {
		return StatusService(ctx), err
	}
	opts.DataDir = absData
	if err := platformInstallService(ctx, opts); err != nil {
		return StatusService(ctx), err
	}
	return StatusService(ctx), nil
}

// UninstallService removes the OS startup service registration.
func UninstallService(ctx context.Context) (ServiceStatus, error) {
	if err := platformUninstallService(ctx); err != nil {
		return StatusService(ctx), err
	}
	return StatusService(ctx), nil
}

// BuildSystemdUnit renders a hardened systemd unit file for NetworkHelper-Core.
func BuildSystemdUnit(coreBin, dataDir, listen, ipc string) string {
	args := fmt.Sprintf("%q serve --mode service --data-dir %q", coreBin, dataDir)
	if listen != "" {
		args += fmt.Sprintf(" --control-listen %q", listen)
	}
	if ipc != "" {
		args += fmt.Sprintf(" --control-ipc %q", ipc)
	}
	return fmt.Sprintf(`[Unit]
Description=NetworkHelper-Core Headless Network Acceleration Daemon
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=%s
Restart=on-failure
RestartSec=3
LimitNOFILE=65536
UMask=0077

[Install]
WantedBy=multi-user.target
`, args)
}

// BuildLaunchdPlist renders a macOS launchd LaunchDaemon property list for NetworkHelper-Core.
func BuildLaunchdPlist(coreBin, dataDir, listen, ipc string) string {
	var extra strings.Builder
	if listen != "" {
		extra.WriteString(fmt.Sprintf("    <string>--control-listen</string>\n    <string>%s</string>\n", listen))
	}
	if ipc != "" {
		extra.WriteString(fmt.Sprintf("    <string>--control-ipc</string>\n    <string>%s</string>\n", ipc))
	}
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>org.networkhelper.core</string>
  <key>ProgramArguments</key>
  <array>
    <string>%s</string>
    <string>serve</string>
    <string>--mode</string>
    <string>service</string>
    <string>--data-dir</string>
    <string>%s</string>
%s  </array>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <true/>
  <key>StandardOutPath</key>
  <string>%s/core-service.log</string>
  <key>StandardErrorPath</key>
  <string>%s/core-service.log</string>
</dict>
</plist>
`, coreBin, dataDir, extra.String(), dataDir, dataDir)
}
