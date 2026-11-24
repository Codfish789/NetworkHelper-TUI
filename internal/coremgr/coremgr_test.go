package coremgr

import (
	"strings"
	"testing"
)

func TestBuildServiceDefinitions(t *testing.T) {
	unit := BuildSystemdUnit("/usr/local/bin/networkhelper-core", "/var/lib/nh", "127.0.0.1:35566", "/run/nh/core.sock")
	if !strings.Contains(unit, "ExecStart=") || !strings.Contains(unit, "--mode service") || !strings.Contains(unit, "Restart=on-failure") {
		t.Fatalf("unexpected systemd unit:\n%s", unit)
	}

	plist := BuildLaunchdPlist("/usr/local/bin/networkhelper-core", "/Library/Application Support/nh", "127.0.0.1:35566", "")
	if !strings.Contains(plist, "org.networkhelper.core") || !strings.Contains(plist, "<true/>") {
		t.Fatalf("unexpected launchd plist:\n%s", plist)
	}
}
