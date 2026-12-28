package gitca

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

type fakeGit struct {
	version string
	cfg     map[string]string
	calls   [][]string
}

func newFakeGit() *fakeGit {
	return &fakeGit{
		version: "git version 2.47.0",
		cfg:     map[string]string{},
	}
}

func (f *fakeGit) run(_ context.Context, args ...string) (string, string, int, error) {
	cp := append([]string(nil), args...)
	f.calls = append(f.calls, cp)
	if len(args) == 1 && args[0] == "--version" {
		if f.version == "" {
			return "", "git: command not found", -1, errors.New("executable file not found")
		}
		return f.version + "\n", "", 0, nil
	}
	if len(args) >= 4 && args[0] == "config" && args[1] == "--global" {
		switch args[2] {
		case "--get-all":
			if v, ok := f.cfg[args[5]]; ok {
				return v + "\x00", "", 0, nil
			}
			return "", "", 1, errors.New("exit status 1")
		case "--unset":
			if _, ok := f.cfg[args[3]]; !ok {
				return "", "", 5, errors.New("exit status 5")
			}
			delete(f.cfg, args[3])
			return "", "", 0, nil
		default:
			if len(args) == 4 {
				f.cfg[args[2]] = args[3]
				return "", "", 0, nil
			}
		}
	}
	return "", "unsupported fake git args", 2, errors.New("unsupported fake git args")
}

func TestGitCAWindowsSchannelApplyStatusRemove(t *testing.T) {
	fg := newFakeGit()
	cfgDir := t.TempDir()
	mgr := &Manager{
		RunGit:        fg.run,
		UserConfigDir: func() (string, error) { return cfgDir, nil },
		GOOS:          "windows",
	}

	ctx := context.Background()
	st0 := mgr.Status(ctx)
	if !st0.GitAvailable || st0.Managed {
		t.Fatalf("unexpected initial status: %+v", st0)
	}

	res, err := mgr.Apply(ctx, nil, ApplyOptions{})
	if err != nil {
		t.Fatalf("Apply (windows schannel): %v", err)
	}
	if !res.Applied || res.Mode != "schannel" || fg.cfg["http.sslBackend"] != "schannel" {
		t.Fatalf("unexpected apply result: %+v cfg=%+v", res, fg.cfg)
	}

	st1 := mgr.Status(ctx)
	if !st1.Managed || st1.ManagedMode != "schannel" || st1.SSLBackend != "schannel" {
		t.Fatalf("unexpected managed status: %+v", st1)
	}

	rem, err := mgr.Remove(ctx)
	if err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if !rem.Removed || fg.cfg["http.sslBackend"] != "" {
		t.Fatalf("unexpected remove result: %+v cfg=%+v", rem, fg.cfg)
	}
}

func TestGitCALinuxBundleApplyAndPreserveCustomCAInfo(t *testing.T) {
	fg := newFakeGit()
	cfgDir := t.TempDir()
	mgr := &Manager{
		RunGit:        fg.run,
		UserConfigDir: func() (string, error) { return cfgDir, nil },
		GOOS:          "linux",
	}

	ctx := context.Background()
	mockPEM := []byte("-----BEGIN CERTIFICATE-----\nTESTCERTDATA\n-----END CERTIFICATE-----\n")
	res, err := mgr.Apply(ctx, func(context.Context) ([]byte, error) {
		return mockPEM, nil
	}, ApplyOptions{})
	if err != nil {
		t.Fatalf("Apply (linux bundle): %v", err)
	}
	expectedPath := filepath.Join(cfgDir, "networkhelper", "ca-bundle.pem")
	if !res.Applied || res.Mode != "bundle" || res.BundlePath != expectedPath || fg.cfg["http.sslCAInfo"] != expectedPath {
		t.Fatalf("unexpected bundle apply result: %+v cfg=%+v", res, fg.cfg)
	}
	raw, err := os.ReadFile(expectedPath)
	if err != nil || string(raw) != string(mockPEM) {
		t.Fatalf("bundle file mismatch: err=%v raw=%q", err, string(raw))
	}
	if runtime.GOOS != "windows" {
		info, _ := os.Stat(expectedPath)
		if info.Mode().Perm() != 0o644 {
			t.Fatalf("expected 0644 permissions on bundle, got %o", info.Mode().Perm())
		}
	}

	st := mgr.Status(ctx)
	if !st.Managed || st.ManagedMode != "bundle" || !st.BundleExists {
		t.Fatalf("expected managed bundle status, got %+v", st)
	}

	// Simulate user overwriting http.sslCAInfo with an unrelated custom CA path: Remove MUST NOT clobber it!
	fg.cfg["http.sslCAInfo"] = "/etc/corp/custom-ca.pem"
	rem, err := mgr.Remove(ctx)
	if err != nil {
		t.Fatalf("Remove with custom sslCAInfo: %v", err)
	}
	if !rem.PreservedCustomCAInfo || fg.cfg["http.sslCAInfo"] != "/etc/corp/custom-ca.pem" {
		t.Fatalf("Remove clobbered unrelated custom http.sslCAInfo: rem=%+v cfg=%+v", rem, fg.cfg)
	}
	if _, err := os.Stat(expectedPath); err != nil {
		t.Fatalf("Git-only cleanup must not delete a shared bundle: %v", err)
	}
	if _, err := mgr.Apply(ctx, func(context.Context) ([]byte, error) { return mockPEM, nil }, ApplyOptions{}); err == nil || fg.cfg["http.sslCAInfo"] != "/etc/corp/custom-ca.pem" {
		t.Fatal("unexpected replacement of custom Git CA")
	}
	delete(fg.cfg, "http.sslCAInfo")

	// Re-apply and cleanly remove when managed
	if _, err := mgr.Apply(ctx, func(context.Context) ([]byte, error) { return mockPEM, nil }, ApplyOptions{}); err != nil {
		t.Fatalf("re-Apply: %v", err)
	}
	rem2, err := mgr.Remove(ctx)
	if err != nil {
		t.Fatalf("Remove managed: %v", err)
	}
	if !rem2.Removed || rem2.PreservedCustomCAInfo || fg.cfg["http.sslCAInfo"] != "" {
		t.Fatalf("expected clean unset of managed http.sslCAInfo: rem=%+v cfg=%+v", rem2, fg.cfg)
	}
}

func TestGitCARejectsPrivateKeyInBundle(t *testing.T) {
	fg := newFakeGit()
	mgr := &Manager{
		RunGit:        fg.run,
		UserConfigDir: func() (string, error) { return t.TempDir(), nil },
		GOOS:          "linux",
	}
	_, err := mgr.Apply(context.Background(), func(context.Context) ([]byte, error) {
		return []byte("-----BEGIN CERTIFICATE-----\nA\n-----END CERTIFICATE-----\n-----BEGIN PRIVATE KEY-----\nSECRET\n-----END PRIVATE KEY-----\n"), nil
	}, ApplyOptions{})
	if err == nil || !strings.Contains(err.Error(), "private key") {
		t.Fatalf("expected private key rejection, got err=%v", err)
	}
}

func TestGitMultipleValuesAndReadFailuresLeaveSettingsUntouched(t *testing.T) {
	for _, readFailure := range []bool{false, true} {
		fg := newFakeGit()
		dir := t.TempDir()
		fg.cfg["http.sslCAInfo"] = "/corp.pem\n" + filepath.Join(dir, "networkhelper", "ca-bundle.pem")
		m := &Manager{GOOS: "linux", UserConfigDir: func() (string, error) { return dir, nil }}
		m.RunGit = func(ctx context.Context, args ...string) (string, string, int, error) {
			if readFailure && len(args) == 6 && args[2] == "--get-all" {
				return "", "read failed", 1, errors.New("exit status 1")
			}
			return fg.run(ctx, args...)
		}
		if _, err := m.Remove(context.Background()); err == nil {
			t.Fatal("ambiguous Git config accepted")
		}
		if _, err := m.Apply(context.Background(), nil, ApplyOptions{}); err == nil {
			t.Fatal("ambiguous Git config accepted")
		}
		for _, call := range fg.calls {
			if len(call) > 2 && call[2] != "--get-all" {
				t.Fatal("unexpected write", call)
			}
		}
	}
}

func TestGitRepeatedBundleApplyRestoresOriginalBackend(t *testing.T) {
	fg := newFakeGit()
	dir := t.TempDir()
	fg.cfg["http.sslBackend"] = "schannel"
	m := &Manager{GOOS: "windows", RunGit: fg.run, UserConfigDir: func() (string, error) { return dir, nil }}
	fetch := func(context.Context) ([]byte, error) {
		return []byte("-----BEGIN CERTIFICATE-----\nMOCK\n-----END CERTIFICATE-----\n"), nil
	}
	for i := 0; i < 2; i++ {
		if _, err := m.Apply(context.Background(), fetch, ApplyOptions{UseBundle: true}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := m.Remove(context.Background()); err != nil {
		t.Fatal(err)
	}
	if fg.cfg["http.sslBackend"] != "schannel" || fg.cfg["http.sslCAInfo"] != "" {
		t.Fatalf("original settings lost: %+v", fg.cfg)
	}
}

func TestGitRollsBackIfStateFileCannotBeSaved(t *testing.T) {
	fg := newFakeGit()
	dir := t.TempDir()
	m := &Manager{GOOS: "windows", RunGit: fg.run, UserConfigDir: func() (string, error) { return dir, nil }}
	_, _, state, err := m.paths()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(state, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Apply(context.Background(), nil, ApplyOptions{}); err == nil || len(fg.cfg) > 0 {
		t.Fatalf("missing ownership record, err=%v cfg=%v", err, fg.cfg)
	}
}

func TestGitIncludesAreReadWithoutTouchingHostConfig(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git unavailable")
	}
	dir := t.TempDir()
	global := filepath.Join(dir, "gitconfig")
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_COUNT", "0")
	if err := os.WriteFile(filepath.Join(dir, "shared"), []byte("[http]\n\tsslCAInfo = /corp.pem\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(global, []byte("[include]\n\tpath = shared\n"), 0600); err != nil {
		t.Fatal(err)
	}
	m := Manager{UserConfigDir: func() (string, error) { return dir, nil }}
	if st := m.Status(context.Background()); st.Error != "" || st.SSLCAInfo != "/corp.pem" {
		t.Fatalf("missing included CA path: %+v", st)
	}
	if err := os.WriteFile(global, []byte("[include]\n\tpath = shared\n[http]\n\tsslCAInfo = /other.pem\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if st := m.Status(context.Background()); st.Error == "" {
		t.Fatalf("ambiguous configuration was accepted: %+v", st)
	}
}
