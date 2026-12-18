//go:build windows

package client

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func uniqueTestPipeName(t *testing.T) string {
	t.Helper()
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	return `\\.\pipe\nh-tui-test-` + hex.EncodeToString(b[:])
}

func createTestNamedPipeServer(t *testing.T, pipePath string, bufSize uint32) windows.Handle {
	t.Helper()
	namePtr, err := windows.UTF16PtrFromString(pipePath)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateNamedPipe(
		namePtr,
		windows.PIPE_ACCESS_DUPLEX|windows.FILE_FLAG_OVERLAPPED,
		windows.PIPE_TYPE_BYTE|windows.PIPE_READMODE_BYTE|windows.PIPE_WAIT,
		windows.PIPE_UNLIMITED_INSTANCES,
		bufSize,
		bufSize,
		0,
		nil,
	)
	if err != nil {
		t.Fatalf("CreateNamedPipe(%s): %v", pipePath, err)
	}
	return h
}

func acceptTestNamedPipe(h windows.Handle) error {
	ev, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(ev)

	ov := new(windows.Overlapped)
	ov.HEvent = ev
	var pinner runtime.Pinner
	pinner.Pin(ov)
	defer pinner.Unpin()

	err = windows.ConnectNamedPipe(h, ov)
	if err == nil || errors.Is(err, windows.ERROR_PIPE_CONNECTED) {
		return nil
	}
	if !errors.Is(err, windows.ERROR_IO_PENDING) {
		return err
	}
	res, werr := windows.WaitForSingleObject(ev, 5000)
	if werr != nil {
		_ = windows.CancelIoEx(h, ov)
		return werr
	}
	if res != windows.WAIT_OBJECT_0 {
		_ = windows.CancelIoEx(h, ov)
		return errors.New("ConnectNamedPipe timed out")
	}
	var dummy uint32
	return windows.GetOverlappedResult(h, ov, &dummy, true)
}

func TestIsAllowedPipeOwnerSID(t *testing.T) {
	curUser, err := currentProcessUserSID()
	if err != nil {
		t.Fatalf("currentProcessUserSID: %v", err)
	}
	sysSID, _ := windows.StringToSid("S-1-5-18")
	adminSID, _ := windows.StringToSid("S-1-5-32-544")
	usersSID, _ := windows.StringToSid("S-1-5-32-545")
	everyoneSID, _ := windows.StringToSid("S-1-1-0")

	if !isAllowedPipeOwnerSID(sysSID, curUser, false) {
		t.Fatalf("expected SYSTEM SID to be allowed")
	}
	if !isAllowedPipeOwnerSID(adminSID, curUser, false) {
		t.Fatalf("expected Administrators SID to be allowed")
	}
	if !isAllowedPipeOwnerSID(curUser, curUser, false) {
		t.Fatalf("expected current user SID to be allowed when requirePrivileged=false")
	}
	if isAllowedPipeOwnerSID(usersSID, curUser, false) {
		t.Fatalf("expected BUILTIN\\Users SID to be rejected")
	}
	if isAllowedPipeOwnerSID(everyoneSID, curUser, false) {
		t.Fatalf("expected Everyone SID to be rejected")
	}
	if isAllowedPipeOwnerSID(nil, curUser, false) {
		t.Fatalf("expected nil SID to be rejected")
	}

	// Privileged / systemOnly mode: SYSTEM and Administrators ONLY; personal user SID MUST be rejected.
	if !isAllowedPipeOwnerSID(sysSID, curUser, true) {
		t.Fatalf("expected SYSTEM SID to be allowed when requirePrivileged=true")
	}
	if !isAllowedPipeOwnerSID(adminSID, curUser, true) {
		t.Fatalf("expected Administrators SID to be allowed when requirePrivileged=true")
	}
	if !isAdminOrSystemSID(curUser) && isAllowedPipeOwnerSID(curUser, curUser, true) {
		t.Fatalf("expected personal current user SID to be rejected when requirePrivileged=true")
	}
	if isAllowedPipeOwnerSID(usersSID, curUser, true) || isAllowedPipeOwnerSID(nil, curUser, true) {
		t.Fatalf("expected non-privileged/nil SID to be rejected when requirePrivileged=true")
	}

	// Privileged pipe policy across systemOnly and elevated modes.
	origElev := isElevatedWindowsFn
	defer func() { isElevatedWindowsFn = origElev }()

	isElevatedWindowsFn = func() bool { return false }
	if !shouldRequirePrivilegedPipe(`\\.\pipe\custom`, true) {
		t.Fatalf("expected systemOnly=true to require privileged pipe even when unelevated")
	}
	if shouldRequirePrivilegedPipe(`\\.\pipe\networkhelper-core`, false) {
		t.Fatalf("expected unelevated non-systemOnly pipe to allow current user")
	}

	isElevatedWindowsFn = func() bool { return true }
	if !shouldRequirePrivilegedPipe(`\\.\pipe\networkhelper-core`, false) {
		t.Fatalf("expected elevated system service pipe to require privileged owner")
	}
	if !shouldRequirePrivilegedPipe(`\\.\pipe\NETWORKHELPER-CORE`, false) {
		t.Fatalf("expected case-insensitive elevated system service pipe to require privileged owner")
	}
	if !shouldRequirePrivilegedPipe(`\\.\pipe\networkhelper-service`, false) {
		t.Fatalf("expected elevated networkhelper-service pipe to require privileged owner")
	}
	if shouldRequirePrivilegedPipe(`\\.\pipe\nh-tui-test-1234`, false) {
		t.Fatalf("expected non-system test pipe with systemOnly=false not to require privileged owner")
	}

	// Server process token identity checks (SYSTEM or elevated enabled Administrators only).
	if !isPrivilegedServerIdentity(sysSID, nil, false) {
		t.Fatalf("expected SYSTEM token user to be accepted")
	}
	if !isPrivilegedServerIdentity(curUser, []windows.SIDAndAttributes{{Sid: adminSID, Attributes: windows.SE_GROUP_ENABLED}}, true) {
		t.Fatalf("expected elevated Administrators member to be accepted")
	}
	if isPrivilegedServerIdentity(curUser, []windows.SIDAndAttributes{{Sid: adminSID, Attributes: windows.SE_GROUP_USE_FOR_DENY_ONLY}}, false) {
		t.Fatalf("expected unelevated UAC split-token user (deny-only BA) to be rejected")
	}
	if isPrivilegedServerIdentity(curUser, []windows.SIDAndAttributes{{Sid: adminSID, Attributes: windows.SE_GROUP_ENABLED}}, false) {
		t.Fatalf("expected non-elevated token to be rejected")
	}
	if isPrivilegedServerIdentity(curUser, []windows.SIDAndAttributes{{Sid: usersSID, Attributes: windows.SE_GROUP_ENABLED}}, true) {
		t.Fatalf("expected elevated token without enabled Administrators SID to be rejected")
	}

	// Elevated discovery ordering: ProgramData precedes %APPDATA% when elevated, and follows when unelevated.
	t.Setenv("NETWORKHELPER_DATA_DIR", "")
	wantSys := strings.ToLower(filepath.Join(windowsProgramDataDir(), "NetworkHelper", "core", "core-endpoint.json"))
	userCfg, uerr := os.UserConfigDir()
	if uerr == nil && strings.TrimSpace(userCfg) != "" {
		wantUser := strings.ToLower(filepath.Join(userCfg, "networkhelper-core", "core-endpoint.json"))
		idxOf := func(list []string, target string) int {
			for i, item := range list {
				if strings.EqualFold(item, target) {
					return i
				}
			}
			return -1
		}
		isElevatedWindowsFn = func() bool { return true }
		elevCands := discoveryCandidates("")
		sysIdx, userIdx := idxOf(elevCands, wantSys), idxOf(elevCands, wantUser)
		if sysIdx < 0 || userIdx < 0 || sysIdx >= userIdx {
			t.Fatalf("expected ProgramData (%d) before UserConfigDir (%d) when elevated; got %v", sysIdx, userIdx, elevCands)
		}

		isElevatedWindowsFn = func() bool { return false }
		stdCands := discoveryCandidates("")
		sysIdx, userIdx = idxOf(stdCands, wantSys), idxOf(stdCands, wantUser)
		if sysIdx < 0 || userIdx < 0 || userIdx >= sysIdx {
			t.Fatalf("expected UserConfigDir (%d) before ProgramData (%d) when unelevated; got %v", userIdx, sysIdx, stdCands)
		}
	}

	// Never auto-send an explicit secret to a non-system auto-discovered descriptor while elevated (HTTP or IPC).
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	isElevatedWindowsFn = func() bool { return true }
	nonSysHTTP := newWithDescriptorPolicy(
		Config{HTTPURL: srv.URL, Secret: "explicit-admin-secret-0123456789"},
		EndpointDescriptor{HTTPURL: srv.URL},
		true, false, true,
	)
	defer nonSysHTTP.Close()
	if nonSysHTTP.Err() == nil {
		t.Fatalf("expected elevated client with explicit secret + non-system discovered HTTP endpoint to fail closed")
	}
	if _, err := nonSysHTTP.Snapshot(context.Background()); err == nil || hits.Load() != 0 {
		t.Fatalf("expected zero HTTP requests and error for non-system discovered endpoint, err=%v hits=%d", err, hits.Load())
	}

	nonSysIPC := newWithDescriptorPolicy(
		Config{IPCPath: `\\.\pipe\attacker-pipe`, Secret: "explicit-admin-secret-0123456789"},
		EndpointDescriptor{IPCPath: `\\.\pipe\attacker-pipe`},
		true, false, true,
	)
	defer nonSysIPC.Close()
	if nonSysIPC.Err() == nil {
		t.Fatalf("expected elevated client with explicit secret + non-system discovered IPC endpoint to fail closed")
	}

	sysIPC := newWithDescriptorPolicy(
		Config{IPCPath: `\\.\pipe\networkhelper-core`, Secret: "explicit-admin-secret-0123456789"},
		EndpointDescriptor{IPCPath: `\\.\pipe\networkhelper-core`},
		true, true, true,
	)
	defer sysIPC.Close()
	if sysIPC.Err() != nil || !sysIPC.systemOnly {
		t.Fatalf("expected elevated client with explicit secret + systemOnly discovered IPC endpoint to be allowed, err=%v systemOnly=%v", sysIPC.Err(), sysIPC.systemOnly)
	}
}

func TestWinPipeRealLargeWriteAndEOF(t *testing.T) {
	pipePath := uniqueTestPipeName(t)
	// Deliberately small 4 KiB buffer to force overlapped pending & multi-chunk Write/Read loops.
	srvHandle := createTestNamedPipeServer(t, pipePath, 4096)

	payload := bytes.Repeat([]byte("NetworkHelper-Pipe-Payload-0123456789ABCDEF!"), 4000) // ~176 KiB
	srvErrCh := make(chan error, 1)

	go func() {
		if err := acceptTestNamedPipe(srvHandle); err != nil {
			_ = windows.CloseHandle(srvHandle)
			srvErrCh <- err
			return
		}
		srvConn, err := newWinPipeClientConn(srvHandle, pipePath)
		if err != nil {
			srvErrCh <- err
			return
		}
		defer srvConn.Close()

		got := make([]byte, len(payload))
		if _, err := io.ReadFull(srvConn, got); err != nil {
			srvErrCh <- err
			return
		}
		if !bytes.Equal(got, payload) {
			srvErrCh <- errors.New("server payload mismatch")
			return
		}
		if _, err := srvConn.Write([]byte("ACK-OK")); err != nil {
			srvErrCh <- err
			return
		}
		// Close cleanly so client observes io.EOF (not (0, nil)).
		srvErrCh <- srvConn.Close()
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := dialIPC(ctx, pipePath, false)
	if err != nil {
		t.Fatalf("dialIPC(%s): %v", pipePath, err)
	}
	defer conn.Close()

	// Trigger concurrent GC during overlapped I/O to exercise runtime.Pinner safety.
	stopGC := make(chan struct{})
	var gcWG sync.WaitGroup
	gcWG.Add(1)
	go func() {
		defer gcWG.Done()
		for {
			select {
			case <-stopGC:
				return
			default:
				runtime.GC()
				time.Sleep(2 * time.Millisecond)
			}
		}
	}()

	n, err := conn.Write(payload)
	if err != nil || n != len(payload) {
		close(stopGC)
		gcWG.Wait()
		t.Fatalf("Write returned (%d, %v), want (%d, nil)", n, err, len(payload))
	}

	reply, err := io.ReadAll(conn)
	close(stopGC)
	gcWG.Wait()
	if err != nil {
		t.Fatalf("ReadAll failed (expected clean EOF): %v", err)
	}
	if string(reply) != "ACK-OK" {
		t.Fatalf("unexpected reply %q", string(reply))
	}
	if serr := <-srvErrCh; serr != nil {
		t.Fatalf("server side error: %v", serr)
	}
}

func TestWinPipeRealDeadlineAndConcurrentCloseRace(t *testing.T) {
	pipePath := uniqueTestPipeName(t)
	srvHandle := createTestNamedPipeServer(t, pipePath, 4096)

	srvDone := make(chan struct{})
	go func() {
		defer close(srvDone)
		if err := acceptTestNamedPipe(srvHandle); err != nil {
			_ = windows.CloseHandle(srvHandle)
			return
		}
		srvConn, err := newWinPipeClientConn(srvHandle, pipePath)
		if err != nil {
			return
		}
		defer srvConn.Close()
		// Hold server open briefly, then send a byte after client extends deadline, then wait until closed.
		time.Sleep(120 * time.Millisecond)
		_, _ = srvConn.Write([]byte("X"))
		buf := make([]byte, 16)
		_, _ = srvConn.Read(buf)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := dialIPC(ctx, pipePath, false)
	if err != nil {
		t.Fatalf("dialIPC: %v", err)
	}

	// 1. Short read deadline that expires MUST return a net.Error with Timeout() == true
	//    AND satisfy errors.Is(err, os.ErrDeadlineExceeded).
	if err := conn.SetReadDeadline(time.Now().Add(20 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	var b [1]byte
	_, err = conn.Read(b[:])
	var ne net.Error
	if !errors.As(err, &ne) || !ne.Timeout() {
		t.Fatalf("expected timeout error on expired read deadline, got %v", err)
	}
	if !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("expected errors.Is(err, os.ErrDeadlineExceeded) == true, got %v", err)
	}

	// 2. Extend/clear deadline concurrently before timeout: Read must NOT fail spuriously and must receive 'X'.
	_ = conn.SetReadDeadline(time.Now().Add(40 * time.Millisecond))
	go func() {
		time.Sleep(10 * time.Millisecond)
		_ = conn.SetReadDeadline(time.Time{}) // clear deadline -> infinite
	}()
	n, err := conn.Read(b[:])
	if err != nil || n != 1 || b[0] != 'X' {
		t.Fatalf("expected ('X', nil) after clearing deadline, got (%q, %v)", string(b[:n]), err)
	}

	// 3. Concurrent Read + SetReadDeadline + Close under -race.
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		var buf [64]byte
		_, _ = conn.Read(buf[:])
	}()
	go func() {
		defer wg.Done()
		time.Sleep(15 * time.Millisecond)
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		_ = conn.Close()
	}()
	wg.Wait()
	<-srvDone
}

type testPipeListener struct {
	pipePath string
	closed   chan struct{}
	once     sync.Once
}

func (l *testPipeListener) Accept() (net.Conn, error) {
	select {
	case <-l.closed:
		return nil, net.ErrClosed
	default:
	}
	namePtr, err := windows.UTF16PtrFromString(l.pipePath)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateNamedPipe(
		namePtr,
		windows.PIPE_ACCESS_DUPLEX|windows.FILE_FLAG_OVERLAPPED,
		windows.PIPE_TYPE_BYTE|windows.PIPE_READMODE_BYTE|windows.PIPE_WAIT,
		windows.PIPE_UNLIMITED_INSTANCES,
		65536,
		65536,
		0,
		nil,
	)
	if err != nil {
		return nil, err
	}
	ev, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		_ = windows.CloseHandle(h)
		return nil, err
	}
	defer windows.CloseHandle(ev)

	ov := new(windows.Overlapped)
	ov.HEvent = ev
	var pinner runtime.Pinner
	pinner.Pin(ov)
	defer pinner.Unpin()

	err = windows.ConnectNamedPipe(h, ov)
	if err != nil && !errors.Is(err, windows.ERROR_PIPE_CONNECTED) {
		if !errors.Is(err, windows.ERROR_IO_PENDING) {
			_ = windows.CloseHandle(h)
			return nil, err
		}
		doneCh := make(chan error, 1)
		go func() {
			for {
				res, werr := windows.WaitForSingleObject(ev, 50)
				if werr != nil {
					doneCh <- werr
					return
				}
				if res == windows.WAIT_OBJECT_0 {
					var dummy uint32
					doneCh <- windows.GetOverlappedResult(h, ov, &dummy, true)
					return
				}
				select {
				case <-l.closed:
					_ = windows.CancelIoEx(h, ov)
					var dummy uint32
					_ = windows.GetOverlappedResult(h, ov, &dummy, true)
					doneCh <- net.ErrClosed
					return
				default:
				}
			}
		}()
		if aerr := <-doneCh; aerr != nil {
			_ = windows.CloseHandle(h)
			return nil, aerr
		}
	}
	return newWinPipeClientConn(h, l.pipePath)
}

func (l *testPipeListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *testPipeListener) Addr() net.Addr { return winPipeAddr(l.pipePath) }

func TestWinPipeHTTPClientOverIPC(t *testing.T) {
	pipePath := uniqueTestPipeName(t)
	ln := &testPipeListener{pipePath: pipePath, closed: make(chan struct{})}
	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer pipe-secret-0123456789abcdef" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"info":{"version":"1.2.0","os":"windows","arch":"amd64","mode":"service"}}`)
		}),
	}
	go func() { _ = srv.Serve(ln) }()
	defer func() {
		_ = ln.Close()
		_ = srv.Close()
	}()

	// Wait briefly until first CreateNamedPipe is ready.
	cli := New(Config{IPCPath: pipePath, Secret: "pipe-secret-0123456789abcdef", Timeout: 5 * time.Second})
	defer cli.Close()

	var snap Snapshot
	var err error
	for i := 0; i < 20; i++ {
		snap, err = cli.Snapshot(context.Background())
		if err == nil {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("HTTP over real Windows named pipe failed: %v", err)
	}
	if snap.Info.Version != "1.2.0" || !cli.usingIPC {
		t.Fatalf("unexpected IPC snapshot: %+v usingIPC=%v", snap.Info, cli.usingIPC)
	}
}

func TestWinPipeCloseReturnsNetErrClosedAndWriteBrokenPipeReturnsErrClosedPipe(t *testing.T) {
	// 1. Error mapping unit checks.
	if !errors.Is(pipeTimeoutErr{}, os.ErrDeadlineExceeded) {
		t.Fatalf("expected pipeTimeoutErr to match os.ErrDeadlineExceeded")
	}
	for _, readCode := range []error{windows.ERROR_BROKEN_PIPE, windows.ERROR_HANDLE_EOF, windows.ERROR_PIPE_NOT_CONNECTED} {
		if got := mapPipeReadErr(readCode); !errors.Is(got, io.EOF) {
			t.Fatalf("mapPipeReadErr(%v) = %v, want io.EOF", readCode, got)
		}
	}
	for _, writeCode := range []error{windows.ERROR_BROKEN_PIPE, windows.ERROR_NO_DATA, windows.ERROR_PIPE_NOT_CONNECTED} {
		if got := mapPipeWriteErr(writeCode); !errors.Is(got, io.ErrClosedPipe) {
			t.Fatalf("mapPipeWriteErr(%v) = %v, want io.ErrClosedPipe", writeCode, got)
		}
	}

	// 2. Concurrent Close() while Read() is blocked in overlapped WaitForMultipleObjects MUST return net.ErrClosed
	//    (never raw ERROR_OPERATION_ABORTED). Run repeatedly to catch the CancelIoEx vs closeEv race.
	for iter := 0; iter < 15; iter++ {
		pipePath := uniqueTestPipeName(t)
		srvHandle := createTestNamedPipeServer(t, pipePath, 4096)
		srvAccepted := make(chan *winPipeClientConn, 1)
		go func() {
			if err := acceptTestNamedPipe(srvHandle); err != nil {
				_ = windows.CloseHandle(srvHandle)
				srvAccepted <- nil
				return
			}
			sc, err := newWinPipeClientConn(srvHandle, pipePath)
			if err != nil {
				srvAccepted <- nil
				return
			}
			srvAccepted <- sc
		}()

		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		conn, err := dialIPC(ctx, pipePath, false)
		cancel()
		if err != nil {
			t.Fatalf("iter %d dialIPC: %v", iter, err)
		}
		sc := <-srvAccepted
		if sc == nil {
			_ = conn.Close()
			t.Fatalf("iter %d server accept failed", iter)
		}

		readErrCh := make(chan error, 1)
		go func() {
			var buf [64]byte
			_, rerr := conn.Read(buf[:])
			readErrCh <- rerr
		}()
		time.Sleep(5 * time.Millisecond)
		_ = conn.Close()
		rerr := <-readErrCh
		_ = sc.Close()
		if !errors.Is(rerr, net.ErrClosed) {
			t.Fatalf("iter %d: blocked Read interrupted by Close() returned %v, want net.ErrClosed", iter, rerr)
		}
	}

	// 3. Writing after peer closes the named pipe MUST return io.ErrClosedPipe (not io.EOF).
	pipePath := uniqueTestPipeName(t)
	srvHandle := createTestNamedPipeServer(t, pipePath, 4096)
	srvClosed := make(chan struct{})
	go func() {
		defer close(srvClosed)
		if err := acceptTestNamedPipe(srvHandle); err != nil {
			_ = windows.CloseHandle(srvHandle)
			return
		}
		_ = windows.CloseHandle(srvHandle)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, err := dialIPC(ctx, pipePath, false)
	if err != nil {
		t.Fatalf("dialIPC: %v", err)
	}
	defer conn.Close()
	<-srvClosed

	var writeErr error
	for i := 0; i < 8; i++ {
		_, writeErr = conn.Write([]byte("ping"))
		if writeErr != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !errors.Is(writeErr, io.ErrClosedPipe) {
		t.Fatalf("Write to peer-closed named pipe returned %v, want io.ErrClosedPipe", writeErr)
	}
}
