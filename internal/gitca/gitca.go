package gitca

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	bundleDirName  = "networkhelper"
	bundleFileName = "ca-bundle.pem"
	stateFileName  = "git-ca-state.json"
	maxStateBytes  = 32 * 1024
)

// GitRunner executes `git` with explicit argv (never a shell) and returns stdout, stderr, exitCode, error.
type GitRunner func(ctx context.Context, args ...string) (stdout string, stderr string, exitCode int, err error)

// Manager manages user-scope Git CA trust without invoking any shell.
type Manager struct {
	RunGit        GitRunner
	UserConfigDir func() (string, error)
	GOOS          string
}

// DefaultManager returns a Manager backed by OS `git` (argv-only) and os.UserConfigDir.
func DefaultManager() *Manager {
	return &Manager{
		RunGit:        defaultRunGit,
		UserConfigDir: os.UserConfigDir,
		GOOS:          runtime.GOOS,
	}
}

func defaultRunGit(ctx context.Context, args ...string) (string, string, int, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err := cmd.Run()
	if err == nil {
		return outBuf.String(), errBuf.String(), 0, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return outBuf.String(), errBuf.String(), exitErr.ExitCode(), err
	}
	return outBuf.String(), errBuf.String(), -1, err
}

// Status describes the current user's global Git TLS/CA configuration.
type Status struct {
	GitAvailable bool   `json:"gitAvailable"`
	GitVersion   string `json:"gitVersion,omitempty"`
	SSLBackend   string `json:"sslBackend,omitempty"`
	SSLCAInfo    string `json:"sslCAInfo,omitempty"`
	Managed      bool   `json:"managed"`
	ManagedMode  string `json:"managedMode,omitempty"` // "schannel" | "bundle"
	BundlePath   string `json:"bundlePath,omitempty"`
	BundleExists bool   `json:"bundleExists"`
	Error        string `json:"error,omitempty"`
}

// ApplyOptions configures Git CA trust installation.
type ApplyOptions struct {
	UseBundle bool
}

// ApplyResult summarizes a `ca git apply` operation.
type ApplyResult struct {
	Applied    bool   `json:"applied"`
	Mode       string `json:"mode"` // "schannel" | "bundle"
	SSLBackend string `json:"sslBackend,omitempty"`
	SSLCAInfo  string `json:"sslCAInfo,omitempty"`
	BundlePath string `json:"bundlePath,omitempty"`
	Message    string `json:"message"`
}

// RemoveResult summarizes a `ca git remove` operation.
type RemoveResult struct {
	Removed               bool   `json:"removed"`
	PreservedCustomCAInfo bool   `json:"preservedCustomCAInfo,omitempty"`
	SSLBackend            string `json:"sslBackend,omitempty"`
	SSLCAInfo             string `json:"sslCAInfo,omitempty"`
	Message               string `json:"message"`
}

type managedState struct {
	Mode               string `json:"mode"` // "schannel" | "bundle"
	BundlePath         string `json:"bundlePath,omitempty"`
	BackendSetByNH     string `json:"backendSetByNH,omitempty"`
	HadPreviousBackend bool   `json:"hadPreviousBackend,omitempty"`
	PreviousBackend    string `json:"previousBackend,omitempty"`
}

func (m *Manager) goos() string {
	if strings.TrimSpace(m.GOOS) != "" {
		return strings.ToLower(strings.TrimSpace(m.GOOS))
	}
	return runtime.GOOS
}

func (m *Manager) runGit(ctx context.Context, args ...string) (string, string, int, error) {
	fn := m.RunGit
	if fn == nil {
		fn = defaultRunGit
	}
	return fn(ctx, args...)
}

func (m *Manager) userConfigDir() (string, error) {
	fn := m.UserConfigDir
	if fn == nil {
		fn = os.UserConfigDir
	}
	dir, err := fn()
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(dir) == "" {
		return "", errors.New("user config directory is empty")
	}
	return filepath.Clean(dir), nil
}

func (m *Manager) paths() (dir, bundlePath, statePath string, err error) {
	base, err := m.userConfigDir()
	if err != nil {
		return "", "", "", err
	}
	dir = filepath.Join(base, bundleDirName)
	return dir, filepath.Join(dir, bundleFileName), filepath.Join(dir, stateFileName), nil
}

func (m *Manager) samePath(a, b string) bool {
	a = strings.TrimSpace(a)
	b = strings.TrimSpace(b)
	if a == "" || b == "" {
		return false
	}
	ca := filepath.Clean(a)
	cb := filepath.Clean(b)
	if m.goos() == "windows" {
		return strings.EqualFold(ca, cb)
	}
	return ca == cb
}

func (m *Manager) gitGetGlobal(ctx context.Context, key string) (string, bool, error) {
	stdout, stderr, exitCode, err := m.runGit(ctx, "config", "--global", "--get-all", "--includes", "--null", key)
	if err == nil {
		// Include referenced config files and retain empty values. A second
		// separator indicates more than one owner of this Git setting.
		value := strings.TrimSuffix(stdout, "\x00")
		if strings.ContainsAny(value, "\r\n\x00") {
			return "", false, fmt.Errorf("multiple or multiline Git values for %s; existing settings preserved", key)
		}
		return strings.TrimSpace(value), true, nil
	}
	// Exit code 1 means section/key not found in git config.
	if exitCode == 1 && strings.TrimSpace(stderr) == "" && stdout == "" {
		return "", false, nil
	}
	msg := strings.TrimSpace(stderr)
	if msg == "" {
		msg = err.Error()
	}
	return "", false, fmt.Errorf("git config --global --get-all %s: %s", key, msg)
}

func (m *Manager) gitSetGlobal(ctx context.Context, key, val string) error {
	_, stderr, _, err := m.runGit(ctx, "config", "--global", key, val)
	if err != nil {
		msg := strings.TrimSpace(stderr)
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("git config --global %s: %s", key, msg)
	}
	return nil
}

func (m *Manager) gitUnsetGlobal(ctx context.Context, key string) error {
	_, stderr, _, err := m.runGit(ctx, "config", "--global", "--unset", key)
	if err == nil {
		return nil
	}
	msg := strings.TrimSpace(stderr)
	if msg == "" {
		msg = err.Error()
	}
	return fmt.Errorf("git config --global --unset %s: %s", key, msg)
}

func readStateFile(path string) (managedState, bool) {
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Size() > maxStateBytes {
		return managedState{}, false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return managedState{}, false
	}
	var st managedState
	if json.Unmarshal(raw, &st) != nil {
		return managedState{}, false
	}
	return st, true
}

func ensureSafeDir(dir string) error {
	if info, err := os.Lstat(dir); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing symlink directory %s", dir)
		}
		if !info.IsDir() {
			return fmt.Errorf("path %s exists and is not a directory", dir)
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	parent := filepath.Dir(dir)
	if pInfo, err := os.Lstat(parent); err == nil && pInfo.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing symlink parent directory %s", parent)
	}
	return os.MkdirAll(dir, 0o700)
}

func atomicWriteFileNoFollow(destPath string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(destPath)
	if err := ensureSafeDir(dir); err != nil {
		return err
	}
	if info, err := os.Lstat(destPath); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing to overwrite symlink %s", destPath)
		}
		if info.IsDir() {
			return fmt.Errorf("refusing to overwrite directory %s", destPath)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".nh-gitca-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func removeRegularFileIfSafe(path string) {
	if strings.TrimSpace(path) == "" {
		return
	}
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return
	}
	_ = os.Remove(path)
}

// Status inspects user-scope Git availability, TLS backend, CA bundle, and NetworkHelper management status.
func (m *Manager) Status(ctx context.Context) Status {
	st := Status{}
	_, bundlePath, statePath, perr := m.paths()
	if perr == nil {
		st.BundlePath = bundlePath
		if info, err := os.Lstat(bundlePath); err == nil && info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0 {
			st.BundleExists = true
		}
	}

	verOut, verErr, _, err := m.runGit(ctx, "--version")
	if err != nil {
		msg := strings.TrimSpace(verErr)
		if msg == "" {
			msg = err.Error()
		}
		st.Error = fmt.Sprintf("git not available: %s", msg)
		return st
	}
	st.GitAvailable = true
	st.GitVersion = strings.TrimSpace(verOut)

	backend, _, berr := m.gitGetGlobal(ctx, "http.sslBackend")
	if berr != nil {
		st.Error = berr.Error()
		return st
	}
	caInfo, _, cerr := m.gitGetGlobal(ctx, "http.sslCAInfo")
	if cerr != nil {
		st.Error = cerr.Error()
		return st
	}
	st.SSLBackend = backend
	st.SSLCAInfo = caInfo

	saved, hasSaved := managedState{}, false
	if statePath != "" {
		saved, hasSaved = readStateFile(statePath)
	}

	if caInfo != "" && (m.samePath(caInfo, bundlePath) || (hasSaved && saved.BundlePath != "" && m.samePath(caInfo, saved.BundlePath))) {
		st.Managed = true
		st.ManagedMode = "bundle"
	} else if hasSaved && saved.Mode == "schannel" && strings.EqualFold(backend, "schannel") {
		st.Managed = true
		st.ManagedMode = "schannel"
	}
	return st
}

// Apply configures user-scope Git CA trust.
// On Windows it prefers `http.sslBackend=schannel` unless opts.UseBundle is true.
// On Linux/macOS (or when opts.UseBundle is true) it downloads Core's combined CA bundle via fetchBundle
// and writes it atomically (0644, symlink-safe) to <userConfigDir>/networkhelper/ca-bundle.pem.
func (m *Manager) Apply(ctx context.Context, fetchBundle func(context.Context) ([]byte, error), opts ApplyOptions) (ApplyResult, error) {
	if _, verErr, _, err := m.runGit(ctx, "--version"); err != nil {
		msg := strings.TrimSpace(verErr)
		if msg == "" {
			msg = err.Error()
		}
		return ApplyResult{}, fmt.Errorf("git not available: %s", msg)
	}

	_, bundlePath, statePath, err := m.paths()
	if err != nil {
		return ApplyResult{}, fmt.Errorf("resolve user config directory: %w", err)
	}

	curBackend, hasBackend, err := m.gitGetGlobal(ctx, "http.sslBackend")
	if err != nil {
		return ApplyResult{}, err
	}
	curCAInfo, _, err := m.gitGetGlobal(ctx, "http.sslCAInfo")
	if err != nil {
		return ApplyResult{}, err
	}

	prevState, hasPrevState := readStateFile(statePath)
	useSchannel := m.goos() == "windows" && !opts.UseBundle

	nextState := managedState{}
	if hasPrevState && prevState.BackendSetByNH != "" && strings.EqualFold(curBackend, prevState.BackendSetByNH) {
		nextState.HadPreviousBackend = prevState.HadPreviousBackend
		nextState.PreviousBackend = prevState.PreviousBackend
	} else {
		nextState.HadPreviousBackend = hasBackend
		nextState.PreviousBackend = curBackend
	}

	managedCA := curCAInfo != "" && (m.samePath(curCAInfo, bundlePath) ||
		(hasPrevState && prevState.BundlePath != "" && m.samePath(curCAInfo, prevState.BundlePath)))
	if curCAInfo != "" && !managedCA {
		return ApplyResult{}, errors.New("Git http.sslCAInfo is already configured outside NetworkHelper; existing value preserved")
	}
	// Roll back only the changes we made if a later Git operation or the
	// ownership record fails. Never claim a pre-existing user backend.
	save := func(backend, caInfo string) error {
		var undo []func() error
		rollback := func(cause error) error {
			for i := len(undo) - 1; i >= 0; i-- {
				cause = errors.Join(cause, undo[i]())
			}
			return cause
		}
		for _, change := range []struct{ key, before, after string }{
			{"http.sslBackend", curBackend, backend}, {"http.sslCAInfo", curCAInfo, caInfo},
		} {
			if change.before == change.after {
				continue
			}
			current, _, err := m.gitGetGlobal(ctx, change.key)
			if err != nil {
				return rollback(err)
			}
			if current != change.before {
				return rollback(fmt.Errorf("Git %s changed during apply", change.key))
			}
			write := func(value string) error {
				if value == "" {
					return m.gitUnsetGlobal(ctx, change.key)
				}
				return m.gitSetGlobal(ctx, change.key, value)
			}
			if err := write(change.after); err != nil {
				return rollback(err)
			}
			undo = append(undo, func() error {
				current, _, err := m.gitGetGlobal(ctx, change.key)
				if err != nil || current != change.after {
					return err
				}
				return write(change.before)
			})
		}
		raw, err := json.MarshalIndent(nextState, "", "  ")
		if err == nil {
			err = atomicWriteFileNoFollow(statePath, append(raw, '\n'), 0600)
		}
		if err != nil {
			return rollback(fmt.Errorf("save Git CA ownership state: %w", err))
		}
		return nil
	}
	if useSchannel {
		nextState.Mode = "schannel"
		nextState.BackendSetByNH = "schannel"
		if err := save("schannel", ""); err != nil {
			return ApplyResult{}, err
		}
		return ApplyResult{
			Applied: true, Mode: "schannel", SSLBackend: "schannel",
			Message: "Configured Git global http.sslBackend=schannel (uses Windows system certificate store).",
		}, nil
	}

	if fetchBundle == nil {
		return ApplyResult{}, errors.New("CA bundle fetcher is required for bundle mode")
	}
	pemBytes, err := fetchBundle(ctx)
	if err != nil {
		return ApplyResult{}, fmt.Errorf("download Core CA bundle: %w", err)
	}
	if !bytes.Contains(pemBytes, []byte("-----BEGIN CERTIFICATE-----")) {
		return ApplyResult{}, errors.New("downloaded CA bundle does not contain any PEM certificates")
	}
	if bytes.Contains(pemBytes, []byte("PRIVATE KEY-----")) {
		return ApplyResult{}, errors.New("refusing CA bundle containing private key material")
	}

	if err := atomicWriteFileNoFollow(bundlePath, pemBytes, 0o644); err != nil {
		return ApplyResult{}, fmt.Errorf("write CA bundle %s: %w", bundlePath, err)
	}

	effectiveBackend := curBackend
	if m.goos() == "windows" && strings.EqualFold(curBackend, "schannel") {
		effectiveBackend = "openssl"
		nextState.BackendSetByNH = "openssl"
	} else if hasPrevState && strings.EqualFold(prevState.BackendSetByNH, curBackend) {
		// Reapplying bundle mode must preserve the original backend for removal.
		nextState.BackendSetByNH = prevState.BackendSetByNH
	}
	nextState.Mode = "bundle"
	nextState.BundlePath = bundlePath
	if err := save(effectiveBackend, bundlePath); err != nil {
		return ApplyResult{}, err
	}

	return ApplyResult{
		Applied:    true,
		Mode:       "bundle",
		SSLBackend: effectiveBackend,
		SSLCAInfo:  bundlePath,
		BundlePath: bundlePath,
		Message:    fmt.Sprintf("Configured Git global http.sslCAInfo=%s.", bundlePath),
	}, nil
}

// Remove safely unsets ONLY NetworkHelper-managed Git CA configuration and never clobbers unrelated user http.sslCAInfo.
func (m *Manager) Remove(ctx context.Context) (RemoveResult, error) {
	if _, verErr, _, err := m.runGit(ctx, "--version"); err != nil {
		msg := strings.TrimSpace(verErr)
		if msg == "" {
			msg = err.Error()
		}
		return RemoveResult{}, fmt.Errorf("git not available: %s", msg)
	}

	_, bundlePath, statePath, err := m.paths()
	if err != nil {
		return RemoveResult{}, fmt.Errorf("resolve user config directory: %w", err)
	}

	curBackend, _, err := m.gitGetGlobal(ctx, "http.sslBackend")
	if err != nil {
		return RemoveResult{}, err
	}
	curCAInfo, _, err := m.gitGetGlobal(ctx, "http.sslCAInfo")
	if err != nil {
		return RemoveResult{}, err
	}

	saved, hasSaved := readStateFile(statePath)
	removedAny := false
	preservedCustomCA := false

	// 1. Only unset http.sslCAInfo if it points to the NetworkHelper-managed bundle path.
	if curCAInfo != "" {
		isManagedCA := m.samePath(curCAInfo, bundlePath) || (hasSaved && saved.BundlePath != "" && m.samePath(curCAInfo, saved.BundlePath))
		if isManagedCA {
			if err := m.gitUnsetGlobal(ctx, "http.sslCAInfo"); err != nil {
				return RemoveResult{}, err
			}
			curCAInfo = ""
			removedAny = true
		} else {
			preservedCustomCA = true
		}
	}

	// 2. Only unset/restore http.sslBackend if NetworkHelper configured it and it hasn't been changed externally.
	if hasSaved && saved.BackendSetByNH != "" && strings.EqualFold(curBackend, saved.BackendSetByNH) {
		if saved.HadPreviousBackend && strings.TrimSpace(saved.PreviousBackend) != "" {
			if err := m.gitSetGlobal(ctx, "http.sslBackend", saved.PreviousBackend); err != nil {
				return RemoveResult{}, err
			}
			curBackend = saved.PreviousBackend
		} else {
			if err := m.gitUnsetGlobal(ctx, "http.sslBackend"); err != nil {
				return RemoveResult{}, err
			}
			curBackend = ""
		}
		removedAny = true
	}

	// This manager owns only the Git state. The shared bundle is collected by
	// devca after checking Git and every developer tool, never from a saved path.
	removeRegularFileIfSafe(statePath)

	msg := "No NetworkHelper-managed Git CA configuration found."
	if removedAny && preservedCustomCA {
		msg = "Removed NetworkHelper-managed Git CA config (preserved existing custom http.sslCAInfo)."
	} else if removedAny {
		msg = "Removed NetworkHelper-managed Git CA configuration."
	} else if preservedCustomCA {
		msg = "Preserved unrelated custom user http.sslCAInfo (not managed by NetworkHelper)."
	}

	return RemoveResult{
		Removed:               removedAny,
		PreservedCustomCAInfo: preservedCustomCA,
		SSLBackend:            curBackend,
		SSLCAInfo:             curCAInfo,
		Message:               msg,
	}, nil
}
