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
