package devca

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Codfish789/NetworkHelper-TUI/internal/gitca"
)

type fakeEnvStore struct {
	vals map[string]string
}

func (f *fakeEnvStore) Read(names []string) (map[string]string, error) {
	out := make(map[string]string, len(names))
	for _, n := range names {
		if v, ok := f.vals[n]; ok {
			out[n] = v
		}
	}
	return out, nil
}

func (f *fakeEnvStore) Apply(vars map[string]string) ([]string, error) {
	if f.vals == nil {
		f.vals = map[string]string{}
	}
	for k, v := range vars {
		f.vals[k] = v
	}
	return []string{"mock-env"}, nil
}

func (f *fakeEnvStore) Remove(names []string, expectedPath string, samePath func(a, b string) bool) (removed []string, preserved []string, targets []string, err error) {
	for _, n := range names {
		cur, ok := f.vals[n]
		if !ok || strings.TrimSpace(cur) == "" {
			continue
		}
		if samePath != nil && samePath(cur, expectedPath) {
			delete(f.vals, n)
			removed = append(removed, n)
		} else {
			preserved = append(preserved, n)
		}
	}
	if len(removed) > 0 {
		targets = []string{"mock-env"}
	}
	return removed, preserved, targets, nil
}

type fakeGitExitErr struct{}

func (fakeGitExitErr) Error() string { return "exit status 1" }

func TestNormalizeTools(t *testing.T) {
	all, err := NormalizeTools(nil)
	if err != nil || strings.Join(all, ",") != "git,node,python,cargo" {
		t.Fatalf("expected all tools, got %v err=%v", all, err)
	}
	sub, err := NormalizeTools([]string{"node,python", "node"})
	if err != nil || strings.Join(sub, ",") != "node,python" {
		t.Fatalf("expected deduped [node python], got %v err=%v", sub, err)
	}
	if _, err := NormalizeTools([]string{"ruby"}); err == nil {
		t.Fatalf("expected error for unsupported tool")
	}
}

func TestShellBlockMergePartialRemoveAndFullRemove(t *testing.T) {
	orig := "# User profile\nexport PATH=\"$HOME/bin:$PATH\"\n"
	merged, err := MergeManagedShellBlock(orig, map[string]string{
		"NODE_EXTRA_CA_CERTS": "/home/user/.config/networkhelper/ca-bundle.pem",
		"CARGO_HTTP_CAINFO":   "/home/user/.config/networkhelper/ca-bundle.pem",
	})
	if err != nil {
		t.Fatalf("MergeManagedShellBlock: %v", err)
	}
	if !strings.Contains(merged, "# User profile\nexport PATH=\"$HOME/bin:$PATH\"") {
		t.Fatalf("user content was modified:\n%s", merged)
	}
	if !strings.Contains(merged, BlockBegin) || !strings.Contains(merged, BlockEnd) {
		t.Fatalf("missing block markers:\n%s", merged)
	}
	parsed := ParseManagedShellBlock(merged)
	if parsed["NODE_EXTRA_CA_CERTS"] != "/home/user/.config/networkhelper/ca-bundle.pem" || parsed["CARGO_HTTP_CAINFO"] != "/home/user/.config/networkhelper/ca-bundle.pem" {
		t.Fatalf("unexpected parsed vars: %+v", parsed)
	}

	// Partial remove: remove only NODE_EXTRA_CA_CERTS -> block stays with CARGO_HTTP_CAINFO.
	same := func(a, b string) bool { return filepath.Clean(a) == filepath.Clean(b) }
	afterPartial, rem, pres, changed := RemoveManagedShellVars(merged, []string{"NODE_EXTRA_CA_CERTS"}, "/home/user/.config/networkhelper/ca-bundle.pem", same)
	if !changed || len(rem) != 1 || rem[0] != "NODE_EXTRA_CA_CERTS" || len(pres) != 0 {
		t.Fatalf("unexpected partial remove: changed=%v rem=%v pres=%v", changed, rem, pres)
	}
	if !strings.Contains(afterPartial, "CARGO_HTTP_CAINFO") || strings.Contains(afterPartial, "NODE_EXTRA_CA_CERTS") {
		t.Fatalf("unexpected partial block content:\n%s", afterPartial)
	}

	// Full remove: remove remaining CARGO_HTTP_CAINFO -> entire marked block removed, user lines intact.
	afterFull, rem2, _, changed2 := RemoveManagedShellVars(afterPartial, []string{"CARGO_HTTP_CAINFO"}, "/home/user/.config/networkhelper/ca-bundle.pem", same)
	if !changed2 || len(rem2) != 1 || rem2[0] != "CARGO_HTTP_CAINFO" {
		t.Fatalf("unexpected full remove: changed=%v rem=%v", changed2, rem2)
	}
	if strings.Contains(afterFull, BlockBegin) || strings.Contains(afterFull, BlockEnd) {
		t.Fatalf("expected markers completely removed:\n%s", afterFull)
	}
	if strings.TrimSpace(afterFull) != strings.TrimSpace(orig) {
		t.Fatalf("expected original content restored verbatim, got:\n%q\nwant:\n%q", afterFull, orig)
	}
}

func TestShellProfileFilesApplyRemoveAndSymlinkRejection(t *testing.T) {
	home := t.TempDir()
	zshrc := filepath.Join(home, ".zshrc")
	if err := os.WriteFile(zshrc, []byte("export FOO=bar\n"), 0o644); err != nil {
		t.Fatalf("write .zshrc: %v", err)
	}

	bundle := "/opt/nh/ca-bundle.pem"
	targets, err := ApplyShellProfileFiles(home, map[string]string{
		"NODE_EXTRA_CA_CERTS": bundle,
		"REQUESTS_CA_BUNDLE":  bundle,
	})
	if err != nil {
		t.Fatalf("ApplyShellProfileFiles: %v", err)
	}
	if len(targets) != 2 {
		t.Fatalf("expected .profile and existing .zshrc updated (not absent .bashrc), got %v", targets)
	}
	if _, err := os.Stat(filepath.Join(home, ".bashrc")); !os.IsNotExist(err) {
		t.Fatalf("must not create absent .bashrc")
	}

	vals, err := ReadShellProfileFiles(home, []string{"NODE_EXTRA_CA_CERTS", "REQUESTS_CA_BUNDLE"})
	if err != nil || vals["NODE_EXTRA_CA_CERTS"] != bundle || vals["REQUESTS_CA_BUNDLE"] != bundle {
		t.Fatalf("ReadShellProfileFiles mismatch: vals=%+v err=%v", vals, err)
	}

	// Remove cleanly restores .zshrc user line
	same := func(a, b string) bool { return a == b }
	rem, pres, _, err := RemoveShellProfileFiles(home, []string{"NODE_EXTRA_CA_CERTS", "REQUESTS_CA_BUNDLE"}, bundle, same)
	if err != nil || len(rem) != 2 || len(pres) != 0 {
		t.Fatalf("RemoveShellProfileFiles: rem=%v pres=%v err=%v", rem, pres, err)
	}
	zRaw, _ := os.ReadFile(zshrc)
	if strings.TrimSpace(string(zRaw)) != "export FOO=bar" {
		t.Fatalf("expected .zshrc user content preserved verbatim, got %q", string(zRaw))
	}

	// Symlink rejection test on .profile (skip gracefully only if OS denies creating symlinks)
	symHome := t.TempDir()
	targetFile := filepath.Join(t.TempDir(), "real-file")
	_ = os.WriteFile(targetFile, []byte("secret"), 0o600)
	symProfile := filepath.Join(symHome, ".profile")
	if err := os.Symlink(targetFile, symProfile); err == nil {
		if _, err := ApplyShellProfileFiles(symHome, map[string]string{"NODE_EXTRA_CA_CERTS": bundle}); err == nil || !strings.Contains(err.Error(), "symlink") {
			t.Fatalf("expected symlink rejection on .profile, got %v", err)
		}
	} else if runtime.GOOS != "windows" {
		t.Fatalf("os.Symlink failed on %s: %v", runtime.GOOS, err)
	}
}

func TestManagerStatusApplyRemoveAndCustomPreservation(t *testing.T) {
	cfgDir := t.TempDir()
	envStore := &fakeEnvStore{
		vals: map[string]string{
			"SSL_CERT_FILE": "/custom/corp/ca.pem",
		},
	}
	gitCfg := map[string]string{}
	gitMgr := &gitca.Manager{
		GOOS:          "linux",
		UserConfigDir: func() (string, error) { return cfgDir, nil },
		RunGit: func(_ context.Context, args ...string) (string, string, int, error) {
			if len(args) == 1 && args[0] == "--version" {
				return "git version 2.46.0\n", "", 0, nil
			}
			if len(args) >= 3 && args[0] == "config" && args[1] == "--global" {
				if args[2] == "--get-all" && len(args) == 6 {
					v, ok := gitCfg[args[5]]
					if !ok {
						return "", "", 1, fakeGitExitErr{}
					}
					return v + "\x00", "", 0, nil
				}
				if args[2] == "--unset" && len(args) == 4 {
					delete(gitCfg, args[3])
					return "", "", 0, nil
				}
				if len(args) == 4 {
					gitCfg[args[2]] = args[3]
					return "", "", 0, nil
				}
			}
			return "", "", 0, nil
		},
	}

	mgr := &Manager{
		GitManager:    gitMgr,
		UserConfigDir: func() (string, error) { return cfgDir, nil },
		EnvStore:      envStore,
		GOOS:          "linux",
	}

	validPEM := []byte("-----BEGIN CERTIFICATE-----\nMOCKDEVBUNDLE\n-----END CERTIFICATE-----\n")
	fetchCalls := 0
	fetchOK := func(context.Context) ([]byte, error) {
		fetchCalls++
		return validPEM, nil
	}

	// Reject PEM containing private key material
	if _, err := mgr.Apply(context.Background(), []string{"node"}, func(context.Context) ([]byte, error) {
		return []byte("-----BEGIN CERTIFICATE-----\nA\n-----END CERTIFICATE-----\n-----BEGIN PRIVATE KEY-----\nB\n-----END PRIVATE KEY-----\n"), nil
	}, ApplyOptions{}); err == nil {
		t.Fatalf("expected private key PEM to be rejected")
	}

	// Apply node + cargo + git -> bundle fetched once, written cleanly
	applyRep, err := mgr.Apply(context.Background(), []string{"node", "cargo", "git"}, fetchOK, ApplyOptions{})
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if !applyRep.Applied || fetchCalls != 1 || !bundleExistsRegular(applyRep.BundlePath) {
		t.Fatalf("unexpected apply report: rep=%+v fetchCalls=%d", applyRep, fetchCalls)
	}

	// Status reports node/cargo/git managed, python custom (because SSL_CERT_FILE points to /custom/corp/ca.pem)
	st, err := mgr.Status(context.Background(), nil)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	byTool := map[string]ToolStatus{}
	for _, ts := range st.Tools {
		byTool[ts.Tool] = ts
	}
	if !byTool["node"].Managed || !byTool["cargo"].Managed || !byTool["git"].Managed {
		t.Fatalf("expected node/cargo/git managed, got %+v", byTool)
	}
	if byTool["python"].Managed || byTool["python"].Detail != "custom" {
		t.Fatalf("expected python status custom (not managed), got %+v", byTool["python"])
	}

	// Removing python MUST preserve unrelated custom SSL_CERT_FILE!
	remPy, err := mgr.Remove(context.Background(), []string{"python"})
	if err != nil {
		t.Fatalf("Remove python: %v", err)
	}
	if envStore.vals["SSL_CERT_FILE"] != "/custom/corp/ca.pem" || !remPy.Tools[0].PreservedCustom {
		t.Fatalf("expected custom SSL_CERT_FILE preserved, got vals=%+v rep=%+v", envStore.vals, remPy)
	}
	if !bundleExistsRegular(applyRep.BundlePath) {
		t.Fatalf("bundle must stay on disk while node/cargo/git still use it")
	}

	// Removing node, cargo, git cleans everything AND deletes ca-bundle.pem
	remAll, err := mgr.Remove(context.Background(), []string{"node", "cargo", "git"})
	if err != nil || !remAll.Removed {
		t.Fatalf("Remove all: rep=%+v err=%v", remAll, err)
	}
	if _, exists := envStore.vals["NODE_EXTRA_CA_CERTS"]; exists {
		t.Fatalf("expected NODE_EXTRA_CA_CERTS deleted")
	}
	if _, exists := envStore.vals["CARGO_HTTP_CAINFO"]; exists {
		t.Fatalf("expected CARGO_HTTP_CAINFO deleted")
	}
	if bundleExistsRegular(applyRep.BundlePath) {
		t.Fatalf("expected ca-bundle.pem removed once no managed dev tool remains")
	}
}
