//go:build windows

package coremgr

import (
	"strings"
	"testing"
)

func TestBuildWindowsTaskActionValidation(t *testing.T) {
	cmd, err := BuildWindowsTaskAction(LaunchOptions{
		CoreBinary: `C:\Program Files\NetworkHelper\networkhelper-core.exe`,
		DataDir:    `C:\ProgramData\NetworkHelper\core`,
	})
	if err != nil {
		t.Fatalf("expected valid Windows task action, got err: %v", err)
	}
	if !strings.Contains(cmd, `--mode service`) || !strings.Contains(cmd, `C:\ProgramData\NetworkHelper\core`) {
		t.Fatalf("unexpected Windows task action: %s", cmd)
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
	}
}
