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
		t.Fatalf("expected BuildWebUISystemdUnit to reject non-loopback listen")
	}
	if _, err := BuildWebUILaunchdPlist("/usr/local/bin/nhctl", "0.0.0.0:35567", "/var/lib/networkhelper"); err == nil {
		t.Fatalf("expected BuildWebUILaunchdPlist to reject non-loopback listen")
	}
}
