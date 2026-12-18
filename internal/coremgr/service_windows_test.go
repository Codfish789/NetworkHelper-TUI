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
	if lp, err := windowsGetLongPathName(tmp); err == nil && strings.TrimSpace(lp) != "" {
		tmp = lp
	}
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

func TestHardeningWindowsDataDirSquattingExclusiveHandlesShortPathIPCAndElevatedStart(t *testing.T) {
	// 1. isServiceDataDirOwnerSID allows only SYSTEM (S-1-5-18) and Administrators (S-1-5-32-544).
	for _, tc := range []struct {
		sid  string
		want bool
	}{
		{"S-1-5-18", true},
		{"S-1-5-32-544", true},
		{"S-1-5-32-545", false},
		{"S-1-5-21-123456789-123456789-123456789-1001", false},
	} {
		s, err := windows.StringToSid(tc.sid)
		if err != nil {
			t.Fatalf("StringToSid(%s): %v", tc.sid, err)
		}
		if got := isServiceDataDirOwnerSID(s); got != tc.want {
			t.Errorf("isServiceDataDirOwnerSID(%s) = %v, want %v", tc.sid, got, tc.want)
		}
	}
	if isServiceDataDirOwnerSID(nil) {
		t.Errorf("isServiceDataDirOwnerSID(nil) = true, want false")
	}

	tmp := t.TempDir()
	if lp, err := windowsGetLongPathName(tmp); err == nil && strings.TrimSpace(lp) != "" {
		tmp = lp
	}

	// 2. Pre-existing non-privileged non-empty directory & file MUST be refused,
	//    while empty non-privileged directory requires exclusive handle (dwShareMode = 0).
	tu, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatalf("GetTokenUser: %v", err)
	}
	if !isServiceDataDirOwnerSID(tu.User.Sid) {
		nonEmptyDir := filepath.Join(tmp, "squatted-nonempty")
		if err := os.Mkdir(nonEmptyDir, 0o700); err != nil {
			t.Fatal(err)
		}
		childFile := filepath.Join(nonEmptyDir, "attacker.yaml")
		if err := os.WriteFile(childFile, []byte("evil: true\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		// Ensure explicit owner is current user SID (even when CI runner is elevated as Administrators).
		_ = windows.SetNamedSecurityInfo(nonEmptyDir, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION, tu.User.Sid, nil, nil, nil)
		_ = windows.SetNamedSecurityInfo(childFile, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION, tu.User.Sid, nil, nil, nil)

		if err := inspectPreExistingWindowsDir(nonEmptyDir); err == nil || !errors.Is(err, errRefusedWindowsObject) {
			t.Fatalf("expected non-privileged non-empty directory to be refused with errRefusedWindowsObject, got: %v", err)
		}
		if err := inspectPreExistingWindowsTree(nonEmptyDir, 0); err == nil || !errors.Is(err, errRefusedWindowsObject) {
			t.Fatalf("expected non-privileged pre-existing file inside tree to be refused with errRefusedWindowsObject, got: %v", err)
		}

		emptyDir := filepath.Join(tmp, "squatted-empty")
		if err := os.Mkdir(emptyDir, 0o700); err != nil {
			t.Fatal(err)
		}
		_ = windows.SetNamedSecurityInfo(emptyDir, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION, tu.User.Sid, nil, nil, nil)

		// Even an empty non-privileged directory with a WRITE_DAC-only handle MUST be refused.
		dirPtr, err := windows.UTF16PtrFromString(emptyDir)
		if err != nil {
			t.Fatal(err)
		}
		heldDirH, err := windows.CreateFile(
			dirPtr,
			windows.WRITE_DAC,
			windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
			nil,
			windows.OPEN_EXISTING,
			windows.FILE_FLAG_BACKUP_SEMANTICS,
			0,
		)
		if err != nil {
			t.Fatalf("open held WRITE_DAC dir handle: %v", err)
		}
		if err := inspectPreExistingWindowsDir(emptyDir); err == nil || !errors.Is(err, errRefusedWindowsObject) {
			_ = windows.CloseHandle(heldDirH)
			t.Fatalf("expected empty non-privileged dir with WRITE_DAC handle to fail closed, got: %v", err)
		}
		_ = windows.CloseHandle(heldDirH)

		// Even after all handles are closed, an empty non-privileged directory MUST NEVER be reclaimed in place.
		if err := inspectPreExistingWindowsDir(emptyDir); err == nil || !errors.Is(err, errRefusedWindowsObject) {
			t.Fatalf("expected closed empty non-privileged dir to be rejected with errRefusedWindowsObject, got: %v", err)
		}
		if h, err := openAndInspectPreExistingWindowsDir(emptyDir); err == nil || !errors.Is(err, errRefusedWindowsObject) {
			if err == nil {
				_ = windows.CloseHandle(h)
			}
			t.Fatalf("expected openAndInspectPreExistingWindowsDir to reject empty non-privileged dir, got: %v", err)
		}
	}

	// 3. Open external write handle on a file MUST cause ERROR_SHARING_VIOLATION
	//    in openNoReparseFileHandleInfo and fail closed in hardenWindowsFile / inspectPreExistingWindowsTree.
	heldFile := filepath.Join(tmp, "held-writer.yaml")
	if err := os.WriteFile(heldFile, []byte("initial"), 0o600); err != nil {
		t.Fatal(err)
	}
	filePtr, err := windows.UTF16PtrFromString(heldFile)
	if err != nil {
		t.Fatal(err)
	}
	heldH, err := windows.CreateFile(
		filePtr,
		windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_ATTRIBUTE_NORMAL,
		0,
	)
	if err != nil {
		t.Fatalf("open held write handle: %v", err)
	}
	if h, _, oerr := openNoReparseFileHandleInfo(heldFile, windows.READ_CONTROL); oerr == nil {
		_ = windows.CloseHandle(h)
		_ = windows.CloseHandle(heldH)
		t.Fatalf("expected openNoReparseFileHandleInfo to fail while another process holds an open write handle")
	} else if !errors.Is(oerr, windows.ERROR_SHARING_VIOLATION) {
		_ = windows.CloseHandle(heldH)
		t.Fatalf("expected ERROR_SHARING_VIOLATION for held write handle, got: %v", oerr)
	}
	adminSID, _ := windows.StringToSid("S-1-5-32-544")
	fileSD, _ := windows.SecurityDescriptorFromString(windowsServiceFileSDDL)
	fileDACL, _, _ := fileSD.DACL()
	if herr := hardenWindowsFile(heldFile, adminSID, fileDACL); herr == nil || !errors.Is(herr, errRefusedWindowsObject) {
		_ = windows.CloseHandle(heldH)
		t.Fatalf("expected hardenWindowsFile to fail fast with errRefusedWindowsObject on open write handle, got: %v", herr)
	}
	_ = windows.CloseHandle(heldH)
	if h, _, oerr := openNoReparseFileHandleInfo(heldFile, windows.READ_CONTROL); oerr != nil {
		t.Fatalf("expected openNoReparseFileHandleInfo to succeed after write handle closed, got: %v", oerr)
	} else {
		_ = windows.CloseHandle(h)
	}

	// 4. Windows 8.3 short-name path expansion and rejection (ProgramData & short-name bypass).
	if pd := windowsProgramDataDir(); pd == "" || !filepath.IsAbs(pd) {
		t.Fatalf("expected absolute windowsProgramDataDir, got %q", pd)
	}
	for _, probeLong := range []string{`C:\Program Files`, windowsProgramDataDir()} {
		src, err := windows.UTF16PtrFromString(probeLong)
		if err != nil {
			continue
		}
		buf := make([]uint16, 260)
		if n, err := windows.GetShortPathName(src, &buf[0], uint32(len(buf))); err == nil && n > 0 && int(n) < len(buf) {
			shortPath := windows.UTF16ToString(buf[:n])
			if pathHasTildeSegment(shortPath) && !strings.EqualFold(shortPath, probeLong) {
				if err := validateWindowsServiceDataDirPath(shortPath); err == nil {
					t.Errorf("expected 8.3 short path %q (-> %q) to be rejected by validateWindowsServiceDataDirPath", shortPath, probeLong)
				}
				if err := validateWindowsServiceDataDirPath(filepath.Join(shortPath, "NetworkHelper", "core")); err == nil {
					t.Errorf("expected 8.3 short-name subdir under %q to be rejected", shortPath)
				}
			}
		}
	}

	// 5. Windows service ControlIPC validation.
	for _, goodIPC := range []string{"", `\\.\pipe\networkhelper-core`, `\\.\pipe\nh_core-1.0`} {
		if err := validateServiceControlIPC(goodIPC); err != nil {
			t.Errorf("expected validateServiceControlIPC(%q) to pass, got: %v", goodIPC, err)
		}
	}
	for _, badIPC := range []string{
		`C:\pipes\core`,
		`\\.\pipe\`,
		`\\.\pipe\a\b`,
		`\\.\pipe\a/b`,
		`\\.\pipe\..`,
		`\\.\pipe\foo..bar`,
		`\\.\pipe\bad"quote`,
		`\\.\pipe\bad%env`,
		"\\\\.\\pipe\\bad\nline",
	} {
		if err := validateServiceControlIPC(badIPC); err == nil {
			t.Errorf("expected validateServiceControlIPC(%q) to fail", badIPC)
		}
	}

	// 6. Elevated StartDetached verifies binary safety and rejects reparse dataDir.
	origElev := isProcessElevatedFn
	defer func() { isProcessElevatedFn = origElev }()
	isProcessElevatedFn = func() bool { return true }

	userBin := filepath.Join(tmp, "networkhelper-core.exe")
	if err := os.WriteFile(userBin, []byte("fake"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := StartDetached(LaunchOptions{
		CoreBinary: userBin,
		DataDir:    filepath.Join(tmp, "elev-data"),
	}); err == nil {
		t.Fatalf("expected elevated StartDetached to reject user-writable binary %s", userBin)
	}

	// prepareElevatedDetachedDataDir rejects NTFS junction and applies protected ACL on created dir.
	realTarget := filepath.Join(tmp, "elev-real")
	if err := os.Mkdir(realTarget, 0o700); err != nil {
		t.Fatal(err)
	}
	junc := filepath.Join(tmp, "elev-junc")
	if out, err := exec.Command("cmd.exe", "/c", "mklink", "/J", junc, realTarget).CombinedOutput(); err == nil {
		if _, err := prepareElevatedDetachedDataDir(filepath.Join(junc, "sub")); err == nil || !strings.Contains(strings.ToLower(err.Error()), "reparse") {
			t.Fatalf("expected prepareElevatedDetachedDataDir to reject NTFS junction, got: %v", err)
		}
	} else {
		t.Logf("skipping elevated junction subtest: %v (%s)", err, string(out))
	}
}

func TestWindowsPathNormalizationSubstVolumeRootUnknownACEAndElevatedStart(t *testing.T) {
	// 1. Trailing dot, trailing space, leading/trailing whitespace, and NTFS ADS colons MUST be rejected.
	for _, bad := range []string{
		`C:\ProgramData.`,
		`C:\PerfLogs.`,
		`C:\PerfLogs...`,
		`C:\Users `,
		`C:\Users \NetworkHelper`,
		`C:\ProgramData.\NetworkHelper\core`,
		`C:\ProgramData\NetworkHelper\core:stream`,
		`C:\ProgramData\NetworkHelper\core::$DATA`,
		` C:\ProgramData\NetworkHelper\core`,
	} {
		if _, err := verifyWindowsFixedLocalPath(bad); err == nil {
			t.Errorf("expected verifyWindowsFixedLocalPath(%q) to reject trailing dot/space/ADS", bad)
		}
		if err := validateWindowsServiceDataDirPath(bad); err == nil {
			t.Errorf("expected validateWindowsServiceDataDirPath(%q) to reject trailing dot/space/ADS", bad)
		}
	}
	for _, good := range []string{
		`C:\ProgramData\NetworkHelper\core`,
		`C:\Program Files (x86)\NetworkHelper\core`,
		`C:\NetworkHelper\v1.2\core`,
	} {
		if err := validateWindowsPathSegments(good); err != nil {
			t.Errorf("expected validateWindowsPathSegments(%q) to pass, got: %v", good, err)
		}
	}

	// 2. QueryDosDevice target classification rejects subst (\??\...) and non-device targets.
	for _, badTarget := range []string{
		"",
		`\??\C:\Users\Public\fake`,
		`\??\UNC\server\share`,
		`\Global??\C:\fake`,
		`C:\local`,
	} {
		if err := validateWindowsDriveDeviceTarget("X:", badTarget); err == nil {
			t.Errorf("expected validateWindowsDriveDeviceTarget(%q) to fail", badTarget)
		}
	}
	for _, goodTarget := range []string{
		`\Device\HarddiskVolume3`,
		`\device\harddiskvolume1`,
		`\Device\Volume{01234567-89ab-cdef-0123-456789abcdef}`,
	} {
		if err := validateWindowsDriveDeviceTarget("C:", goodTarget); err != nil {
			t.Errorf("expected validateWindowsDriveDeviceTarget(%q) to pass, got: %v", goodTarget, err)
		}
	}

	// Stock system drive root passes shared-root ancestor verification; real drive maps to \Device\...
	sysDrive := strings.TrimSpace(os.Getenv("SystemDrive"))
	if len(sysDrive) != 2 || sysDrive[1] != ':' {
		sysDrive = "C:"
	}
	target, err := queryWindowsDriveDeviceTarget(sysDrive)
	if err != nil {
		t.Fatalf("queryWindowsDriveDeviceTarget(%s): %v", sysDrive, err)
	}
	if err := validateWindowsDriveDeviceTarget(sysDrive, target); err != nil {
		t.Fatalf("expected system drive %s target %q to pass, got: %v", sysDrive, target, err)
	}
	if err := verifyWindowsSharedRootAncestor(sysDrive + `\`); err != nil {
		t.Fatalf("expected stock system drive root %s\\ to pass shared-root ancestor check, got: %v", sysDrive, err)
	}

	// Permissive directory/root ACL granting Authenticated Users Modify (includes DELETE) fails shared-root check.
	permSD, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;0x1301bf;;;AU)")
	if err != nil {
		t.Fatal(err)
	}
	permDACL, _, err := permSD.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := inspectWindowsDACLWithMask(`D:\`, permDACL, dangerousSharedRootMask); err == nil {
		t.Fatalf("expected permissive Authenticated Users Modify root ACL to fail shared-root check")
	}

	// 3. inspectWindowsDACLWithMask fails closed on unknown ACE types and truncated compound ACEs,
	//    while permitting known Deny ACEs alongside privileged allow ACEs.
	unknownACE := make([]byte, 12)
	unknownACE[0] = 0x7f
	binary.LittleEndian.PutUint16(unknownACE[2:4], uint16(len(unknownACE)))
	unknownACL := buildSyntheticACL(t, unknownACE)
	if err := inspectWindowsDACL(`C:\test`, (*windows.ACL)(unsafe.Pointer(&unknownACL[0]))); err == nil {
		t.Fatalf("expected unknown ACE type 0x7f to fail closed")
	}

	truncCompound := make([]byte, 6)
	truncCompound[0] = aceTypeAccessAllowedCompound
	binary.LittleEndian.PutUint16(truncCompound[2:4], uint16(len(truncCompound)))
	truncACL := buildSyntheticACL(t, truncCompound)
	if err := inspectWindowsDACL(`C:\test`, (*windows.ACL)(unsafe.Pointer(&truncACL[0]))); err == nil {
		t.Fatalf("expected truncated compound allow ACE to fail closed")
	}

	denySD, err := windows.SecurityDescriptorFromString("D:P(D;;GW;;;WD)(A;;FA;;;SY)(A;;FA;;;BA)")
	if err != nil {
		t.Fatal(err)
	}
	denyDACL, _, err := denySD.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := inspectWindowsDACL(`C:\test`, denyDACL); err != nil {
		t.Fatalf("expected known Deny ACE + privileged allow ACEs to pass, got: %v", err)
	}

	// 4. Elevated StartDetached rejects unsafe ControlIPC and user-writable dataDir.
	origElev := isProcessElevatedFn
	defer func() { isProcessElevatedFn = origElev }()
	isProcessElevatedFn = func() bool { return true }

	for _, badIPC := range []string{`C:\pipes\bad`, `\\.\pipe\a\b`, `\\.\pipe\..`, `\\.\pipe\bad%env`} {
		if _, err := StartDetached(LaunchOptions{ControlIPC: badIPC}); err == nil {
			t.Errorf("expected elevated StartDetached to reject ControlIPC %q", badIPC)
		}
	}
	tmp := t.TempDir()
	if lp, lerr := windowsGetLongPathName(tmp); lerr == nil && strings.TrimSpace(lp) != "" {
		tmp = lp
	}
	if _, err := prepareElevatedDetachedDataDir(filepath.Join(tmp, "elev-sub")); err == nil {
		t.Fatalf("expected prepareElevatedDetachedDataDir to reject user-writable temp directory")
	}

	// 5. DefaultSystemDataDir resolves dynamically via windowsProgramDataDir.
	wantDefault := filepath.Join(windowsProgramDataDir(), "NetworkHelper", "core")
	if got := DefaultSystemDataDir(); !strings.EqualFold(got, wantDefault) {
		t.Fatalf("DefaultSystemDataDir() = %q, want %q", got, wantDefault)
	}
}
