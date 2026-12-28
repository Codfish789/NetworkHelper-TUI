package devca

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Codfish789/NetworkHelper-TUI/internal/gitca"
)

func newCAFixture(t *testing.T) (*Manager, *fakeEnvStore) {
	dir := t.TempDir()
	cfg := func() (string, error) { return dir, nil }
	gitCfg := map[string]string{}
	gm := &gitca.Manager{GOOS: "linux", UserConfigDir: cfg, RunGit: func(_ context.Context, args ...string) (string, string, int, error) {
		if len(args) == 1 && args[0] == "--version" {
			return "git version 2.46.0\n", "", 0, nil
		}
		if len(args) >= 4 && args[0] == "config" && args[1] == "--global" {
			switch args[2] {
			case "--get-all":
				v, ok := gitCfg[args[5]]
				if !ok {
					return "", "", 1, fakeGitExitErr{}
				}
				return v + "\x00", "", 0, nil
			case "--unset":
				delete(gitCfg, args[3])
			default:
				gitCfg[args[2]] = args[3]
			}
		}
		return "", "", 0, nil
	}}
	env := &fakeEnvStore{vals: map[string]string{}}
	return &Manager{GOOS: "linux", GitManager: gm, UserConfigDir: cfg, EnvStore: env}, env
}
func fixtureBundle(context.Context) ([]byte, error) {
	return []byte("-----BEGIN CERTIFICATE-----\nMOCKDEVBUNDLE\n-----END CERTIFICATE-----\n"), nil
}
func TestGitRemoveSharedBundle(t *testing.T) {
	for _, direct := range []bool{false, true} {
		m, env := newCAFixture(t)
		ctx := context.Background()
		a, e := m.Apply(ctx, []string{"git", "node", "cargo"}, fixtureBundle, ApplyOptions{})
		if e != nil || !bundleExistsRegular(a.BundlePath) {
			t.Fatal(e)
		}
		if direct {
			_, e = m.GitManager.Remove(ctx)
		} else {
			_, e = m.Remove(ctx, []string{"git"})
		}
		if e != nil {
			t.Fatal(e)
		}
		if !bundleExistsRegular(env.vals["NODE_EXTRA_CA_CERTS"]) || !bundleExistsRegular(env.vals["CARGO_HTTP_CAINFO"]) {
			t.Errorf("directGitRemove=%t: node and cargo still reference bundle, but bundle missing", direct)
		}
		if _, err := m.Remove(ctx, []string{"git"}); err != nil || !bundleExistsRegular(a.BundlePath) {
			t.Fatal("repeat Git removal must preserve shared bundle", err)
		}
		if _, err := m.Remove(ctx, []string{"node", "cargo"}); err != nil || bundleExistsRegular(a.BundlePath) {
			t.Fatal("last consumer removal must release bundle", err)
		}
	}
}
func TestApplyAndRemoveCustomUserCA(t *testing.T) {
	m, env := newCAFixture(t)
	ctx := context.Background()
	old := "existing-user-bundle.pem"
	env.vals["SSL_CERT_FILE"] = old
	if _, e := m.Apply(ctx, []string{"python"}, fixtureBundle, ApplyOptions{}); e == nil || len(env.vals) != 1 {
		t.Fatal("must reject replacing user CA settings before writing any variables")
	}
	if _, e := m.Remove(ctx, []string{"python"}); e != nil {
		t.Fatal(e)
	}
	if got := env.vals["SSL_CERT_FILE"]; got != old {
		t.Errorf("custom user value before=%q after=%q", old, got)
	}
}
func TestLegacyDesktopShellPath(t *testing.T) {
	// Desktop format_unix_export_line uses double quotes and escapes the dollar in the folder name.
	current := "# BEGIN networkhelper-ca\nexport NODE_EXTRA_CA_CERTS=\"/home/test\\$work/ca.pem\"\n# END networkhelper-ca\n"
	next, err := MergeManagedShellBlock(current, map[string]string{"CARGO_HTTP_CAINFO": "other.pem"})
	if err != nil {
		t.Fatal(err)
	}
	if now := ParseManagedShellBlock(next)["NODE_EXTRA_CA_CERTS"]; now != "/home/test$work/ca.pem" {
		t.Errorf("a Desktop-written path changed after TUI update, now=%q", now)
	}
}

type unreadableEnvironment struct{ *fakeEnvStore }

func (u unreadableEnvironment) Read([]string) (map[string]string, error) {
	return nil, errors.New("unreadable profile")
}

func TestBundleSurvivesReferenceReadError(t *testing.T) {
	m, env := newCAFixture(t)
	ctx := context.Background()
	a, err := m.Apply(ctx, []string{"git", "node"}, fixtureBundle, ApplyOptions{})
	if err != nil {
		t.Fatal(err)
	}
	m.EnvStore = unreadableEnvironment{env}
	if _, err := m.Remove(ctx, []string{"git"}); err == nil || !bundleExistsRegular(a.BundlePath) {
		t.Fatalf("need explicit error and intact bundle, err=%v", err)
	}
}

func TestMalformedProfilesRejectAllWrites(t *testing.T) {
	for _, bad := range []string{BlockBegin + "\nalias keep=keep\n", BlockEnd, BlockBegin + "\n" + BlockBegin + "\n" + BlockEnd, BlockBegin + "\n" + BlockEnd + "\n" + BlockBegin + "\n" + BlockEnd, BlockBegin + "\nalias keep='echo keep'\n" + BlockEnd} {
		home := t.TempDir()
		orig := BlockBegin + "\nexport NODE_EXTRA_CA_CERTS='managed.pem'\n" + BlockEnd + "\n"
		goodPath, badPath := filepath.Join(home, ".profile"), filepath.Join(home, ".bashrc")
		for file, data := range map[string]string{goodPath: orig, badPath: bad} {
			if err := os.WriteFile(file, []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
		}
		vars := map[string]string{"CARGO_HTTP_CAINFO": "other.pem"}
		if next, err := MergeManagedShellBlock(bad, vars); err == nil || next != bad {
			t.Fatalf("corrupt block accepted: %q", bad)
		}
		if _, err := ApplyShellProfileFiles(home, vars); err == nil {
			t.Fatalf("applied with corrupt block: %q", bad)
		}
		keys := []string{"NODE_EXTRA_CA_CERTS"}
		if _, _, _, err := RemoveShellProfileFiles(home, keys, "managed.pem", nil); err == nil {
			t.Fatal("removed with corrupt block")
		}
		if _, err := ReadShellProfileFiles(home, keys); err == nil {
			t.Fatal("incomplete read accepted")
		}
		for file, data := range map[string]string{goodPath: orig, badPath: bad} {
			if got, err := os.ReadFile(file); err != nil || string(got) != data {
				t.Fatalf("profile %s changed: %s, %v", file, got, err)
			}
		}
	}
}

func TestShellPathRoundTripAndOwnership(t *testing.T) {
	path := "/home/a'b/$work\\a`x`/bundle.pem"
	key := "NODE_EXTRA_CA_CERTS"
	s, err := MergeManagedShellBlock("", map[string]string{key: path})
	if err != nil {
		t.Fatal(err)
	}
	if got := ParseManagedShellBlock(s)[key]; got != path {
		t.Fatalf("round trip %q != %q", got, path)
	}
	if next, err := MergeManagedShellBlock(s, map[string]string{key: "unrelated.pem"}); err == nil || next != s {
		t.Fatal("overwrote existing user value")
	}
}

func TestProfileUnmanagedVariablesAreNeverShadowedOrRemoved(t *testing.T) {
	home := t.TempDir()
	key := "SSL_CERT_FILE"
	for _, line := range []string{"export SSL_CERT_FILE='/corp.pem'", "SSL_CERT_FILE=/corp.pem"} {
		path := filepath.Join(home, ".profile")
		orig := line + "\n"
		if err := os.WriteFile(path, []byte(orig), 0600); err != nil {
			t.Fatal(err)
		}
		values, err := ReadShellProfileFiles(home, []string{key})
		if err != nil || values[key] != "/corp.pem" {
			t.Fatalf("read external references: %v %v", values, err)
		}
		if _, err := ApplyShellProfileFiles(home, map[string]string{key: "/managed.pem"}); err == nil {
			t.Fatal("shadowed external declaration")
		}
		if _, _, _, err := RemoveShellProfileFiles(home, []string{key}, "/corp.pem", nil); err != nil {
			t.Fatal(err)
		}
		if after, err := os.ReadFile(path); err != nil || string(after) != orig {
			t.Fatal("external declaration changed")
		}
	}
	for _, line := range []string{`export CUSTOM="/a/b"`, `export SSL_CERT_FILE="$HOME/ca.pem"`} {
		orig := BlockBegin + "\n" + line + "\n" + BlockEnd + "\n"
		if next, err := MergeManagedShellBlock(orig, map[string]string{"CARGO_HTTP_CAINFO": "/ca.pem"}); err == nil || next != orig {
			t.Fatal("requoted unknown assignment", line)
		}
	}
}
