package client

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestExtendedAPIEndpointsAndOutcomeDetails(t *testing.T) {
	if maxExportYAMLBytes != 16<<20 {
		t.Fatalf("maxExportYAMLBytes = %d, want %d", maxExportYAMLBytes, 16<<20)
	}

	var gotForce, gotRestoreInitial bool
	var gotResolveQuery, gotLogFileQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/rules/reset-builtins":
			_, _ = io.WriteString(w, `{"version":2,"rules":[{"id":"r1","builtin":true}],"groups":[]}`)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/rules/r1/reset":
			_, _ = io.WriteString(w, `{"version":3,"rules":[{"id":"r1","builtin":true}],"groups":[]}`)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/hosts/flush":
			_, _ = io.WriteString(w, `{"status":"ok","attempts":1,"successes":1}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/hosts/backups/bk-1":
			_, _ = io.WriteString(w, `{"id":"bk-1","sizeBytes":12,"content":"127.0.0.1 x\n"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/ca/cert":
			w.Header().Set("Content-Type", "application/x-pem-file")
			_, _ = io.WriteString(w, "-----BEGIN CERTIFICATE-----\nTEST\n-----END CERTIFICATE-----\n")
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/dns/resolve":
			gotResolveQuery = r.URL.RawQuery
			_, _ = io.WriteString(w, `{"domain":"example.com","ips":["1.2.3.4"],"durationMs":5}`)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/dns/cache/clear":
			_, _ = io.WriteString(w, `{"cleared":true}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/proxy/upstreams":
			_, _ = io.WriteString(w, `{"upstreams":{"example.com":["1.2.3.4"]}}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/proxy/sni-cache":
			_, _ = io.WriteString(w, `{"entries":[{"host":"example.com","mode":"fragment"}]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/logs/download":
			gotLogFileQuery = r.URL.RawQuery
			w.Header().Set("Content-Type", "text/plain")
			_, _ = io.WriteString(w, "line1\nline2\n")
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/state/reset":
			_, _ = io.WriteString(w, `{"reset":true,"backupPath":"/tmp/state.bak"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/jobs":
			_, _ = io.WriteString(w, `[{"jobId":"j1","kind":"probe","status":"completed"}]`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/metrics":
			w.Header().Set("Content-Type", "text/plain")
			_, _ = io.WriteString(w, "nh_up 1\n")
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/hosts/apply":
			var req ProbeJobRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			gotForce = req.Force
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{"jobId":"j-apply","kind":"apply","status":"running"}`)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/hosts/restore":
			var req RestoreRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			gotRestoreInitial = req.RestoreInitial
			_, _ = io.WriteString(w, `{"action":"restore","success":true,"hostsCommitted":true}`)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/ip-update/run" && r.URL.Query().Get("async") == "true":
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{"jobId":"j-ip","kind":"ip_update","status":"queued"}`)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/subscriptions/s1/sync" && r.URL.Query().Get("async") == "true":
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{"jobId":"j-sub","kind":"sub_sync","status":"queued"}`)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/subscriptions/sync-all" && r.URL.Query().Get("async") == "true":
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{"jobId":"j-sub-all","kind":"sub_sync_all","status":"queued"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cli := New(Config{HTTPURL: srv.URL})
	defer cli.Close()
	ctx := context.Background()

	if r, err := cli.ResetBuiltinRules(ctx); err != nil || r.Version != 2 {
		t.Fatalf("ResetBuiltinRules: %+v, %v", r, err)
	}
	if r, err := cli.ResetRule(ctx, "r1"); err != nil || r.Version != 3 {
		t.Fatalf("ResetRule: %+v, %v", r, err)
	}
	if f, err := cli.FlushHosts(ctx); err != nil || f.Status != "ok" {
		t.Fatalf("FlushHosts: %+v, %v", f, err)
	}
	if bk, err := cli.GetHostsBackup(ctx, "bk-1"); err != nil || bk.Content != "127.0.0.1 x\n" {
		t.Fatalf("GetHostsBackup: %+v, %v", bk, err)
	}
	if pem, err := cli.DownloadCACert(ctx); err != nil || !strings.Contains(string(pem), "BEGIN CERTIFICATE") {
		t.Fatalf("DownloadCACert: %q, %v", string(pem), err)
	}
	if dns, err := cli.ResolveDNS(ctx, "example.com", true); err != nil || len(dns.IPs) != 1 || !strings.Contains(gotResolveQuery, "fresh=true") {
		t.Fatalf("ResolveDNS: %+v query=%q err=%v", dns, gotResolveQuery, err)
	}
	if err := cli.ClearDNSCache(ctx); err != nil {
		t.Fatalf("ClearDNSCache: %v", err)
	}
	if up, err := cli.ProxyUpstreams(ctx); err != nil || len(up.Upstreams["example.com"]) != 1 {
		t.Fatalf("ProxyUpstreams: %+v, %v", up, err)
	}
	if sc, err := cli.ProxySNICache(ctx); err != nil || len(sc.Entries) != 1 || sc.Entries[0].Mode != "fragment" {
		t.Fatalf("ProxySNICache: %+v, %v", sc, err)
	}
	if logRaw, err := cli.DownloadLogFile(ctx, "core.log"); err != nil || string(logRaw) != "line1\nline2\n" || gotLogFileQuery != "file=core.log" {
		t.Fatalf("DownloadLogFile: %q q=%q err=%v", string(logRaw), gotLogFileQuery, err)
	}
	if sr, err := cli.ResetState(ctx); err != nil || !sr.Reset || sr.BackupPath != "/tmp/state.bak" {
		t.Fatalf("ResetState: %+v, %v", sr, err)
	}
	if jobs, err := cli.ListJobs(ctx); err != nil || len(jobs) != 1 || jobs[0].JobID != "j1" {
		t.Fatalf("ListJobs: %+v, %v", jobs, err)
	}
	if m, err := cli.Metrics(ctx); err != nil || strings.TrimSpace(m) != "nh_up 1" {
		t.Fatalf("Metrics: %q, %v", m, err)
	}
	if _, err := cli.StartApplyWithRequest(ctx, ProbeJobRequest{Force: true}); err != nil || !gotForce {
		t.Fatalf("StartApplyWithRequest: gotForce=%v err=%v", gotForce, err)
	}
	if _, err := cli.RestoreHostsWithOptions(ctx, RestoreRequest{RestoreInitial: true}); err != nil || !gotRestoreInitial {
		t.Fatalf("RestoreHostsWithOptions: gotRestoreInitial=%v err=%v", gotRestoreInitial, err)
	}
	if j, err := cli.IPAutoUpdateRunAsync(ctx); err != nil || j.JobID != "j-ip" {
		t.Fatalf("IPAutoUpdateRunAsync: %+v, %v", j, err)
	}
	if j, err := cli.SyncSubscriptionAsync(ctx, "s1", SubscriptionSyncRequest{}); err != nil || j.JobID != "j-sub" {
		t.Fatalf("SyncSubscriptionAsync: %+v, %v", j, err)
	}
	if j, err := cli.SyncAllSubscriptionsAsync(ctx, SubscriptionSyncRequest{}); err != nil || j.JobID != "j-sub-all" {
		t.Fatalf("SyncAllSubscriptionsAsync: %+v, %v", j, err)
	}

	out := ApplyOutcome{
		Success:            true,
		HostsCommitted:     true,
		SkippedNoCandidate: 2,
		SkippedRules:       []string{"r-a", "r-b"},
	}
	details := strings.Join(out.OutcomeDetails(), "; ")
	if !strings.Contains(details, "skipped 2") || !strings.Contains(details, "r-a, r-b") {
		t.Fatalf("expected skipped summary in OutcomeDetails, got %q", details)
	}
}

func TestStreamEventsIncludeLogsFalseAndStreamLogs(t *testing.T) {
	var seenIncludeLogs string
	var seenLogsPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fl := w.(http.Flusher)
		switch r.URL.Path {
		case "/api/v1/events":
			seenIncludeLogs = r.URL.Query().Get("includeLogs")
			fmt.Fprint(w, "event: rules.updated\ndata: {\"seq\":2,\"type\":\"rules.updated\"}\n\n")
			fmt.Fprint(w, "event: config.updated\ndata: {\"seq\":7,\"type\":\"config.updated\"}\n\n")
			fl.Flush()
		case "/api/v1/logs/stream":
			seenLogsPath = r.URL.RequestURI()
			fmt.Fprint(w, "event: log.entry\ndata: {\"seq\":1,\"type\":\"log.entry\",\"payload\":{\"seq\":1,\"message\":\"hi\"}}\n\n")
			fl.Flush()
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cli := New(Config{HTTPURL: srv.URL})
	defer cli.Close()

	// includeLogs=false MUST NOT synthesize sequence-gap resync_required on 2 -> 7.
	var types []string
	if err := cli.StreamEventsWithOptions(context.Background(), 1, false, func(ev EventEnvelope) error {
		types = append(types, ev.Type)
		return nil
	}); err != nil {
		t.Fatalf("StreamEventsWithOptions(includeLogs=false): %v", err)
	}
	if seenIncludeLogs != "false" {
		t.Fatalf("expected includeLogs=false query param, got %q", seenIncludeLogs)
	}
	for _, tp := range types {
		if tp == "resync_required" {
			t.Fatalf("unexpected synthetic resync_required when includeLogs=false: %v", types)
		}
	}

	// includeLogs=true DOES synthesize sequence-gap resync_required on 2 -> 7.
	var typesWithGap []string
	if err := cli.StreamEvents(context.Background(), 1, func(ev EventEnvelope) error {
		typesWithGap = append(typesWithGap, ev.Type)
		return nil
	}); err != nil {
		t.Fatalf("StreamEvents: %v", err)
	}
	if !strings.Contains(strings.Join(typesWithGap, ","), "resync_required") {
		t.Fatalf("expected synthetic resync_required when includeLogs=true on gap 2->7, got %v", typesWithGap)
	}

	// StreamLogs connects to /api/v1/logs/stream?cursor=5.
	var logEvents int
	if err := cli.StreamLogs(context.Background(), 5, func(ev EventEnvelope) error {
		if ev.Type == "log.entry" {
			logEvents++
		}
		return nil
	}); err != nil {
		t.Fatalf("StreamLogs: %v", err)
	}
	if seenLogsPath != "/api/v1/logs/stream?cursor=5" || logEvents != 1 {
		t.Fatalf("StreamLogs path=%q events=%d", seenLogsPath, logEvents)
	}
}
