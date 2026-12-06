//go:build windows

package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	// SECURITY_SQOS_PRESENT | SECURITY_ANONYMOUS prevents a rogue pipe server from impersonating the caller.
	pipeClientSecurityFlags = windows.SECURITY_SQOS_PRESENT | windows.SECURITY_ANONYMOUS

	// Cap single Win32 ReadFile/WriteFile call length cleanly within uint32.
	maxWinPipeIOChunk = 1 << 30
)

var (
	modKernel32   = windows.NewLazySystemDLL("kernel32.dll")
	procReadFile  = modKernel32.NewProc("ReadFile")
	procWriteFile = modKernel32.NewProc("WriteFile")
)

func validatePipePath(pipePath string) (string, error) {
	pipePath = strings.TrimSpace(pipePath)
	if !strings.HasPrefix(strings.ToLower(pipePath), `\\.\pipe\`) {
		return "", fmt.Errorf("invalid Windows named pipe path %q (must start with \\\\.\\pipe\\)", pipePath)
	}
	name := pipePath[len(`\\.\pipe\`):]
	if name == "" || strings.Contains(name, "..") || strings.ContainsAny(name, `/\`+"\r\n\x00") {
		return "", fmt.Errorf("unsafe Windows named pipe path %q", pipePath)
	}
	return pipePath, nil
}

func currentProcessUserSID() (*windows.SID, error) {
	tok := windows.GetCurrentProcessToken()
	tu, err := tok.GetTokenUser()
	if err != nil {
		return nil, err
	}
	return tu.User.Sid, nil
}

func isAllowedPipeOwnerSID(owner *windows.SID, currentUser *windows.SID) bool {
	if owner == nil || !owner.IsValid() {
		return false
	}
	switch owner.String() {
	case "S-1-5-18", "S-1-5-32-544": // NT AUTHORITY\SYSTEM, BUILTIN\Administrators
		return true
	}
	if currentUser != nil && currentUser.IsValid() && owner.Equals(currentUser) {
		return true
	}
	return false
}

// verifyPipeServerOwner checks the kernel object owner of an opened named pipe handle to defeat
// multi-user Windows pipe-squatting attacks before any Bearer secret is transmitted.
func verifyPipeServerOwner(h windows.Handle, pipePath string) error {
	sd, err := windows.GetSecurityInfo(h, windows.SE_KERNEL_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return fmt.Errorf("query named pipe owner for %s: %w", pipePath, err)
	}
	owner, _, err := sd.Owner()
	if err != nil || owner == nil || !owner.IsValid() {
		return fmt.Errorf("unable to determine named pipe owner for %s", pipePath)
	}
	curUser, err := currentProcessUserSID()
	if err != nil {
		return fmt.Errorf("query current process user SID: %w", err)
	}
	if !isAllowedPipeOwnerSID(owner, curUser) {
		return fmt.Errorf("refusing named pipe %s owned by untrusted principal %s (expected SYSTEM, Administrators, or current user)", pipePath, owner.String())
	}
	return nil
}

func dialIPC(ctx context.Context, pipePath string) (net.Conn, error) {
	cleanPath, err := validatePipePath(pipePath)
	if err != nil {
		return nil, err
	}
	namePtr, err := windows.UTF16PtrFromString(cleanPath)
	if err != nil {
		return nil, err
	}
	timer := time.NewTimer(25 * time.Millisecond)
	defer timer.Stop()
	if !timer.Stop() {
		select {
		case <-timer.C:
		default:
		}
	}

	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		h, err := windows.CreateFile(
			namePtr,
			windows.GENERIC_READ|windows.GENERIC_WRITE|windows.READ_CONTROL,
			0,
			nil,
			windows.OPEN_EXISTING,
			windows.FILE_FLAG_OVERLAPPED|pipeClientSecurityFlags,
			0,
		)
		if err == nil {
			if verr := verifyPipeServerOwner(h, cleanPath); verr != nil {
				_ = windows.CloseHandle(h)
				return nil, verr
			}
			return newWinPipeClientConn(h, cleanPath)
		}
		if !errors.Is(err, windows.ERROR_PIPE_BUSY) {
			return nil, fmt.Errorf("open named pipe %s: %w", cleanPath, err)
		}
		timer.Reset(25 * time.Millisecond)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}

// overlappedReadFile invokes kernel32!ReadFile directly with lpNumberOfBytesRead = NULL
// as required by the Win32 overlapped I/O contract.
func overlappedReadFile(h windows.Handle, b []byte, ov *windows.Overlapped) error {
	n := len(b)
	if n > maxWinPipeIOChunk {
		n = maxWinPipeIOChunk
	}
	r1, _, e1 := syscall.SyscallN(
		procReadFile.Addr(),
		uintptr(h),
		uintptr(unsafe.Pointer(&b[0])),
		uintptr(n),
		0, // lpNumberOfBytesRead = NULL for overlapped I/O
		uintptr(unsafe.Pointer(ov)),
	)
	if r1 == 0 {
		if e1 != 0 {
			return e1
		}
		return syscall.EINVAL
	}
	return nil
}

// overlappedWriteFile invokes kernel32!WriteFile directly with lpNumberOfBytesWritten = NULL
// as required by the Win32 overlapped I/O contract.
func overlappedWriteFile(h windows.Handle, b []byte, ov *windows.Overlapped) error {
	n := len(b)
	if n > maxWinPipeIOChunk {
		n = maxWinPipeIOChunk
	}
	r1, _, e1 := syscall.SyscallN(
		procWriteFile.Addr(),
		uintptr(h),
		uintptr(unsafe.Pointer(&b[0])),
		uintptr(n),
		0, // lpNumberOfBytesWritten = NULL for overlapped I/O
		uintptr(unsafe.Pointer(ov)),
	)
	if r1 == 0 {
		if e1 != 0 {
			return e1
		}
		return syscall.EINVAL
	}
	return nil
}

func mapPipeReadErr(err error) error {
	if errors.Is(err, windows.ERROR_BROKEN_PIPE) ||
		errors.Is(err, windows.ERROR_HANDLE_EOF) ||
		errors.Is(err, windows.ERROR_PIPE_NOT_CONNECTED) {
		return io.EOF
	}
	return err
}

func mapPipeWriteErr(err error) error {
	if errors.Is(err, windows.ERROR_BROKEN_PIPE) ||
		errors.Is(err, windows.ERROR_NO_DATA) ||
		errors.Is(err, windows.ERROR_PIPE_NOT_CONNECTED) {
		return io.ErrClosedPipe
	}
	return err
}

type winPipeAddr string

func (a winPipeAddr) Network() string { return "pipe" }
func (a winPipeAddr) String() string  { return string(a) }

type winPipeClientConn struct {
	handle          windows.Handle
	name            string
	closeEvent      windows.Handle
	readDeadlineEv  windows.Handle
	writeDeadlineEv windows.Handle
	readDeadline    atomic.Int64
	writeDeadline   atomic.Int64
	closedFlag      atomic.Bool

	mu       sync.Mutex
	closed   bool
	activeIO sync.WaitGroup
}

func newWinPipeClientConn(h windows.Handle, name string) (*winPipeClientConn, error) {
	closeEv, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		_ = windows.CloseHandle(h)
		return nil, err
	}
	rEv, err := windows.CreateEvent(nil, 0, 0, nil)
	if err != nil {
		_ = windows.CloseHandle(closeEv)
		_ = windows.CloseHandle(h)
		return nil, err
	}
	wEv, err := windows.CreateEvent(nil, 0, 0, nil)
	if err != nil {
		_ = windows.CloseHandle(rEv)
		_ = windows.CloseHandle(closeEv)
		_ = windows.CloseHandle(h)
		return nil, err
	}
	return &winPipeClientConn{
		handle:          h,
		name:            name,
		closeEvent:      closeEv,
		readDeadlineEv:  rEv,
		writeDeadlineEv: wEv,
	}, nil
}

// cancelAndWaitOverlappedClient cancels a pending overlapped operation and blocks until the
// kernel completes it, returning any bytes transferred concurrently with cancellation.
func cancelAndWaitOverlappedClient(h windows.Handle, ov *windows.Overlapped) (int, error) {
	_ = windows.CancelIoEx(h, ov)
	var transferred uint32
	err := windows.GetOverlappedResult(h, ov, &transferred, true)
	return int(transferred), err
}

func clampTimeoutMs(d time.Duration) uint32 {
	ms := d.Milliseconds()
	if ms <= 0 {
		return 1
	}
	if ms >= math.MaxUint32 {
		return math.MaxUint32 - 1
	}
	return uint32(ms)
}

func encodeDeadlineNano(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	ns := t.UnixNano()
	if ns <= 0 {
		// Pre-epoch or epoch-zero non-zero deadline: store sentinel 1 so it expires immediately rather than becoming infinite.
		return 1
	}
	return ns
}

func (c *winPipeClientConn) beginIO(isWrite bool) (windows.Handle, windows.Handle, windows.Handle, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return windows.InvalidHandle, windows.InvalidHandle, windows.InvalidHandle, false
	}
	c.activeIO.Add(1)
	dlEv := c.readDeadlineEv
	if isWrite {
		dlEv = c.writeDeadlineEv
	}
	return c.handle, c.closeEvent, dlEv, true
}

func (c *winPipeClientConn) waitIO(h, closeEv, dlEv windows.Handle, ov *windows.Overlapped, ioEvent windows.Handle, deadline *atomic.Int64, isWrite bool) (int, error) {
	mapErr := mapPipeReadErr
	if isWrite {
		mapErr = mapPipeWriteErr
	}
	handles := []windows.Handle{ioEvent, closeEv, dlEv}
	for {
		timeoutMs := uint32(windows.INFINITE)
		if dl := deadline.Load(); dl > 0 {
			rem := time.Until(time.Unix(0, dl))
			if rem <= 0 {
				n, gerr := cancelAndWaitOverlappedClient(h, ov)
				if gerr == nil && n > 0 {
					return n, nil
				}
				if errors.Is(gerr, windows.ERROR_OPERATION_ABORTED) && c.closedFlag.Load() {
					return n, net.ErrClosed
				}
				if mapped := mapErr(gerr); mapped != gerr {
					return n, mapped
				}
				return n, pipeTimeoutErr{}
			}
			timeoutMs = clampTimeoutMs(rem)
		}
		res, err := windows.WaitForMultipleObjects(handles, false, timeoutMs)
		if err != nil {
			n, _ := cancelAndWaitOverlappedClient(h, ov)
			return n, err
		}
		switch res {
		case windows.WAIT_OBJECT_0:
			var n uint32
			if gerr := windows.GetOverlappedResult(h, ov, &n, true); gerr != nil {
				if errors.Is(gerr, windows.ERROR_OPERATION_ABORTED) && c.closedFlag.Load() {
					return int(n), net.ErrClosed
				}
				return int(n), mapErr(gerr)
			}
			return int(n), nil
		case windows.WAIT_OBJECT_0 + 1:
			n, gerr := cancelAndWaitOverlappedClient(h, ov)
			if gerr == nil && n > 0 {
				return n, nil
			}
			return n, net.ErrClosed
		case windows.WAIT_OBJECT_0 + 2:
			continue
		case uint32(windows.WAIT_TIMEOUT):
			// Re-check deadline.Load() before failing: deadline may have been cleared/extended concurrently
			// or a sub-millisecond clamp may have awakened slightly before the deadline instant.
			if dl := deadline.Load(); dl == 0 || time.Until(time.Unix(0, dl)) > 0 {
				continue
			}
			n, gerr := cancelAndWaitOverlappedClient(h, ov)
			if gerr == nil && n > 0 {
				return n, nil
			}
			if errors.Is(gerr, windows.ERROR_OPERATION_ABORTED) && c.closedFlag.Load() {
				return n, net.ErrClosed
			}
			if mapped := mapErr(gerr); mapped != gerr {
				return n, mapped
			}
			return n, pipeTimeoutErr{}
		default:
			n, _ := cancelAndWaitOverlappedClient(h, ov)
			return n, fmt.Errorf("unexpected pipe wait result: %d", res)
		}
	}
}

func (c *winPipeClientConn) Read(b []byte) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}
	h, closeEv, dlEv, ok := c.beginIO(false)
	if !ok {
		return 0, net.ErrClosed
	}
	defer c.activeIO.Done()

	if dl := c.readDeadline.Load(); dl > 0 && time.Until(time.Unix(0, dl)) <= 0 {
		return 0, pipeTimeoutErr{}
	}

	ev, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(ev)

	ov := new(windows.Overlapped)
	ov.HEvent = ev

	var pinner runtime.Pinner
	pinner.Pin(&b[0])
	pinner.Pin(ov)
	defer pinner.Unpin()
	defer runtime.KeepAlive(b)
	defer runtime.KeepAlive(ov)

	err = overlappedReadFile(h, b, ov)
	if err == nil {
		var done uint32
		if gerr := windows.GetOverlappedResult(h, ov, &done, true); gerr != nil {
			if errors.Is(gerr, windows.ERROR_OPERATION_ABORTED) && c.closedFlag.Load() {
				return int(done), net.ErrClosed
			}
			return int(done), mapPipeReadErr(gerr)
		}
		return int(done), nil
	}
	if !errors.Is(err, windows.ERROR_IO_PENDING) {
		if errors.Is(err, windows.ERROR_OPERATION_ABORTED) && c.closedFlag.Load() {
			return 0, net.ErrClosed
		}
		return 0, mapPipeReadErr(err)
	}
	return c.waitIO(h, closeEv, dlEv, ov, ev, &c.readDeadline, false)
}

func (c *winPipeClientConn) Write(b []byte) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}
	h, closeEv, dlEv, ok := c.beginIO(true)
	if !ok {
		return 0, net.ErrClosed
	}
	defer c.activeIO.Done()

	ev, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(ev)

	ov := new(windows.Overlapped)

	var pinner runtime.Pinner
	pinner.Pin(&b[0])
	pinner.Pin(ov)
	defer pinner.Unpin()
	defer runtime.KeepAlive(b)
	defer runtime.KeepAlive(ov)

	total := 0
	for total < len(b) {
		if c.closedFlag.Load() {
			return total, net.ErrClosed
		}
		if dl := c.writeDeadline.Load(); dl > 0 && time.Until(time.Unix(0, dl)) <= 0 {
			return total, pipeTimeoutErr{}
		}
		if rerr := windows.ResetEvent(ev); rerr != nil {
			return total, rerr
		}
		*ov = windows.Overlapped{HEvent: ev}

		chunk := b[total:]
		if len(chunk) > maxWinPipeIOChunk {
			chunk = chunk[:maxWinPipeIOChunk]
		}
		err = overlappedWriteFile(h, chunk, ov)
		if err == nil {
			var done uint32
			if gerr := windows.GetOverlappedResult(h, ov, &done, true); gerr != nil {
				total += int(done)
				if errors.Is(gerr, windows.ERROR_OPERATION_ABORTED) && c.closedFlag.Load() {
					return total, net.ErrClosed
				}
				return total, mapPipeWriteErr(gerr)
			}
			if done == 0 {
				return total, io.ErrShortWrite
			}
			total += int(done)
			continue
		}
		if !errors.Is(err, windows.ERROR_IO_PENDING) {
			if errors.Is(err, windows.ERROR_OPERATION_ABORTED) && c.closedFlag.Load() {
				return total, net.ErrClosed
			}
			return total, mapPipeWriteErr(err)
		}
		n, werr := c.waitIO(h, closeEv, dlEv, ov, ev, &c.writeDeadline, true)
		total += n
		if werr != nil {
			return total, werr
		}
		if n == 0 {
			return total, io.ErrShortWrite
		}
	}
	return total, nil
}

func (c *winPipeClientConn) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	c.closedFlag.Store(true)
	h := c.handle
	closeEv := c.closeEvent
	rEv := c.readDeadlineEv
	wEv := c.writeDeadlineEv
	_ = windows.SetEvent(closeEv)
	_ = windows.CancelIoEx(h, nil)
	c.mu.Unlock()

	c.activeIO.Wait()
	e1 := windows.CloseHandle(h)
	e2 := windows.CloseHandle(closeEv)
	_ = windows.CloseHandle(rEv)
	_ = windows.CloseHandle(wEv)
	if e1 != nil {
		return e1
	}
	return e2
}

func (c *winPipeClientConn) LocalAddr() net.Addr  { return winPipeAddr(c.name) }
func (c *winPipeClientConn) RemoteAddr() net.Addr { return winPipeAddr(c.name) }

func (c *winPipeClientConn) SetDeadline(t time.Time) error {
	_ = c.SetReadDeadline(t)
	return c.SetWriteDeadline(t)
}

func (c *winPipeClientConn) SetReadDeadline(t time.Time) error {
	c.readDeadline.Store(encodeDeadlineNano(t))
	c.mu.Lock()
	if !c.closed {
		_ = windows.SetEvent(c.readDeadlineEv)
	}
	c.mu.Unlock()
	return nil
}

func (c *winPipeClientConn) SetWriteDeadline(t time.Time) error {
	c.writeDeadline.Store(encodeDeadlineNano(t))
	c.mu.Lock()
	if !c.closed {
		_ = windows.SetEvent(c.writeDeadlineEv)
	}
	c.mu.Unlock()
	return nil
}

type pipeTimeoutErr struct{}

func (pipeTimeoutErr) Error() string        { return "i/o timeout" }
func (pipeTimeoutErr) Timeout() bool        { return true }
func (pipeTimeoutErr) Temporary() bool      { return true }
func (pipeTimeoutErr) Is(target error) bool { return target == os.ErrDeadlineExceeded }
