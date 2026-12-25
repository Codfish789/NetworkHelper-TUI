package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAPIv1Phase1StructSync(t *testing.T) {
	rawHealth := `{"ruleId":"rule-gh","domain":"github.com","ip":"140.82.121.4","port":443,"healthy":true,"latencyMs":12.5}`
	var hi HealthCheckItem
	if err := json.Unmarshal([]byte(rawHealth), &hi); err != nil {
		t.Fatalf("unmarshal HealthCheckItem: %v", err)
	}
	if hi.RuleID != "rule-gh" || hi.Domain != "github.com" {
		t.Fatalf("unexpected HealthCheckItem: %+v", hi)
	}

	rawProxy := `{"enabled":true,"listen":"127.0.0.1:443","httpListen":"127.0.0.1:80","sniMode":"passthrough","caDir":"ca","nssUser":"alice","nssDataHome":"/home/alice/.pki","insecureUpstream":true}`
	var pc ProxyConfig
	if err := json.Unmarshal([]byte(rawProxy), &pc); err != nil {
		t.Fatalf("unmarshal ProxyConfig: %v", err)
	}
	if pc.CADir != "ca" || pc.NSSUser != "alice" || pc.NSSDataHome != "/home/alice/.pki" || !pc.InsecureUpstream || pc.SNIMode != "passthrough" {
		t.Fatalf("unexpected ProxyConfig: %+v", pc)
	}
}

func TestAPIv1Phase2StructSyncAndDiagnoseDomain(t *testing.T) {
	tlsCheck := true
	rawRule := `{"id":"gh-wild","name":"GitHub Wildcard","group":"Dev","enabled":true,"domains":["github.com","*.github.com"],"sniMode":"passthrough","mode":"sni_guard","preferFamily":"ipv4","tlsCheck":true,"cdnProvider":"fastly","customSni":"cdn.example.com","excludeDomains":["status.github.com"]}`
	var r Rule
	if err := json.Unmarshal([]byte(rawRule), &r); err != nil {
		t.Fatalf("unmarshal Rule: %v", err)
	}
	if r.SNIMode != "passthrough" || r.Mode != "sni_guard" || r.PreferFamily != "ipv4" || r.TLSCheck == nil || *r.TLSCheck != tlsCheck || r.CDNProvider != "fastly" || r.CustomSNI != "cdn.example.com" || len(r.ExcludeDomains) != 1 || r.ExcludeDomains[0] != "status.github.com" {
		t.Fatalf("unexpected Phase-2 Rule: %+v", r)
	}

	var rp RulePatch
	if err := json.Unmarshal([]byte(rawRule), &rp); err != nil {
		t.Fatalf("unmarshal RulePatch: %v", err)
	}
	if rp.SNIMode == nil || *rp.SNIMode != "passthrough" || rp.Mode == nil || *rp.Mode != "sni_guard" || rp.PreferFamily == nil || *rp.PreferFamily != "ipv4" || rp.TLSCheck == nil || !*rp.TLSCheck || rp.CDNProvider == nil || *rp.CDNProvider != "fastly" || rp.CustomSNI == nil || *rp.CustomSNI != "cdn.example.com" || rp.ExcludeDomains == nil || len(*rp.ExcludeDomains) != 1 {
		t.Fatalf("unexpected Phase-2 RulePatch: %+v", rp)
	}

	rawCand := `{"ip":"104.16.1.1","family":"ipv4","source":"cloudflare","tcpReachable":true,"tcpLatencyMs":21.5,"jitterMs":1.2,"tcpSuccesses":3,"tcpAttempts":3,"packetLoss":0.0,"httpStatus":204,"score":95.1}`
	var cm CandidateMetric
	if err := json.Unmarshal([]byte(rawCand), &cm); err != nil {
		t.Fatalf("unmarshal CandidateMetric: %v", err)
	}
	if cm.TCPSuccesses != 3 || cm.TCPAttempts != 3 || cm.PacketLoss != 0.0 || cm.HTTPStatus != 204 {
		t.Fatalf("unexpected Phase-2 CandidateMetric: %+v", cm)
	}

	var gotReq DomainDiagnoseRequest
	var gotHeader string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/diagnostics/domain" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		gotHeader = r.Header.Get("X-NH-Control")
		if err := json.NewDecoder(r.Body).Decode(&gotReq); err != nil {
			t.Errorf("decode request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(DomainDiagnoseReport{
			Domain:            "github.com",
			MatchedRuleID:     "github",
			MatchedRuleName:   "GitHub",
			EffectiveMode:     "combined",
			EffectiveSNIMode:  "passthrough",
			HostsMappedIP:     "127.0.0.1",
			ResolvedIPs:       []string{"140.82.121.4"},
			SelectedIP:        "140.82.121.4",
			TCPLatencyMs:      38.4,
			HTTPStatus:        200,
			Verdict:           "sni_blocked",
			RecommendedAction: "use_passthrough",
			Summary:           "Direct TLS blocked by SNI reset; passthrough fragmentation succeeded.",
			DurationMs:        412,
			Strategies: []DomainStrategyCheck{
				{Strategy: "real", OK: false, ErrorKind: "reset", Error: "connection reset by peer"},
				{Strategy: "passthrough", OK: true, LatencyMs: 52.1},
			},
		})
	}))
	defer srv.Close()

	cli := New(Config{HTTPURL: srv.URL})
	defer cli.Close()
	rep, err := cli.DiagnoseDomain(context.Background(), DomainDiagnoseRequest{Domain: "github.com", Fresh: true})
	if err != nil {
		t.Fatalf("DiagnoseDomain: %v", err)
	}
	if gotHeader != "1" || gotReq.Domain != "github.com" || !gotReq.Fresh {
		t.Fatalf("unexpected diagnose request: header=%q req=%+v", gotHeader, gotReq)
	}
	if rep.Verdict != "sni_blocked" || rep.RecommendedAction != "use_passthrough" || rep.HTTPStatus != 200 || len(rep.Strategies) != 2 || !rep.Strategies[1].OK {
		t.Fatalf("unexpected DomainDiagnoseReport: %+v", rep)
	}
}

func TestAPIv1Phase3StructSyncAndClientMethods(t *testing.T) {
	// 1. Verify ProxyConfig, HostsConfig, HostsPatch, AlertsConfig, AlertsPatch, CoreConfig, ConfigPatchRequest
	rawCfg := `{
		"schemaVersion": 3,
		"language": "en-US",
		"hosts": {"mode":"loopback","loopbackIP":"127.0.0.1","dualStackLoopback":true,"tag":"nh","flushDns":true,"flushTimes":1,"backup":true},
		"proxy": {"enabled":true,"listen":"127.0.0.1:443","httpListen":"127.0.0.1:80","forwardListen":"127.0.0.1:10808","extraPorts":[8443,2053],"blockQuic":true,"sniMode":"passthrough"},
		"alerts": {"enabled":true,"provider":"telegram","url":"https://api.telegram.org","tokenConfigured":true,"chatId":"12345","events":["health_fail","ca_expiring"],"cooldownSec":300}
	}`
	var cc CoreConfig
	if err := json.Unmarshal([]byte(rawCfg), &cc); err != nil {
		t.Fatalf("unmarshal CoreConfig: %v", err)
	}
	if cc.SchemaVersion != 3 || !cc.Hosts.DualStackLoopback || cc.Proxy.ForwardListen != "127.0.0.1:10808" ||
		len(cc.Proxy.ExtraPorts) != 2 || cc.Proxy.ExtraPorts[0] != 8443 || !cc.Proxy.BlockQUIC ||
		!cc.Alerts.Enabled || cc.Alerts.Provider != "telegram" || !cc.Alerts.TokenConfigured ||
		cc.Alerts.ChatID != "12345" || len(cc.Alerts.Events) != 2 || cc.Alerts.CooldownSec != 300 {
		t.Fatalf("unexpected CoreConfig: %+v", cc)
	}

	// Ensure AlertsConfig.Token is never serialized to JSON (`json:"-"`).
	cc.Alerts.Token = "secret-bot-token"
	marshaled, err := json.Marshal(cc.Alerts)
	if err != nil {
		t.Fatalf("marshal AlertsConfig: %v", err)
	}
	if string(marshaled) == "" || json.Valid(marshaled) && (string(marshaled) != "" && (len(marshaled) > 0)) {
		var m map[string]any
		_ = json.Unmarshal(marshaled, &m)
		if _, leaked := m["token"]; leaked {
			t.Fatalf("AlertsConfig.Token must not serialize to JSON: %s", string(marshaled))
		}
	}

	// Verify ConfigPatchRequest + HostsPatch + AlertsPatch JSON marshaling
	fwd := "127.0.0.1:10808"
	extra := []int{8443, 2053}
	blockQuic := true
	dualStack := true
	alEnabled := true
	alProv := "webhook"
	alURL := "https://hooks.example.com/nh"
	alTok := "tok-123"
	alChat := "chat-1"
	alEvents := []string{"health_fail"}
	alCool := 120
	patchReq := ConfigPatchRequest{
		ProxyForwardListen: &fwd,
		ProxyExtraPorts:    &extra,
		ProxyBlockQUIC:     &blockQuic,
		Hosts:              &HostsPatch{DualStackLoopback: &dualStack},
		Alerts: &AlertsPatch{
			Enabled:     &alEnabled,
			Provider:    &alProv,
			URL:         &alURL,
			Token:       &alTok,
			ChatID:      &alChat,
			Events:      &alEvents,
			CooldownSec: &alCool,
		},
	}
	patchBytes, err := json.Marshal(patchReq)
	if err != nil {
		t.Fatalf("marshal ConfigPatchRequest: %v", err)
	}
	var patchMap map[string]any
	if err := json.Unmarshal(patchBytes, &patchMap); err != nil {
		t.Fatalf("unmarshal patchMap: %v", err)
	}
	if patchMap["proxyForwardListen"] != "127.0.0.1:10808" || patchMap["proxyBlockQuic"] != true {
		t.Fatalf("unexpected ConfigPatchRequest JSON: %s", string(patchBytes))
	}
	if hostsMap, ok := patchMap["hosts"].(map[string]any); !ok || hostsMap["dualStackLoopback"] != true {
		t.Fatalf("missing hosts.dualStackLoopback in patch: %s", string(patchBytes))
	}
	if alertsMap, ok := patchMap["alerts"].(map[string]any); !ok || alertsMap["provider"] != "webhook" || alertsMap["token"] != "tok-123" {
		t.Fatalf("missing alerts patch fields: %s", string(patchBytes))
	}

	// 2. Verify ProxyStatus, DNSServerStatus, AlertsStatus, DomainDiagnoseReport.ECHSupported on Snapshot
	rawSnap := `{
		"configVersion": 5,
		"proxy": {
			"running": true,
			"listen": "127.0.0.1:443",
			"httpListen": "127.0.0.1:80",
			"forwardListen": "127.0.0.1:10808",
			"forwardListenError": "",
			"forwardConns": 12,
			"extraPorts": [8443],
			"blockQuic": true,
			"quicBlockedCount": 42,
			"bytesIn": 102400,
			"bytesOut": 204800,
			"sniMode": "passthrough"
		},
		"dnsServer": {
			"running": true,
			"enabled": true,
			"listen": "127.0.0.1:5353",
			"queries": 100,
			"ruleHits": 25,
			"httpsSuppressed": 9
		},
		"alerts": {
			"enabled": true,
			"provider": "gotify",
			"urlConfigured": true,
			"tokenConfigured": true,
			"sentCount": 4,
			"failedCount": 1,
			"lastSentAt": "2026-12-25T12:00:00Z",
			"lastError": ""
		}
	}`
	var snap Snapshot
	if err := json.Unmarshal([]byte(rawSnap), &snap); err != nil {
		t.Fatalf("unmarshal Snapshot: %v", err)
	}
	if snap.Proxy.ForwardListen != "127.0.0.1:10808" || snap.Proxy.ForwardConns != 12 || len(snap.Proxy.ExtraPorts) != 1 ||
		!snap.Proxy.BlockQUIC || snap.Proxy.QUICBlockedCount != 42 || snap.Proxy.BytesIn != 102400 || snap.Proxy.BytesOut != 204800 {
		t.Fatalf("unexpected Phase-3 ProxyStatus: %+v", snap.Proxy)
	}
	if snap.DNSServer.HTTPSSuppressed != 9 {
		t.Fatalf("expected DNSServer.HTTPSSuppressed=9, got %+v", snap.DNSServer)
	}
	if !snap.Alerts.Enabled || snap.Alerts.Provider != "gotify" || !snap.Alerts.URLConfigured || !snap.Alerts.TokenConfigured || snap.Alerts.SentCount != 4 || snap.Alerts.FailedCount != 1 {
		t.Fatalf("unexpected Phase-3 Snapshot.Alerts: %+v", snap.Alerts)
	}

	var diagRep DomainDiagnoseReport
	if err := json.Unmarshal([]byte(`{"domain":"cloudflare.com","echSupported":true,"verdict":"healthy"}`), &diagRep); err != nil {
		t.Fatalf("unmarshal DomainDiagnoseReport: %v", err)
	}
	if !diagRep.ECHSupported {
		t.Fatalf("expected DomainDiagnoseReport.ECHSupported=true")
	}

	// 3. Exercise all 5 new Phase-3 Client methods against mock Core server
	var statsResetCalled, alertTestCalled bool
	var gotStatsLimit, gotHistoryLimit string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/proxy/stats":
			gotStatsLimit = r.URL.Query().Get("limit")
			_ = json.NewEncoder(w).Encode(ProxyDomainStatsResponse{
				Items: []DomainTrafficStat{
					{
						Host:           "github.com",
						Requests:       15,
						Successes:      14,
						Errors:         1,
						CATrustErrors:  0,
						BytesIn:        4096,
						BytesOut:       81920,
						AvgLatencyMs:   32.5,
						LastLatencyMs:  29.1,
						LastSNIMode:    "passthrough",
						LastUpstreamIP: "140.82.121.4",
						LastStatus:     200,
					},
				},
				TotalBytesIn:  4096,
				TotalBytesOut: 81920,
				SNIHits:       map[string]int64{"passthrough": 15},
			})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/proxy/stats":
			if r.Header.Get("X-NH-Control") != "1" {
				t.Errorf("DELETE /api/v1/proxy/stats missing X-NH-Control header")
			}
			statsResetCalled = true
			_, _ = w.Write([]byte(`{"reset":true}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/diagnostics/history":
			gotHistoryLimit = r.URL.Query().Get("limit")
			_ = json.NewEncoder(w).Encode(DiagnosticsHistoryResponse{
				Points: []ProbeHistoryPoint{
					{
						Kind:         "probe",
						TotalRules:   10,
						OKRules:      9,
						NoCandidate:  1,
						AvgLatencyMs: 28.4,
						AvgSpeedKBps: 5400.5,
						EntryCount:   18,
					},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/ca/firefox-policy":
			_ = json.NewEncoder(w).Encode(FirefoxPolicyResponse{
				PolicyJSON: `{"policies":{"Certificates":{"Install":["/path/ca.pem"]}}}`,
				Paths:      map[string]string{"linux": "/etc/firefox/policies/policies.json"},
				CertPath:   "/path/ca.pem",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/alerts/test":
			if r.Header.Get("X-NH-Control") != "1" {
				t.Errorf("POST /api/v1/alerts/test missing X-NH-Control header")
			}
			alertTestCalled = true
			_ = json.NewEncoder(w).Encode(AlertTestResponse{
				Sent:       true,
				Provider:   "webhook",
				StatusCode: 200,
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cli := New(Config{HTTPURL: srv.URL})
	defer cli.Close()
	ctx := context.Background()

	statsResp, err := cli.ProxyStats(ctx, 25)
	if err != nil {
		t.Fatalf("ProxyStats: %v", err)
	}
	if gotStatsLimit != "25" || len(statsResp.Items) != 1 || statsResp.Items[0].Host != "github.com" || statsResp.TotalBytesOut != 81920 || statsResp.SNIHits["passthrough"] != 15 {
		t.Fatalf("unexpected ProxyStats response: limit=%q resp=%+v", gotStatsLimit, statsResp)
	}

	if err := cli.ResetProxyStats(ctx); err != nil {
		t.Fatalf("ResetProxyStats: %v", err)
	}
	if !statsResetCalled {
		t.Fatalf("expected DELETE /api/v1/proxy/stats to be called")
	}

	histResp, err := cli.DiagnosticsHistory(ctx, 40)
	if err != nil {
		t.Fatalf("DiagnosticsHistory: %v", err)
	}
	if gotHistoryLimit != "40" || len(histResp.Points) != 1 || histResp.Points[0].AvgLatencyMs != 28.4 || histResp.Points[0].AvgSpeedKBps != 5400.5 {
		t.Fatalf("unexpected DiagnosticsHistory response: limit=%q resp=%+v", gotHistoryLimit, histResp)
	}

	ffResp, err := cli.CAFirefoxPolicy(ctx)
	if err != nil {
		t.Fatalf("CAFirefoxPolicy: %v", err)
	}
	if ffResp.CertPath != "/path/ca.pem" || ffResp.Paths["linux"] == "" || ffResp.PolicyJSON == "" {
		t.Fatalf("unexpected CAFirefoxPolicy response: %+v", ffResp)
	}

	alResp, err := cli.TestAlerts(ctx)
	if err != nil {
		t.Fatalf("TestAlerts: %v", err)
	}
	if !alertTestCalled || !alResp.Sent || alResp.Provider != "webhook" || alResp.StatusCode != 200 {
		t.Fatalf("unexpected TestAlerts response: %+v", alResp)
	}
}
