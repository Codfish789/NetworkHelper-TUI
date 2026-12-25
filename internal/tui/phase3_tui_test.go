package tui

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Codfish789/NetworkHelper-TUI/internal/client"
	"github.com/Codfish789/NetworkHelper-TUI/internal/coremgr"
	"github.com/Codfish789/NetworkHelper-TUI/internal/i18n"
)

func TestPhase3TUILocalDNSWebUIServiceTrafficAndAlerts(t *testing.T) {
	origStatus := tuiWebUIStatusServiceFn
	origInstall := tuiWebUIInstallServiceFn
	origUninstall := tuiWebUIUninstallServiceFn
	origRestart := tuiWebUIRestartServiceFn
	defer func() {
		tuiWebUIStatusServiceFn = origStatus
		tuiWebUIInstallServiceFn = origInstall
		tuiWebUIUninstallServiceFn = origUninstall
		tuiWebUIRestartServiceFn = origRestart
	}()

	var svcInstalled, svcRunning, svcRestarted bool
	tuiWebUIStatusServiceFn = func(ctx context.Context) coremgr.ServiceStatus {
		return coremgr.ServiceStatus{Platform: "linux", Manager: "systemd", Installed: svcInstalled, Running: svcRunning, Detail: "mock"}
	}
	tuiWebUIInstallServiceFn = func(ctx context.Context, opts coremgr.WebUIServiceOptions) (coremgr.ServiceStatus, error) {
		svcInstalled = true
		svcRunning = true
		return coremgr.ServiceStatus{Platform: "linux", Manager: "systemd", Installed: true, Running: true, UnitPath: "/etc/systemd/system/networkhelper-webui.service"}, nil
	}
	tuiWebUIUninstallServiceFn = func(ctx context.Context) (coremgr.ServiceStatus, error) {
		svcInstalled = false
		svcRunning = false
		return coremgr.ServiceStatus{Platform: "linux", Manager: "systemd", Installed: false, Running: false}, nil
	}
	tuiWebUIRestartServiceFn = func(ctx context.Context) (coremgr.ServiceStatus, error) {
		svcRestarted = true
		return coremgr.ServiceStatus{Platform: "linux", Manager: "systemd", Installed: svcInstalled, Running: true}, nil
	}

	var mu sync.Mutex
	dnsEnabled := false
	dnsListen := "127.0.0.1:5353"
	alertsEnabled := false
	var trafficReset bool
	var alertsTested bool

	mockCore := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/snapshot":
			_ = json.NewEncoder(w).Encode(client.Snapshot{
				ConfigVersion: 5,
				Info:          client.CoreInfo{Version: "1.7.0", OS: "linux", Arch: "amd64", Mode: "user"},
				Hosts:         client.HostsStatus{Path: "/etc/hosts", Mode: "ip", Writable: true},
				DNSServer:     client.DNSServerStatus{Enabled: dnsEnabled, Running: dnsEnabled, Listen: dnsListen, Queries: 42, RuleHits: 7, HTTPSSuppressed: 3},
				Alerts:        client.AlertsStatus{Enabled: alertsEnabled, Provider: "webhook", URLConfigured: true, TokenConfigured: true, SentCount: 2, FailedCount: 0},
				Config:        map[string]any{"dnsServer": map[string]any{"enabled": dnsEnabled, "listen": dnsListen}},
			})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/config":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if ds, ok := body["dnsServer"].(map[string]any); ok {
				if en, ok := ds["enabled"].(bool); ok {
					dnsEnabled = en
				}
				if l, ok := ds["listen"].(string); ok {
					dnsListen = l
				}
			}
			if al, ok := body["alerts"].(map[string]any); ok {
				if en, ok := al["enabled"].(bool); ok {
					alertsEnabled = en
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"version": 6})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/proxy/stats":
			items := []client.DomainTrafficStat{
				{Host: "api.github.com", Requests: 14, Errors: 1, CATrustErrors: 0, BytesIn: 8192, BytesOut: 1024, AvgLatencyMs: 18.2, LastSNIMode: "passthrough", LastUpstreamIP: "140.82.121.6"},
			}
			if trafficReset {
				items = nil
			}
			_ = json.NewEncoder(w).Encode(client.ProxyDomainStatsResponse{
				Items:         items,
				TotalBytesIn:  8192,
				TotalBytesOut: 1024,
				SNIHits:       map[string]int64{"passthrough": 14},
			})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/proxy/stats":
			trafficReset = true
			_ = json.NewEncoder(w).Encode(map[string]any{"reset": true})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/alerts/test":
			alertsTested = true
			_ = json.NewEncoder(w).Encode(client.AlertTestResponse{Sent: true, Provider: "webhook", StatusCode: 204})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockCore.Close()

	// Scripted session:
	// n (Local DNS) -> 1 (toggle on) -> 2 + 0.0.0.0:53 (reject non-loopback) -> 2 + 127.0.0.1:5354 -> b
	// w (WebUI) -> s (WebUI service) -> 1 (install) -> 3 (restart) -> 2 (uninstall) -> b
	// t (Traffic stats) -> c (reset) -> b
	// e (Alerts) -> 1 (send test alert) -> 2 (toggle enabled) -> b
	// q (quit)
	script := strings.Join([]string{
		"n", "1", "2", "0.0.0.0:53", "2", "127.0.0.1:5354", "b",
		"w", "s", "1", "3", "2", "b",
		"t", "c", "b",
		"e", "1", "2", "b",
		"q",
	}, "\n") + "\n"

	cli := client.New(client.Config{HTTPURL: mockCore.URL})
	defer cli.Close()
	var out bytes.Buffer
	app := New(Options{
		In:          strings.NewReader(script),
		Out:         &out,
		Client:      cli,
		Lang:        i18n.EN,
		WebUIListen: "127.0.0.1:0",
	})
	if err := app.Run(context.Background()); err != nil {
		t.Fatalf("Phase-3 TUI session failed: %v", err)
	}

	mu.Lock()
	gotDNSEnabled := dnsEnabled
	gotDNSListen := dnsListen
	gotAlertsEnabled := alertsEnabled
	gotTrafficReset := trafficReset
	gotAlertsTested := alertsTested
	mu.Unlock()

	if !gotDNSEnabled || gotDNSListen != "127.0.0.1:5354" {
		t.Fatalf("expected Local DNS enabled=true listen=127.0.0.1:5354, got enabled=%v listen=%q", gotDNSEnabled, gotDNSListen)
	}
	if !svcRestarted || svcInstalled {
		t.Fatalf("expected WebUI service installed -> restarted -> uninstalled, got restarted=%v installed=%v", svcRestarted, svcInstalled)
	}
	if !gotTrafficReset {
		t.Fatalf("expected proxy traffic stats reset via DELETE /api/v1/proxy/stats")
	}
	if !gotAlertsTested || !gotAlertsEnabled {
		t.Fatalf("expected alerts tested & enabled, got tested=%v enabled=%v", gotAlertsTested, gotAlertsEnabled)
	}
	rendered := out.String()
	for _, want := range []string{"api.github.com", "HTTP 204", "127.0.0.1:5354", "WebUI OS service restarted"} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("expected TUI output to contain %q:\n%s", want, rendered)
		}
	}
}
