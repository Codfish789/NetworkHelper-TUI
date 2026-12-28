package tui

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/Codfish789/NetworkHelper-TUI/internal/client"
	"github.com/Codfish789/NetworkHelper-TUI/internal/i18n"
)

func TestVersionedRuleEditsAndTLSInheritance(t *testing.T) {
	const regex = `re:(?i)^cdn-[a-z]{1,3}\.example\.test$`
	requests := make(chan map[string]any, 3)
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/rules":
			_ = json.NewEncoder(w).Encode(client.RulesResponse{Version: 67, Rules: []client.Rule{
				{ID: "custom", Enabled: true, TLSCheck: new(bool), Name: "Mine", Group: "Custom", Domains: []string{"example.test"}},
			}})
		case "PATCH /api/v1/rules/custom":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			select {
			case requests <- body:
			default:
				t.Error("unexpected additional patch")
			}
			_ = json.NewEncoder(w).Encode(client.RulesResponse{Version: 68})
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer mock.Close()
	input := strings.Join([]string{
		"e", "1", "Mine", "Custom", "example.test", "-", "-", "-", "false", "-", "0",
		"e", "1", "Mine", "Custom", regex, "", "", "", "", "", "",
		"tls", "1 false", "tls", "1 inherit", "b", "",
	}, "\n")
	var out bytes.Buffer
	app := New(Options{In: strings.NewReader(input), Out: &out, Client: client.New(client.Config{HTTPURL: mock.URL}), Lang: i18n.EN})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	app.startLineReader(ctx)
	app.menuRules(ctx)
	want := []map[string]any{
		{"expectedVersion": float64(67), "domains": []any{regex}},
		{"expectedVersion": float64(67), "clearTlsCheck": true},
	}
	if len(requests) != len(want) {
		t.Fatalf("got %d patches, want %d\n%s", len(requests), len(want), out.String())
	}
	for i, w := range want {
		if got := <-requests; !reflect.DeepEqual(got, w) {
			t.Errorf("patch %d: got %#v, want %#v", i, got, w)
		}
	}
}
