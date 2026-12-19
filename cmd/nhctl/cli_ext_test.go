package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Codfish789/NetworkHelper-TUI/internal/client"
	"github.com/Codfish789/NetworkHelper-TUI/internal/coremgr"
	"github.com/Codfish789/NetworkHelper-TUI/internal/updater"
)

func TestCLICompletionAndNewCommands(t *testing.T) {
	for _, sh := range []string{"bash", "zsh", "fish", "powershell"} {
		out := captureStdout(t, func() {
			if code := run([]string{"completion", sh}); code != 0 {
				t.Errorf("completion %s exited %d", sh, code)
			}
		})
		if !strings.Contains(out, "nhctl") || !strings.Contains(out, "upstreams") {
			t.Errorf("completion %s output missing expected entries", sh)
		}
	}
	if code := run([]string{"completion", "tcsh"}); code != 2 {
		t.Fatalf("expected exit 2 for unsupported shell, got %d", code)
	}

	var calls []string
	var lastApplyForce, lastRestoreInitial bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/rules/r1/reset":
			_, _ = io.WriteString(w, `{"version":2,"rules":[{"id":"r1"}],"groups":[]}`)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/rules/reset-builtins":
			_, _ = io.WriteString(w, `{"version":3,"rules":[],"groups":[]}`)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/hosts/flush":
			_, _ = io.WriteString(w, `{"status":"ok","attempts":1,"successes":1}`)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/hosts/apply":
			var req client.ProbeJobRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			lastApplyForce = req.Force
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{"jobId":"ja","kind":"apply","status":"completed"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/jobs/ja":
			_, _ = io.WriteString(w, `{"jobId":"ja","kind":"apply","status":"completed","report":{"action":"apply","success":true,"hostsCommitted":true,"entryCount":1,"flush":{"status":"ok"}}}`)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/hosts/restore":
			var req client.RestoreRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			lastRestoreInitial = req.RestoreInitial
			_, _ = io.WriteString(w, `{"action":"restore","success":true,"hostsCommitted":true,"flush":{"status":"ok"}}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/hosts/backups/b42":
			_, _ = io.WriteString(w, `{"id":"b42","sizeBytes":10,"content":"1.1.1.1 a\n"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/dns/resolve":
			_, _ = io.WriteString(w, `{"domain":"github.com","ips":["140.82.121.4"],"durationMs":9}`)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/dns/cache/clear":
			_, _ = io.WriteString(w, `{"cleared":true}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/proxy/upstreams":
			_, _ = io.WriteString(w, `{"upstreams":{"github.com":["140.82.121.4"]}}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/proxy/sni-cache":
			_, _ = io.WriteString(w, `{"entries":[{"host":"github.com","mode":"fragment"}]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/jobs":
			_, _ = io.WriteString(w, `[{"jobId":"ja","kind":"apply","status":"completed","done":1,"total":1}]`)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/jobs/ja/cancel":
			_, _ = io.WriteString(w, `{"jobId":"ja","status":"canceled"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/metrics":
			w.Header().Set("Content-Type", "text/plain")
			_, _ = io.WriteString(w, "nh_requests_total 42\n")
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/ca/cert":
			w.Header().Set("Content-Type", "application/x-pem-file")
			_, _ = io.WriteString(w, "-----BEGIN CERTIFICATE-----\nDEMO\n-----END CERTIFICATE-----\n")
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/state/reset":
			_, _ = io.WriteString(w, `{"reset":true,"backupPath":"/tmp/s.bak"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/snapshot":
			_, _ = io.WriteString(w, `{"configVersion":1,"info":{"version":"1.4.0"}}`)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/shutdown":
			_, _ = io.WriteString(w, `{"ok":true}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	base := []string{"--core-url", srv.URL}
	caOut := filepath.Join(t.TempDir(), "root-ca.pem")
	for _, argv := range [][]string{
		append(base, "rules", "reset", "r1", "--json"),
		append(base, "rules", "reset", "--all"),
		append(base, "hosts", "flush"),
		append(base, "hosts", "apply", "--force", "--json"),
		append(base, "hosts", "restore", "--initial"),
		append(base, "hosts", "backup", "show", "b42"),
		append(base, "backups", "--show", "b42"),
		append(base, "dns", "resolve", "github.com", "--fresh"),
		append(base, "dns", "cache", "clear"),
		append(base, "proxy", "upstreams"),
		append(base, "proxy", "sni-cache"),
		append(base, "jobs"),
		append(base, "jobs", "--id", "ja"),
		append(base, "jobs", "--cancel", "ja"),
		append(base, "metrics"),
		append(base, "ca", "export", "--out", caOut),
		append(base, "state", "reset", "--yes", "--json"),
		append(base, "webui", "service", "status"),
	} {
		_ = captureStdout(t, func() {
			if code := run(argv); code != 0 {
				t.Errorf("command %v exited %d", argv, code)
			}
		})
	}
	if !lastApplyForce || !lastRestoreInitial {
		t.Fatalf("expected force=%v and restoreInitial=%v to be true", lastApplyForce, lastRestoreInitial)
	}
	if raw, err := os.ReadFile(caOut); err != nil || !strings.Contains(string(raw), "DEMO") {
		t.Fatalf("exported CA PEM missing: err=%v raw=%q", err, string(raw))
	}
	if code := run(append(base, "state", "reset", "--json")); code != 2 {
		t.Fatalf("expected state reset --json without --yes to exit 2, got %d", code)
	}
	if !isValidProxySNIMode("fragment") {
		t.Fatalf("expected fragment to be a valid proxy SNI mode")
	}

	// core update check & apply with rollback on service restart failure.
	origCoreCheck, origCoreApply := coreUpdaterCheckFn, coreUpdaterApplyFn
	origSvcStatus, origSvcStop, origSvcStart := coreMgrStatusServiceFn, coreMgrStopServiceFn, coreMgrStartServiceFn
	origFindSvc := coreMgrFindSvcBinaryFn
	defer func() {
		coreUpdaterCheckFn, coreUpdaterApplyFn = origCoreCheck, origCoreApply
		coreMgrStatusServiceFn, coreMgrStopServiceFn, coreMgrStartServiceFn = origSvcStatus, origSvcStop, origSvcStart
		coreMgrFindSvcBinaryFn = origFindSvc
	}()
	fakeCore := filepath.Join(t.TempDir(), "networkhelper-core")
	if err := os.WriteFile(fakeCore, []byte("old-binary"), 0o700); err != nil {
		t.Fatal(err)
	}
	coreMgrStatusServiceFn = func(context.Context) coremgr.ServiceStatus {
		return coremgr.ServiceStatus{Installed: true, Running: true}
	}
	stopped := false
	startCalls := 0
	coreMgrStopServiceFn = func(context.Context) error { stopped = true; return nil }
	coreMgrStartServiceFn = func(context.Context) error {
		startCalls++
		if startCalls == 1 {
			return errors.New("boom")
		}
		return nil
	}
	coreMgrFindSvcBinaryFn = func(string) (string, error) { return fakeCore, nil }
	coreUpdaterCheckFn = func(_ context.Context, cur string) (updater.CheckResult, error) {
		return updater.CheckResult{CurrentVersion: cur, LatestVersion: "1.5.0", UpdateAvailable: true, AssetName: "networkhelper-core-linux-amd64"}, nil
	}
	// 1. Download/signature failure must NOT stop the running Core service.
	coreUpdaterApplyFn = func(_ context.Context, _ updater.CheckResult, opts updater.ApplyOptions) (updater.ApplyResult, error) {
		if stopped {
			t.Errorf("service must stay running while downloading/verifying Core update")
		}
		if opts.BeforeReplace == nil {
			t.Errorf("expected BeforeReplace hook to be wired")
		}
		return updater.ApplyResult{}, errors.New("network timeout")
	}
	if code := run(append(base, "core", "update", "apply", "--yes", "--json")); code != 1 {
		t.Fatalf("expected exit 1 on download failure, got %d", code)
	}
	if stopped || startCalls != 0 {
		t.Fatalf("expected Core service untouched on download failure, stopped=%v startCalls=%d", stopped, startCalls)
	}

	// 2. Once download & verification succeed, BeforeReplace stops the service right before swap;
	// if restart fails, rollback restores old-binary and restarts cleanly.
	coreUpdaterApplyFn = func(ctx context.Context, _ updater.CheckResult, opts updater.ApplyOptions) (updater.ApplyResult, error) {
		if stopped {
			t.Errorf("service must still be running before BeforeReplace runs")
		}
		if opts.BeforeReplace == nil {
			return updater.ApplyResult{}, errors.New("missing BeforeReplace")
		}
		if err := opts.BeforeReplace(ctx); err != nil {
			return updater.ApplyResult{}, err
		}
		if !stopped {
			t.Errorf("expected BeforeReplace to stop Core service before swap")
		}
		if err := os.WriteFile(opts.TargetExecutable, []byte("new-broken-binary"), 0o700); err != nil {
			return updater.ApplyResult{}, err
		}
		return updater.ApplyResult{PreviousVersion: "1.4.0", UpdatedVersion: "1.5.0", Updated: true, ExecutablePath: opts.TargetExecutable}, nil
	}
	_ = captureStdout(t, func() {
		if code := run(append(base, "core", "update", "check", "--json")); code != 0 {
			t.Errorf("core update check exited %d", code)
		}
	})
	if code := run(append(base, "core", "update", "apply", "--yes", "--json")); code != 1 {
		t.Fatalf("expected exit 1 on restart failure with rollback, got %d", code)
	}
	if !stopped || startCalls < 2 {
		t.Fatalf("expected service stop and restart retry after rollback, stopped=%v startCalls=%d", stopped, startCalls)
	}
	if got, err := os.ReadFile(fakeCore); err != nil || string(got) != "old-binary" {
		t.Fatalf("expected rollback to old-binary, got %q (err=%v)", string(got), err)
	}
}
