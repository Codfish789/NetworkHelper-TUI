//go:build windows

package coremgr

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestBuildWindowsTaskXMLValidation(t *testing.T) {
	opts := LaunchOptions{
		CoreBinary: `C:\Program Files\NetworkHelper\networkhelper-core.exe`,
		DataDir:    `C:\ProgramData\NetworkHelper\core`,
	}

	xmlDoc, err := BuildWindowsTaskXML(opts)
	if err != nil {
		t.Fatalf("expected valid Windows task XML, got err: %v", err)
	}
	for _, want := range []string{
		"<UserId>S-1-5-18</UserId>",
		"<RunLevel>HighestAvailable</RunLevel>",
		"<ExecutionTimeLimit>PT0S</ExecutionTimeLimit>",
		"<DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>",
		"<StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>",
		"<RestartOnFailure>",
		`<Command>&quot;C:\Program Files\NetworkHelper\networkhelper-core.exe&quot;</Command>`,
		`\\.\pipe\networkhelper-core`,
	} {
		if !strings.Contains(xmlDoc, want) {
			t.Fatalf("expected %q in Windows task XML:\n%s", want, xmlDoc)
		}
	}

	badCases := []string{
		`C:\bad"quote\core.exe`,
		`C:\bad\trailing\`,
		`C:\bad\%TEMP%\core.exe`,
		`C:\bad\single%percent\core.exe`,
		"C:\\bad\\new\nline\\core.exe",
		"C:\\bad\\ctrl\x1b\\core.exe",
		"C:\\bad\\del\x7f\\core.exe",
	}
	for _, bad := range badCases {
		if _, err := BuildWindowsTaskXML(LaunchOptions{
			CoreBinary: bad,
			DataDir:    `C:\ProgramData\NetworkHelper\core`,
		}); err == nil {
			t.Errorf("expected BuildWindowsTaskXML(%q) to fail", bad)
		}
	}
}

func TestVerifyServiceBinarySafeRejectsUserTempBinary(t *testing.T) {
	tmpDir := t.TempDir()
	fakeBin := filepath.Join(tmpDir, "networkhelper-core.exe")
	if err := os.WriteFile(fakeBin, []byte("fake"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := verifyServiceBinarySafe(fakeBin); err == nil {
		t.Fatalf("expected user-writable temp binary %s to be rejected by verifyServiceBinarySafe", fakeBin)
	}
}

func TestResolveSystemBinaryUsesSystemDirectory(t *testing.T) {
	got, err := ResolveSystemBinary("schtasks")
	if err != nil {
		t.Fatalf("expected schtasks in System32, got err: %v", err)
	}
	if !strings.HasSuffix(strings.ToLower(got), `\schtasks.exe`) {
		t.Fatalf("unexpected schtasks path: %q", got)
	}
}

func buildSyntheticACL(t *testing.T, aceBytes ...[]byte) []byte {
	t.Helper()
	total := 8
	for _, a := range aceBytes {
		total += len(a)
	}
	buf := make([]byte, total)
	buf[0] = 4 // ACL_REVISION_DS
	buf[1] = 0
	binary.LittleEndian.PutUint16(buf[2:4], uint16(total))
	binary.LittleEndian.PutUint16(buf[4:6], uint16(len(aceBytes)))
	off := 8
	for _, a := range aceBytes {
		copy(buf[off:], a)
		off += len(a)
	}
	return buf
}

func encodeSIDBytes(t *testing.T, sidStr string) []byte {
	t.Helper()
	sid, err := windows.StringToSid(sidStr)
	if err != nil {
		t.Fatalf("StringToSid(%s): %v", sidStr, err)
	}
	n := sid.Len()
	out := make([]byte, n)
	copy(out, unsafe.Slice((*byte)(unsafe.Pointer(sid)), n))
	return out
}

func buildCallbackAllowACE(t *testing.T, aceType byte, mask uint32, sidStr string) []byte {
	t.Helper()
	sidBytes := encodeSIDBytes(t, sidStr)
	var body []byte
	if aceType == aceTypeAccessAllowedCallbackObject {
		// Header(4) + Mask(4) + Flags(4, 0 = no GUIDs) + SID + 4 bytes dummy condition
		size := 12 + len(sidBytes) + 4
		body = make([]byte, size)
		body[0] = aceType
		body[1] = 0
		binary.LittleEndian.PutUint16(body[2:4], uint16(size))
		binary.LittleEndian.PutUint32(body[4:8], mask)
		binary.LittleEndian.PutUint32(body[8:12], 0)
		copy(body[12:], sidBytes)
	} else {
		// Header(4) + Mask(4) + SID + 4 bytes dummy condition
		size := 8 + len(sidBytes) + 4
		body = make([]byte, size)
		body[0] = aceType
		body[1] = 0
		binary.LittleEndian.PutUint16(body[2:4], uint16(size))
		binary.LittleEndian.PutUint32(body[4:8], mask)
		copy(body[8:], sidBytes)
	}
	return body
}

func TestInspectWindowsDACLChecksCallbackAllowACEs(t *testing.T) {
	// Callback allow ACE (0x09) granting FILE_WRITE_DATA to BUILTIN\Users MUST be rejected.
	badCallback := buildSyntheticACL(t, buildCallbackAllowACE(t, aceTypeAccessAllowedCallback, windows.FILE_WRITE_DATA, "S-1-5-32-545"))
	if err := inspectWindowsDACL(`C:\test`, (*windows.ACL)(unsafe.Pointer(&badCallback[0]))); err == nil {
		t.Fatalf("expected ACCESS_ALLOWED_CALLBACK_ACE (0x09) for non-privileged Users to be rejected")
	}

	// Callback object allow ACE (0x0B) granting FILE_WRITE_DATA to BUILTIN\Users MUST be rejected.
	badCallbackObj := buildSyntheticACL(t, buildCallbackAllowACE(t, aceTypeAccessAllowedCallbackObject, windows.FILE_WRITE_DATA, "S-1-5-32-545"))
	if err := inspectWindowsDACL(`C:\test`, (*windows.ACL)(unsafe.Pointer(&badCallbackObj[0]))); err == nil {
		t.Fatalf("expected ACCESS_ALLOWED_CALLBACK_OBJECT_ACE (0x0B) for non-privileged Users to be rejected")
	}

	// Callback allow ACEs for SYSTEM (S-1-5-18) are privileged and allowed.
	okCallback := buildSyntheticACL(t,
		buildCallbackAllowACE(t, aceTypeAccessAllowedCallback, windows.GENERIC_ALL, "S-1-5-18"),
		buildCallbackAllowACE(t, aceTypeAccessAllowedCallbackObject, windows.GENERIC_ALL, "S-1-5-32-544"),
	)
	if err := inspectWindowsDACL(`C:\test`, (*windows.ACL)(unsafe.Pointer(&okCallback[0]))); err != nil {
		t.Fatalf("expected privileged callback ACEs to pass, got %v", err)
	}
}

func TestVerifyAndHardenServiceDataDirRejectsUnsafeAndReparse(t *testing.T) {
	// 1. User-writable TempDir must be rejected by ancestor ACL verification.
	tmp := t.TempDir()
	if err := verifyAndHardenServiceDataDir(filepath.Join(tmp, "core")); err == nil {
		t.Fatalf("expected user-writable temp dataDir to be rejected")
	}

	// 2. Reparse point (NTFS directory junction) in path must be rejected BEFORE resolving.
	realTarget := filepath.Join(tmp, "real")
	if err := os.Mkdir(realTarget, 0o700); err != nil {
		t.Fatal(err)
	}
	junc := filepath.Join(tmp, "junc")
	if out, err := exec.Command("cmd.exe", "/c", "mklink", "/J", junc, realTarget).CombinedOutput(); err == nil {
		err = verifyAndHardenServiceDataDir(filepath.Join(junc, "core"))
		if err == nil || !strings.Contains(strings.ToLower(err.Error()), "reparse") {
			t.Fatalf("expected reparse point rejection before path resolution, got: %v", err)
		}
	} else {
		t.Logf("skipping junction check: %v (%s)", err, string(out))
	}

	// 3. Stock Windows ProgramData passes shared-root ancestor verification.
	pd := windowsProgramDataDir()
	if _, err := os.Stat(pd); err == nil {
		if err := verifyWindowsSharedRootAncestor(pd); err != nil {
			t.Fatalf("expected stock ProgramData %s to pass shared-root ancestor check, got: %v", pd, err)
		}
	}
}

func TestWindowsUNCRejectionHardlinkRejectionAndTaskStopPolling(t *testing.T) {
	// 1. Reject UNC, device, and forward-slash UNC paths before any filesystem/SMB I/O.
	for _, badPath := range []string{
		`\\attacker.example\share\networkhelper-core.exe`,
		`//attacker.example/share/networkhelper-core.exe`,
		`\\.\pipe\fake`,
		`\\?\C:\ProgramData\NetworkHelper\core`,
	} {
		if err := verifyServiceBinarySafe(badPath); err == nil {
			t.Errorf("expected verifyServiceBinarySafe(%q) to reject UNC/device path", badPath)
		}
		if err := verifyAndHardenServiceDataDir(badPath); err == nil {
			t.Errorf("expected verifyAndHardenServiceDataDir(%q) to reject UNC/device path", badPath)
		}
	}

	// 2. Reject single '%' in ValidateWindowsTaskArg (prevents cross-arg %...% expansion).
	if err := ValidateWindowsTaskArg("dataDir", `C:\Data\100%safe`); err == nil {
		t.Fatalf("expected single '%%' in ValidateWindowsTaskArg to be rejected")
	}

	// 3. Reject NTFS hardlinked regular files (NumberOfLinks > 1) inside dataDir tree.
	tmp := t.TempDir()
	origFile := filepath.Join(tmp, "orig.yaml")
	if err := os.WriteFile(origFile, []byte("test"), 0o600); err != nil {
		t.Fatal(err)
	}
	hardlink := filepath.Join(tmp, "linked.yaml")
	if err := os.Link(origFile, hardlink); err != nil {
		t.Fatalf("os.Link failed: %v", err)
	}
	if h, err := openNoReparseFileHandle(hardlink, windows.READ_CONTROL); err == nil {
		_ = windows.CloseHandle(h)
		t.Fatalf("expected openNoReparseFileHandle to reject NTFS hardlinked file (links=2)")
	} else if !strings.Contains(strings.ToLower(err.Error()), "hardlink") {
		t.Fatalf("expected hardlink error, got: %v", err)
	}

	// Regular single-link disk file succeeds in openNoReparseFileHandle.
	solo := filepath.Join(tmp, "solo.yaml")
	if err := os.WriteFile(solo, []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	h, err := openNoReparseFileHandle(solo, windows.READ_CONTROL)
	if err != nil {
		t.Fatalf("expected single-link regular file to open cleanly, got: %v", err)
	}
	_ = windows.CloseHandle(h)

	// 4. Poll Windows task teardown state between schtasks /End and /Run.
	origQuery := queryWindowsTaskStateFn
	origStep := windowsTaskStopPollStep
	defer func() {
		queryWindowsTaskStateFn = origQuery
		windowsTaskStopPollStep = origStep
	}()
	windowsTaskStopPollStep = 5 * time.Millisecond

	calls := 0
	queryWindowsTaskStateFn = func(context.Context) (string, bool) {
		calls++
		if calls < 3 {
			return "Running", true
		}
		return "Ready", true
	}
	if err := waitWindowsTaskNotRunning(context.Background(), 200*time.Millisecond); err != nil {
		t.Fatalf("expected waitWindowsTaskNotRunning to succeed once state transitions to Ready, got: %v", err)
	}
	if calls != 3 {
		t.Fatalf("expected 3 state polls, got %d", calls)
	}

	queryWindowsTaskStateFn = func(context.Context) (string, bool) {
		return "Running", true
	}
	if err := waitWindowsTaskNotRunning(context.Background(), 20*time.Millisecond); err == nil {
		t.Fatalf("expected timeout error when task stays Running past deadline")
	}
}

func TestWindowsProtectedDirCreationAndFileIDIdentity(t *testing.T) {
	// 1. createProtectedWindowsDir creates directories with SE_DACL_PROTECTED at creation time
	//    and treats pre-existing directories cleanly (ERROR_ALREADY_EXISTS).
	var token windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_QUERY, &token); err != nil {
		t.Fatalf("OpenProcessToken: %v", err)
	}
	defer token.Close()
	tu, err := token.GetTokenUser()
	if err != nil {
		t.Fatalf("GetTokenUser: %v", err)
	}
	testSDDL := "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;FA;;;" + tu.User.Sid.String() + ")"
	sd, err := windows.SecurityDescriptorFromString(testSDDL)
	if err != nil {
		t.Fatalf("SecurityDescriptorFromString: %v", err)
	}

	dirPath := filepath.Join(t.TempDir(), "protected-dir")
	if err := createProtectedWindowsDir(dirPath, sd); err != nil {
		t.Fatalf("createProtectedWindowsDir failed: %v", err)
	}
	// Second call on existing directory must succeed idempotently.
	if err := createProtectedWindowsDir(dirPath, sd); err != nil {
		t.Fatalf("createProtectedWindowsDir on existing dir failed: %v", err)
	}

	gotSD, err := windows.GetNamedSecurityInfo(dirPath, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatalf("GetNamedSecurityInfo: %v", err)
	}
	ctrl, _, err := gotSD.Control()
	if err != nil {
		t.Fatalf("Control: %v", err)
	}
	if ctrl&windows.SE_DACL_PROTECTED == 0 {
		t.Fatalf("expected SE_DACL_PROTECTED at directory creation time, got control=0x%x", ctrl)
	}

	// 2. openNoReparseDirHandleInfo populates NTFS volume+file identity and sameNTFSFileID detects mismatch.
	h1, fi1, err := openNoReparseDirHandleInfo(dirPath, windows.READ_CONTROL)
	if err != nil {
		t.Fatalf("openNoReparseDirHandleInfo(1) failed: %v", err)
	}
	_ = windows.CloseHandle(h1)

	h2, fi2, err := openNoReparseDirHandleInfo(dirPath, windows.READ_CONTROL)
	if err != nil {
		t.Fatalf("openNoReparseDirHandleInfo(2) failed: %v", err)
	}
	_ = windows.CloseHandle(h2)
	if !sameNTFSFileID(fi1, fi2) {
		t.Fatalf("expected identical NTFS file IDs for same directory, got %+v vs %+v", fi1, fi2)
	}
	fiMut := fi2
	fiMut.FileIndexLow++
	if sameNTFSFileID(fi1, fiMut) {
		t.Fatalf("expected sameNTFSFileID to reject mismatched FileIndexLow")
	}
	fiMutVol := fi2
	fiMutVol.VolumeSerialNumber++
	if sameNTFSFileID(fi1, fiMutVol) {
		t.Fatalf("expected sameNTFSFileID to reject mismatched VolumeSerialNumber")
	}

	// 3. hardenWindowsFile fails fast on errRefusedWindowsObject (hardlink) without falling through.
	tmp := t.TempDir()
	orig := filepath.Join(tmp, "a.txt")
	link := filepath.Join(tmp, "b.txt")
	if err := os.WriteFile(orig, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(orig, link); err != nil {
		t.Fatal(err)
	}
	adminSID, _ := windows.StringToSid("S-1-5-32-544")
	fileSD, _ := windows.SecurityDescriptorFromString(windowsServiceFileSDDL)
	fileDACL, _, _ := fileSD.DACL()
	herr := hardenWindowsFile(link, adminSID, fileDACL)
	if herr == nil || !errors.Is(herr, errRefusedWindowsObject) {
		t.Fatalf("expected hardenWindowsFile on hardlink to return errRefusedWindowsObject, got: %v", herr)
	}
}

func TestValidateWindowsServiceDataDirRejectsRootsAndSharedOSDirs(t *testing.T) {
	rejected := []string{
		`C:\`,
		`C:\Windows`,
		`C:\Windows\System32`,
		`C:\ProgramData`,
		`C:\ProgramData\`,
		`C:\Program Files`,
		`C:\Program Files (x86)`,
		`C:\Users`,
		`C:\Users\Public`,
		`C:\PerfLogs`,
		`C:\Recovery`,
	}
	for _, envName := range []string{"SystemRoot", "ProgramData", "LOCALAPPDATA", "APPDATA", "TEMP", "TMP"} {
		if v := strings.TrimSpace(os.Getenv(envName)); v != "" {
			rejected = append(rejected, v)
		}
	}
	for _, bad := range rejected {
		if err := validateWindowsServiceDataDirPath(bad); err == nil {
			t.Errorf("expected validateWindowsServiceDataDirPath(%q) to reject root/shared OS dir", bad)
		}
		if err := verifyAndHardenServiceDataDir(bad); err == nil {
			t.Errorf("expected verifyAndHardenServiceDataDir(%q) to fail without mutating shared dir", bad)
		} else if !strings.Contains(strings.ToLower(err.Error()), "refusing") {
			t.Errorf("expected explicit refusal error for %q, got: %v", bad, err)
		}
	}

	// Dedicated subdirectories pass path validation.
	for _, good := range []string{
		`C:\ProgramData\NetworkHelper\core`,
		`C:\NetworkHelper\core-data`,
	} {
		if err := validateWindowsServiceDataDirPath(good); err != nil {
			t.Errorf("expected dedicated subdirectory %q to pass validateWindowsServiceDataDirPath, got: %v", good, err)
		}
	}
}
