//go:build windows

package safefs

import (
	"os"
	"path/filepath"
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
	if err := inspectPrivateWindowsDACL(`C:\test`, nil); err == nil {
		t.Fatalf("expected null DACL to be rejected")
	}
}
