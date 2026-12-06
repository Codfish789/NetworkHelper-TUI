package safefs

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func TestReadBoundedRegularFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "sample.txt")
	if err := os.WriteFile(p, []byte("hello world"), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := ReadBoundedRegularFile(p, 64)
	if err != nil {
		t.Fatalf("ReadBoundedRegularFile failed: %v", err)
	}
	if string(got) != "hello world" {
		t.Fatalf("unexpected content: %q", string(got))
	}

	if _, err := ReadBoundedRegularFile(p, 5); err == nil {
		t.Fatalf("expected oversized file to be rejected")
	}

	if _, err := ReadBoundedRegularFile(filepath.Join(dir, "missing.txt"), 64); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected os.ErrNotExist for missing file, got %v", err)
	}

	if _, err := ReadBoundedRegularFile(dir, 64); err == nil {
		t.Fatalf("expected directory to be rejected")
	}
}

func TestOpenAppendRegularNoFollow(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "daemon.log")

	f1, err := OpenAppendRegularNoFollow(logPath, 0o600)
	if err != nil {
		t.Fatalf("first OpenAppendRegularNoFollow failed: %v", err)
	}
	if _, err := f1.WriteString("line1\n"); err != nil {
		_ = f1.Close()
		t.Fatal(err)
	}
	_ = f1.Close()

	f2, err := OpenAppendRegularNoFollow(logPath, 0o600)
	if err != nil {
		t.Fatalf("second OpenAppendRegularNoFollow failed: %v", err)
	}
	if _, err := f2.WriteString("line2\n"); err != nil {
		_ = f2.Close()
		t.Fatal(err)
	}
	_ = f2.Close()

	got, err := ReadBoundedRegularFile(logPath, 1024)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "line1\nline2\n" {
		t.Fatalf("unexpected appended log content: %q", string(got))
	}

	if f, err := OpenAppendRegularNoFollow(dir, 0o600); err == nil {
		_ = f.Close()
		t.Fatalf("expected OpenAppendRegularNoFollow to reject directory")
	}
}

func TestRejectsSymlinkOrReparsePoint(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "real.txt")
	if err := os.WriteFile(target, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}

	link := filepath.Join(dir, "link.txt")
	if err := os.Symlink(target, link); err == nil {
		if _, rerr := ReadBoundedRegularFile(link, 1024); rerr == nil {
			t.Fatalf("expected ReadBoundedRegularFile to reject symlink %s", link)
		}
		if f, aerr := OpenAppendRegularNoFollow(link, 0o600); aerr == nil {
			_ = f.Close()
			t.Fatalf("expected OpenAppendRegularNoFollow to reject symlink %s", link)
		}
		return
	} else if runtime.GOOS != "windows" {
		t.Fatalf("os.Symlink failed on %s: %v", runtime.GOOS, err)
	}

	// On unprivileged Windows without Developer Mode, file symlinks may require SeCreateSymbolicLinkPrivilege,
	// whereas NTFS directory junctions always work unprivileged and exercise the same FILE_FLAG_OPEN_REPARSE_POINT guard.
	targetDir := filepath.Join(dir, "realdir")
	if err := os.Mkdir(targetDir, 0o700); err != nil {
		t.Fatal(err)
	}
	junc := filepath.Join(dir, "juncdir")
	cmd := exec.Command("cmd.exe", "/c", "mklink", "/J", junc, targetDir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("unable to create symlink or junction in this environment: %v (%s)", err, string(out))
	}
	if _, err := ReadBoundedRegularFile(junc, 1024); err == nil {
		t.Fatalf("expected ReadBoundedRegularFile to reject NTFS junction reparse point %s", junc)
	}
	if f, err := OpenAppendRegularNoFollow(junc, 0o600); err == nil {
		_ = f.Close()
		t.Fatalf("expected OpenAppendRegularNoFollow to reject NTFS junction reparse point %s", junc)
	}
}
