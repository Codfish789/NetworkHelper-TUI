package client

import (
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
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

func parseCoreStructJSONTags(t *testing.T, typesPath string) map[string]map[string]string {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, typesPath, nil, 0)
	if err != nil {
		t.Fatalf("parse Core types.go (%s): %v", typesPath, err)
	}
	out := map[string]map[string]string{}
	for _, decl := range file.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok || gd.Tok != token.TYPE {
			continue
		}
		for _, spec := range gd.Specs {
			ts, ok := spec.(*ast.TypeSpec)
			if !ok {
				continue
			}
			st, ok := ts.Type.(*ast.StructType)
			if !ok {
				continue
			}
			fields := map[string]string{}
			for _, f := range st.Fields.List {
				tagVal := ""
				if f.Tag != nil {
					rawTag, uerr := strconv.Unquote(f.Tag.Value)
					if uerr == nil {
						tagVal = reflect.StructTag(rawTag).Get("json")
					}
				}
				for _, name := range f.Names {
					if name.IsExported() {
						fields[name.Name] = tagVal
					}
				}
			}
			out[ts.Name.Name] = fields
		}
	}
	return out
}

func assertStructMatchesCoreTags(t *testing.T, coreStructs map[string]map[string]string, coreName string, tuiSample any) {
	t.Helper()
	coreFields, ok := coreStructs[coreName]
	if !ok {
		t.Fatalf("Core pkg/api/v1/types.go missing struct %s", coreName)
	}
	rt := reflect.TypeOf(tuiSample)
	if rt.Kind() == reflect.Pointer {
		rt = rt.Elem()
	}
	tuiFields := map[string]string{}
	for i := 0; i < rt.NumField(); i++ {
		sf := rt.Field(i)
		if !sf.IsExported() {
			continue
		}
		tuiFields[sf.Name] = sf.Tag.Get("json")
	}
	for fname, ctag := range coreFields {
		ttag, exists := tuiFields[fname]
		if !exists {
			t.Errorf("TUI %s missing Core field %s (json:%q)", rt.Name(), fname, ctag)
			continue
		}
		if ttag != ctag {
			t.Errorf("TUI %s.%s json tag mismatch: got %q, Core has %q", rt.Name(), fname, ttag, ctag)
		}
	}
	for fname, ttag := range tuiFields {
		if _, exists := coreFields[fname]; !exists {
			t.Errorf("TUI %s has extra field %s (json:%q) not in Core %s", rt.Name(), fname, ttag, coreName)
		}
	}
}

func TestAPIv1Phase4StructSyncAndClientMethods(t *testing.T) {
	// 1. 100% reflection/AST field-tag match against ../NetworkHelper-Core/pkg/api/v1/types.go
	coreTypesCandidates := []string{
		filepath.Join("..", "..", "..", "NetworkHelper-Core", "pkg", "api", "v1", "types.go"),
		filepath.Join("..", "NetworkHelper-Core", "pkg", "api", "v1", "types.go"),
	}
	coreTypesPath := ""
	for _, cand := range coreTypesCandidates {
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			coreTypesPath = cand
			break
		}
	}
	if coreTypesPath != "" {
		coreStructs := parseCoreStructJSONTags(t, coreTypesPath)
		assertStructMatchesCoreTags(t, coreStructs, "DNSServerConfig", DNSServerConfig{})
		assertStructMatchesCoreTags(t, coreStructs, "DNSServerPatch", DNSServerPatch{})
		assertStructMatchesCoreTags(t, coreStructs, "DNSServerStatus", DNSServerStatus{})
		assertStructMatchesCoreTags(t, coreStructs, "SystemDNSResult", SystemDNSResult{})
		assertStructMatchesCoreTags(t, coreStructs, "CAStatus", CAStatus{})
		assertStructMatchesCoreTags(t, coreStructs, "FirefoxPolicyResponse", FirefoxPolicyResponse{})
		assertStructMatchesCoreTags(t, coreStructs, "FirefoxPolicyApplyResponse", FirefoxPolicyApplyResponse{})
		assertStructMatchesCoreTags(t, coreStructs, "DomainStrategyCheck", DomainStrategyCheck{})
		assertStructMatchesCoreTags(t, coreStructs, "DomainDiagnoseReport", DomainDiagnoseReport{})
	} else {
		t.Log("sibling NetworkHelper-Core/pkg/api/v1/types.go not present; running standalone reflection & JSON contract assertions")
	}

	// 2. JSON round-trip verification for Phase-4 structs (independent of sibling checkout)
	rawCfg := `{
		"dnsServer": {
			"enabled": true,
			"listen": "127.0.0.1:53",
			"autoConfigureSystemDns": true,
			"allowPrivateForward": true,
			"privateDomains": ["local", "lan", "corp"]
		},
		"proxy": {
			"enabled": true,
			"listen": "127.0.0.1:443",
			"httpListen": "127.0.0.1:80",
			"sniMode": "ech"
		}
	}`
	var cc CoreConfig
	if err := json.Unmarshal([]byte(rawCfg), &cc); err != nil {
		t.Fatalf("unmarshal Phase-4 CoreConfig: %v", err)
	}
	if !cc.DNSServer.AutoConfigureSystemDNS || !cc.DNSServer.AllowPrivateForward || len(cc.DNSServer.PrivateDomains) != 3 || cc.Proxy.SNIMode != "ech" {
		t.Fatalf("unexpected Phase-4 CoreConfig: dns=%+v proxy=%+v", cc.DNSServer, cc.Proxy)
	}

	autoSys := true
	allowPriv := false
	privDoms := []string{"local", "internal"}
	patchBytes, err := json.Marshal(ConfigPatchRequest{
		DNSServer: &DNSServerPatch{
			AutoConfigureSystemDNS: &autoSys,
			AllowPrivateForward:    &allowPriv,
			PrivateDomains:         &privDoms,
		},
	})
	if err != nil {
		t.Fatalf("marshal Phase-4 ConfigPatchRequest: %v", err)
	}
	var patchMap map[string]any
	if err := json.Unmarshal(patchBytes, &patchMap); err != nil {
		t.Fatalf("unmarshal patchMap: %v", err)
	}
	dnsMap, _ := patchMap["dnsServer"].(map[string]any)
	if dnsMap == nil || dnsMap["autoConfigureSystemDns"] != true || dnsMap["allowPrivateForward"] != false {
		t.Fatalf("unexpected DNSServerPatch JSON: %s", string(patchBytes))
	}

	rawSnap := `{
		"dnsServer": {
			"running": true,
			"enabled": true,
			"listen": "127.0.0.1:53",
			"autoConfigureSystemDns": true,
			"allowPrivateForward": true,
			"privateDomains": ["local", "lan"],
			"systemDnsActive": true,
			"systemDnsInterfaces": ["Wi-Fi", "Ethernet"],
			"systemDnsError": "",
			"queries": 250,
			"ruleHits": 80,
			"httpsSuppressed": 14,
			"privateForwarded": 19
		},
		"ca": {
			"caDir": "/var/lib/nh/ca",
			"certPath": "/var/lib/nh/ca/root.pem",
			"keyPath": "/var/lib/nh/ca/root.key",
			"bundlePath": "/var/lib/nh/ca/ca-bundle.pem",
			"exists": true,
			"valid": true,
			"permissionsSafe": true,
			"systemTrusted": true,
			"firefoxPolicyInstalled": true,
			"firefoxPolicyPath": "/etc/firefox/policies/policies.json"
		}
	}`
	var snap Snapshot
	if err := json.Unmarshal([]byte(rawSnap), &snap); err != nil {
		t.Fatalf("unmarshal Phase-4 Snapshot: %v", err)
	}
	if !snap.DNSServer.AutoConfigureSystemDNS || !snap.DNSServer.AllowPrivateForward || !snap.DNSServer.SystemDNSActive ||
		len(snap.DNSServer.SystemDNSInterfaces) != 2 || snap.DNSServer.PrivateForwarded != 19 || len(snap.DNSServer.PrivateDomains) != 2 {
		t.Fatalf("unexpected Phase-4 DNSServerStatus: %+v", snap.DNSServer)
	}
	if snap.CA.BundlePath != "/var/lib/nh/ca/ca-bundle.pem" || !snap.CA.FirefoxPolicyInstalled || snap.CA.FirefoxPolicyPath != "/etc/firefox/policies/policies.json" {
		t.Fatalf("unexpected Phase-4 CAStatus: %+v", snap.CA)
	}

	// 3. Exercise all 5 new Phase-4 Client methods against isolated httptest server
	var applySysDNSCalled, restoreSysDNSCalled, bundleCalled, ffApplyCalled, ffRemoveCalled bool
	var bundleAccept string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/dns/system/apply":
			if r.Header.Get("X-NH-Control") != "1" {
				t.Errorf("POST /api/v1/dns/system/apply missing X-NH-Control")
			}
			applySysDNSCalled = true
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(SystemDNSResult{
				Applied:         true,
				Active:          true,
				Interfaces:      []string{"Wi-Fi"},
				OriginalServers: []string{"192.168.1.1"},
				BackupPath:      "/var/lib/nh/sysdns_backup.json",
				Message:         "system DNS switched to 127.0.0.1",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/dns/system/restore":
			if r.Header.Get("X-NH-Control") != "1" {
				t.Errorf("POST /api/v1/dns/system/restore missing X-NH-Control")
			}
			restoreSysDNSCalled = true
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(SystemDNSResult{
				Restored:   true,
				Active:     false,
				Interfaces: []string{"Wi-Fi"},
				Message:    "system DNS restored",
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/ca/bundle":
			bundleCalled = true
			bundleAccept = r.Header.Get("Accept")
			w.Header().Set("Content-Type", "application/x-pem-file")
			_, _ = w.Write([]byte("-----BEGIN CERTIFICATE-----\nMOCKBUNDLE\n-----END CERTIFICATE-----\n"))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/ca/firefox-policy/apply":
			if r.Header.Get("X-NH-Control") != "1" {
				t.Errorf("POST /api/v1/ca/firefox-policy/apply missing X-NH-Control")
			}
			ffApplyCalled = true
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(FirefoxPolicyApplyResponse{
				Applied:         true,
				Installed:       true,
				Path:            "/etc/firefox/policies/policies.json",
				CertPath:        "/var/lib/nh/ca/root.pem",
				Message:         "Firefox policy installed",
				RestartRequired: true,
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/ca/firefox-policy/remove":
			if r.Header.Get("X-NH-Control") != "1" {
				t.Errorf("POST /api/v1/ca/firefox-policy/remove missing X-NH-Control")
			}
			ffRemoveCalled = true
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(FirefoxPolicyApplyResponse{
				Removed:         true,
				Installed:       false,
				Path:            "/etc/firefox/policies/policies.json",
				Message:         "Firefox policy removed",
				RestartRequired: true,
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cli := New(Config{HTTPURL: srv.URL})
	defer cli.Close()
	ctx := context.Background()

	applyRes, err := cli.ApplySystemDNS(ctx)
	if err != nil {
		t.Fatalf("ApplySystemDNS: %v", err)
	}
	if !applySysDNSCalled || !applyRes.Applied || !applyRes.Active || len(applyRes.Interfaces) != 1 || applyRes.BackupPath == "" {
		t.Fatalf("unexpected ApplySystemDNS response: %+v", applyRes)
	}

	restoreRes, err := cli.RestoreSystemDNS(ctx)
	if err != nil {
		t.Fatalf("RestoreSystemDNS: %v", err)
	}
	if !restoreSysDNSCalled || !restoreRes.Restored || restoreRes.Active {
		t.Fatalf("unexpected RestoreSystemDNS response: %+v", restoreRes)
	}

	bundlePEM, err := cli.DownloadCABundle(ctx)
	if err != nil {
		t.Fatalf("DownloadCABundle: %v", err)
	}
	if !bundleCalled || bundleAccept != "application/x-pem-file" || !strings.Contains(string(bundlePEM), "MOCKBUNDLE") {
		t.Fatalf("unexpected DownloadCABundle result: accept=%q len=%d", bundleAccept, len(bundlePEM))
	}

	ffApply, err := cli.ApplyFirefoxPolicy(ctx)
	if err != nil {
		t.Fatalf("ApplyFirefoxPolicy: %v", err)
	}
	if !ffApplyCalled || !ffApply.Applied || !ffApply.Installed || !ffApply.RestartRequired || ffApply.Path == "" {
		t.Fatalf("unexpected ApplyFirefoxPolicy response: %+v", ffApply)
	}

	ffRemove, err := cli.RemoveFirefoxPolicy(ctx)
	if err != nil {
		t.Fatalf("RemoveFirefoxPolicy: %v", err)
	}
	if !ffRemoveCalled || !ffRemove.Removed || ffRemove.Installed || !ffRemove.RestartRequired {
		t.Fatalf("unexpected RemoveFirefoxPolicy response: %+v", ffRemove)
	}
}

func TestAPIv1Phase5StructSyncAndClientMethods(t *testing.T) {
	// 1. AST field-tag sync against ../NetworkHelper-Core/pkg/api/v1/types.go
	coreTypesCandidates := []string{
		filepath.Join("..", "..", "..", "NetworkHelper-Core", "pkg", "api", "v1", "types.go"),
		filepath.Join("..", "NetworkHelper-Core", "pkg", "api", "v1", "types.go"),
	}
	coreTypesPath := ""
	for _, cand := range coreTypesCandidates {
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			coreTypesPath = cand
			break
		}
	}
	if coreTypesPath != "" {
		coreStructs := parseCoreStructJSONTags(t, coreTypesPath)
		assertStructMatchesCoreTags(t, coreStructs, "Config", CoreConfig{})
		assertStructMatchesCoreTags(t, coreStructs, "ConfigPatchRequest", ConfigPatchRequest{})
		assertStructMatchesCoreTags(t, coreStructs, "NetworkInterfaceInfo", NetworkInterfaceInfo{})
		assertStructMatchesCoreTags(t, coreStructs, "NetworkInterfacesResponse", NetworkInterfacesResponse{})
		assertStructMatchesCoreTags(t, coreStructs, "RuleSelectionRequest", RuleSelectionRequest{})
		assertStructMatchesCoreTags(t, coreStructs, "RuleRestoreRequest", RuleRestoreRequest{})
		assertStructMatchesCoreTags(t, coreStructs, "RuleImportResponse", RuleImportResponse{})
		assertStructMatchesCoreTags(t, coreStructs, "RulePatch", RulePatch{})
		assertStructMatchesCoreTags(t, coreStructs, "HostsStatus", HostsStatus{})
		assertStructMatchesCoreTags(t, coreStructs, "ApplyOutcome", ApplyOutcome{})
	} else {
		t.Log("sibling NetworkHelper-Core/pkg/api/v1/types.go not present; running standalone JSON contract assertions")
	}

	// 2. JSON round-trip for CoreConfig.OutboundInterface & ConfigPatchRequest.OutboundInterface
	var cc CoreConfig
	if err := json.Unmarshal([]byte(`{"language":"en-US","outboundInterface":"Ethernet 2"}`), &cc); err != nil {
		t.Fatalf("unmarshal CoreConfig: %v", err)
	}
	if cc.OutboundInterface != "Ethernet 2" {
		t.Fatalf("expected OutboundInterface='Ethernet 2', got %q", cc.OutboundInterface)
	}

	emptyIface := ""
	patchBytes, err := json.Marshal(ConfigPatchRequest{OutboundInterface: &emptyIface})
	if err != nil {
		t.Fatalf("marshal ConfigPatchRequest: %v", err)
	}
	var patchMap map[string]any
	if err := json.Unmarshal(patchBytes, &patchMap); err != nil {
		t.Fatalf("unmarshal patchMap: %v", err)
	}
	if v, ok := patchMap["outboundInterface"]; !ok || v != "" {
		t.Fatalf("expected outboundInterface='' present in JSON patch to clear override, got %s", string(patchBytes))
	}

	// 3. Mock GET /api/v1/network/interfaces
	var calledIfaces bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v1/network/interfaces" {
			calledIfaces = true
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(NetworkInterfacesResponse{
				Configured: "eth0",
				Interfaces: []NetworkInterfaceInfo{
					{Name: "eth0", Index: 2, IPv4: []string{"192.168.1.20"}, IPv6: []string{"2001:db8::2"}, Up: true, Virtual: false},
					{Name: "utun3", Index: 9, IPv4: []string{"198.18.0.1"}, Up: true, Virtual: true},
				},
			})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	cli := New(Config{HTTPURL: srv.URL})
	defer cli.Close()
	resp, err := cli.ListNetworkInterfaces(context.Background())
	if err != nil {
		t.Fatalf("ListNetworkInterfaces: %v", err)
	}
	if !calledIfaces || resp.Configured != "eth0" || len(resp.Interfaces) != 2 || resp.Interfaces[0].Name != "eth0" || !resp.Interfaces[1].Virtual {
		t.Fatalf("unexpected ListNetworkInterfaces response: %+v", resp)
	}

	// 4. ValidateOutboundInterface & ValidateRuleDomainPattern contract
	if got, err := ValidateOutboundInterface("  Wi-Fi  "); err != nil || got != "Wi-Fi" {
		t.Fatalf("ValidateOutboundInterface valid: got=%q err=%v", got, err)
	}
	if got, err := ValidateOutboundInterface("   "); err != nil || got != "" {
		t.Fatalf("ValidateOutboundInterface clear: got=%q err=%v", got, err)
	}
	for _, badIface := range []string{"eth0/1", `eth\0`, "eth\n0", strings.Repeat("a", MaxOutboundInterfaceNameLen+1)} {
		if _, err := ValidateOutboundInterface(badIface); err == nil {
			t.Fatalf("expected ValidateOutboundInterface to reject %q", badIface)
		}
	}

	for _, tc := range []struct {
		raw  string
		want string
	}{
		{"GitHub.com.", "github.com"},
		{"*.Example.COM", "*.example.com"},
		{"cdn-*.example.com", "cdn-*.example.com"},
		{"s*-v*.cdn.example.net", "s*-v*.cdn.example.net"},
		{"RE:^cdn-[0-9]+\\.example\\.com$", `re:^cdn-[0-9]+\.example\.com$`},
	} {
		got, err := ValidateRuleDomainPattern(tc.raw)
		if err != nil || got != tc.want {
			t.Fatalf("ValidateRuleDomainPattern(%q): got=%q want=%q err=%v", tc.raw, got, tc.want, err)
		}
	}
	for _, badPat := range []string{
		"",
		"localhost",
		"foo.local",
		"cdn-**.example.com",
		"a*.b*.c*.d*.example.com",
		"*.com",
		"cdn-*.local",
		"re:",
		"re:.*",
		"re:.+",
		"re:[unclosed",
		"re:" + strings.Repeat("a", MaxRegexPatternLen+1),
	} {
		if _, err := ValidateRuleDomainPattern(badPat); err == nil {
			t.Fatalf("expected ValidateRuleDomainPattern to reject %q", badPat)
		}
	}
}
