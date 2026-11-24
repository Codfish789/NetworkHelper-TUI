package coremgr

import (
	"strings"
	"testing"
)

func TestBuildServiceDefinitions(t *testing.T) {
	unit, err := BuildSystemdUnit("/usr/local/bin/networkhelper-core", "/var/lib/nh", "127.0.0.1:35566", "/run/nh/core.sock")
	if err != nil {
		t.Fatalf("BuildSystemdUnit failed: %v", err)
	}
	if !strings.Contains(unit, "ExecStart=") || !strings.Contains(unit, "--mode service") || !strings.Contains(unit, "Restart=on-failure") {
		t.Fatalf("unexpected systemd unit:\n%s", unit)
	}

	plist, err := BuildLaunchdPlist("/usr/local/bin/networkhelper-core", "/Library/Application Support/nh", "127.0.0.1:35566", "")
	if err != nil {
		t.Fatalf("BuildLaunchdPlist failed: %v", err)
	}
	if !strings.Contains(plist, "org.networkhelper.core") || !strings.Contains(plist, "<true/>") {
		t.Fatalf("unexpected launchd plist:\n%s", plist)
	}
}

func TestBuildServiceDefinitionsRejectInjectionAndEscape(t *testing.T) {
	// Reject newline / control-char injection in systemd unit and launchd plist.
	if _, err := BuildSystemdUnit("/usr/bin/core\nExecStartPost=/bin/sh", "/var/lib/nh", "127.0.0.1:35566", ""); err == nil {
		t.Fatalf("expected newline injection in systemd binary path to fail")
	}
	if _, err := BuildLaunchdPlist("/usr/bin/core", "/tmp/bad\npath", "127.0.0.1:35566", ""); err == nil {
		t.Fatalf("expected newline injection in launchd dataDir to fail")
	}

	// Verify systemd '%' specifier escaping.
	unit, err := BuildSystemdUnit("/opt/100%/core", "/var/lib/nh%i", "127.0.0.1:35566", "")
	if err != nil {
		t.Fatalf("unexpected error escaping %%: %v", err)
	}
	if !strings.Contains(unit, "100%%") || !strings.Contains(unit, "nh%%i") {
		t.Fatalf("expected %% to be escaped as %%%% in systemd unit:\n%s", unit)
	}

	// Verify XML escaping in launchd plist.
	plist, err := BuildLaunchdPlist("/opt/nh&co/core", "/Library/Application Support/a<b&c>", "127.0.0.1:35566", "")
	if err != nil {
		t.Fatalf("unexpected error XML-escaping launchd plist: %v", err)
	}
	if !strings.Contains(plist, "nh&amp;co") || !strings.Contains(plist, "a&lt;b&amp;c&gt;") {
		t.Fatalf("expected XML entities in launchd plist:\n%s", plist)
	}
}
