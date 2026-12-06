package coremgr

import (
	"strings"
	"testing"
)

func TestBuildServiceDefinitions(t *testing.T) {
	unit, err := BuildSystemdUnit("/usr/local/bin/networkhelper-core", "/var/lib/nh", "127.0.0.1:35566", "/run/networkhelper-core/core.sock")
	if err != nil {
		t.Fatalf("BuildSystemdUnit failed: %v", err)
	}
	for _, want := range []string{
		"ExecStart=",
		"--mode service",
		"Restart=on-failure",
		"RuntimeDirectory=networkhelper-core",
		"RuntimeDirectoryMode=0750",
		"UMask=0077",
	} {
		if !strings.Contains(unit, want) {
			t.Fatalf("expected %q in systemd unit:\n%s", want, unit)
		}
	}

	plist, err := BuildLaunchdPlist("/usr/local/bin/networkhelper-core", "/Library/Application Support/nh", "127.0.0.1:35566", "/var/run/networkhelper-core/core.sock")
	if err != nil {
		t.Fatalf("BuildLaunchdPlist failed: %v", err)
	}
	for _, want := range []string{
		"org.networkhelper.core",
		"<true/>",
		"<key>Umask</key>",
		"<key>ExitTimeOut</key>",
	} {
		if !strings.Contains(plist, want) {
			t.Fatalf("expected %q in launchd plist:\n%s", want, plist)
		}
	}
}

func TestBuildServiceDefinitionsRejectInjectionAndEscape(t *testing.T) {
	if _, err := BuildSystemdUnit("/usr/bin/core\nExecStartPost=/bin/sh", "/var/lib/nh", "127.0.0.1:35566", ""); err == nil {
		t.Fatalf("expected newline injection in systemd binary path to fail")
	}
	if _, err := BuildLaunchdPlist("/usr/bin/core", "/tmp/bad\npath", "127.0.0.1:35566", ""); err == nil {
		t.Fatalf("expected newline injection in launchd dataDir to fail")
	}

	// Verify systemd '%' specifier AND '$' environment variable escaping.
	unit, err := BuildSystemdUnit("/opt/100%/$HOME/core", "/var/lib/nh%i/$USER", "127.0.0.1:35566", "")
	if err != nil {
		t.Fatalf("unexpected error escaping %% and $: %v", err)
	}
	if !strings.Contains(unit, "100%%") || !strings.Contains(unit, "nh%%i") {
		t.Fatalf("expected %% to be escaped as %%%% in systemd unit:\n%s", unit)
	}
	if !strings.Contains(unit, "$$HOME") || !strings.Contains(unit, "$$USER") {
		t.Fatalf("expected $ to be escaped as $$ in systemd unit:\n%s", unit)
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

func TestValidateServiceArgRejectsAllC0AndDELControlBytes(t *testing.T) {
	for b := 0; b < 0x20; b++ {
		val := "/opt/nh/" + string([]byte{byte(b)}) + "/core"
		if err := ValidateServiceArg("test", val); err == nil {
			t.Fatalf("expected C0 control byte 0x%02x to be rejected", b)
		}
	}
	if err := ValidateServiceArg("test", "/opt/nh/\x7f/core"); err == nil {
		t.Fatalf("expected DEL byte 0x7f to be rejected")
	}
	// Valid printable ASCII and UTF-8 paths pass.
	for _, ok := range []string{`/usr/local/bin/networkhelper-core`, `/Library/Application Support/NetworkHelper/核心`} {
		if err := ValidateServiceArg("test", ok); err != nil {
			t.Fatalf("expected valid path %q to pass, got: %v", ok, err)
		}
	}
}
