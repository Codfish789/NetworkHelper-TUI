//go:build windows

package coremgr

import (
	"context"
	"strings"
	"testing"
)

func TestWindowsWebUITaskXMLAndDesktopConflictHint(t *testing.T) {
	// Empty listen omits --webui-listen so webui.json governs bind/allowLan settings.
	xmlDefault, err := BuildWebUIWindowsTaskXML(WebUIServiceOptions{
		NhctlBinary: `C:\Program Files\NetworkHelper\nhctl.exe`,
		DataDir:     `C:\ProgramData\NetworkHelper\core`,
	})
	if err != nil {
		t.Fatalf("BuildWebUIWindowsTaskXML(empty listen): %v", err)
	}
	if strings.Contains(xmlDefault, "--webui-listen") {
		t.Fatalf("expected Windows task XML without explicit listen to omit --webui-listen:\n%s", xmlDefault)
	}
	for _, want := range []string{
		`&quot;C:\Program Files\NetworkHelper\nhctl.exe&quot;`,
		`--data-dir &#34;C:\ProgramData\NetworkHelper\core&#34;`,
		`webui`,
	} {
		if !strings.Contains(xmlDefault, want) {
			t.Fatalf("expected %q in default WebUI task XML:\n%s", want, xmlDefault)
		}
	}

	xmlDoc, err := BuildWebUIWindowsTaskXML(WebUIServiceOptions{
		NhctlBinary: `C:\Program Files\NetworkHelper\nhctl.exe`,
		Listen:      "127.0.0.1:35568",
		DataDir:     `C:\ProgramData\NetworkHelper\core`,
	})
	if err != nil {
		t.Fatalf("BuildWebUIWindowsTaskXML: %v", err)
	}
	for _, want := range []string{
		`&quot;C:\Program Files\NetworkHelper\nhctl.exe&quot;`,
		`--webui-listen &#34;127.0.0.1:35568&#34;`,
		`webui`,
	} {
		if !strings.Contains(xmlDoc, want) {
			t.Fatalf("expected %q in WebUI task XML:\n%s", want, xmlDoc)
		}
	}
	if _, err := BuildWebUIWindowsTaskXML(WebUIServiceOptions{
		NhctlBinary: `C:\Program Files\NetworkHelper\nhctl.exe`,
		Listen:      "0.0.0.0:35567",
	}); err == nil {
		t.Fatalf("expected non-loopback listen to be rejected without AllowLAN")
	}

	xmlLAN, err := BuildWebUIWindowsTaskXML(WebUIServiceOptions{
		NhctlBinary: `C:\Program Files\NetworkHelper\nhctl.exe`,
		Listen:      "0.0.0.0:35567",
		DataDir:     `C:\ProgramData\NetworkHelper\core`,
		AllowLAN:    true,
		TrustProxy:  true,
		TokenFile:   `C:\ProgramData\NetworkHelper\core\webui.token`,
	})
	if err != nil {
		t.Fatalf("BuildWebUIWindowsTaskXML(LAN): %v", err)
	}
	for _, want := range []string{
		`--webui-listen &#34;0.0.0.0:35567&#34;`,
		`--allow-lan`,
		`--webui-trust-proxy`,
		`--webui-token-file &#34;C:\ProgramData\NetworkHelper\core\webui.token&#34;`,
		`webui`,
	} {
		if !strings.Contains(xmlLAN, want) {
			t.Fatalf("expected %q in LAN WebUI task XML:\n%s", want, xmlLAN)
		}
	}

	origDetect := detectDesktopServiceFn
	defer func() { detectDesktopServiceFn = origDetect }()
	detectDesktopServiceFn = func(context.Context) bool { return true }

	st := StatusService(context.Background())
	if !strings.Contains(st.Warning, "NetworkHelperService") {
		t.Fatalf("expected non-blocking NetworkHelperService warning in status, got %+v", st)
	}
	if err := platformInstallService(context.Background(), LaunchOptions{
		CoreBinary: `C:\Program Files\NetworkHelper\networkhelper-core.exe`,
		DataDir:    `C:\ProgramData\NetworkHelper\core`,
	}); err == nil || !strings.Contains(err.Error(), "NetworkHelperService") {
		t.Fatalf("expected NetworkHelperService conflict error on install, got %v", err)
	}
}
