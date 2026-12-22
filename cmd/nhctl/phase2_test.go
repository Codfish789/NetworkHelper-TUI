package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Codfish789/NetworkHelper-TUI/internal/client"
)

func TestPhase2DiagnoseAndPassthroughCLICommands(t *testing.T) {
	var (
		lastDiagReq client.DomainDiagnoseRequest
		lastPatch   map[string]any
		cfgVersion  int64 = 3
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/diagnostics/domain":
			_ = json.NewDecoder(r.Body).Decode(&lastDiagReq)
			_ = json.NewEncoder(w).Encode(client.DomainDiagnoseReport{
				Domain:            lastDiagReq.Domain,
				MatchedRuleID:     "github-core",
				MatchedRuleName:   "GitHub Core",
				EffectiveMode:     "combined",
				EffectiveSNIMode:  "passthrough",
				HostsMappedIP:     "127.0.0.1",
				ResolvedIPs:       []string{"140.82.121.4"},
				SelectedIP:        "140.82.121.4",
				TCPLatencyMs:      31.5,
				HTTPStatus:        200,
				Verdict:           "sni_blocked",
				RecommendedAction: "use_passthrough",
				Summary:           "Real SNI reset; passthrough succeeded.",
				DurationMs:        142,
				Strategies: []client.DomainStrategyCheck{
					{Strategy: "real", OK: false, ErrorKind: "reset"},
					{Strategy: "passthrough", OK: true, LatencyMs: 42.1},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/snapshot":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"configVersion": cfgVersion,
				"modes": map[string]any{
					"hostsOptimize": true,
					"sniGuard":      true,
					"effectiveMode": "combined",
				},
				"proxy": map[string]any{
					"running": true,
					"listen":  "127.0.0.1:443",
					"sniMode": "passthrough",
				},
				"config": map[string]any{
					"proxy": map[string]any{"sniMode": "passthrough"},
				},
			})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/config":
			_ = json.NewDecoder(r.Body).Decode(&lastPatch)
			cfgVersion++
			_ = json.NewEncoder(w).Encode(map[string]any{"configVersion": cfgVersion})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	base := []string{"--core-url", srv.URL}

	// 1. nhctl diagnose extracts hostname from URL & forwards --fresh
	if rc := run(append(append([]string{}, base...), "diagnose", "https://GitHub.com/org/repo", "--fresh")); rc != 0 {
		t.Fatalf("nhctl diagnose text rc = %d, want 0", rc)
	}
	if lastDiagReq.Domain != "github.com" || !lastDiagReq.Fresh {
		t.Fatalf("unexpected diagnose request: %+v", lastDiagReq)
	}

	// JSON output works cleanly
	if rc := run(append(append([]string{}, base...), "--json", "diagnose", "--fresh", "github.com")); rc != 0 {
		t.Fatalf("nhctl diagnose json rc = %d, want 0", rc)
	}

	// Missing argument returns usage error (exit 2)
	if rc := run(append(append([]string{}, base...), "diagnose")); rc != 2 {
		t.Fatalf("nhctl diagnose empty args rc = %d, want 2", rc)
	}

	// 2. nhctl proxy sni-mode passthrough succeeds and patches proxySniMode="passthrough"
	if rc := run(append(append([]string{}, base...), "--json", "proxy", "sni-mode", "passthrough")); rc != 0 {
		t.Fatalf("nhctl proxy sni-mode passthrough rc = %d, want 0", rc)
	}
	if got, _ := lastPatch["proxySniMode"].(string); got != "passthrough" {
		t.Fatalf("expected proxySniMode=passthrough, got %#v", lastPatch)
	}

	// 3. nhctl mode --proxy-sni-mode=passthrough also succeeds
	lastPatch = nil
	if rc := run(append(append([]string{}, base...), "--json", "mode", "--proxy-sni-mode=passthrough")); rc != 0 {
		t.Fatalf("nhctl mode --proxy-sni-mode=passthrough rc = %d, want 0", rc)
	}
	if got, _ := lastPatch["proxySniMode"].(string); got != "passthrough" {
		t.Fatalf("expected mode patch proxySniMode=passthrough, got %#v", lastPatch)
	}
}

func TestPhase2CompletionsIncludeDiagnoseAndPassthrough(t *testing.T) {
	scripts := map[string]string{
		"bash":       bashCompletionScript,
		"zsh":        zshCompletionScript,
		"fish":       fishCompletionScript,
		"powershell": powershellCompletionScript,
	}
	for sh, script := range scripts {
		if !strings.Contains(script, "diagnose") {
			t.Errorf("%s completion missing diagnose command", sh)
		}
		if !strings.Contains(script, "passthrough") {
			t.Errorf("%s completion missing passthrough SNI mode", sh)
		}
	}
}
