//go:build !windows

package safefs

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestUnixOpenNonblockRejectsFIFOWithoutHangingAndClearsNonblockOnRegularFile(t *testing.T) {
	dir := t.TempDir()
	fifoPath := filepath.Join(dir, "trap.fifo")
	if err := syscall.Mkfifo(fifoPath, 0o600); err != nil {
		t.Fatalf("Mkfifo: %v", err)
	}

	done := make(chan error, 1)
	go func() {
		if f, err := OpenRegularFileNoFollow(fifoPath); err == nil {
			_ = f.Close()
			done <- nil
			return
		}
		if f, err := OpenAppendRegularNoFollow(fifoPath, 0o600); err == nil {
			_ = f.Close()
			done <- nil
			return
		}
		done <- os.ErrInvalid
	}()

	select {
	case err := <-done:
		if err == nil {
			t.Fatalf("expected FIFO %s to be rejected by OpenRegularFileNoFollow and OpenAppendRegularNoFollow", fifoPath)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("opening FIFO hung; expected O_NONBLOCK to fail fast")
	}

	regPath := filepath.Join(dir, "regular.txt")
	if err := os.WriteFile(regPath, []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := OpenRegularFileNoFollow(regPath)
	if err != nil {
		t.Fatalf("OpenRegularFileNoFollow regular file failed: %v", err)
	}
	defer f.Close()

	flags, err := unix.FcntlInt(f.Fd(), unix.F_GETFL, 0)
	if err != nil {
		t.Fatalf("FcntlInt F_GETFL failed: %v", err)
	}
	if flags&unix.O_NONBLOCK != 0 {
		t.Fatalf("expected O_NONBLOCK to be cleared after regular-file verification, flags=0x%x", flags)
	}
}

func TestUnixCheckAndReadPrivateFile(t *testing.T) {
	dir := t.TempDir()
	privPath := filepath.Join(dir, "secret.txt")
	if err := os.WriteFile(privPath, []byte("top-secret-value-123456"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := CheckPrivateFile(privPath); err != nil {
		t.Fatalf("expected 0600 file to pass CheckPrivateFile, got %v", err)
	}
	got, err := ReadBoundedPrivateFile(privPath, 1024)
	if err != nil || string(got) != "top-secret-value-123456" {
		t.Fatalf("ReadBoundedPrivateFile(0600) = (%q, %v)", string(got), err)
	}

	// Group/world readable or writable permissions MUST fail closed.
	for _, badMode := range []os.FileMode{0o640, 0o644, 0o604, 0o660, 0o666, 0o601} {
		if err := os.Chmod(privPath, badMode); err != nil {
			t.Fatal(err)
		}
		if err := CheckPrivateFile(privPath); err == nil {
			t.Errorf("expected mode %04o to be rejected by CheckPrivateFile", badMode)
		}
		if _, err := ReadBoundedPrivateFile(privPath, 1024); err == nil {
			t.Errorf("expected mode %04o to be rejected by ReadBoundedPrivateFile", badMode)
		}
	}

	// Symlink to a 0600 file MUST fail closed.
	if err := os.Chmod(privPath, 0o600); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(dir, "secret.link")
	if err := os.Symlink(privPath, linkPath); err != nil {
		t.Fatal(err)
	}
	if err := CheckPrivateFile(linkPath); err == nil {
		t.Fatalf("expected symlink to be rejected by CheckPrivateFile")
	}

	// OpenAppendRegularNoFollow rejects hardlinks (Nlink > 1).
	logOrig := filepath.Join(dir, "daemon.log")
	if err := os.WriteFile(logOrig, []byte("ok\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	logLink := filepath.Join(dir, "daemon-hardlink.log")
	if err := os.Link(logOrig, logLink); err != nil {
		t.Fatalf("os.Link: %v", err)
	}
	if f, err := OpenAppendRegularNoFollow(logLink, 0o600); err == nil {
		_ = f.Close()
		t.Fatalf("expected OpenAppendRegularNoFollow to reject hardlinked file")
	} else if !strings.Contains(strings.ToLower(err.Error()), "hardlink") {
		t.Fatalf("expected hardlink error, got: %v", err)
	}
	_ = os.Remove(logLink)

	// OpenAppendElevatedRegularNoFollow rejects non-root owner or group/other-readable mode.
	if os.Geteuid() != 0 {
		if f, err := OpenAppendElevatedRegularNoFollow(logOrig, 0o600); err == nil {
			_ = f.Close()
			t.Fatalf("expected OpenAppendElevatedRegularNoFollow to reject non-root file")
		}
	}
	if err := os.Chmod(logOrig, 0o644); err != nil {
		t.Fatal(err)
	}
	if f, err := OpenAppendElevatedRegularNoFollow(logOrig, 0o600); err == nil {
		_ = f.Close()
		t.Fatalf("expected OpenAppendElevatedRegularNoFollow to reject mode 0644 file")
	}
}
