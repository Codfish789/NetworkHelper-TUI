//go:build windows

package safefs

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func createWindowsFileWithSDDL(t *testing.T, path, sddl string, content []byte) {
	t.Helper()
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		t.Fatalf("SecurityDescriptorFromString(%q): %v", sddl, err)
	}
	sa := &windows.SecurityAttributes{
		Length:             uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
		SecurityDescriptor: sd,
	}
	ptr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(
		ptr,
		windows.GENERIC_WRITE,
		0,
		sa,
		windows.CREATE_ALWAYS,
		windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT,
		0,
	)
	if err != nil {
		t.Fatalf("CreateFile(%s): %v", path, err)
	}
	f := os.NewFile(uintptr(h), path)
	if _, err := f.Write(content); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestWindowsCheckAndReadPrivateFile(t *testing.T) {
	tu, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatalf("GetTokenUser: %v", err)
	}
	userSID := tu.User.Sid.String()
	dir := t.TempDir()

	// 1. Owner-private protected DACL (SYSTEM + Administrators + current user) succeeds.
	privPath := filepath.Join(dir, "private.secret")
	createWindowsFileWithSDDL(t, privPath, "D:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;FA;;;"+userSID+")", []byte("strong-secret-value-123456"))
	if err := CheckPrivateFile(privPath); err != nil {
		t.Fatalf("expected owner-private file to pass CheckPrivateFile, got %v", err)
	}
	raw, err := ReadBoundedPrivateFile(privPath, 1024)
	if err != nil || string(raw) != "strong-secret-value-123456" {
		t.Fatalf("ReadBoundedPrivateFile failed: raw=%q err=%v", string(raw), err)
	}

	// 1b. Core-style OWNER RIGHTS (S-1-3-4 / "OW") protected DACL also succeeds because file owner is already verified.
	owPath := filepath.Join(dir, "core-owner-rights.secret")
	createWindowsFileWithSDDL(t, owPath, "D:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;FA;;;OW)", []byte("core-secret-value-abcdef"))
	if err := CheckPrivateFile(owPath); err != nil {
		t.Fatalf("expected OWNER RIGHTS (S-1-3-4) private file to pass CheckPrivateFile, got %v", err)
	}
	owRaw, err := ReadBoundedPrivateFile(owPath, 1024)
	if err != nil || string(owRaw) != "core-secret-value-abcdef" {
		t.Fatalf("ReadBoundedPrivateFile(OW) failed: raw=%q err=%v", string(owRaw), err)
	}

	// 2. Files readable/writable by Everyone (WD), BUILTIN\Users (BU), or Authenticated Users (AU) MUST be rejected.
	badCases := []struct {
		name string
		sddl string
	}{
		{"everyone-read", "D:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;FA;;;" + userSID + ")(A;;FR;;;WD)"},
		{"users-read", "D:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;FA;;;" + userSID + ")(A;;FR;;;BU)"},
		{"authusers-write", "D:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;FA;;;" + userSID + ")(A;;FW;;;AU)"},
		{"users-full", "D:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;FA;;;" + userSID + ")(A;;FA;;;BU)"},
	}
	for _, tc := range badCases {
		p := filepath.Join(dir, tc.name+".secret")
		createWindowsFileWithSDDL(t, p, tc.sddl, []byte("leaked-secret-value-123456"))
		if err := CheckPrivateFile(p); err == nil {
			t.Errorf("expected %s (%s) to be rejected by CheckPrivateFile", tc.name, p)
		}
		if _, err := ReadBoundedPrivateFile(p, 1024); err == nil {
			t.Errorf("expected %s (%s) to be rejected by ReadBoundedPrivateFile", tc.name, p)
		}
	}

	// 3. Directory and null DACL fail closed.
	if err := CheckPrivateFile(dir); err == nil {
		t.Fatalf("expected directory to be rejected by CheckPrivateFile")
	}
	if err := inspectPrivateWindowsDACL(`C:\test`, nil, tu.User.Sid); err == nil {
		t.Fatalf("expected null DACL to be rejected")
	}
}

func buildSyntheticPrivateACL(t *testing.T, aceBytes ...[]byte) []byte {
	t.Helper()
	total := 8
	for _, a := range aceBytes {
		total += len(a)
	}
	buf := make([]byte, total)
	buf[0] = 2 // ACL_REVISION
	binary.LittleEndian.PutUint16(buf[2:4], uint16(total))
	binary.LittleEndian.PutUint16(buf[4:6], uint16(len(aceBytes)))
	off := 8
	for _, a := range aceBytes {
		copy(buf[off:], a)
		off += len(a)
	}
	return buf
}

func TestWindowsPrivateDACLStrictAllowlistAndOpenAppendACL(t *testing.T) {
	tu, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatalf("GetTokenUser: %v", err)
	}
	userSID := tu.User.Sid.String()
	dir := t.TempDir()

	// 1. Strict allowlist rejects INTERACTIVE (S-1-5-4), ALL APPLICATION PACKAGES (S-1-15-2-1),
	//    and another distinct user SID even when not in the old 6-SID denylist.
	for _, tc := range []struct {
		name string
		sid  string
	}{
		{"interactive", "S-1-5-4"},
		{"app-packages", "S-1-15-2-1"},
		{"other-user", "S-1-5-21-123456789-123456789-123456789-1001"},
	} {
		sddl := "D:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;FA;;;" + userSID + ")(A;;FR;;;" + tc.sid + ")"
		sd, err := windows.SecurityDescriptorFromString(sddl)
		if err != nil {
			t.Fatalf("SecurityDescriptorFromString(%s): %v", tc.name, err)
		}
		dacl, _, err := sd.DACL()
		if err != nil {
			t.Fatalf("sd.DACL(%s): %v", tc.name, err)
		}
		if err := inspectPrivateWindowsDACL(`C:\test\secret`, dacl, tu.User.Sid); err == nil {
			t.Errorf("expected unauthorized SID %s (%s) to be rejected by strict allowlist", tc.name, tc.sid)
		}
	}

	// 2. Known Deny ACE alongside allowlisted SIDs passes cleanly.
	denySD, err := windows.SecurityDescriptorFromString("D:P(D;;FR;;;WD)(A;;FA;;;SY)(A;;FA;;;BA)(A;;FA;;;" + userSID + ")")
	if err != nil {
		t.Fatalf("SecurityDescriptorFromString(deny): %v", err)
	}
	denyDACL, _, err := denySD.DACL()
	if err != nil {
		t.Fatalf("denySD.DACL(): %v", err)
	}
	if err := inspectPrivateWindowsDACL(`C:\test\secret`, denyDACL, tu.User.Sid); err != nil {
		t.Fatalf("expected known Deny ACE + allowlisted principals to pass, got %v", err)
	}

	// 3. Unknown ACE type (0x7f) fails closed.
	unknownACE := make([]byte, 12)
	unknownACE[0] = 0x7f
	binary.LittleEndian.PutUint16(unknownACE[2:4], uint16(len(unknownACE)))
	unknownACL := buildSyntheticPrivateACL(t, unknownACE)
	if err := inspectPrivateWindowsDACL(`C:\test\secret`, (*windows.ACL)(unsafe.Pointer(&unknownACL[0])), tu.User.Sid); err == nil {
		t.Fatalf("expected unknown ACE type 0x7f to fail closed")
	}

	// 4. OpenAppendRegularNoFollow with perm 0o600 creates a file with SE_DACL_PROTECTED that passes CheckPrivateFile.
	appendPath := filepath.Join(dir, "audit.log")
	f, err := OpenAppendRegularNoFollow(appendPath, 0o600)
	if err != nil {
		t.Fatalf("OpenAppendRegularNoFollow: %v", err)
	}
	if _, err := f.Write([]byte("line-1\n")); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := CheckPrivateFile(appendPath); err != nil {
		t.Fatalf("expected OpenAppendRegularNoFollow(0o600) file to pass CheckPrivateFile, got: %v", err)
	}
	sd, err := windows.GetNamedSecurityInfo(appendPath, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatalf("GetNamedSecurityInfo: %v", err)
	}
	ctrl, _, err := sd.Control()
	if err != nil {
		t.Fatalf("sd.Control: %v", err)
	}
	if ctrl&windows.SE_DACL_PROTECTED == 0 {
		t.Fatalf("expected SE_DACL_PROTECTED on OpenAppendRegularNoFollow(0o600) file, got control=0x%x", ctrl)
	}

	// 5. OpenAppendRegularNoFollow and OpenAppendElevatedRegularNoFollow reject NTFS hardlinks (NumberOfLinks > 1).
	linkPath := filepath.Join(dir, "audit-hardlink.log")
	if err := os.Link(appendPath, linkPath); err != nil {
		t.Fatalf("os.Link failed: %v", err)
	}
	if f, err := OpenAppendRegularNoFollow(linkPath, 0o600); err == nil {
		_ = f.Close()
		t.Fatalf("expected OpenAppendRegularNoFollow to reject hardlinked file %s", linkPath)
	} else if !strings.Contains(strings.ToLower(err.Error()), "hardlink") {
		t.Fatalf("expected hardlink error from OpenAppendRegularNoFollow, got: %v", err)
	}
	if f, err := OpenAppendElevatedRegularNoFollow(linkPath, 0o600); err == nil {
		_ = f.Close()
		t.Fatalf("expected OpenAppendElevatedRegularNoFollow to reject hardlinked file %s", linkPath)
	}
	_ = os.Remove(linkPath)

	// 6. OpenAppendElevatedRegularNoFollow rejects non-privileged pre-existing file (owned by current user or granting user write).
	if !isAllowedPrivateOwnerSID(tu.User.Sid, nil) {
		userOwnedLog := filepath.Join(dir, "user-owned.log")
		createWindowsFileWithSDDL(t, userOwnedLog, "D:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;FA;;;"+userSID+")", []byte("x\n"))
		_ = windows.SetNamedSecurityInfo(userOwnedLog, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION, tu.User.Sid, nil, nil, nil)
		if f, err := OpenAppendElevatedRegularNoFollow(userOwnedLog, 0o600); err == nil {
			_ = f.Close()
			t.Fatalf("expected OpenAppendElevatedRegularNoFollow to reject non-privileged pre-existing file")
		}
	}
}
