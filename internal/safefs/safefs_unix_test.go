//go:build !windows

package safefs

import (
	"os"
	"path/filepath"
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
