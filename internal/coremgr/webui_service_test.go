package coremgr

import (
	"strings"
	"testing"
)

func TestWebUIServiceDescriptorsAndLoopbackValidation(t *testing.T) {
	for _, okAddr := range []string{"127.0.0.1:35567", "[::1]:35567", "localhost:8080"} {
		if err := ValidateLoopbackListen(okAddr); err != nil {
			t.Errorf("ValidateLoopbackListen(%q) failed: %v", okAddr, err)
		}
	}
	for _, badAddr := range []string{"0.0.0.0:35567", "192.168.1.5:35567", "example.com:80", "127.0.0.1", "127.0.0.1:99999"} {
		if err := ValidateLoopbackListen(badAddr); err == nil {
			t.Errorf("expected ValidateLoopbackListen(%q) to fail", badAddr)
		}
	}

	// Empty listen must NOT bake --webui-listen into the service descriptor so webui.json governs listen/allowLan.
	unitDefault, err := BuildWebUISystemdUnit("/usr/local/bin/nhctl", "", "/var/lib/networkhelper")
	if err != nil {
		t.Fatalf("BuildWebUISystemdUnit(empty listen): %v", err)
	}
	if strings.Contains(unitDefault, "--webui-listen") {
		t.Fatalf("expected systemd unit without explicit listen to omit --webui-listen:\n%s", unitDefault)
	}
	for _, want := range []string{`"/usr/local/bin/nhctl"`, `--data-dir "/var/lib/networkhelper"`, " webui", "NoNewPrivileges=true"} {
		if !strings.Contains(unitDefault, want) {
			t.Fatalf("expected %q in default systemd unit:\n%s", want, unitDefault)
		}
	}

	plistDefault, err := BuildWebUILaunchdPlist("/usr/local/bin/nhctl", "", "/var/lib/networkhelper")
	if err != nil {
		t.Fatalf("BuildWebUILaunchdPlist(empty listen): %v", err)
	}
	if strings.Contains(plistDefault, "--webui-listen") {
		t.Fatalf("expected launchd plist without explicit listen to omit --webui-listen:\n%s", plistDefault)
	}
	if !strings.Contains(plistDefault, "<string>webui</string>") {
		t.Fatalf("expected webui subcommand in default launchd plist:\n%s", plistDefault)
	}

	unit, err := BuildWebUISystemdUnit("/usr/local/bin/nhctl", "127.0.0.1:35568", "/var/lib/networkhelper")
	if err != nil {
		t.Fatalf("BuildWebUISystemdUnit: %v", err)
	}
	for _, want := range []string{`"/usr/local/bin/nhctl"`, `--webui-listen "127.0.0.1:35568"`, `--data-dir "/var/lib/networkhelper"`, " webui", "NoNewPrivileges=true"} {
		if !strings.Contains(unit, want) {
			t.Fatalf("expected %q in systemd unit:\n%s", want, unit)
		}
	}

	plist, err := BuildWebUILaunchdPlist("/usr/local/bin/nhctl", "127.0.0.1:35568", "/var/lib/networkhelper")
	if err != nil {
		t.Fatalf("BuildWebUILaunchdPlist: %v", err)
	}
	for _, want := range []string{"org.networkhelper.webui", "--webui-listen", "127.0.0.1:35568", "<string>webui</string>"} {
		if !strings.Contains(plist, want) {
			t.Fatalf("expected %q in launchd plist:\n%s", want, plist)
		}
	}

	if _, err := BuildWebUISystemdUnit("/usr/local/bin/nhctl", "0.0.0.0:35567", "/var/lib/networkhelper"); err == nil {
		t.Fatalf("expected BuildWebUISystemdUnit to reject non-loopback listen without AllowLAN")
	}
	if _, err := BuildWebUILaunchdPlist("/usr/local/bin/nhctl", "0.0.0.0:35567", "/var/lib/networkhelper"); err == nil {
		t.Fatalf("expected BuildWebUILaunchdPlist to reject non-loopback listen without AllowLAN")
	}

	// Non-loopback listen IS allowed when AllowLAN is explicitly enabled (with optional TrustProxy and TokenFile).
	unitLAN, err := BuildWebUISystemdUnitWithOptions(WebUIServiceOptions{
		NhctlBinary: "/usr/local/bin/nhctl",
		Listen:      "0.0.0.0:35567",
		DataDir:     "/var/lib/networkhelper",
		AllowLAN:    true,
		TrustProxy:  true,
		TokenFile:   "/etc/networkhelper/webui.token",
	})
	if err != nil {
		t.Fatalf("BuildWebUISystemdUnitWithOptions(LAN): %v", err)
	}
	for _, want := range []string{
		`--webui-listen "0.0.0.0:35567"`,
		"--allow-lan",
		"--webui-trust-proxy",
		`--webui-token-file "/etc/networkhelper/webui.token"`,
		`--data-dir "/var/lib/networkhelper"`,
		" webui",
	} {
		if !strings.Contains(unitLAN, want) {
			t.Fatalf("expected %q in LAN systemd unit:\n%s", want, unitLAN)
		}
	}

	plistLAN, err := BuildWebUILaunchdPlistWithOptions(WebUIServiceOptions{
		NhctlBinary: "/usr/local/bin/nhctl",
		Listen:      "[::]:35567",
		DataDir:     "/var/lib/networkhelper",
		AllowLAN:    true,
		TrustProxy:  true,
		TokenFile:   "/etc/networkhelper/webui.token",
	})
	if err != nil {
		t.Fatalf("BuildWebUILaunchdPlistWithOptions(LAN): %v", err)
	}
	for _, want := range []string{
		"<string>--webui-listen</string>",
		"<string>[::]:35567</string>",
		"<string>--allow-lan</string>",
		"<string>--webui-trust-proxy</string>",
		"<string>--webui-token-file</string>",
		"<string>/etc/networkhelper/webui.token</string>",
	} {
		if !strings.Contains(plistLAN, want) {
			t.Fatalf("expected %q in LAN launchd plist:\n%s", want, plistLAN)
		}
	}

	// Reserved proxy ports 80/443 are rejected even with AllowLAN.
	for _, badPort := range []string{"127.0.0.1:443", "0.0.0.0:80", "example.com:35567"} {
		if err := ValidateWebUIServiceListen(badPort, true); err == nil {
			t.Fatalf("expected ValidateWebUIServiceListen(%q, true) to fail", badPort)
		}
	}
}
