package client

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Config configures how NetworkHelper-TUI connects to NetworkHelper-Core.
type Config struct {
	HTTPURL  string
	IPCPath  string
	Secret   string
	DataDir  string
	Language string
	Timeout  time.Duration
}

// Client is a completely decoupled Control API v1 HTTP/SSE/IPC client.
type Client struct {
	cfg        Config
	baseURL    string
	usingIPC   bool
	transport  *http.Transport
	httpClient *http.Client
	sseClient  *http.Client
	langMu     sync.RWMutex
	lang       string
}

// Discover reads core-endpoint.json from dataDir or standard OS config directories.
func Discover(dataDir string) (EndpointDescriptor, bool) {
	candidates := []string{}
	if strings.TrimSpace(dataDir) != "" {
		candidates = append(candidates, filepath.Join(dataDir, "core-endpoint.json"))
	}
	if envDir := strings.TrimSpace(os.Getenv("NETWORKHELPER_DATA_DIR")); envDir != "" {
		candidates = append(candidates, filepath.Join(envDir, "core-endpoint.json"))
	}
	if base, err := os.UserConfigDir(); err == nil {
		candidates = append(candidates, filepath.Join(base, "networkhelper-core", "core-endpoint.json"))
	}
	// Unified system service locations across Core, Desktop, and TUI
	candidates = append(candidates,
		`/var/lib/networkhelper-core/core-endpoint.json`,
		`/Library/Application Support/NetworkHelper/core/core-endpoint.json`,
		`/Library/Application Support/networkhelper-core/core-endpoint.json`,
		`C:\ProgramData\NetworkHelper\core\core-endpoint.json`,
	)

	for _, p := range candidates {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var desc EndpointDescriptor
		if json.Unmarshal(raw, &desc) == nil && (desc.HTTPURL != "" || desc.IPCPath != "") {
			return desc, true
		}
	}
	return EndpointDescriptor{}, false
}

// New constructs a Client, auto-discovering core-endpoint.json if URL/IPC are omitted.
func New(cfg Config) *Client {
	if cfg.HTTPURL == "" && cfg.IPCPath == "" {
		if desc, ok := Discover(cfg.DataDir); ok {
			cfg.HTTPURL = desc.HTTPURL
			cfg.IPCPath = desc.IPCPath
			if cfg.Secret == "" {
				cfg.Secret = desc.Secret
			}
		}
	}
	if cfg.HTTPURL == "" && cfg.IPCPath == "" {
		cfg.HTTPURL = "http://127.0.0.1:35566"
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 30 * time.Second
	}

	tr := &http.Transport{
		MaxIdleConns:    16,
		IdleConnTimeout: 60 * time.Second,
	}
	baseURL := strings.TrimRight(cfg.HTTPURL, "/")
	useIPC := false
	// Prefer OS-authenticated local IPC (Unix socket / Named Pipe) when explicitly configured or reachable.
	if cfg.IPCPath != "" {
		if cfg.HTTPURL == "" {
			useIPC = true
		} else {
			probeCtx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
			if conn, err := dialIPC(probeCtx, cfg.IPCPath); err == nil {
				_ = conn.Close()
				useIPC = true
			}
			cancel()
		}
	}
	if useIPC {
		baseURL = "http://127.0.0.1"
		ipcTarget := cfg.IPCPath
		tr.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialIPC(ctx, ipcTarget)
		}
	}

	return &Client{
		cfg:       cfg,
		baseURL:   baseURL,
		usingIPC:  useIPC,
		transport: tr,
		httpClient: &http.Client{
			Transport: tr,
			Timeout:   cfg.Timeout,
		},
		sseClient: &http.Client{
			Transport: tr.Clone(),
		},
		lang: strings.TrimSpace(cfg.Language),
	}
}

// SetLanguage sets the Accept-Language header sent on subsequent API requests to Core.
func (c *Client) SetLanguage(lang string) {
	c.langMu.Lock()
	c.lang = strings.TrimSpace(lang)
	c.langMu.Unlock()
}

func (c *Client) currentLanguage() string {
	c.langMu.RLock()
	defer c.langMu.RUnlock()
	return c.lang
}

// BaseURL returns the resolved HTTP base URL for proxy forwarding.
func (c *Client) BaseURL() string { return c.baseURL }

// Secret returns the configured Bearer token.
func (c *Client) Secret() string { return c.cfg.Secret }

// Transport returns the underlying HTTP RoundTripper (supports both HTTP and UDS/NamedPipe!).
func (c *Client) Transport() http.RoundTripper { return c.transport }

// EndpointSummary returns a human-readable connection target string.
func (c *Client) EndpointSummary() string {
	if c.usingIPC && c.cfg.IPCPath != "" {
		return "ipc://" + c.cfg.IPCPath
	}
	return c.baseURL
}

func (c *Client) do(ctx context.Context, method, path string, reqBody any, dst any) error {
	var rdr io.Reader
	if reqBody != nil {
		raw, err := json.Marshal(reqBody)
		if err != nil {
			return err
		}
		rdr = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, rdr)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if method != http.MethodGet && method != http.MethodHead {
		req.Header.Set("X-NH-Control", "1")
	}
	if c.cfg.Secret != "" {
		req.Header.Set("Authorization", "Bearer "+c.cfg.Secret)
	}
	if lang := c.currentLanguage(); lang != "" {
		req.Header.Set("Accept-Language", lang)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		var env ErrorEnvelope
		if json.Unmarshal(body, &env) == nil && env.Error.Code != "" {
			env.Error.Status = resp.StatusCode
			return &env.Error
		}
		return &APIError{Code: "HTTP_ERROR", Message: strings.TrimSpace(string(body)), Status: resp.StatusCode}
	}
	if dst != nil && len(body) > 0 {
		return json.Unmarshal(body, dst)
	}
	return nil
}

func (c *Client) Healthz(ctx context.Context) error {
	return c.do(ctx, http.MethodGet, "/api/v1/healthz", nil, nil)
}

func (c *Client) Info(ctx context.Context) (CoreInfo, error) {
	var out CoreInfo
	return out, c.do(ctx, http.MethodGet, "/api/v1/info", nil, &out)
}

func (c *Client) Snapshot(ctx context.Context) (Snapshot, error) {
	var out Snapshot
	return out, c.do(ctx, http.MethodGet, "/api/v1/snapshot", nil, &out)
}

func (c *Client) GetJob(ctx context.Context, id string) (JobSnapshot, error) {
	var out JobSnapshot
	return out, c.do(ctx, http.MethodGet, "/api/v1/jobs/"+url.PathEscape(id), nil, &out)
}

func (c *Client) CancelJob(ctx context.Context, id string) (JobSnapshot, error) {
	var out JobSnapshot
	return out, c.do(ctx, http.MethodPost, "/api/v1/jobs/"+url.PathEscape(id)+"/cancel", map[string]any{}, &out)
}

func (c *Client) StartProbe(ctx context.Context, ruleIDs []string, fresh, withSpeed bool) (JobSnapshot, error) {
	var out JobSnapshot
	err := c.do(ctx, http.MethodPost, "/api/v1/jobs/probe", map[string]any{
		"ruleIds":   ruleIDs,
		"fresh":     fresh,
		"withSpeed": withSpeed,
		"source":    "nhctl",
	}, &out)
	return out, err
}

func (c *Client) StartPreview(ctx context.Context, ruleIDs []string, fresh, withSpeed bool) (JobSnapshot, error) {
	var out JobSnapshot
	err := c.do(ctx, http.MethodPost, "/api/v1/apply/previews", map[string]any{
		"ruleIds":   ruleIDs,
		"fresh":     fresh,
		"withSpeed": withSpeed,
		"source":    "nhctl",
	}, &out)
	return out, err
}

func (c *Client) CommitPreview(ctx context.Context, planID string) (ApplyOutcome, error) {
	var out ApplyOutcome
	return out, c.do(ctx, http.MethodPost, "/api/v1/apply/previews/"+url.PathEscape(planID)+"/commit", map[string]any{}, &out)
}

func (c *Client) StartApply(ctx context.Context, ruleIDs []string, fresh, withSpeed bool) (JobSnapshot, error) {
	var out JobSnapshot
	err := c.do(ctx, http.MethodPost, "/api/v1/hosts/apply", map[string]any{
		"ruleIds":   ruleIDs,
		"fresh":     fresh,
		"withSpeed": withSpeed,
		"source":    "nhctl",
	}, &out)
	return out, err
}

func (c *Client) RestoreHosts(ctx context.Context, fromBackup bool) (ApplyOutcome, error) {
	var out ApplyOutcome
	return out, c.do(ctx, http.MethodPost, "/api/v1/hosts/restore", map[string]any{"fromBackup": fromBackup}, &out)
}

func (c *Client) StartHealthCheck(ctx context.Context) (JobSnapshot, error) {
	var out JobSnapshot
	return out, c.do(ctx, http.MethodPost, "/api/v1/jobs/health", map[string]any{"source": "nhctl"}, &out)
}

func (c *Client) StartResolverBench(ctx context.Context, domain string) (JobSnapshot, error) {
	var out JobSnapshot
	return out, c.do(ctx, http.MethodPost, "/api/v1/jobs/resolvers", map[string]any{"domain": domain, "source": "nhctl"}, &out)
}

func (c *Client) ListRules(ctx context.Context) (RulesResponse, error) {
	var out RulesResponse
	return out, c.do(ctx, http.MethodGet, "/api/v1/rules", nil, &out)
}

func (c *Client) UpsertRule(ctx context.Context, r Rule) (RulesResponse, error) {
	var out RulesResponse
	return out, c.do(ctx, http.MethodPost, "/api/v1/rules", r, &out)
}

func (c *Client) PatchRule(ctx context.Context, id string, p RulePatch) (RulesResponse, error) {
	var out RulesResponse
	return out, c.do(ctx, http.MethodPatch, "/api/v1/rules/"+url.PathEscape(id), p, &out)
}

func (c *Client) DeleteRule(ctx context.Context, id string) (RulesResponse, error) {
	var out RulesResponse
	return out, c.do(ctx, http.MethodDelete, "/api/v1/rules/"+url.PathEscape(id), nil, &out)
}

func (c *Client) ToggleGroup(ctx context.Context, group string, enabled bool) (GroupToggleResponse, error) {
	var out GroupToggleResponse
	return out, c.do(ctx, http.MethodPost, "/api/v1/rules/group-toggle", map[string]any{"group": group, "enabled": enabled}, &out)
}

func (c *Client) ImportRules(ctx context.Context, content, rawURL string) (RuleImportResponse, error) {
	var out RuleImportResponse
	return out, c.do(ctx, http.MethodPost, "/api/v1/rules/import", map[string]any{"content": content, "url": rawURL}, &out)
}

func (c *Client) ExportRulesYAML(ctx context.Context) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/api/v1/rules/export", nil)
	if err != nil {
		return nil, err
	}
	if c.cfg.Secret != "" {
		req.Header.Set("Authorization", "Bearer "+c.cfg.Secret)
	}
	if lang := c.currentLanguage(); lang != "" {
		req.Header.Set("Accept-Language", lang)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 8<<20))
}

func (c *Client) PatchConfig(ctx context.Context, patch map[string]any) (map[string]any, error) {
	var out map[string]any
	return out, c.do(ctx, http.MethodPatch, "/api/v1/config", patch, &out)
}

func (c *Client) ProxyStart(ctx context.Context) (ProxyStatus, error) {
	var out ProxyStatus
	return out, c.do(ctx, http.MethodPost, "/api/v1/proxy/start", map[string]any{}, &out)
}

func (c *Client) ProxyStop(ctx context.Context) (ProxyStatus, error) {
	var out ProxyStatus
	return out, c.do(ctx, http.MethodPost, "/api/v1/proxy/stop", map[string]any{}, &out)
}

func (c *Client) ProxyRestart(ctx context.Context) (ProxyStatus, error) {
	var out ProxyStatus
	return out, c.do(ctx, http.MethodPost, "/api/v1/proxy/restart", map[string]any{}, &out)
}

func (c *Client) CAInit(ctx context.Context) (CAStatus, error) {
	var out CAStatus
	return out, c.do(ctx, http.MethodPost, "/api/v1/ca/init", map[string]any{}, &out)
}

func (c *Client) CAInstall(ctx context.Context) (CAStatus, error) {
	var out CAStatus
	return out, c.do(ctx, http.MethodPost, "/api/v1/ca/install", map[string]any{}, &out)
}

func (c *Client) CARemove(ctx context.Context) (CAStatus, error) {
	var out CAStatus
	return out, c.do(ctx, http.MethodPost, "/api/v1/ca/remove", map[string]any{}, &out)
}

func (c *Client) RedirectInstall(ctx context.Context) (RedirectStatus, error) {
	var out RedirectStatus
	return out, c.do(ctx, http.MethodPost, "/api/v1/redirect/install", map[string]any{}, &out)
}

func (c *Client) RedirectRemove(ctx context.Context) (RedirectStatus, error) {
	var out RedirectStatus
	return out, c.do(ctx, http.MethodPost, "/api/v1/redirect/remove", map[string]any{}, &out)
}

func (c *Client) SchedulerStart(ctx context.Context, refreshSec, healthSec *int) (SchedulerStatus, error) {
	body := map[string]any{}
	if refreshSec != nil {
		body["refreshIntervalSec"] = *refreshSec
	}
	if healthSec != nil {
		body["healthCheckSec"] = *healthSec
	}
	var out SchedulerStatus
	return out, c.do(ctx, http.MethodPost, "/api/v1/scheduler/start", body, &out)
}

func (c *Client) SchedulerStop(ctx context.Context) (SchedulerStatus, error) {
	var out SchedulerStatus
	return out, c.do(ctx, http.MethodPost, "/api/v1/scheduler/stop", map[string]any{}, &out)
}

func (c *Client) CloudflareRefresh(ctx context.Context) (CloudflarePoolStatus, error) {
	var out CloudflarePoolStatus
	return out, c.do(ctx, http.MethodPost, "/api/v1/cloudflare/refresh", map[string]any{}, &out)
}

func (c *Client) ListSubscriptions(ctx context.Context) (SubscriptionsResponse, error) {
	var out SubscriptionsResponse
	return out, c.do(ctx, http.MethodGet, "/api/v1/subscriptions", nil, &out)
}

func (c *Client) UpsertSubscription(ctx context.Context, sub Subscription) (SubscriptionsResponse, error) {
	var out SubscriptionsResponse
	return out, c.do(ctx, http.MethodPost, "/api/v1/subscriptions", sub, &out)
}

func (c *Client) PatchSubscription(ctx context.Context, id string, patch SubscriptionPatch) (SubscriptionsResponse, error) {
	var out SubscriptionsResponse
	return out, c.do(ctx, http.MethodPatch, "/api/v1/subscriptions/"+url.PathEscape(id), patch, &out)
}

func (c *Client) DeleteSubscription(ctx context.Context, id string, removeRules bool) (SubscriptionsResponse, error) {
	p := "/api/v1/subscriptions/" + url.PathEscape(id)
	if !removeRules {
		p += "?removeRules=false"
	}
	var out SubscriptionsResponse
	return out, c.do(ctx, http.MethodDelete, p, nil, &out)
}

func (c *Client) SyncSubscription(ctx context.Context, id string, req SubscriptionSyncRequest) (SubscriptionSyncResult, error) {
	var out SubscriptionSyncResult
	return out, c.do(ctx, http.MethodPost, "/api/v1/subscriptions/"+url.PathEscape(id)+"/sync", req, &out)
}

func (c *Client) SyncAllSubscriptions(ctx context.Context, req SubscriptionSyncRequest) ([]SubscriptionSyncResult, error) {
	var out []SubscriptionSyncResult
	return out, c.do(ctx, http.MethodPost, "/api/v1/subscriptions/sync-all", req, &out)
}

func (c *Client) IPAutoUpdateStatus(ctx context.Context) (IPAutoUpdateStatus, error) {
	var out IPAutoUpdateStatus
	return out, c.do(ctx, http.MethodGet, "/api/v1/ip-update/status", nil, &out)
}

func (c *Client) IPAutoUpdateStart(ctx context.Context) (IPAutoUpdateStatus, error) {
	var out IPAutoUpdateStatus
	return out, c.do(ctx, http.MethodPost, "/api/v1/ip-update/start", map[string]any{}, &out)
}

func (c *Client) IPAutoUpdateStop(ctx context.Context) (IPAutoUpdateStatus, error) {
	var out IPAutoUpdateStatus
	return out, c.do(ctx, http.MethodPost, "/api/v1/ip-update/stop", map[string]any{}, &out)
}

func (c *Client) IPAutoUpdateRunNow(ctx context.Context) (IPAutoUpdateStatus, error) {
	var out IPAutoUpdateStatus
	return out, c.do(ctx, http.MethodPost, "/api/v1/ip-update/run", map[string]any{}, &out)
}

func (c *Client) Doctor(ctx context.Context) (DoctorReport, error) {
	var out DoctorReport
	return out, c.do(ctx, http.MethodGet, "/api/v1/doctor", nil, &out)
}

func (c *Client) Logs(ctx context.Context, level string, limit int) ([]LogEntry, error) {
	q := url.Values{}
	if level != "" {
		q.Set("level", level)
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	p := "/api/v1/logs"
	if len(q) > 0 {
		p += "?" + q.Encode()
	}
	var out []LogEntry
	return out, c.do(ctx, http.MethodGet, p, nil, &out)
}

func (c *Client) ShutdownCore(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, "/api/v1/shutdown", map[string]any{}, nil)
}

func (c *Client) HostsBackups(ctx context.Context) ([]HostsBackupInfo, error) {
	var out []HostsBackupInfo
	return out, c.do(ctx, http.MethodGet, "/api/v1/hosts/backups", nil, &out)
}

func (c *Client) RestoreBackupByID(ctx context.Context, backupID string) (ApplyOutcome, error) {
	var out ApplyOutcome
	return out, c.do(ctx, http.MethodPost, "/api/v1/hosts/restore/"+url.PathEscape(backupID), map[string]any{}, &out)
}

func (c *Client) PreviewSubscription(ctx context.Context, id string) (SubscriptionPreviewResult, error) {
	var out SubscriptionPreviewResult
	return out, c.do(ctx, http.MethodPost, "/api/v1/subscriptions/"+url.PathEscape(id)+"/preview", map[string]any{}, &out)
}

func (c *Client) AuditLogs(ctx context.Context, limit int) ([]AuditEntry, error) {
	p := "/api/v1/audit"
	if limit > 0 {
		p += "?limit=" + strconv.Itoa(limit)
	}
	var out []AuditEntry
	return out, c.do(ctx, http.MethodGet, p, nil, &out)
}

func (c *Client) SupportBundle(ctx context.Context) (map[string]any, error) {
	var out map[string]any
	return out, c.do(ctx, http.MethodGet, "/api/v1/support-bundle", nil, &out)
}

// WaitJob polls and streams SSE updates for jobID until it reaches a terminal state.
func (c *Client) WaitJob(ctx context.Context, jobID string, onProgress func(JobSnapshot)) (JobSnapshot, error) {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	var lastSeq int64 = -1

	for {
		snap, err := c.GetJob(ctx, jobID)
		if err != nil {
			return JobSnapshot{}, err
		}
		if snap.Seq != lastSeq {
			lastSeq = snap.Seq
			if onProgress != nil {
				onProgress(snap)
			}
		}
		switch snap.Status {
		case "completed", "failed", "canceled":
			return snap, nil
		}
		select {
		case <-ctx.Done():
			return snap, ctx.Err()
		case <-ticker.C:
		}
	}
}

// StreamEvents listens to GET /api/v1/events.
func (c *Client) StreamEvents(ctx context.Context, cursor int64, fn func(EventEnvelope) error) error {
	path := "/api/v1/events"
	if cursor > 0 {
		path += "?cursor=" + strconv.FormatInt(cursor, 10)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")
	if c.cfg.Secret != "" {
		req.Header.Set("Authorization", "Bearer "+c.cfg.Secret)
	}
	if lang := c.currentLanguage(); lang != "" {
		req.Header.Set("Accept-Language", lang)
	}
	resp, err := c.sseClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("SSE HTTP %d", resp.StatusCode)
	}

	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	var data strings.Builder
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			if data.Len() > 0 {
				var ev EventEnvelope
				if json.Unmarshal([]byte(data.String()), &ev) == nil {
					if err := fn(ev); err != nil {
						return err
					}
				}
				data.Reset()
			}
			continue
		}
		if strings.HasPrefix(line, "data:") {
			if data.Len() > 0 {
				data.WriteByte('\n')
			}
			data.WriteString(strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		}
	}
	return sc.Err()
}
