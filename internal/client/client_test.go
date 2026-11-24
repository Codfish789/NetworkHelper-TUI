package client

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestClientAPIHeadersErrorsAndNewEndpoints(t *testing.T) {
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"error":{"code":"UNAUTHORIZED","message":"missing bearer"}}`)
			return
		}
		if r.Header.Get("Accept-Language") != "zh-CN" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"code":"BAD_LANG","message":"missing Accept-Language"}}`)
			return
		}
		if r.Method != http.MethodGet && r.Header.Get("X-NH-Control") != "1" {
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"error":{"code":"MISSING_CTRL","message":"missing X-NH-Control"}}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/hosts/backups":
			_ = json.NewEncoder(w).Encode([]HostsBackupInfo{{ID: "bak-001", SizeBytes: 128}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/hosts/restore/bak-001":
			_ = json.NewEncoder(w).Encode(ApplyOutcome{EntryCount: 0, Flush: FlushResult{Status: "ok"}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/subscriptions/cloud-1/preview":
			_ = json.NewEncoder(w).Encode(SubscriptionPreviewResult{SubscriptionID: "cloud-1", IncomingRules: 2, AddedIDs: []string{"r1"}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/audit":
			_ = json.NewEncoder(w).Encode([]AuditEntry{{Action: "hosts.apply", Actor: "api", Outcome: "ok"}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/support-bundle":
			_ = json.NewEncoder(w).Encode(map[string]any{"redacted": true})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/events":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "event: hosts.applied\ndata: {\"seq\":42,\"type\":\"hosts.applied\"}\n\n")
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":{"code":"NOT_FOUND","message":"unknown route"}}`)
		}
	}))
	defer mock.Close()

	cli := New(Config{HTTPURL: mock.URL, Secret: "test-secret", Language: "zh-CN"})
	ctx := context.Background()

	backups, err := cli.HostsBackups(ctx)
	if err != nil || len(backups) != 1 || backups[0].ID != "bak-001" {
		t.Fatalf("HostsBackups failed: %v %+v", err, backups)
	}
	restored, err := cli.RestoreBackupByID(ctx, "bak-001")
	if err != nil || restored.Flush.Status != "ok" {
		t.Fatalf("RestoreBackupByID failed: %v %+v", err, restored)
	}
	prev, err := cli.PreviewSubscription(ctx, "cloud-1")
	if err != nil || prev.IncomingRules != 2 || len(prev.AddedIDs) != 1 {
		t.Fatalf("PreviewSubscription failed: %v %+v", err, prev)
	}
	audit, err := cli.AuditLogs(ctx, 10)
	if err != nil || len(audit) != 1 || audit[0].Action != "hosts.apply" || audit[0].Outcome != "ok" {
		t.Fatalf("AuditLogs failed: %v %+v", err, audit)
	}
	bundle, err := cli.SupportBundle(ctx)
	if err != nil || bundle["redacted"] != true {
		t.Fatalf("SupportBundle failed: %v %+v", err, bundle)
	}

	// Verify SSE StreamEvents parsing.
	var gotSeq int64
	if err := cli.StreamEvents(ctx, 0, func(ev EventEnvelope) error {
		gotSeq = ev.Seq
		return nil
	}); err != nil {
		t.Fatalf("StreamEvents failed: %v", err)
	}
	if gotSeq != 42 {
		t.Fatalf("expected SSE seq 42, got %d", gotSeq)
	}

	// Verify structured APIError decoding on 404.
	_, err = cli.Info(ctx)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Code != "NOT_FOUND" || apiErr.Status != http.StatusNotFound {
		t.Fatalf("expected structured NOT_FOUND APIError, got %v", err)
	}
}
