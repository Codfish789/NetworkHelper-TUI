//go:build windows

package coremgr

import (
	"strings"
	"testing"
)

func TestBuildWindowsTaskActionAndXMLValidation(t *testing.T) {
	opts := LaunchOptions{
		CoreBinary: `C:\Program Files\NetworkHelper\networkhelper-core.exe`,
		DataDir:    `C:\ProgramData\NetworkHelper\core`,
	}
	cmd, err := BuildWindowsTaskAction(opts)
	if err != nil {
		t.Fatalf("expected valid Windows task action, got err: %v", err)
	}
	if !strings.Contains(cmd, `--mode service`) || !strings.Contains(cmd, `C:\ProgramData\NetworkHelper\core`) {
		t.Fatalf("unexpected Windows task action: %s", cmd)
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
		if _, err := BuildWindowsTaskAction(LaunchOptions{
			CoreBinary: bad,
			DataDir:    `C:\ProgramData\NetworkHelper\core`,
		}); err == nil {
			t.Errorf("expected BuildWindowsTaskAction(%q) to fail", bad)
		}
		if _, err := BuildWindowsTaskXML(LaunchOptions{
			CoreBinary: bad,
			DataDir:    `C:\ProgramData\NetworkHelper\core`,
		}); err == nil {
			t.Errorf("expected BuildWindowsTaskXML(%q) to fail", bad)
		}
	}
}
