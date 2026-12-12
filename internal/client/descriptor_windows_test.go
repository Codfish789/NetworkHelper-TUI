//go:build windows

package client

import (
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func applyTestWindowsSDDL(t *testing.T, path, sddl string) {
	t.Helper()
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		t.Fatalf("SecurityDescriptorFromString(%q): %v", sddl, err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatalf("sd.DACL(): %v", err)
	}
	if err := windows.SetNamedSecurityInfo(
		path,
		windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		nil,
		nil,
		dacl,
		nil,
	); err != nil {
		t.Fatalf("SetNamedSecurityInfo(%s): %v", path, err)
	}
}

func TestWindowsReadSafeDescriptorOwnershipAndPermissions(t *testing.T) {
	curUser, err := currentProcessUserSID()
	if err != nil {
		t.Fatalf("currentProcessUserSID: %v", err)
	}
	curSID := curUser.String()

	base := t.TempDir()
	goodDir := filepath.Join(base, "private-dir")
	if err := os.Mkdir(goodDir, 0o700); err != nil {
		t.Fatal(err)
	}
	privateDirSDDL := "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;FA;;;" + curSID + ")"
	privateFileSDDL := "D:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;FA;;;" + curSID + ")"
	applyTestWindowsSDDL(t, goodDir, privateDirSDDL)

	validJSON := []byte(`{"httpUrl":"http://127.0.0.1:35566","ipcPath":"\\\\.\\pipe\\nh-test-pipe","secret":"unit-test-secret-0123456789"}`)
	goodPath := filepath.Join(goodDir, "core-endpoint.json")
	if err := os.WriteFile(goodPath, validJSON, 0o600); err != nil {
		t.Fatal(err)
	}
	applyTestWindowsSDDL(t, goodPath, privateFileSDDL)

	// 1. Owner-private protected descriptor is accepted.
	desc, ok := readSafeDescriptor(goodPath)
	if !ok || desc.HTTPURL != "http://127.0.0.1:35566" || desc.Secret != "unit-test-secret-0123456789" {
		t.Fatalf("expected owner-private descriptor to be accepted, got ok=%v desc=%+v", ok, desc)
	}

	// 2. Descriptor writable by Everyone / BUILTIN\Users / Authenticated Users MUST be rejected.
	for _, principal := range []string{"WD", "BU", "AU"} {
		badFileSDDL := "D:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;FA;;;" + curSID + ")(A;;GW;;;" + principal + ")"
		applyTestWindowsSDDL(t, goodPath, badFileSDDL)
		if _, ok := readSafeDescriptor(goodPath); ok {
			t.Fatalf("expected descriptor writable by %s to be rejected", principal)
		}
	}
	applyTestWindowsSDDL(t, goodPath, privateFileSDDL)

	// 3. Parent directory writable by BUILTIN\Users or Everyone MUST be rejected even if file itself is private.
	for _, principal := range []string{"WD", "BU", "AU"} {
		badDirSDDL := "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;FA;;;" + curSID + ")(A;;0x1201bf;;;" + principal + ")"
		applyTestWindowsSDDL(t, goodDir, badDirSDDL)
		if _, ok := readSafeDescriptor(goodPath); ok {
			t.Fatalf("expected descriptor in parent dir writable by %s to be rejected", principal)
		}
	}
	applyTestWindowsSDDL(t, goodDir, privateDirSDDL)

	// 4. NTFS directory junction as parent directory MUST be rejected.
	juncDir := filepath.Join(base, "junc-dir")
	if out, err := exec.Command("cmd.exe", "/c", "mklink", "/J", juncDir, goodDir).CombinedOutput(); err == nil {
		if _, ok := readSafeDescriptor(filepath.Join(juncDir, "core-endpoint.json")); ok {
			t.Fatalf("expected descriptor under NTFS junction parent dir to be rejected")
		}
	} else {
		t.Logf("skipping junction subtest: %v (%s)", err, string(out))
	}

	// 5. System service path detection & systemOnly DACL enforcement.
	if !isSystemServiceDescriptorPath(`C:\ProgramData\NetworkHelper\core\core-endpoint.json`) {
		t.Fatalf("expected ProgramData NetworkHelper path to be classified as system service path")
	}
	if isSystemServiceDescriptorPath(goodPath) {
		t.Fatalf("expected temp path %s NOT to be classified as system service path", goodPath)
	}

	sysSD, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;SY)(A;;FA;;;BA)")
	if err != nil {
		t.Fatal(err)
	}
	sysDACL, _, err := sysSD.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := inspectWindowsDescriptorDACL(`C:\ProgramData\NetworkHelper\core\core-endpoint.json`, sysDACL, true, curUser); err != nil {
		t.Fatalf("expected SYSTEM+Administrators DACL to pass systemOnly check, got %v", err)
	}

	nonAdminSD, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;GW;;;BU)")
	if err != nil {
		t.Fatal(err)
	}
	nonAdminDACL, _, err := nonAdminSD.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := inspectWindowsDescriptorDACL(`C:\ProgramData\NetworkHelper\core\core-endpoint.json`, nonAdminDACL, true, curUser); err == nil || !strings.Contains(err.Error(), "non-admin") {
		t.Fatalf("expected non-admin write ACE to fail systemOnly check, got %v", err)
	}

	// 6. Non-system user descriptor DACL uses strict allowlist (SY, BA, currentUser only)
	//    and fails closed on unknown ACE types.
	for _, tc := range []struct {
		name string
		sid  string
	}{
		{"interactive", "S-1-5-4"},
		{"app-packages", "S-1-15-2-1"},
		{"other-user", "S-1-5-21-123456789-123456789-123456789-1001"},
	} {
		sd, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;FA;;;" + curSID + ")(A;;GW;;;" + tc.sid + ")")
		if err != nil {
			t.Fatalf("SecurityDescriptorFromString(%s): %v", tc.name, err)
		}
		dacl, _, err := sd.DACL()
		if err != nil {
			t.Fatalf("sd.DACL(%s): %v", tc.name, err)
		}
		if err := inspectWindowsDescriptorDACL(goodPath, dacl, false, curUser); err == nil {
			t.Errorf("expected unauthorized SID %s (%s) write ACE to be rejected on user descriptor", tc.name, tc.sid)
		}
	}

	// Known Deny ACE alongside allowlisted principals passes.
	denySD, err := windows.SecurityDescriptorFromString("D:P(D;;GW;;;WD)(A;;FA;;;SY)(A;;FA;;;BA)(A;;FA;;;" + curSID + ")")
	if err != nil {
		t.Fatal(err)
	}
	denyDACL, _, err := denySD.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := inspectWindowsDescriptorDACL(goodPath, denyDACL, false, curUser); err != nil {
		t.Fatalf("expected known Deny ACE + allowlisted principals to pass, got %v", err)
	}

	// Unknown ACE type (0x7f) fails closed.
	unknownACL := make([]byte, 8+12)
	unknownACL[0] = 2 // ACL_REVISION
	binary.LittleEndian.PutUint16(unknownACL[2:4], uint16(len(unknownACL)))
	binary.LittleEndian.PutUint16(unknownACL[4:6], 1)
	unknownACL[8] = 0x7f
	binary.LittleEndian.PutUint16(unknownACL[10:12], 12)
	if err := inspectWindowsDescriptorDACL(goodPath, (*windows.ACL)(unsafe.Pointer(&unknownACL[0])), false, curUser); err == nil {
		t.Fatalf("expected unknown ACE type 0x7f to fail closed on descriptor DACL")
	}
}
