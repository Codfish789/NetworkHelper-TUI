//go:build windows

package coremgr

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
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
		"C:\\bad\\new\nline\\core.exe",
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
