package client

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestIsLoopbackURL(t *testing.T) {
	good := []string{
		"http://127.0.0.1:35566",
		"https://127.0.0.1:35566",
		"http://localhost:35566",
		"http://[::1]:35566",
	}
	for _, u := range good {
		if !IsLoopbackURL(u) {
			t.Errorf("expected loopback URL %q to be valid", u)
		}
	}
	bad := []string{
		"",
		"http://192.168.1.5:35566",
		"https://evil.example:35566",
		"ftp://127.0.0.1:21",
		"http://0.0.0.0:35566",
	}
	for _, u := range bad {
		if IsLoopbackURL(u) {
			t.Errorf("expected non-loopback/invalid URL %q to be rejected", u)
		}
	}
}

func TestValidateCoreURL(t *testing.T) {
	validDefault := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"http://127.0.0.1:35566", "http://127.0.0.1:35566"},
		{"http://127.0.0.1:35566/", "http://127.0.0.1:35566"},
		{"http://localhost:35566", "http://localhost:35566"},
		{"http://[::1]:35566", "http://[::1]:35566"},
		{"https://core.example.com:35566", "https://core.example.com:35566"},
		{"HTTPS://10.0.0.5:35566/", "https://10.0.0.5:35566"},
	}
	for _, tc := range validDefault {
		got, err := ValidateCoreURL(tc.in, false)
		if err != nil {
			t.Errorf("ValidateCoreURL(%q, false) unexpected err: %v", tc.in, err)
		}
		if got != tc.want {
			t.Errorf("ValidateCoreURL(%q, false) = %q, want %q", tc.in, got, tc.want)
		}
	}

	rejectedDefault := []string{
		"http://192.168.1.5:35566",
		"http://core.example.com:35566",
		"https://user:pass@core.example.com:35566",
		"http://user@127.0.0.1:35566",
		"https://core.example.com:35566/api",
		"http://127.0.0.1:35566/prefix",
		"https://core.example.com:35566?foo=1",
		"https://core.example.com:35566#frag",
		"ftp://127.0.0.1:35566",
		"http://127.0.0.1:99999",
		"http://127.0.0.1:35566\r\nX-Inject: 1",
	}
	for _, raw := range rejectedDefault {
		if _, err := ValidateCoreURL(raw, false); err == nil {
			t.Errorf("expected ValidateCoreURL(%q, false) to fail", raw)
		}
	}

	// Explicit opt-in permits cleartext non-loopback http://, while still rejecting userinfo & paths.
	got, err := ValidateCoreURL("http://192.168.1.5:35566/", true)
	if err != nil || got != "http://192.168.1.5:35566" {
		t.Fatalf("expected opt-in remote http URL to succeed, got %q err=%v", got, err)
	}
	if _, err := ValidateCoreURL("http://user:pass@192.168.1.5:35566", true); err == nil {
		t.Fatalf("expected embedded userinfo to remain rejected even with allowInsecureRemote=true")
	}
	if _, err := ValidateCoreURL("http://192.168.1.5:35566/subpath", true); err == nil {
		t.Fatalf("expected path prefix to remain rejected even with allowInsecureRemote=true")
	}
}

func TestDiscoverRejectsNonLoopbackAndAcceptsValidLoopback(t *testing.T) {
	dir := t.TempDir()
	setClientTestPrivateDir(t, dir)
	epPath := filepath.Join(dir, "core-endpoint.json")

	// Malicious non-loopback descriptor must be rejected.
	if err := os.WriteFile(epPath, []byte(`{"httpUrl":"http://evil.example:35566","secret":"stolen-secret-0123456789"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	setClientTestPrivateFile(t, epPath)
	if _, ok := readSafeDescriptor(epPath); ok {
		t.Fatalf("expected non-loopback core-endpoint.json to be rejected")
	}

	// Valid loopback descriptor is accepted.
	ipc := "/tmp/nh-test.sock"
	if runtime.GOOS == "windows" {
		if err := os.WriteFile(epPath, []byte(`{"httpUrl":"http://127.0.0.1:35566","ipcPath":"\\\\.\\pipe\\nh-test-pipe","secret":"loopback-secret-0123456789"}`), 0o600); err != nil {
			t.Fatal(err)
		}
	} else {
		if err := os.WriteFile(epPath, []byte(`{"httpUrl":"http://127.0.0.1:35566","ipcPath":"`+filepath.ToSlash(ipc)+`","secret":"loopback-secret-0123456789"}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	setClientTestPrivateFile(t, epPath)
	desc, ok := readSafeDescriptor(epPath)
	if !ok {
		t.Fatalf("expected valid loopback core-endpoint.json to be accepted")
	}
	if desc.HTTPURL != "http://127.0.0.1:35566" || desc.Secret != "loopback-secret-0123456789" {
		t.Fatalf("unexpected descriptor: %+v", desc)
	}
}

func TestValidateDiscoveredEndpointHardening(t *testing.T) {
	bad := []EndpointDescriptor{
		{HTTPURL: "http://user:pass@127.0.0.1:35566"},
		{HTTPURL: "http://127.0.0.1:35566/api"},
		{HTTPURL: "http://127.0.0.1:35566?foo=1"},
		{HTTPURL: "http://127.0.0.1:35566", Secret: "bad\r\nX-Injected: 1"},
		{HTTPURL: "http://127.0.0.1:35566", Secret: "null\x00byte"},
	}
	if runtime.GOOS == "windows" {
		bad = append(bad,
			EndpointDescriptor{IPCPath: `\\.\pipe\`},
			EndpointDescriptor{IPCPath: `\\.\pipe\..\evil`},
		)
	} else {
		bad = append(bad,
			EndpointDescriptor{IPCPath: "relative/core.sock"},
			EndpointDescriptor{IPCPath: "/tmp/../evil.sock"},
		)
	}
	for _, d := range bad {
		if ValidateDiscoveredEndpoint(d) {
			t.Errorf("expected descriptor %+v to be rejected", d)
		}
	}
}

func TestClientRejects3xxEmptyBodyAndSupportsCARotate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/doctor":
			w.Header().Set("Location", "http://evil.example/")
			w.WriteHeader(http.StatusFound)
		case "/api/v1/snapshot":
			w.WriteHeader(http.StatusOK)
		case "/api/v1/ca/rotate":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"exists":true,"valid":true,"fingerprintSha256":"deadbeef"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cli := New(Config{HTTPURL: srv.URL})
	defer cli.Close()

	if _, err := cli.Doctor(context.Background()); err == nil {
		t.Fatalf("expected 302 redirect response to fail")
	}
	if _, err := cli.Snapshot(context.Background()); err == nil {
		t.Fatalf("expected empty 200 JSON response body to fail")
	}
	ca, err := cli.CARotate(context.Background(), true)
	if err != nil || !ca.Valid || ca.FingerprintSHA256 != "deadbeef" {
		t.Fatalf("CARotate failed: ca=%+v err=%v", ca, err)
	}
}

func TestWaitJobCancelsRemoteJobOnContextCancel(t *testing.T) {
	var cancelCalled atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/jobs/job-99":
			_, _ = io.WriteString(w, `{"jobId":"job-99","status":"running","seq":1,"phase":"probe","done":1,"total":10}`)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/jobs/job-99/cancel":
			cancelCalled.Store(true)
			_, _ = io.WriteString(w, `{"jobId":"job-99","status":"canceled","seq":2}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cli := New(Config{HTTPURL: srv.URL})
	defer cli.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	snap, err := cli.WaitJob(ctx, "job-99", func(JobSnapshot) {
		cancel()
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if !cancelCalled.Load() {
		t.Fatalf("expected WaitJob to call POST /api/v1/jobs/job-99/cancel on context cancellation")
	}
	if snap.Status != "canceled" {
		t.Fatalf("expected canceled job snapshot, got %+v", snap)
	}
}

func TestProviderConcurrentCurrentAndClose(t *testing.T) {
	dir := t.TempDir()
	prov := NewProvider(Config{DataDir: dir})
	prov.minCheckStep = 0

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				if c := prov.Current(); c == nil {
					t.Errorf("expected non-nil client before Close()")
					return
				}
			}
		}()
	}
	wg.Wait()
	prov.Close()
	if c := prov.Current(); c != nil {
		t.Fatalf("expected nil client after Close(), got %v", c)
	}
}

func TestNewClientFailsClosedOnCleartextRemoteURL(t *testing.T) {
	cli := New(Config{HTTPURL: "http://192.0.2.10:35566", Secret: "top-secret-0123456789abcdef"})
	defer cli.Close()
	if cli.Err() == nil {
		t.Fatalf("expected cli.Err() != nil for cleartext non-loopback HTTP URL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := cli.Snapshot(ctx); err == nil {
		t.Fatalf("expected cleartext non-loopback HTTP URL to fail closed")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://192.0.2.10:35566/api/v1/info", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cli.Transport().RoundTrip(req); err == nil {
		t.Fatalf("expected Client.Transport().RoundTrip to fail closed when cfgErr != nil")
	}
}

func TestImportRulesRequestFields(t *testing.T) {
	var got RuleImportRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/rules/import" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"version":2,"imported":3,"total":10}`)
	}))
	defer srv.Close()

	cli := New(Config{HTTPURL: srv.URL})
	defer cli.Close()

	res, err := cli.ImportRules(context.Background(), RuleImportRequest{
		URL:              "https://example.com/rules.yaml",
		ExpectedSHA256:   "deadbeef",
		Ed25519PublicKey: "pubkey-hex",
		Signature:        "sig-hex",
		AllowOverwrite:   true,
	})
	if err != nil {
		t.Fatalf("ImportRules failed: %v", err)
	}
	if res.Imported != 3 || res.Total != 10 {
		t.Fatalf("unexpected ImportRules response: %+v", res)
	}
	if got.URL != "https://example.com/rules.yaml" ||
		got.ExpectedSHA256 != "deadbeef" ||
		got.Ed25519PublicKey != "pubkey-hex" ||
		got.Signature != "sig-hex" ||
		!got.AllowOverwrite {
		t.Fatalf("ImportRules request payload mismatch: %+v", got)
	}
}

func TestWaitJobTransientRetryAndPermanentFailure(t *testing.T) {
	// 1. Recovers after 4 consecutive transient 503 poll errors and completes on poll #5.
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := attempts.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if n <= 4 {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, `{"error":{"code":"TEMP_BUSY","message":"transient","retryable":true}}`)
			return
		}
		_, _ = io.WriteString(w, `{"jobId":"job-retry","status":"completed","seq":5}`)
	}))
	defer srv.Close()

	cli := New(Config{HTTPURL: srv.URL})
	cli.waitJobRetryBase = 5 * time.Millisecond
	defer cli.Close()

	snap, err := cli.WaitJob(context.Background(), "job-retry", nil)
	if err != nil {
		t.Fatalf("expected WaitJob to recover after 4 transient errors, got err=%v", err)
	}
	if snap.Status != "completed" || attempts.Load() != 5 {
		t.Fatalf("unexpected WaitJob result: snap=%+v attempts=%d", snap, attempts.Load())
	}

	// 2. Gives up after >4 consecutive transient errors (5th failure returns error).
	var failAttempts atomic.Int32
	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		failAttempts.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadGateway)
		_, _ = io.WriteString(w, `{"error":{"code":"UPSTREAM_ERR","message":"still down"}}`)
	}))
	defer failSrv.Close()

	cli2 := New(Config{HTTPURL: failSrv.URL})
	cli2.waitJobRetryBase = 5 * time.Millisecond
	defer cli2.Close()

	if _, err := cli2.WaitJob(context.Background(), "job-fail", nil); err == nil {
		t.Fatalf("expected WaitJob to fail after exceeding 4 consecutive transient poll errors")
	}
	if failAttempts.Load() != 5 {
		t.Fatalf("expected 5 total attempts (1 initial + 4 retries), got %d", failAttempts.Load())
	}

	// 3. Permanent 404 fails immediately without retrying.
	var permAttempts atomic.Int32
	permSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		permAttempts.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"error":{"code":"NOT_FOUND","message":"unknown job"}}`)
	}))
	defer permSrv.Close()

	cli3 := New(Config{HTTPURL: permSrv.URL})
	cli3.waitJobRetryBase = 5 * time.Millisecond
	defer cli3.Close()

	if _, err := cli3.WaitJob(context.Background(), "job-missing", nil); err == nil {
		t.Fatalf("expected 404 job poll to fail immediately")
	}
	if permAttempts.Load() != 1 {
		t.Fatalf("expected permanent 404 to NOT retry, got %d attempts", permAttempts.Load())
	}
}

func TestPerRequestDeadlinesAndLongOpTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(180 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/snapshot":
			_, _ = io.WriteString(w, `{"configVersion":1}`)
		case "/api/v1/subscriptions/sub-1/sync":
			_, _ = io.WriteString(w, `{"subscriptionId":"sub-1","changed":true,"ruleCount":3}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cli := New(Config{HTTPURL: srv.URL, Timeout: 80 * time.Millisecond})
	defer cli.Close()

	if cli.httpClient.Timeout != 0 {
		t.Fatalf("expected http.Client.Timeout to be 0 (per-request deadlines), got %v", cli.httpClient.Timeout)
	}
	// Normal call uses Config.Timeout (80ms) and times out against 180ms server.
	if _, err := cli.Snapshot(context.Background()); err == nil {
		t.Fatalf("expected Snapshot to time out with 80ms default timeout")
	}
	// Long operation (SyncSubscription) uses >=120s budget and succeeds against 180ms server.
	res, err := cli.SyncSubscription(context.Background(), "sub-1", SubscriptionSyncRequest{Force: true})
	if err != nil || !res.Changed || res.RuleCount != 3 {
		t.Fatalf("expected SyncSubscription to succeed with long request deadline, got res=%+v err=%v", res, err)
	}
}

func TestMultiProviderCDNTypesAndSecretConfiguredHint(t *testing.T) {
	// 1. Core v1 CDNProviderStatus / ProbeConfig.CDNCustomIPs / ConfigPatchRequest.CDNCustomIPs / Subscription / RuleProbeResult round-trip.
	rawSnap := `{
		"configVersion": 9,
		"cloudflare": {
			"enabled": true,
			"poolSize": 25,
			"customIps": ["104.16.0.1"],
			"providers": [
				{"id":"cloudflare","name":"Cloudflare","poolSize":25,"customIps":["104.16.0.1"]},
				{"id":"fastly","name":"Fastly","poolSize":12,"customIps":["151.101.1.69"]}
			]
		},
		"subscriptions": [
			{"id":"s1","name":"Cloud","url":"https://example.com/s.yaml","cachedCustomIps":["104.16.0.2"],"cachedIpFeeds":["https://example.com/feed.txt"]}
		],
		"lastResults": [
			{
				"ruleId":"r1","ruleName":"R1","group":"G","signature":"sig-v1","status":"ok",
				"candidates":[{"ip":"104.16.0.1","family":"ipv4","source":"cloudflare","tcpReachable":true,"tcpLatencyMs":15.5,"tlsValid":true,"score":15.5}],
				"resolverStats":[{"name":"DoH","type":"doh","address":"https://1.1.1.1/dns-query","success":true,"latencyMs":12.1}]
			}
		]
	}`
	var snap Snapshot
	if err := json.Unmarshal([]byte(rawSnap), &snap); err != nil {
		t.Fatalf("unmarshal v1 snapshot failed: %v", err)
	}
	if len(snap.Cloudflare.Providers) != 2 || snap.Cloudflare.Providers[1].ID != "fastly" || snap.Cloudflare.Providers[1].CustomIPs[0] != "151.101.1.69" {
		t.Fatalf("unexpected CDN providers: %+v", snap.Cloudflare.Providers)
	}
	if len(snap.Subscriptions) != 1 || len(snap.Subscriptions[0].CachedCustomIPs) != 1 || len(snap.Subscriptions[0].CachedIPFeeds) != 1 {
		t.Fatalf("unexpected subscription cached fields: %+v", snap.Subscriptions)
	}
	if len(snap.LastResults) != 1 || snap.LastResults[0].Signature != "sig-v1" || len(snap.LastResults[0].Candidates) != 1 || len(snap.LastResults[0].ResolverStats) != 1 {
		t.Fatalf("unexpected RuleProbeResult v1 fields: %+v", snap.LastResults)
	}
	cdnMap := map[string][]string{"fastly": {"151.101.1.69"}}
	patchBytes, err := json.Marshal(ConfigPatchRequest{CDNCustomIPs: &cdnMap})
	if err != nil || !strings.Contains(string(patchBytes), `"cdnCustomIPs":{"fastly":["151.101.1.69"]}`) {
		t.Fatalf("unexpected ConfigPatchRequest JSON: %s err=%v", string(patchBytes), err)
	}
	probeBytes, err := json.Marshal(ProbeConfig{CDNCustomIPs: cdnMap})
	if err != nil || !strings.Contains(string(probeBytes), `"cdnCustomIPs":{"fastly":["151.101.1.69"]}`) {
		t.Fatalf("unexpected ProbeConfig JSON: %s err=%v", string(probeBytes), err)
	}

	// 2. EndpointDescriptor.SecretConfigured + SecretSource hint when Secret == "".
	unauthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":{"code":"UNAUTHORIZED","message":"missing bearer secret"}}`)
	}))
	defer unauthSrv.Close()

	dir := t.TempDir()
	setClientTestPrivateDir(t, dir)
	epPath := filepath.Join(dir, "core-endpoint.json")
	epBytes, _ := json.Marshal(EndpointDescriptor{
		InstanceID:       "inst-1",
		ProtocolVersion:  "1.0",
		HTTPURL:          unauthSrv.URL,
		SecretConfigured: true,
		SecretSource:     "file",
		SecretFile:       "/etc/networkhelper/core.secret",
	})
	if err := os.WriteFile(epPath, epBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	setClientTestPrivateFile(t, epPath)

	prov := NewProvider(Config{DataDir: dir})
	defer prov.Close()
	cli := prov.Current()
	hint := cli.MissingSecretHint()
	if !strings.Contains(hint, "--secret-file") || !strings.Contains(hint, "/etc/networkhelper/core.secret") {
		t.Fatalf("expected actionable MissingSecretHint, got %q", hint)
	}
	_, err = cli.Snapshot(context.Background())
	if err == nil || !strings.Contains(err.Error(), "--secret-file") {
		t.Fatalf("expected 401 error to include MissingSecretHint, got %v", err)
	}
}

func TestHostsRawCDNRefreshProviderAndSpeedTestClient(t *testing.T) {
	var gotPutReq HostsRawWriteRequest
	var gotPutCtrlHeader string
	var gotRefreshQueries []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/hosts/raw":
			_, _ = io.WriteString(w, `{"path":"/etc/hosts","writable":true,"digest":"abc123","sizeBytes":18,"content":"127.0.0.1 localhost\n"}`)
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/hosts/raw":
			gotPutCtrlHeader = r.Header.Get("X-NH-Control")
			_ = json.NewDecoder(r.Body).Decode(&gotPutReq)
			_, _ = io.WriteString(w, `{"action":"manual","success":true,"hostsCommitted":true,"entryCount":1,"flush":{"status":"ok","attempts":1,"successes":1}}`)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/cloudflare/refresh":
			time.Sleep(120 * time.Millisecond)
			gotRefreshQueries = append(gotRefreshQueries, r.URL.RawQuery)
			_, _ = io.WriteString(w, `{
				"enabled":true,"source":"https://www.cloudflare.com/ips-v4","origin":"remote","poolSize":24,
				"providers":[
					{"id":"cloudflare","name":"Cloudflare","source":"https://www.cloudflare.com/ips-v4","origin":"remote","poolSize":24,"updatedAt":"2026-12-05T12:00:00Z"},
					{"id":"bunny","name":"Bunny CDN","source":"https://api.bunny.net/system/edgeserverlist","origin":"remote","poolSize":64,"updatedAt":"2026-12-05T12:00:00Z"}
				]
			}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/speed-test/status":
			_, _ = io.WriteString(w, `{"running":true,"enabled":true,"intervalSec":1800,"applyOnSuccess":true,"runCount":3,"lastAvgKBps":512.5,"lastMaxKBps":1024.0,"lastRunAt":"2026-12-05T11:00:00Z","nextRunAt":"2026-12-05T11:30:00Z"}`)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/speed-test/start":
			_, _ = io.WriteString(w, `{"running":true,"enabled":true,"intervalSec":1800,"applyOnSuccess":true,"runCount":3}`)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/speed-test/stop":
			_, _ = io.WriteString(w, `{"running":false,"enabled":true,"intervalSec":1800,"applyOnSuccess":true,"runCount":3}`)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/speed-test/run":
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{"jobId":"spd-42","kind":"probe","source":"speed-scheduler","status":"running"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	// Use short default timeout (60ms) to verify CloudflareRefreshProvider uses >=120s longRequestTimeout.
	cli := New(Config{HTTPURL: srv.URL, Timeout: 60 * time.Millisecond})
	defer cli.Close()

	// 1. HostsRaw + WriteHostsRaw (with 1s explicit ctx timeout > 60ms default, wait: withRequestDeadline clamps to min(ctx, cfg.Timeout), so test normal calls with default timeout).
	cliNorm := New(Config{HTTPURL: srv.URL})
	defer cliNorm.Close()

	doc, err := cliNorm.HostsRaw(context.Background())
	if err != nil || doc.Digest != "abc123" || !doc.Writable || doc.SizeBytes != 18 {
		t.Fatalf("HostsRaw unexpected result: doc=%+v err=%v", doc, err)
	}
	tVal := true
	out, err := cliNorm.WriteHostsRaw(context.Background(), HostsRawWriteRequest{
		Content:        "127.0.0.1 localhost\n104.16.0.1 example.com\n",
		ExpectedDigest: doc.Digest,
		CreateBackup:   &tVal,
		FlushDNS:       &tVal,
	})
	if err != nil || !out.Success || !out.HostsCommitted || out.Action != "manual" {
		t.Fatalf("WriteHostsRaw failed: out=%+v err=%v", out, err)
	}
	if gotPutCtrlHeader != "1" || gotPutReq.ExpectedDigest != "abc123" || gotPutReq.CreateBackup == nil || !*gotPutReq.CreateBackup || gotPutReq.FlushDNS == nil || !*gotPutReq.FlushDNS {
		t.Fatalf("unexpected PUT /api/v1/hosts/raw request: ctrl=%q req=%+v", gotPutCtrlHeader, gotPutReq)
	}

	// 2. CloudflareRefreshProvider (both all & bunny) succeeds with longRequestTimeout despite 60ms default timeout!
	cfAll, err := cli.CloudflareRefreshProvider(context.Background(), "")
	if err != nil || len(cfAll.Providers) != 2 || cfAll.Providers[1].ID != "bunny" || cfAll.Providers[1].Origin != "remote" {
		t.Fatalf("CloudflareRefreshProvider('') failed: cf=%+v err=%v", cfAll, err)
	}
	cfBunny, err := cli.CloudflareRefreshProvider(context.Background(), "bunny")
	if err != nil || cfBunny.Providers[1].Source != "https://api.bunny.net/system/edgeserverlist" {
		t.Fatalf("CloudflareRefreshProvider('bunny') failed: cf=%+v err=%v", cfBunny, err)
	}
	if len(gotRefreshQueries) != 2 || gotRefreshQueries[0] != "" || gotRefreshQueries[1] != "provider=bunny" {
		t.Fatalf("unexpected refresh queries: %v", gotRefreshQueries)
	}

	// 3. SpeedTestStatus / Start / Stop / Run (202 Accepted)
	st, err := cliNorm.SpeedTestStatus(context.Background())
	if err != nil || !st.Running || st.IntervalSec != 1800 || st.LastAvgKBps != 512.5 || st.LastMaxKBps != 1024.0 || st.LastRunAt.IsZero() {
		t.Fatalf("SpeedTestStatus failed: st=%+v err=%v", st, err)
	}
	stStart, err := cliNorm.SpeedTestStart(context.Background())
	if err != nil || !stStart.Running {
		t.Fatalf("SpeedTestStart failed: st=%+v err=%v", stStart, err)
	}
	stStop, err := cliNorm.SpeedTestStop(context.Background())
	if err != nil || stStop.Running {
		t.Fatalf("SpeedTestStop failed: st=%+v err=%v", stStop, err)
	}
	job, err := cliNorm.SpeedTestRun(context.Background())
	if err != nil || job.JobID != "spd-42" || job.Status != "running" {
		t.Fatalf("SpeedTestRun failed: job=%+v err=%v", job, err)
	}

	// 4. ConfigPatchRequest & ProbeConfig round-trip for CDNSources and SpeedTestSchedule.
	sources := map[string]string{"bunny": "https://api.bunny.net/system/edgeserverlist"}
	en := true
	iv := 900
	ap := false
	patchRaw, err := json.Marshal(ConfigPatchRequest{
		CDNSources: &sources,
		SpeedTestSchedule: &SpeedTestSchedulePatch{
			Enabled:        &en,
			IntervalSec:    &iv,
			ApplyOnSuccess: &ap,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	s := string(patchRaw)
	if !strings.Contains(s, `"cdnSources":{"bunny":"https://api.bunny.net/system/edgeserverlist"}`) ||
		!strings.Contains(s, `"speedTestSchedule":{"enabled":true,"intervalSec":900,"applyOnSuccess":false}`) {
		t.Fatalf("unexpected ConfigPatchRequest JSON: %s", s)
	}
	probeRaw, err := json.Marshal(ProbeConfig{CDNSources: sources})
	if err != nil || !strings.Contains(string(probeRaw), `"cdnSources":{"bunny":"https://api.bunny.net/system/edgeserverlist"}`) {
		t.Fatalf("unexpected ProbeConfig JSON: %s err=%v", string(probeRaw), err)
	}
}

func TestDetailedLoggingClientAPI(t *testing.T) {
	var gotLogsQuery string
	var deleteCalled atomic.Bool
	var deleteCtrlHeader string
	var gotSSECursor string
	var gotSSEAccept string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/snapshot":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{
				"configVersion": 14,
				"logging": {
					"level": "debug",
					"fileEnabled": true,
					"filePath": "/var/log/networkhelper/core.log",
					"fileSize": 4096,
					"maxFileMB": 10,
					"maxBackups": 3,
					"ringCount": 42,
					"ringCap": 2000,
					"totalLogged": 128,
					"components": ["control", "probe", "proxy"],
					"lastError": ""
				}
			}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/logs":
			gotLogsQuery = r.URL.RawQuery
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `[
				{"seq":11,"timestamp":"2026-12-06T10:00:00Z","level":"warn","component":"proxy","message":"tls retry","fields":{"port":443,"domain":"example.com"}}
			]`)
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/logs":
			deleteCalled.Store(true)
			deleteCtrlHeader = r.Header.Get("X-NH-Control")
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/events":
			gotSSECursor = r.URL.Query().Get("cursor")
			gotSSEAccept = r.Header.Get("Accept")
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
			fl, _ := w.(http.Flusher)
			_, _ = io.WriteString(w, ": connected\n\n")
			// Duplicate seq=5 should be skipped when sinceSeq=5.
			_, _ = io.WriteString(w, "id: 5\nevent: log.entry\ndata: {\"type\":\"log.entry\",\"seq\":5,\"payload\":{\"seq\":5,\"timestamp\":\"2026-12-06T10:00:00Z\",\"level\":\"info\",\"component\":\"core\",\"message\":\"dup\"}}\n\n")
			// Non-log event should be ignored.
			_, _ = io.WriteString(w, "id: 6\nevent: config.updated\ndata: {\"type\":\"config.updated\",\"seq\":6,\"payload\":{}}\n\n")
			// New log entry seq=6 with fields should be delivered.
			_, _ = io.WriteString(w, "id: 7\nevent: log.entry\ndata: {\"type\":\"log.entry\",\"seq\":7,\"payload\":{\"seq\":6,\"timestamp\":\"2026-12-06T10:00:01Z\",\"level\":\"error\",\"component\":\"probe\",\"message\":\"dial failed\",\"fields\":{\"ip\":\"104.16.0.1\",\"attempt\":2}}}\n\n")
			if fl != nil {
				fl.Flush()
			}
			<-r.Context().Done()
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cli := New(Config{HTTPURL: srv.URL})
	defer cli.Close()

	// 1. Snapshot.Logging round-trip
	snap, err := cli.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if snap.Logging.Level != "debug" || !snap.Logging.FileEnabled || snap.Logging.FilePath != "/var/log/networkhelper/core.log" ||
		snap.Logging.FileSize != 4096 || snap.Logging.MaxFileMB != 10 || snap.Logging.MaxBackups != 3 ||
		snap.Logging.RingCount != 42 || snap.Logging.RingCap != 2000 || snap.Logging.TotalLogged != 128 ||
		len(snap.Logging.Components) != 3 {
		t.Fatalf("unexpected Snapshot.Logging: %+v", snap.Logging)
	}

	// 2. ConfigPatchRequest logging fields JSON serialization
	lvl := "debug"
	fileOn := true
	maxMB := 20
	maxB := 5
	patchJSON, err := json.Marshal(ConfigPatchRequest{
		LogLevel:       &lvl,
		LogFileEnabled: &fileOn,
		LogMaxFileMB:   &maxMB,
		LogMaxBackups:  &maxB,
	})
	if err != nil {
		t.Fatal(err)
	}
	ps := string(patchJSON)
	for _, want := range []string{`"logLevel":"debug"`, `"logFileEnabled":true`, `"logMaxFileMB":20`, `"logMaxBackups":5`} {
		if !strings.Contains(ps, want) {
			t.Fatalf("expected %s in ConfigPatchRequest JSON: %s", want, ps)
		}
	}

	// 3. LogsWithQuery passes all query params and decodes Fields
	entries, err := cli.LogsWithQuery(context.Background(), LogsQuery{
		Level:     "warn",
		MinLevel:  "info",
		Component: "proxy",
		Query:     "tls",
		Limit:     250,
		SinceSeq:  10,
	})
	if err != nil {
		t.Fatalf("LogsWithQuery failed: %v", err)
	}
	for _, want := range []string{"level=warn", "minLevel=info", "component=proxy", "q=tls", "limit=250", "sinceSeq=10"} {
		if !strings.Contains(gotLogsQuery, want) {
			t.Fatalf("expected %q in GET /api/v1/logs query %q", want, gotLogsQuery)
		}
	}
	if len(entries) != 1 || entries[0].Seq != 11 || entries[0].Fields["domain"] != "example.com" || entries[0].Fields["port"] != float64(443) {
		t.Fatalf("unexpected LogsWithQuery entries: %+v", entries)
	}

	// Legacy Logs() delegates cleanly
	if _, err := cli.Logs(context.Background(), "error", 50); err != nil {
		t.Fatalf("Logs delegation failed: %v", err)
	}
	if !strings.Contains(gotLogsQuery, "level=error") || !strings.Contains(gotLogsQuery, "limit=50") {
		t.Fatalf("unexpected legacy Logs() query: %q", gotLogsQuery)
	}

	// 4. ClearLogs sends DELETE /api/v1/logs with X-NH-Control: 1
	if err := cli.ClearLogs(context.Background()); err != nil {
		t.Fatalf("ClearLogs failed: %v", err)
	}
	if !deleteCalled.Load() || deleteCtrlHeader != "1" {
		t.Fatalf("expected DELETE /api/v1/logs with X-NH-Control=1, got called=%v hdr=%q", deleteCalled.Load(), deleteCtrlHeader)
	}

	// 5. StreamLogEvents connects live (no ?cursor=), performs post-connect catch-up, deduplicates by LogEntry.Seq, ignores non-log events, and stops cleanly on cancel
	streamCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var received []LogEntry
	err = cli.StreamLogEvents(streamCtx, 0, func(e LogEntry) {
		received = append(received, e)
		if e.Seq == 6 {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled from StreamLogEvents, got %v", err)
	}
	if gotSSECursor != "" || gotSSEAccept != "text/event-stream" {
		t.Fatalf("expected SSE request without ?cursor= and Accept=text/event-stream, got cursor=%q accept=%q", gotSSECursor, gotSSEAccept)
	}
	if len(received) != 2 || received[0].Seq != 5 || received[1].Seq != 6 || received[1].Component != "probe" || received[1].Fields["ip"] != "104.16.0.1" {
		t.Fatalf("unexpected streamed log entries: %+v", received)
	}

	// 6. StreamLogEvents rejects non-SSE Content-Type
	badCT := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{}`)
	}))
	defer badCT.Close()
	cliBad := New(Config{HTTPURL: badCT.URL})
	defer cliBad.Close()
	if err := cliBad.StreamLogEvents(context.Background(), 0, nil); err == nil || !strings.Contains(err.Error(), "content-type") {
		t.Fatalf("expected StreamLogEvents to reject non-SSE content-type, got %v", err)
	}
}

func TestStreamLogEventsDecoupledCatchupResyncRestartAndAggregateCap(t *testing.T) {
	var sseCursors []string
	var backfillQueries []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/logs":
			backfillQueries = append(backfillQueries, r.URL.RawQuery)
			since := r.URL.Query().Get("sinceSeq")
			w.Header().Set("Content-Type", "application/json")
			switch since {
			case "5":
				// Catch-up returns seq 6 and 7 (7 will also arrive on SSE and must be deduplicated).
				_, _ = io.WriteString(w, `[
					{"seq":6,"timestamp":"2026-12-06T10:00:01Z","level":"info","component":"probe","message":"catchup-6"},
					{"seq":7,"timestamp":"2026-12-06T10:00:02Z","level":"info","component":"probe","message":"catchup-7"}
				]`)
			case "8":
				// Backfill triggered by resync_required returns seq 9 and 10.
				_, _ = io.WriteString(w, `[
					{"seq":9,"timestamp":"2026-12-06T10:00:04Z","level":"warn","component":"proxy","message":"resync-9"},
					{"seq":10,"timestamp":"2026-12-06T10:00:05Z","level":"warn","component":"proxy","message":"resync-10"}
				]`)
			default:
				_, _ = io.WriteString(w, `[]`)
			}
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/events":
			sseCursors = append(sseCursors, r.URL.Query().Get("cursor"))
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
			fl, _ := w.(http.Flusher)
			_, _ = io.WriteString(w, ": connected\n\n")
			// Overlapping seq=7 (already delivered by catch-up) must be deduplicated.
			_, _ = io.WriteString(w, "id: 901\nevent: log.entry\ndata: {\"instanceId\":\"inst-A\",\"type\":\"log.entry\",\"seq\":901,\"payload\":{\"seq\":7,\"level\":\"info\",\"component\":\"probe\",\"message\":\"dup-7\"}}\n\n")
			// Live seq=8 delivered.
			_, _ = io.WriteString(w, "id: 902\nevent: log.entry\ndata: {\"instanceId\":\"inst-A\",\"type\":\"log.entry\",\"seq\":902,\"payload\":{\"seq\":8,\"level\":\"info\",\"component\":\"probe\",\"message\":\"live-8\"}}\n\n")
			// resync_required triggers automatic backfill sinceSeq=8 -> delivers 9 & 10 in order.
			_, _ = io.WriteString(w, "id: 950\nevent: resync_required\ndata: {\"instanceId\":\"inst-A\",\"type\":\"resync_required\",\"seq\":950}\n\n")
			// Duplicate seq=10 after backfill must be skipped; seq=11 delivered.
			_, _ = io.WriteString(w, "id: 951\nevent: log.entry\ndata: {\"instanceId\":\"inst-A\",\"type\":\"log.entry\",\"seq\":951,\"payload\":{\"seq\":10,\"level\":\"warn\",\"component\":\"proxy\",\"message\":\"dup-10\"}}\n\n")
			_, _ = io.WriteString(w, "id: 952\nevent: log.entry\ndata: {\"instanceId\":\"inst-A\",\"type\":\"log.entry\",\"seq\":952,\"payload\":{\"seq\":11,\"level\":\"error\",\"component\":\"core\",\"message\":\"live-11\"}}\n\n")
			// Core restart (new instanceId inst-B) resets lastSeq so seq=1 is NOT dropped.
			_, _ = io.WriteString(w, "id: 1\nevent: log.entry\ndata: {\"instanceId\":\"inst-B\",\"type\":\"log.entry\",\"seq\":1,\"payload\":{\"seq\":1,\"level\":\"info\",\"component\":\"core\",\"message\":\"restarted-1\"}}\n\n")
			if fl != nil {
				fl.Flush()
			}
			<-r.Context().Done()
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cli := New(Config{HTTPURL: srv.URL})
	defer cli.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var got []LogEntry
	err := cli.StreamLogEvents(ctx, 5, func(e LogEntry) {
		got = append(got, e)
		if e.Message == "restarted-1" {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if len(sseCursors) != 1 || sseCursors[0] != "" {
		t.Fatalf("StreamLogEvents must NOT pass LogEntry.Seq as ?cursor=, got %v", sseCursors)
	}
	if len(backfillQueries) != 3 ||
		!strings.Contains(backfillQueries[0], "sinceSeq=5") || !strings.Contains(backfillQueries[0], "limit=2000") ||
		!strings.Contains(backfillQueries[1], "sinceSeq=8") || !strings.Contains(backfillQueries[1], "limit=2000") ||
		strings.Contains(backfillQueries[2], "sinceSeq=") || !strings.Contains(backfillQueries[2], "limit=2000") {
		t.Fatalf("unexpected backfill queries: %v", backfillQueries)
	}
	wantMsgs := []string{"catchup-6", "catchup-7", "live-8", "resync-9", "resync-10", "live-11", "restarted-1"}
	if len(got) != len(wantMsgs) {
		t.Fatalf("got %d entries (%+v), want %d (%v)", len(got), got, len(wantMsgs), wantMsgs)
	}
	for i, want := range wantMsgs {
		if got[i].Message != want {
			t.Fatalf("entry[%d] = %q (seq=%d), want %q", i, got[i].Message, got[i].Seq, want)
		}
	}

	// Aggregate SSE event payload cap (4 MiB) rejects multi-line events exceeding 4 MiB
	// even when each individual line is under the 1 MiB scanner line limit.
	bigChunk := strings.Repeat("x", 900*1024)
	capSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for i := 0; i < 5; i++ {
			_, _ = io.WriteString(w, "data: "+bigChunk+"\n")
		}
		_, _ = io.WriteString(w, "\n")
	}))
	defer capSrv.Close()
	cliCap := New(Config{HTTPURL: capSrv.URL})
	defer cliCap.Close()
	if err := cliCap.StreamLogEvents(context.Background(), 0, nil); err == nil || !strings.Contains(err.Error(), "exceeded") {
		t.Fatalf("expected >4 MiB multi-line SSE event to fail with limit error, got %v", err)
	}
}

func TestIPAutoUpdatePatchClearCustomFeedURLsAndContractParity(t *testing.T) {
	// Explicit non-nil empty slice marshals "customFeedUrls":[], whereas nil omits the key.
	empty := []string{}
	clearRaw, err := json.Marshal(IPAutoUpdatePatch{CustomFeedURLs: &empty})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(clearRaw), `"customFeedUrls":[]`) {
		t.Fatalf("expected explicit empty customFeedUrls array in JSON, got %s", string(clearRaw))
	}
	keepRaw, err := json.Marshal(IPAutoUpdatePatch{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(keepRaw), "customFeedUrls") {
		t.Fatalf("expected nil CustomFeedURLs to be omitted from JSON, got %s", string(keepRaw))
	}

	// CandidateMetric.TLSLatencyMs round-trips and omits when zero.
	var cm CandidateMetric
	if err := json.Unmarshal([]byte(`{"ip":"104.16.0.1","family":"ipv4","source":"cloudflare","tcpReachable":true,"tcpLatencyMs":1.2,"tlsChecked":true,"tlsValid":true,"tlsLatencyMs":42.75,"score":42.75}`), &cm); err != nil {
		t.Fatal(err)
	}
	if cm.TLSLatencyMs != 42.75 {
		t.Fatalf("expected TLSLatencyMs=42.75, got %v", cm.TLSLatencyMs)
	}
	cmJSON, err := json.Marshal(cm)
	if err != nil || !strings.Contains(string(cmJSON), `"tlsLatencyMs":42.75`) {
		t.Fatalf("expected tlsLatencyMs in marshaled CandidateMetric: %s err=%v", string(cmJSON), err)
	}
	cmZeroJSON, err := json.Marshal(CandidateMetric{IP: "1.1.1.1"})
	if err != nil || strings.Contains(string(cmZeroJSON), "tlsLatencyMs") {
		t.Fatalf("expected zero TLSLatencyMs to be omitted: %s err=%v", string(cmZeroJSON), err)
	}

	// All 16+ optional time.Time fields omit zero values instead of emitting 0001-01-01T00:00:00Z.
	zeroSnap := Snapshot{
		Info:          CoreInfo{Version: "1.4.2", StartedAt: time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)},
		Proxy:         ProxyStatus{Listen: "127.0.0.1:443"},
		CA:            CAStatus{CADir: "/tmp/ca"},
		Scheduler:     SchedulerStatus{RefreshIntervalSec: 1800},
		Cloudflare:    CloudflarePoolStatus{Enabled: true},
		IPAutoUpdate:  IPAutoUpdateStatus{IntervalSec: 3600},
		Subscriptions: []Subscription{{ID: "s1", Name: "Sub", URL: "https://example.com/s.yaml"}},
		ActiveJob:     &JobSnapshot{JobID: "j1", Kind: "probe", Status: "running", StartedAt: time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC), UpdatedAt: time.Date(2026, 12, 6, 12, 0, 1, 0, time.UTC)},
	}
	snapBytes, err := json.Marshal(zeroSnap)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(snapBytes), "0001-01-01") {
		t.Fatalf("expected all optional zero time.Time fields to be omitted via omitzero, got %s", string(snapBytes))
	}
	epBytes, err := json.Marshal(EndpointDescriptor{InstanceID: "i1", ProtocolVersion: "1.0"})
	if err != nil || strings.Contains(string(epBytes), "0001-01-01") {
		t.Fatalf("expected zero EndpointDescriptor.StartedAt to be omitted: %s err=%v", string(epBytes), err)
	}
}

func TestPreConnectCoreRestartBackfillAndHostsHostname(t *testing.T) {
	// Seeded knownInstanceID="inst-A" with sinceLogSeq=50 detects pre-connect restart to "inst-B",
	// resets lastSeq=0, immediately backfills seq 1..2 from inst-B, then delivers SSE seq 3 without drops.
	var queries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/logs":
			queries = append(queries, r.URL.RawQuery)
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Query().Get("sinceSeq") == "50" {
				// New inst-B has seqs 1..2 only, so sinceSeq=50 returns empty.
				_, _ = io.WriteString(w, `[]`)
				return
			}
			// Post-reset backfill (sinceSeq omitted / 0) returns inst-B's early logs 1..2.
			_, _ = io.WriteString(w, `[
				{"seq":1,"level":"info","component":"core","message":"instB-boot-1"},
				{"seq":2,"level":"info","component":"core","message":"instB-boot-2"}
			]`)
		case "/api/v1/events":
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
			fl, _ := w.(http.Flusher)
			_, _ = io.WriteString(w, ": connected\n\n")
			_, _ = io.WriteString(w, "id: 3\nevent: log.entry\ndata: {\"instanceId\":\"inst-B\",\"type\":\"log.entry\",\"seq\":3,\"payload\":{\"seq\":3,\"level\":\"warn\",\"component\":\"proxy\",\"message\":\"instB-live-3\"}}\n\n")
			if fl != nil {
				fl.Flush()
			}
			<-r.Context().Done()
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cli := New(Config{HTTPURL: srv.URL})
	defer cli.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var got []LogEntry
	err := cli.StreamLogEventsWithInstance(ctx, 50, "inst-A", func(e LogEntry) {
		got = append(got, e)
		if e.Seq == 3 {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if len(queries) != 2 || !strings.Contains(queries[0], "sinceSeq=50") || strings.Contains(queries[1], "sinceSeq=") {
		t.Fatalf("expected initial sinceSeq=50 then full reset backfill, got %v", queries)
	}
	want := []string{"instB-boot-1", "instB-boot-2", "instB-live-3"}
	if len(got) != len(want) {
		t.Fatalf("got %d entries (%+v), want %v", len(got), got, want)
	}
	for i, wmsg := range want {
		if got[i].Message != wmsg {
			t.Fatalf("entry[%d] = %q, want %q", i, got[i].Message, wmsg)
		}
	}

	// Strict IsValidHostsHostname matching Core rules.
	for _, valid := range []string{"localhost", "example.com", "a_b-1.sub.example.com", strings.Repeat("a", 255)} {
		if !IsValidHostsHostname(valid) {
			t.Errorf("expected IsValidHostsHostname(%q) = true", valid)
		}
	}
	for _, invalid := range []string{"", ".", "..", "a..b.com", "https://example.com", "foo/bar", "foo bar", "#comment", "host:443", "例.jp", strings.Repeat("a", 256)} {
		if IsValidHostsHostname(invalid) {
			t.Errorf("expected IsValidHostsHostname(%q) = false", invalid)
		}
	}
}

func TestSnapshotDisplayProxySNIModeAndSuppressUnanchoredResync(t *testing.T) {
	// 1. DisplayProxySNIMode prefers persisted config.proxy.sniMode and annotates divergent active mode.
	s1 := Snapshot{
		Config: map[string]any{"proxy": map[string]any{"sniMode": "auto"}},
		Proxy:  ProxyStatus{Running: false, SNIMode: "none"},
	}
	if got := s1.ConfiguredProxySNIMode(); got != "auto" {
		t.Fatalf("ConfiguredProxySNIMode = %q, want auto", got)
	}
	if got := s1.DisplayProxySNIMode(); got != "auto" {
		t.Fatalf("stopped proxy DisplayProxySNIMode = %q, want auto", got)
	}

	s2 := Snapshot{
		Config: map[string]any{"proxy": map[string]any{"sniMode": "auto"}},
		Proxy:  ProxyStatus{Running: true, SNIMode: "none"},
	}
	if got := s2.DisplayProxySNIMode(); got != "auto (active: none)" {
		t.Fatalf("divergent running proxy DisplayProxySNIMode = %q, want 'auto (active: none)'", got)
	}

	s3 := Snapshot{
		Config: map[string]any{"proxy": map[string]any{"sniMode": "fake"}},
		Proxy:  ProxyStatus{Running: true, SNIMode: "fake"},
	}
	if got := s3.DisplayProxySNIMode(); got != "fake" {
		t.Fatalf("matching running proxy DisplayProxySNIMode = %q, want fake", got)
	}

	// 2. StreamLogEventsWithOptions with SuppressUnanchored=true does NOT dump historic logs on resync_required when unanchored (SinceSeq=0).
	var logQueries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/logs":
			logQueries = append(logQueries, r.URL.RawQuery)
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `[{"seq":40,"level":"info","component":"core","message":"old-history"}]`)
		case "/api/v1/events":
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
			fl, _ := w.(http.Flusher)
			_, _ = io.WriteString(w, ": connected\n\n")
			_, _ = io.WriteString(w, "id: 41\nevent: resync_required\ndata: {\"instanceId\":\"inst-Z\",\"type\":\"resync_required\",\"seq\":41}\n\n")
			_, _ = io.WriteString(w, "id: 42\nevent: log.entry\ndata: {\"instanceId\":\"inst-Z\",\"type\":\"log.entry\",\"seq\":42,\"payload\":{\"seq\":41,\"level\":\"info\",\"component\":\"core\",\"message\":\"live-after-resync\"}}\n\n")
			if fl != nil {
				fl.Flush()
			}
			<-r.Context().Done()
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cli := New(Config{HTTPURL: srv.URL})
	defer cli.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var got []LogEntry
	var lastReportedSeq int64
	var lastReportedInst string
	err := cli.StreamLogEventsWithOptions(ctx, StreamLogsOptions{
		SinceSeq:           0,
		SuppressUnanchored: true,
		OnState: func(seq int64, instanceID string) {
			lastReportedSeq = seq
			lastReportedInst = instanceID
		},
	}, func(e LogEntry) {
		got = append(got, e)
		if e.Seq == 41 {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if len(got) != 1 || got[0].Message != "live-after-resync" {
		t.Fatalf("expected only live-after-resync (no historic dump), got %+v", got)
	}
	if len(logQueries) != 1 || !strings.Contains(logQueries[0], "limit=1") {
		t.Fatalf("expected only anchor query with limit=1, got %v", logQueries)
	}
	if lastReportedSeq != 41 || lastReportedInst != "inst-Z" {
		t.Fatalf("unexpected OnState: seq=%d inst=%q", lastReportedSeq, lastReportedInst)
	}
}

func TestClientIPCAuthoritativeNoTCPDowngradeAndUnverifiedDefaultSecretFailClosed(t *testing.T) {
	var tcpHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tcpHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"configVersion":1}`)
	}))
	defer srv.Close()

	missingIPC := filepath.Join(t.TempDir(), "nonexistent-core.sock")
	if runtime.GOOS == "windows" {
		missingIPC = `\\.\pipe\nh-nonexistent-hardening-ipc-test`
	}

	// 1. endpointReachable MUST NOT fall back to TCP when IPCPath is non-empty and unreachable.
	if endpointReachable(EndpointDescriptor{HTTPURL: srv.URL, IPCPath: missingIPC}) {
		t.Fatalf("expected endpointReachable to return false when IPCPath is unreachable (must not probe TCP)")
	}
	if tcpHits.Load() != 0 {
		t.Fatalf("expected 0 TCP hits during endpointReachable with unreachable IPCPath, got %d", tcpHits.Load())
	}

	// 2. Explicit or discovered IPCPath is authoritative: client MUST fail over IPC and NEVER downgrade to TCP.
	cliExplicit := New(Config{
		HTTPURL: srv.URL,
		IPCPath: missingIPC,
		Secret:  "ipc-authoritative-secret-0123456789",
		Timeout: 500 * time.Millisecond,
	})
	defer cliExplicit.Close()
	if !cliExplicit.usingIPC {
		t.Fatalf("expected usingIPC=true when IPCPath is set")
	}
	if _, err := cliExplicit.Snapshot(context.Background()); err == nil {
		t.Fatalf("expected Snapshot over nonexistent IPCPath to fail")
	}
	if tcpHits.Load() != 0 {
		t.Fatalf("expected 0 TCP hits after failed IPC request (must never downgrade to TCP), got %d", tcpHits.Load())
	}

	cliDiscovered := newWithDescriptor(Config{
		HTTPURL: srv.URL,
		IPCPath: missingIPC,
		Secret:  "ipc-authoritative-secret-0123456789",
		Timeout: 500 * time.Millisecond,
	}, EndpointDescriptor{
		HTTPURL: srv.URL,
		IPCPath: missingIPC,
		Secret:  "ipc-authoritative-secret-0123456789",
	}, true)
	defer cliDiscovered.Close()
	if !cliDiscovered.usingIPC {
		t.Fatalf("expected usingIPC=true for discovered IPC descriptor")
	}
	if _, err := cliDiscovered.Snapshot(context.Background()); err == nil {
		t.Fatalf("expected discovered IPC Snapshot over nonexistent pipe/socket to fail")
	}
	if tcpHits.Load() != 0 {
		t.Fatalf("expected 0 TCP hits for discovered IPC descriptor, got %d", tcpHits.Load())
	}

	// 3. Hardcoded default fallback (no discovered descriptor, no explicit HTTPURL/IPCPath):
	//    - WITH a secret -> MUST fail closed (never leak Bearer secret to unverified default port).
	//    - WITHOUT a secret -> allowed cleanly (cli.Err() == nil).
	cliWithSecret := newWithDescriptor(Config{
		DataDir: t.TempDir(),
		Secret:  "user-provided-secret-0123456789",
	}, EndpointDescriptor{}, false)
	defer cliWithSecret.Close()
	if cliWithSecret.Err() == nil {
		t.Fatalf("expected cli.Err() != nil when falling back to unverified default endpoint with Secret set")
	}
	if _, err := cliWithSecret.Snapshot(context.Background()); err == nil {
		t.Fatalf("expected Snapshot to fail closed with Secret on unverified default endpoint")
	}

	cliNoSecret := newWithDescriptor(Config{
		DataDir: t.TempDir(),
	}, EndpointDescriptor{}, false)
	defer cliNoSecret.Close()
	if cliNoSecret.Err() != nil {
		t.Fatalf("expected cli.Err() == nil when falling back to default endpoint without Secret, got %v", cliNoSecret.Err())
	}
}

func TestApplyRuleSelectionUsesOneVersionedRequest(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/rules/selection" {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		var body struct {
			Expected int64    `json:"expectedVersion"`
			IDs      []string `json:"enabledRuleIds"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Expected != 109 || len(body.IDs) != 2 || body.IDs[0] != "Review" || body.IDs[1] != "review" {
			t.Errorf("selection body=%+v err=%v", body, err)
		}
		_ = json.NewEncoder(w).Encode(RulesResponse{Version: 110})
	}))
	defer server.Close()
	cli := New(Config{HTTPURL: server.URL})
	defer cli.Close()
	got, err := cli.ApplyRuleSelection(context.Background(), RuleSelectionRequest{ExpectedVersion: 109, EnabledRuleIDs: []string{"Review", "review"}})
	if err != nil || got.Version != 110 {
		t.Fatalf("reply=%+v err=%v", got, err)
	}
}

func TestRestoreRulesSingleVersionedBatch(t *testing.T) {
	for _, tc := range []struct {
		name    string
		status  int
		reply   string
		wantErr bool
	}{
		{"complete", 200, `{"version":19,"imported":2,"total":21}`, false},
		{"unconfirmed", 200, `{"version":19,"imported":1,"total":21}`, true},
		{"conflict", 409, `{"error":{"code":"VERSION_CONFLICT","message":"stale"}}`, true},
		{"legacy Core", 404, `{"error":{"code":"NOT_FOUND","message":"unsupported"}}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Method != http.MethodPost || r.URL.Path != "/api/v1/rules/restore" {
					t.Errorf("%s %s", r.Method, r.URL.Path)
				}
				var body struct {
					Expected int64  `json:"expectedVersion"`
					Rules    []Rule `json:"rules"`
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Expected != 18 || len(body.Rules) != 2 ||
					body.Rules[0].ID != "custom-1" || body.Rules[1].ID != "custom-2" || body.Rules[1].TLSCheck == nil || *body.Rules[1].TLSCheck {
					t.Errorf("body=%+v err=%v", body, err)
				}
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.reply)
			}))
			defer server.Close()
			cli := New(Config{HTTPURL: server.URL})
			defer cli.Close()
			got, err := cli.RestoreRules(context.Background(), RuleRestoreRequest{
				ExpectedVersion: 18, Rules: []Rule{{ID: "custom-1", Domains: []string{"one.example"}}, {ID: "custom-2", TLSCheck: new(bool), Domains: []string{"two.example"}}},
			})
			if (err != nil) != tc.wantErr || calls.Load() != 1 || (!tc.wantErr && (got.Imported != 2 || got.Version != 19)) {
				t.Fatalf("reply=%+v err=%v requests=%d", got, err, calls.Load())
			}
		})
	}
}
