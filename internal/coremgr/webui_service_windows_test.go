//go:build windows

package coremgr

import (
	"context"
	"strings"
	"testing"
)

func TestWindowsWebUITaskXMLAndDesktopConflictHint(t *testing.T) {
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
		t.Fatalf("expected non-loopback listen to be rejected")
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
