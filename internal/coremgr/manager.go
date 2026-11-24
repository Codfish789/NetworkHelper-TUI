package coremgr

import (
	"bytes"
	"context"
	"encoding/xml"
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

// ValidateServiceArg rejects control characters, newlines, and NUL bytes before generating OS service descriptors.
func ValidateServiceArg(label, val string) error {
	if strings.ContainsAny(val, "\r\n\x00") {
		return fmt.Errorf("%s contains forbidden control characters", label)
	}
	return nil
}

// ResolveSystemBinary resolves a standard OS management binary strictly from OS system directories.
func ResolveSystemBinary(name string) (string, error) {
	if runtime.GOOS == "windows" {
		root := os.Getenv("SystemRoot")
		if root == "" {
			root = `C:\Windows`
		}
		sys32 := filepath.Join(root, "System32")
		for _, cand := range []string{
			filepath.Join(sys32, name),
			filepath.Join(sys32, name+".exe"),
			filepath.Join(sys32, "WindowsPowerShell", "v1.0", name+".exe"),
		} {
			if info, err := os.Stat(cand); err == nil && !info.IsDir() {
				return cand, nil
			}
		}
		return "", fmt.Errorf("system binary %q not found under %s", name, sys32)
	}
	for _, dir := range []string{"/usr/sbin", "/sbin", "/usr/bin", "/bin"} {
		cand := filepath.Join(dir, name)
		if info, err := os.Stat(cand); err == nil && !info.IsDir() {
			return cand, nil
		}
	}
	return "", fmt.Errorf("system binary %q not found in standard system directories", name)
}

func resolveRegularNonSymlink(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(abs)
	if err != nil {
		return "", err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return "", fmt.Errorf("must be a regular non-symlink file: %s", abs)
	}
	realPath, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("resolve canonical path for %s: %w", abs, err)
	}
	realInfo, err := os.Lstat(realPath)
	if err != nil || realInfo.Mode()&os.ModeSymlink != 0 || !realInfo.Mode().IsRegular() {
		return "", fmt.Errorf("canonical target must be a regular non-symlink file: %s", realPath)
	}
	return realPath, nil
}

// FindCoreBinary locates networkhelper-core beside nhctl, in sibling repo paths, or in PATH.
// Symlinks are rejected and ancestor symlinks are canonicalized before returning.
func FindCoreBinary(explicit string) (string, error) {
	if strings.TrimSpace(explicit) != "" {
		realPath, err := resolveRegularNonSymlink(explicit)
		if err != nil {
			return "", fmt.Errorf("specified core binary invalid: %w", err)
		}
		return realPath, nil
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
			if realPath, rerr := resolveRegularNonSymlink(cand); rerr == nil {
				return realPath, nil
			}
		}
	}

	if found, err := exec.LookPath(binName); err == nil {
		if realPath, rerr := resolveRegularNonSymlink(found); rerr == nil {
			return realPath, nil
		}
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

// DefaultSystemDataDir returns the unified system-level data directory matching Core and Desktop.
func DefaultSystemDataDir() string {
	switch runtime.GOOS {
	case "windows":
		return `C:\ProgramData\NetworkHelper\core`
	case "darwin":
		return "/Library/Application Support/NetworkHelper/core"
	default:
		return "/var/lib/networkhelper-core"
	}
}

// StartDetached spawns networkhelper-core in the background and polls briefly for endpoint readiness.
func StartDetached(opts LaunchOptions) (int, error) {
	bin, err := FindCoreBinary(opts.CoreBinary)
	if err != nil {
		return 0, err
	}
	dataDir := opts.DataDir
	if dataDir == "" {
		dataDir = DefaultDataDir()
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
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
	if info, err := os.Lstat(logPath); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return 0, fmt.Errorf("refusing to open non-regular or symlink log file %s", logPath)
		}
	}
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return 0, fmt.Errorf("open core log: %w", err)
	}

	launchedAt := time.Now().Add(-500 * time.Millisecond)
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

	// Poll up to 3s for Core to publish a fresh core-endpoint.json.
	epPath := filepath.Join(dataDir, "core-endpoint.json")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if info, serr := os.Lstat(epPath); serr == nil && info.Mode().IsRegular() && info.Size() > 0 && info.ModTime().After(launchedAt) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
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
	if err := verifyServiceBinarySafe(bin); err != nil {
		return StatusService(ctx), err
	}
	opts.CoreBinary = bin
	if opts.DataDir == "" {
		opts.DataDir = DefaultSystemDataDir()
	}
	absData, err := filepath.Abs(opts.DataDir)
	if err != nil {
		return StatusService(ctx), err
	}
	opts.DataDir = absData
	for _, pair := range [][2]string{
		{"coreBinary", opts.CoreBinary},
		{"dataDir", opts.DataDir},
		{"controlListen", opts.ControlListen},
		{"controlIPC", opts.ControlIPC},
	} {
		if err := ValidateServiceArg(pair[0], pair[1]); err != nil {
			return StatusService(ctx), err
		}
	}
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

func escapeSystemdArg(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	s = strings.ReplaceAll(s, `%`, `%%`)
	s = strings.ReplaceAll(s, `$`, `$$`)
	return `"` + s + `"`
}

// BuildSystemdUnit renders a hardened systemd unit file for NetworkHelper-Core with proper specifier and variable escaping.
func BuildSystemdUnit(coreBin, dataDir, listen, ipc string) (string, error) {
	for _, pair := range [][2]string{
		{"coreBin", coreBin}, {"dataDir", dataDir}, {"listen", listen}, {"ipc", ipc},
	} {
		if err := ValidateServiceArg(pair[0], pair[1]); err != nil {
			return "", err
		}
	}
	args := fmt.Sprintf("%s serve --mode service --data-dir %s", escapeSystemdArg(coreBin), escapeSystemdArg(dataDir))
	if listen != "" {
		args += fmt.Sprintf(" --control-listen %s", escapeSystemdArg(listen))
	}
	if ipc != "" {
		args += fmt.Sprintf(" --control-ipc %s", escapeSystemdArg(ipc))
	}
	return fmt.Sprintf(`[Unit]
Description=NetworkHelper-Core Headless Network Acceleration Daemon
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=%s
RuntimeDirectory=networkhelper-core
RuntimeDirectoryMode=0750
Restart=on-failure
RestartSec=3
LimitNOFILE=65536
UMask=0077
PrivateTmp=true

[Install]
WantedBy=multi-user.target
`, args), nil
}

func escapeXML(s string) string {
	var buf bytes.Buffer
	_ = xml.EscapeText(&buf, []byte(s))
	return buf.String()
}

// BuildLaunchdPlist renders an XML-escaped macOS launchd LaunchDaemon property list for NetworkHelper-Core.
func BuildLaunchdPlist(coreBin, dataDir, listen, ipc string) (string, error) {
	for _, pair := range [][2]string{
		{"coreBin", coreBin}, {"dataDir", dataDir}, {"listen", listen}, {"ipc", ipc},
	} {
		if err := ValidateServiceArg(pair[0], pair[1]); err != nil {
			return "", err
		}
	}
	var extra strings.Builder
	if listen != "" {
		extra.WriteString(fmt.Sprintf("    <string>--control-listen</string>\n    <string>%s</string>\n", escapeXML(listen)))
	}
	if ipc != "" {
		extra.WriteString(fmt.Sprintf("    <string>--control-ipc</string>\n    <string>%s</string>\n", escapeXML(ipc)))
	}
	escBin := escapeXML(coreBin)
	escData := escapeXML(dataDir)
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
  <key>Umask</key>
  <integer>63</integer>
  <key>ExitTimeOut</key>
  <integer>15</integer>
  <key>StandardOutPath</key>
  <string>%s/core-service.log</string>
  <key>StandardErrorPath</key>
  <string>%s/core-service.log</string>
</dict>
</plist>
`, escBin, escData, extra.String(), escData, escData), nil
}
