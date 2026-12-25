package coremgr

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/Codfish789/NetworkHelper-TUI/internal/safefs"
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
	Warning    string `json:"warning,omitempty"`
}

// DefaultWebUIListen is the default loopback bind address for the embedded WebUI service.
const DefaultWebUIListen = "127.0.0.1:35567"

// WebUIServiceOptions specifies how to register `nhctl webui` as an OS background service.
// When Listen is empty, the generated service descriptor omits `--webui-listen` so
// webui.json controls listen address, allowLan, trustProxy, TLS, and auth cleanly.
type WebUIServiceOptions struct {
	NhctlBinary string
	Listen      string
	DataDir     string
	AllowLAN    bool
	TrustProxy  bool
	TokenFile   string
}

// LaunchOptions specifies how to launch or register NetworkHelper-Core.
type LaunchOptions struct {
	CoreBinary    string
	DataDir       string
	ControlListen string
	ControlIPC    string
}

// ValidateServiceArg rejects ASCII C0 and DEL control bytes (< 0x20 or 0x7f) before generating OS service descriptors.
func ValidateServiceArg(label, val string) error {
	for i := 0; i < len(val); i++ {
		if val[i] < 0x20 || val[i] == 0x7f {
			return fmt.Errorf("%s contains forbidden control character (0x%02x)", label, val[i])
		}
	}
	return nil
}

// ResolveSystemBinary resolves a standard OS management binary strictly from OS system directories.
func ResolveSystemBinary(name string) (string, error) {
	if strings.ContainsAny(name, `/\:`+"\r\n\x00") || strings.TrimSpace(name) == "" {
		return "", fmt.Errorf("invalid system binary name %q", name)
	}
	for _, cand := range resolveSystemBinaryCandidates(name) {
		if info, err := os.Stat(cand); err == nil && !info.IsDir() {
			return cand, nil
		}
	}
	return "", fmt.Errorf("system binary %q not found in standard OS system directories", name)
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
	return defaultSystemDataDir()
}

// FindCoreBinaryForService locates networkhelper-core for privileged OS service registration.
// Unlike FindCoreBinary, it never searches ambient PATH to avoid untrusted binary hijacking.
func FindCoreBinaryForService(explicit string) (string, error) {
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

	var candidates []string
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		candidates = append(candidates, filepath.Join(dir, binName))
	}
	if runtime.GOOS == "windows" {
		candidates = append(candidates,
			filepath.Join(`C:\Program Files\NetworkHelper`, binName),
			filepath.Join(`C:\Program Files\NetworkHelper-Core`, binName),
		)
	} else {
		candidates = append(candidates,
			filepath.Join("/usr/local/bin", binName),
			filepath.Join("/usr/bin", binName),
		)
	}
	for _, cand := range candidates {
		if realPath, rerr := resolveRegularNonSymlink(cand); rerr == nil {
			return realPath, nil
		}
	}
	return "", fmt.Errorf("could not locate privileged %s binary (pass --core-bin pointing to a root/Administrator-owned location)", binName)
}

func readEndpointPID(epPath string) (int, bool) {
	raw, err := safefs.ReadBoundedRegularFile(epPath, 32*1024)
	if err != nil || len(raw) == 0 {
		return 0, false
	}
	var ep struct {
		PID int `json:"pid"`
	}
	if json.Unmarshal(raw, &ep) != nil || ep.PID <= 0 {
		return 0, false
	}
	return ep.PID, true
}

var isProcessElevatedFn = isProcessElevated

// StartDetached spawns networkhelper-core in the background, reaps it cleanly if it exits
// while the parent stays alive, and waits briefly for core-endpoint.json matching the child PID.
func StartDetached(opts LaunchOptions) (int, error) {
	pid, _, _, _, err := startCoreProcess(opts, true)
	return pid, err
}

func startCoreProcess(opts LaunchOptions, detached bool) (int, *exec.Cmd, <-chan error, func(), error) {
	elevated := isProcessElevatedFn()
	var (
		bin string
		err error
	)
	if elevated {
		if runtime.GOOS == "windows" {
			for _, pair := range [][2]string{
				{"coreBinary", opts.CoreBinary},
				{"dataDir", opts.DataDir},
			} {
				trimmed := strings.TrimSpace(pair[1])
				if strings.HasPrefix(trimmed, `\\`) || strings.HasPrefix(trimmed, "//") {
					return 0, nil, nil, nil, fmt.Errorf("refusing UNC or device path for %s: %s", pair[0], pair[1])
				}
			}
		}
		opts.ControlIPC = strings.TrimSpace(opts.ControlIPC)
		for _, pair := range [][2]string{
			{"coreBinary", opts.CoreBinary},
			{"dataDir", opts.DataDir},
			{"controlListen", opts.ControlListen},
			{"controlIPC", opts.ControlIPC},
		} {
			if err := ValidateServiceArg(pair[0], pair[1]); err != nil {
				return 0, nil, nil, nil, err
			}
		}
		if opts.ControlIPC != "" {
			if err := validateServiceControlIPC(opts.ControlIPC); err != nil {
				return 0, nil, nil, nil, err
			}
		}
		bin, err = FindCoreBinaryForService(opts.CoreBinary)
		if err != nil {
			return 0, nil, nil, nil, err
		}
		if err := verifyServiceBinarySafe(bin); err != nil {
			return 0, nil, nil, nil, err
		}
	} else {
		bin, err = FindCoreBinary(opts.CoreBinary)
		if err != nil {
			return 0, nil, nil, nil, err
		}
	}
	dataDir := opts.DataDir
	if strings.TrimSpace(dataDir) == "" {
		if elevated {
			dataDir = DefaultSystemDataDir()
		} else {
			dataDir = DefaultDataDir()
		}
	}
	if elevated {
		dataDir, err = prepareElevatedDetachedDataDir(dataDir)
		if err != nil {
			return 0, nil, nil, nil, err
		}
	} else {
		if err := os.MkdirAll(dataDir, 0o700); err != nil {
			return 0, nil, nil, nil, fmt.Errorf("create dataDir: %w", err)
		}
	}

	args := []string{"serve", "--data-dir", dataDir}
	if strings.TrimSpace(opts.ControlListen) != "" {
		args = append(args, "--control-listen", opts.ControlListen)
	}
	if strings.TrimSpace(opts.ControlIPC) != "" {
		args = append(args, "--control-ipc", opts.ControlIPC)
	}

	logPath := filepath.Join(dataDir, "core-daemon.log")
	var logFile *os.File
	if elevated {
		logFile, err = safefs.OpenAppendElevatedRegularNoFollow(logPath, 0o600)
	} else {
		logFile, err = safefs.OpenAppendRegularNoFollow(logPath, 0o600)
	}
	if err != nil {
		return 0, nil, nil, nil, fmt.Errorf("open core log: %w", err)
	}

	cmd := exec.Command(bin, args...)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	if detached {
		configureDetached(cmd)
	} else {
		configureManaged(cmd)
	}

	if err := cmd.Start(); err != nil {
		_ = logFile.Close()
		return 0, nil, nil, nil, fmt.Errorf("start %s: %w", bin, err)
	}
	pid := cmd.Process.Pid
	_ = logFile.Close()

	var deathCleanup func()
	if !detached {
		if c, berr := bindManagedParentDeath(pid); berr == nil {
			deathCleanup = c
		}
	}

	// Reap the child in the background to prevent zombies in long-lived nhctl tui sessions
	// and detect immediate startup crashes cleanly.
	exitedCh := make(chan error, 1)
	go func() {
		exitedCh <- cmd.Wait()
	}()

	epPath := filepath.Join(dataDir, "core-endpoint.json")
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	timeout := time.NewTimer(3 * time.Second)
	defer timeout.Stop()

	for {
		if epPID, ok := readEndpointPID(epPath); ok && epPID == pid {
			return pid, cmd, exitedCh, deathCleanup, nil
		}
		select {
		case exitErr := <-exitedCh:
			if deathCleanup != nil {
				deathCleanup()
			}
			if exitErr != nil {
				return 0, nil, nil, nil, fmt.Errorf("networkhelper-core (pid %d) exited immediately: %w (see %s)", pid, exitErr, logPath)
			}
			return 0, nil, nil, nil, fmt.Errorf("networkhelper-core (pid %d) exited immediately with status 0 (see %s)", pid, logPath)
		case <-timeout.C:
			return pid, cmd, exitedCh, deathCleanup, nil
		case <-ticker.C:
		}
	}
}

// StatusService queries the OS service manager state.
func StatusService(ctx context.Context) ServiceStatus {
	return platformServiceStatus(ctx)
}

// InstallService registers and enables NetworkHelper-Core as an OS startup service.
func InstallService(ctx context.Context, opts LaunchOptions) (ServiceStatus, error) {
	if runtime.GOOS == "windows" {
		for _, pair := range [][2]string{
			{"coreBinary", opts.CoreBinary},
			{"dataDir", opts.DataDir},
		} {
			trimmed := strings.TrimSpace(pair[1])
			if strings.HasPrefix(trimmed, `\\`) || strings.HasPrefix(trimmed, "//") {
				return StatusService(ctx), fmt.Errorf("refusing UNC or device path for %s: %s", pair[0], pair[1])
			}
		}
	}
	bin, err := FindCoreBinaryForService(opts.CoreBinary)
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
	opts.ControlIPC = strings.TrimSpace(opts.ControlIPC)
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
	if opts.ControlIPC != "" {
		if err := validateServiceControlIPC(opts.ControlIPC); err != nil {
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

// StartService starts an installed OS-managed NetworkHelper-Core service.
func StartService(ctx context.Context) error {
	return platformStartService(ctx)
}

// StopService stops a running OS-managed NetworkHelper-Core service.
func StopService(ctx context.Context) error {
	return platformStopService(ctx)
}

// ValidateLoopbackListen verifies that addr is a valid host:port bound strictly to loopback.
func ValidateLoopbackListen(addr string) error {
	host, portStr, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return fmt.Errorf("invalid listen address %q: %w", addr, err)
	}
	if portStr == "" {
		return fmt.Errorf("invalid listen address %q: missing port", addr)
	}
	var port int
	if _, err := fmt.Sscanf(portStr, "%d", &port); err != nil || port < 1 || port > 65535 || fmt.Sprintf("%d", port) != portStr {
		return fmt.Errorf("invalid listen port %q in %q", portStr, addr)
	}
	h := strings.Trim(strings.TrimSpace(host), "[]")
	if strings.EqualFold(h, "localhost") {
		return nil
	}
	if ip := net.ParseIP(h); ip != nil && ip.IsLoopback() {
		return nil
	}
	return fmt.Errorf("webui service listen address %q must bind to loopback (127.0.0.1, ::1, or localhost)", addr)
}

// ValidateWebUIServiceListen verifies that addr is a valid host:port for the embedded WebUI service.
// Ports 80 and 443 are refused (reserved for NetworkHelper-Core local proxy).
// Non-loopback hosts are rejected unless allowLAN is true.
func ValidateWebUIServiceListen(addr string, allowLAN bool) error {
	host, portStr, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return fmt.Errorf("invalid listen address %q: %w", addr, err)
	}
	if portStr == "" {
		return fmt.Errorf("invalid listen address %q: missing port", addr)
	}
	var port int
	if _, err := fmt.Sscanf(portStr, "%d", &port); err != nil || port < 1 || port > 65535 || fmt.Sprintf("%d", port) != portStr {
		return fmt.Errorf("invalid listen port %q in %q", portStr, addr)
	}
	if port == 80 || port == 443 {
		return fmt.Errorf("webui service refuses port %d (reserved for NetworkHelper-Core local proxy)", port)
	}
	h := strings.Trim(strings.TrimSpace(host), "[]")
	if strings.EqualFold(h, "localhost") {
		return nil
	}
	if ip := net.ParseIP(h); ip != nil && ip.IsLoopback() {
		return nil
	}
	if !allowLAN {
		return fmt.Errorf("webui service listen address %q must bind to loopback (127.0.0.1, ::1, or localhost) unless --allow-lan is enabled", addr)
	}
	if h == "" || net.ParseIP(h) != nil {
		return nil
	}
	return fmt.Errorf("invalid webui service listen host %q in %q (use an IP literal, wildcard, or localhost)", host, addr)
}

// StatusWebUIService queries the OS service manager state for the embedded WebUI service.
func StatusWebUIService(ctx context.Context) ServiceStatus {
	return platformWebUIServiceStatus(ctx)
}

// InstallWebUIService registers and starts `nhctl webui` as an OS background service.
// When opts.Listen is empty, `--webui-listen` is omitted so webui.json governs bind settings.
func InstallWebUIService(ctx context.Context, opts WebUIServiceOptions) (ServiceStatus, error) {
	if runtime.GOOS == "windows" {
		for _, pair := range [][2]string{
			{"nhctlBinary", opts.NhctlBinary},
			{"dataDir", opts.DataDir},
			{"tokenFile", opts.TokenFile},
		} {
			trimmed := strings.TrimSpace(pair[1])
			if strings.HasPrefix(trimmed, `\\`) || strings.HasPrefix(trimmed, "//") {
				return StatusWebUIService(ctx), fmt.Errorf("refusing UNC or device path for %s: %s", pair[0], pair[1])
			}
		}
	}
	binInput := strings.TrimSpace(opts.NhctlBinary)
	if binInput == "" {
		exe, err := os.Executable()
		if err != nil {
			return StatusWebUIService(ctx), fmt.Errorf("resolve nhctl executable: %w", err)
		}
		binInput = exe
	}
	bin, err := resolveRegularNonSymlink(binInput)
	if err != nil {
		return StatusWebUIService(ctx), fmt.Errorf("nhctl binary invalid: %w", err)
	}
	if err := verifyServiceBinarySafe(bin); err != nil {
		return StatusWebUIService(ctx), err
	}
	opts.NhctlBinary = bin

	listen := strings.TrimSpace(opts.Listen)
	if listen != "" {
		if err := ValidateWebUIServiceListen(listen, opts.AllowLAN); err != nil {
			return StatusWebUIService(ctx), err
		}
	}
	opts.Listen = listen

	tokenFile := strings.TrimSpace(opts.TokenFile)
	if tokenFile != "" {
		resolvedToken, err := resolveRegularNonSymlink(tokenFile)
		if err != nil {
			return StatusWebUIService(ctx), fmt.Errorf("webui token file invalid: %w", err)
		}
		tokenFile = resolvedToken
	}
	opts.TokenFile = tokenFile

	dataDir := strings.TrimSpace(opts.DataDir)
	if dataDir == "" {
		dataDir = DefaultSystemDataDir()
	}
	absData, err := filepath.Abs(dataDir)
	if err != nil {
		return StatusWebUIService(ctx), err
	}
	opts.DataDir = absData

	for _, pair := range [][2]string{
		{"nhctlBinary", opts.NhctlBinary},
		{"listen", opts.Listen},
		{"dataDir", opts.DataDir},
		{"tokenFile", opts.TokenFile},
	} {
		if err := ValidateServiceArg(pair[0], pair[1]); err != nil {
			return StatusWebUIService(ctx), err
		}
	}
	if err := platformInstallWebUIService(ctx, opts); err != nil {
		return StatusWebUIService(ctx), err
	}
	return StatusWebUIService(ctx), nil
}

// UninstallWebUIService removes the OS background service registration for `nhctl webui`.
func UninstallWebUIService(ctx context.Context) (ServiceStatus, error) {
	if err := platformUninstallWebUIService(ctx); err != nil {
		return StatusWebUIService(ctx), err
	}
	return StatusWebUIService(ctx), nil
}

// RestartWebUIService restarts an installed OS background service for `nhctl webui`.
func RestartWebUIService(ctx context.Context) (ServiceStatus, error) {
	if err := platformRestartWebUIService(ctx); err != nil {
		return StatusWebUIService(ctx), err
	}
	return StatusWebUIService(ctx), nil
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
RuntimeDirectoryMode=0700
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

// BuildWebUISystemdUnit renders a hardened systemd unit file for `nhctl webui`.
func BuildWebUISystemdUnit(nhctlBin, listen, dataDir string) (string, error) {
	return BuildWebUISystemdUnitWithOptions(WebUIServiceOptions{
		NhctlBinary: nhctlBin,
		Listen:      listen,
		DataDir:     dataDir,
	})
}

// BuildWebUISystemdUnitWithOptions renders a hardened systemd unit file for `nhctl webui`.
// When opts.Listen is empty, `--webui-listen` is omitted so webui.json governs listen/allowLan settings.
func BuildWebUISystemdUnitWithOptions(opts WebUIServiceOptions) (string, error) {
	listen := strings.TrimSpace(opts.Listen)
	dataDir := strings.TrimSpace(opts.DataDir)
	tokenFile := strings.TrimSpace(opts.TokenFile)
	for _, pair := range [][2]string{
		{"nhctlBin", opts.NhctlBinary}, {"listen", listen}, {"dataDir", dataDir}, {"tokenFile", tokenFile},
	} {
		if err := ValidateServiceArg(pair[0], pair[1]); err != nil {
			return "", err
		}
	}
	if listen != "" {
		if err := ValidateWebUIServiceListen(listen, opts.AllowLAN); err != nil {
			return "", err
		}
	}
	args := escapeSystemdArg(opts.NhctlBinary)
	if listen != "" {
		args += fmt.Sprintf(" --webui-listen %s", escapeSystemdArg(listen))
	}
	if opts.AllowLAN {
		args += " --allow-lan"
	}
	if opts.TrustProxy {
		args += " --webui-trust-proxy"
	}
	if tokenFile != "" {
		args += fmt.Sprintf(" --webui-token-file %s", escapeSystemdArg(tokenFile))
	}
	if dataDir != "" {
		args += fmt.Sprintf(" --data-dir %s", escapeSystemdArg(dataDir))
	}
	args += " webui"
	return fmt.Sprintf(`[Unit]
Description=NetworkHelper Embedded WebUI Service
After=network-online.target networkhelper-core.service
Wants=network-online.target

[Service]
Type=simple
ExecStart=%s
Restart=on-failure
RestartSec=3
UMask=0077
PrivateTmp=true
NoNewPrivileges=true

[Install]
WantedBy=multi-user.target
`, args), nil
}

// BuildWebUILaunchdPlist renders an XML-escaped macOS launchd LaunchDaemon plist for `nhctl webui`.
func BuildWebUILaunchdPlist(nhctlBin, listen, dataDir string) (string, error) {
	return BuildWebUILaunchdPlistWithOptions(WebUIServiceOptions{
		NhctlBinary: nhctlBin,
		Listen:      listen,
		DataDir:     dataDir,
	})
}

// BuildWebUILaunchdPlistWithOptions renders an XML-escaped macOS launchd LaunchDaemon plist for `nhctl webui`.
// When opts.Listen is empty, `--webui-listen` is omitted so webui.json governs listen/allowLan settings.
func BuildWebUILaunchdPlistWithOptions(opts WebUIServiceOptions) (string, error) {
	listen := strings.TrimSpace(opts.Listen)
	dataDir := strings.TrimSpace(opts.DataDir)
	tokenFile := strings.TrimSpace(opts.TokenFile)
	for _, pair := range [][2]string{
		{"nhctlBin", opts.NhctlBinary}, {"listen", listen}, {"dataDir", dataDir}, {"tokenFile", tokenFile},
	} {
		if err := ValidateServiceArg(pair[0], pair[1]); err != nil {
			return "", err
		}
	}
	if listen != "" {
		if err := ValidateWebUIServiceListen(listen, opts.AllowLAN); err != nil {
			return "", err
		}
	}
	var extra strings.Builder
	if listen != "" {
		extra.WriteString(fmt.Sprintf("    <string>--webui-listen</string>\n    <string>%s</string>\n", escapeXML(listen)))
	}
	if opts.AllowLAN {
		extra.WriteString("    <string>--allow-lan</string>\n")
	}
	if opts.TrustProxy {
		extra.WriteString("    <string>--webui-trust-proxy</string>\n")
	}
	if tokenFile != "" {
		extra.WriteString(fmt.Sprintf("    <string>--webui-token-file</string>\n    <string>%s</string>\n", escapeXML(tokenFile)))
	}
	if dataDir != "" {
		extra.WriteString(fmt.Sprintf("    <string>--data-dir</string>\n    <string>%s</string>\n", escapeXML(dataDir)))
	}
	logDir := dataDir
	if logDir == "" {
		logDir = "/var/log"
	}
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>org.networkhelper.webui</string>
  <key>ProgramArguments</key>
  <array>
    <string>%s</string>
%s    <string>webui</string>
  </array>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <true/>
  <key>Umask</key>
  <integer>63</integer>
  <key>ExitTimeOut</key>
  <integer>15</integer>
  <key>StandardOutPath</key>
  <string>%s/webui-service.log</string>
  <key>StandardErrorPath</key>
  <string>%s/webui-service.log</string>
</dict>
</plist>
`, escapeXML(opts.NhctlBinary), extra.String(), escapeXML(logDir), escapeXML(logDir)), nil
}
