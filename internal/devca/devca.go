package devca

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/Codfish789/NetworkHelper-TUI/internal/gitca"
)

const (
	ToolGit    = "git"
	ToolNode   = "node"
	ToolPython = "python"
	ToolCargo  = "cargo"

	bundleDirName  = "networkhelper"
	bundleFileName = "ca-bundle.pem"
)

// AllTools lists every supported developer runtime tool in canonical order.
var AllTools = []string{ToolGit, ToolNode, ToolPython, ToolCargo}

// EnvVarsForTool returns the environment variable names managed for a tool.
func EnvVarsForTool(tool string) []string {
	switch strings.ToLower(strings.TrimSpace(tool)) {
	case ToolNode:
		return []string{"NODE_EXTRA_CA_CERTS"}
	case ToolPython:
		return []string{"REQUESTS_CA_BUNDLE", "SSL_CERT_FILE"}
	case ToolCargo:
		return []string{"CARGO_HTTP_CAINFO"}
	default:
		return nil
	}
}

// NormalizeTools expands empty / "all" into AllTools and validates explicit tool names.
func NormalizeTools(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return append([]string(nil), AllTools...), nil
	}
	seen := make(map[string]bool, len(AllTools))
	out := make([]string, 0, len(AllTools))
	for _, arg := range raw {
		for _, tok := range strings.Split(arg, ",") {
			name := strings.ToLower(strings.TrimSpace(tok))
			if name == "" {
				continue
			}
			if name == "all" {
				return append([]string(nil), AllTools...), nil
			}
			switch name {
			case ToolGit, ToolNode, ToolPython, ToolCargo:
				if !seen[name] {
					seen[name] = true
					out = append(out, name)
				}
			default:
				return nil, fmt.Errorf("unsupported dev tool %q (use git|node|python|cargo|all)", tok)
			}
		}
	}
	if len(out) == 0 {
		return append([]string(nil), AllTools...), nil
	}
	return out, nil
}

// EnvStore abstracts user-scope environment variable persistence across OSes (HKCU Registry on Windows,
// marked shell rc blocks on Unix) and enables isolated unit testing.
type EnvStore interface {
	Read(names []string) (map[string]string, error)
	Apply(vars map[string]string) (targets []string, err error)
	Remove(names []string, expectedPath string, samePath func(a, b string) bool) (removed []string, preserved []string, targets []string, err error)
}

// ToolStatus reports CA trust configuration status for one developer tool.
type ToolStatus struct {
	Tool            string            `json:"tool"`
	EnvVars         []string          `json:"envVars,omitempty"`
	Managed         bool              `json:"managed"`
	Configured      bool              `json:"configured"`
	PreservedCustom bool              `json:"preservedCustom,omitempty"`
	Values          map[string]string `json:"values,omitempty"`
	Targets         []string          `json:"targets,omitempty"`
	Detail          string            `json:"detail,omitempty"`
	Error           string            `json:"error,omitempty"`
	GitStatus       *gitca.Status     `json:"gitStatus,omitempty"`
}

// StatusReport summarizes dev-tool CA trust status across requested tools.
type StatusReport struct {
	Platform     string       `json:"platform"`
	BundlePath   string       `json:"bundlePath,omitempty"`
	BundleExists bool         `json:"bundleExists"`
	Tools        []ToolStatus `json:"tools"`
}

// ApplyOptions configures dev-tool CA trust application.
type ApplyOptions struct {
	UseBundleForGit bool
}

// ApplyReport summarizes a `ca devtools apply` run.
type ApplyReport struct {
	Applied    bool         `json:"applied"`
	BundlePath string       `json:"bundlePath,omitempty"`
	Tools      []ToolStatus `json:"tools"`
	Message    string       `json:"message"`
}

// RemoveReport summarizes a `ca devtools remove` run.
type RemoveReport struct {
	Removed bool         `json:"removed"`
	Tools   []ToolStatus `json:"tools"`
	Message string       `json:"message"`
}

// Manager manages user-scope CA environment trust for Node.js, Python, Cargo, and Git.
type Manager struct {
	GitManager    *gitca.Manager
	UserConfigDir func() (string, error)
	UserHomeDir   func() (string, error)
	EnvStore      EnvStore
	GOOS          string
}

// DefaultManager returns a Manager using OS defaults and zero shell invocations.
func DefaultManager() *Manager {
	return &Manager{
		GitManager:    gitca.DefaultManager(),
		UserConfigDir: os.UserConfigDir,
		UserHomeDir:   os.UserHomeDir,
		GOOS:          runtime.GOOS,
	}
}

func (m *Manager) goos() string {
	if strings.TrimSpace(m.GOOS) != "" {
		return strings.ToLower(strings.TrimSpace(m.GOOS))
	}
	return runtime.GOOS
}

func (m *Manager) gitMgr() *gitca.Manager {
	if m.GitManager != nil {
		return m.GitManager
	}
	gm := gitca.DefaultManager()
	if m.UserConfigDir != nil {
		gm.UserConfigDir = m.UserConfigDir
	}
	if m.GOOS != "" {
		gm.GOOS = m.GOOS
	}
	return gm
}

func (m *Manager) envStore() EnvStore {
	if m.EnvStore != nil {
		return m.EnvStore
	}
	homeFn := m.UserHomeDir
	if homeFn == nil {
		homeFn = os.UserHomeDir
	}
	return defaultPlatformEnvStore(homeFn)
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

// BundlePath resolves <userConfigDir>/networkhelper/ca-bundle.pem.
func (m *Manager) BundlePath() (string, error) {
	base, err := m.userConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, bundleDirName, bundleFileName), nil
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

func bundleExistsRegular(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0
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
	tmp, err := os.CreateTemp(dir, ".nh-devca-*.tmp")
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

func validateCABundlePEM(pemBytes []byte) error {
	if !bytes.Contains(pemBytes, []byte("-----BEGIN CERTIFICATE-----")) {
		return errors.New("downloaded CA bundle does not contain any PEM certificates")
	}
	if bytes.Contains(pemBytes, []byte("PRIVATE KEY-----")) {
		return errors.New("refusing CA bundle containing private key material")
	}
	return nil
}

func allEnvVarNames(tools []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, tool := range tools {
		for _, v := range EnvVarsForTool(tool) {
			if !seen[v] {
				seen[v] = true
				out = append(out, v)
			}
		}
	}
	return out
}

// Status inspects user-scope CA trust status for the requested tools (or all tools if empty).
func (m *Manager) Status(ctx context.Context, tools []string) (StatusReport, error) {
	normTools, err := NormalizeTools(tools)
	if err != nil {
		return StatusReport{}, err
	}
	bundlePath, _ := m.BundlePath()
	rep := StatusReport{
		Platform:     m.goos(),
		BundlePath:   bundlePath,
		BundleExists: bundleExistsRegular(bundlePath),
		Tools:        make([]ToolStatus, 0, len(normTools)),
	}

	envNames := allEnvVarNames(normTools)
	var envVals map[string]string
	var envErr error
	if len(envNames) > 0 {
		envVals, envErr = m.envStore().Read(envNames)
	}

	for _, tool := range normTools {
		if tool == ToolGit {
			gst := m.gitMgr().Status(ctx)
			ts := ToolStatus{
				Tool:       ToolGit,
				Managed:    gst.Managed,
				Configured: gst.Error == "" && (gst.ManagedMode != "bundle" || gst.BundleExists) && (gst.Managed || gst.SSLCAInfo != "" || strings.EqualFold(gst.SSLBackend, "schannel")),
				Error:      gst.Error,
				GitStatus:  &gst,
			}
			if gst.ManagedMode == "bundle" && !gst.BundleExists {
				ts.Detail = "managed (bundle missing)"
			} else if gst.Managed {
				ts.Detail = fmt.Sprintf("managed (%s)", gst.ManagedMode)
			} else if gst.SSLCAInfo != "" {
				ts.Detail = fmt.Sprintf("custom sslCAInfo=%s", gst.SSLCAInfo)
			} else if gst.SSLBackend != "" {
				ts.Detail = fmt.Sprintf("sslBackend=%s", gst.SSLBackend)
			} else if gst.GitAvailable {
				ts.Detail = "not configured"
			}
			rep.Tools = append(rep.Tools, ts)
			continue
		}

		vars := EnvVarsForTool(tool)
		ts := ToolStatus{
			Tool:    tool,
			EnvVars: append([]string(nil), vars...),
		}
		if envErr != nil {
			ts.Error = envErr.Error()
			rep.Tools = append(rep.Tools, ts)
			continue
		}
		vals := map[string]string{}
		managedCount := 0
		configuredCount := 0
		for _, k := range vars {
			v := strings.TrimSpace(envVals[k])
			if v != "" {
				vals[k] = v
				configuredCount++
				if bundlePath != "" && m.samePath(v, bundlePath) {
					managedCount++
				}
			}
		}
		if len(vals) > 0 {
			ts.Values = vals
		}
		ts.Configured = configuredCount == len(vars) && len(vars) > 0 && (managedCount == 0 || managedCount == len(vars) && rep.BundleExists)
		ts.Managed = managedCount == len(vars) && len(vars) > 0
		switch {
		case ts.Managed && rep.BundleExists:
			ts.Detail = "managed"
		case ts.Managed && !rep.BundleExists:
			ts.Detail = "managed (bundle missing)"
		case managedCount > 0:
			ts.Detail = "partial"
			ts.PreservedCustom = configuredCount > managedCount
		case configuredCount > 0:
			ts.Detail = "custom"
		default:
			ts.Detail = "unset"
		}
		rep.Tools = append(rep.Tools, ts)
	}
	return rep, nil
}

// Apply downloads Core's combined CA bundle (when needed) and configures user-scope CA trust
// for the selected tools without invoking any shell.
func (m *Manager) Apply(ctx context.Context, tools []string, fetchBundle func(context.Context) ([]byte, error), opts ApplyOptions) (ApplyReport, error) {
	normTools, err := NormalizeTools(tools)
	if err != nil {
		return ApplyReport{}, err
	}
	bundlePath, err := m.BundlePath()
	if err != nil {
		return ApplyReport{}, fmt.Errorf("resolve user config directory: %w", err)
	}

	envNames := allEnvVarNames(normTools)
	var cachedPEM []byte
	fetchOnce := func(fctx context.Context) ([]byte, error) {
		if len(cachedPEM) > 0 {
			return cachedPEM, nil
		}
		if fetchBundle == nil {
			return nil, errors.New("CA bundle fetcher is required")
		}
		raw, ferr := fetchBundle(fctx)
		if ferr != nil {
			return nil, fmt.Errorf("download Core CA bundle: %w", ferr)
		}
		if verr := validateCABundlePEM(raw); verr != nil {
			return nil, verr
		}
		cachedPEM = raw
		return cachedPEM, nil
	}

	if len(envNames) > 0 {
		current, err := m.envStore().Read(envNames)
		if err != nil {
			return ApplyReport{}, fmt.Errorf("read CA settings before applying: %w", err)
		}
		for _, name := range envNames {
			if v, exists := current[name]; exists && !m.samePath(v, bundlePath) {
				return ApplyReport{}, fmt.Errorf("%s has a custom value; no CA variables were changed", name)
			}
		}
		pemBytes, ferr := fetchOnce(ctx)
		if ferr != nil {
			return ApplyReport{}, ferr
		}
		if werr := atomicWriteFileNoFollow(bundlePath, pemBytes, 0o644); werr != nil {
			return ApplyReport{}, fmt.Errorf("write CA bundle %s: %w", bundlePath, werr)
		}
	}

	var appliedTargets []string
	if len(envNames) > 0 {
		toSet := make(map[string]string, len(envNames))
		for _, k := range envNames {
			toSet[k] = bundlePath
		}
		targets, aerr := m.envStore().Apply(toSet)
		if aerr != nil {
			return ApplyReport{}, aerr
		}
		appliedTargets = targets
	}

	rep := ApplyReport{
		Applied:    true,
		BundlePath: bundlePath,
		Tools:      make([]ToolStatus, 0, len(normTools)),
	}
	var errs []string
	for _, tool := range normTools {
		if tool == ToolGit {
			res, gerr := m.gitMgr().Apply(ctx, fetchOnce, gitca.ApplyOptions{UseBundle: opts.UseBundleForGit})
			if gerr != nil {
				errs = append(errs, fmt.Sprintf("git: %v", gerr))
				rep.Tools = append(rep.Tools, ToolStatus{
					Tool:  ToolGit,
					Error: gerr.Error(),
				})
				continue
			}
			rep.Tools = append(rep.Tools, ToolStatus{
				Tool:       ToolGit,
				Managed:    true,
				Configured: true,
				Detail:     res.Message,
			})
			continue
		}
		vars := EnvVarsForTool(tool)
		vals := make(map[string]string, len(vars))
		for _, k := range vars {
			vals[k] = bundlePath
		}
		rep.Tools = append(rep.Tools, ToolStatus{
			Tool:       tool,
			EnvVars:    append([]string(nil), vars...),
			Managed:    true,
			Configured: true,
			Values:     vals,
			Targets:    append([]string(nil), appliedTargets...),
			Detail:     fmt.Sprintf("configured %s", strings.Join(vars, ", ")),
		})
	}
	if len(errs) > 0 {
		return rep, errors.New(strings.Join(errs, "; "))
	}
	rep.Message = fmt.Sprintf("Configured dev-tool CA trust (%s).", strings.Join(normTools, ", "))
	return rep, nil
}

// Remove safely unsets ONLY NetworkHelper-managed dev-tool CA trust values without clobbering unrelated user settings.
func (m *Manager) Remove(ctx context.Context, tools []string) (RemoveReport, error) {
	normTools, err := NormalizeTools(tools)
	if err != nil {
		return RemoveReport{}, err
	}
	bundlePath, err := m.BundlePath()
	if err != nil {
		return RemoveReport{}, fmt.Errorf("resolve user config directory: %w", err)
	}

	rep := RemoveReport{
		Tools: make([]ToolStatus, 0, len(normTools)),
	}
	removedAny := false
	var errs []string

	envNames := allEnvVarNames(normTools)
	removedSet := map[string]bool{}
	preservedSet := map[string]bool{}
	var targets []string
	if len(envNames) > 0 {
		rem, pres, tgs, rerr := m.envStore().Remove(envNames, bundlePath, m.samePath)
		if rerr != nil {
			return RemoveReport{}, rerr
		}
		for _, k := range rem {
			removedSet[k] = true
			removedAny = true
		}
		for _, k := range pres {
			preservedSet[k] = true
		}
		targets = tgs
	}

	for _, tool := range normTools {
		if tool == ToolGit {
			res, gerr := m.gitMgr().Remove(ctx)
			if gerr != nil {
				errs = append(errs, fmt.Sprintf("git: %v", gerr))
				rep.Tools = append(rep.Tools, ToolStatus{
					Tool:  ToolGit,
					Error: gerr.Error(),
				})
				continue
			}
			if res.Removed {
				removedAny = true
			}
			rep.Tools = append(rep.Tools, ToolStatus{
				Tool:            ToolGit,
				PreservedCustom: res.PreservedCustomCAInfo,
				Detail:          res.Message,
			})
			continue
		}
		vars := EnvVarsForTool(tool)
		var remVars, presVars []string
		for _, k := range vars {
			if removedSet[k] {
				remVars = append(remVars, k)
			}
			if preservedSet[k] {
				presVars = append(presVars, k)
			}
		}
		sort.Strings(remVars)
		sort.Strings(presVars)
		detail := "not configured"
		if len(remVars) > 0 && len(presVars) > 0 {
			detail = fmt.Sprintf("removed %s (preserved custom %s)", strings.Join(remVars, ", "), strings.Join(presVars, ", "))
		} else if len(remVars) > 0 {
			detail = fmt.Sprintf("removed %s", strings.Join(remVars, ", "))
		} else if len(presVars) > 0 {
			detail = fmt.Sprintf("preserved custom %s", strings.Join(presVars, ", "))
		}
		rep.Tools = append(rep.Tools, ToolStatus{
			Tool:            tool,
			EnvVars:         append([]string(nil), vars...),
			PreservedCustom: len(presVars) > 0,
			Targets:         append([]string(nil), targets...),
			Detail:          detail,
		})
	}

	if len(errs) == 0 {
		deleted, releaseErr := m.releaseUnusedBundle(ctx, bundlePath)
		removedAny = removedAny || deleted
		if releaseErr != nil {
			errs = append(errs, releaseErr.Error())
		}
	}

	rep.Removed = removedAny
	if len(errs) > 0 {
		return rep, errors.New(strings.Join(errs, "; "))
	}
	if removedAny {
		rep.Message = fmt.Sprintf("Removed NetworkHelper-managed dev-tool CA trust (%s).", strings.Join(normTools, ", "))
	} else {
		rep.Message = "No NetworkHelper-managed dev-tool CA configuration found."
	}
	return rep, nil
}

// The only owner allowed to unlink the bundle is the component that can
// inspect all consumers. An incomplete inspection never implies zero references.
func (m *Manager) releaseUnusedBundle(ctx context.Context, path string) (bool, error) {
	if !bundleExistsRegular(path) {
		return false, nil
	}
	values, err := m.envStore().Read(allEnvVarNames(AllTools))
	if err != nil {
		return false, fmt.Errorf("preserved CA bundle; cannot verify tool references: %w", err)
	}
	for _, value := range values {
		if m.samePath(value, path) {
			return false, nil
		}
	}
	git := m.gitMgr().Status(ctx)
	if git.Error != "" || !git.GitAvailable {
		return false, nil
	}
	if m.samePath(git.SSLCAInfo, path) {
		return false, nil
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return false, fmt.Errorf("remove unused CA bundle: %w", err)
	}
	return true, nil
}

// RemoveGit is the Git-only CLI/TUI entry point. Preserve its existing result format.
func RemoveGit(ctx context.Context, gm *gitca.Manager) (gitca.RemoveResult, error) {
	res, err := gm.Remove(ctx)
	if err != nil {
		return res, err
	}
	m := &Manager{GitManager: gm, UserConfigDir: gm.UserConfigDir, GOOS: gm.GOOS}
	path, err := m.BundlePath()
	if err != nil {
		return res, err
	}
	_, err = m.releaseUnusedBundle(ctx, path)
	return res, err
}
