package client

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	maxDescriptorBytes        = 32 * 1024
	maxResponseBytes          = 16 << 20
	maxExportYAMLBytes        = 16 << 20
	maxLogDownloadBytes       = 16 << 20
	maxMetricsBytes           = 4 << 20
	maxCACertBytes            = 1 << 20
	maxCABundleBytes          = 8 << 20
	maxSSEEventBytes          = 4 << 20
	logBackfillLimit          = 2000
	defaultRequestTimeout     = 30 * time.Second
	longRequestTimeout        = 120 * time.Second
	maxWaitJobTransientErrors = 4
	defaultWaitJobRetryBase   = 250 * time.Millisecond
	maxWaitJobRetryBackoff    = 2 * time.Second
)

// Config configures how NetworkHelper-TUI connects to NetworkHelper-Core.
type Config struct {
	HTTPURL                 string
	IPCPath                 string
	Secret                  string
	DataDir                 string
	Language                string
	Timeout                 time.Duration
	AllowInsecureRemoteHTTP bool
}

// Client is a completely decoupled Control API v1 HTTP/SSE/IPC client.
type Client struct {
	cfg                        Config
	baseURL                    string
	cfgErr                     error
	usingIPC                   bool
	systemOnly                 bool
	discoveredSecretConfigured bool
	discoveredSecretSource     string
	discoveredSecretFile       string
	waitJobRetryBase           time.Duration
	transport                  *http.Transport
	httpClient                 *http.Client
	langMu                     sync.RWMutex
	lang                       string
}

// ValidateDiscoveredEndpoint checks that an auto-discovered descriptor points only to safe local endpoints.
func ValidateDiscoveredEndpoint(desc EndpointDescriptor) bool {
	if desc.HTTPURL == "" && desc.IPCPath == "" {
		return false
	}
	if strings.ContainsAny(desc.Secret, "\r\n\x00") {
		return false
	}
	if desc.HTTPURL != "" && !IsLoopbackURL(desc.HTTPURL) {
		return false
	}
	if desc.IPCPath != "" {
		ipc := strings.TrimSpace(desc.IPCPath)
		if strings.ContainsAny(ipc, "\r\n\x00") {
			return false
		}
		if runtime.GOOS == "windows" {
			if !strings.HasPrefix(strings.ToLower(ipc), `\\.\pipe\`) {
				return false
			}
			pipeName := ipc[len(`\\.\pipe\`):]
			if pipeName == "" || strings.Contains(pipeName, "..") || strings.ContainsAny(pipeName, `/\`) {
				return false
			}
		} else {
			if !strings.HasPrefix(ipc, "/") {
				return false
			}
			for _, seg := range strings.Split(ipc, "/") {
				if seg == ".." {
					return false
				}
			}
		}
	}
	return true
}

// ValidateCoreURL validates an explicit --core-url origin and TLS policy.
// It rejects control characters, embedded userinfo, queries, fragments, unexpected path prefixes,
// and cleartext non-loopback http:// URLs unless allowInsecureRemote is explicitly true.
func ValidateCoreURL(raw string, allowInsecureRemote bool) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if strings.ContainsAny(trimmed, "\r\n\x00") {
		return "", fmt.Errorf("core URL must not contain control characters")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("invalid core URL %q: %w", trimmed, err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("core URL %q must use http:// or https://", trimmed)
	}
	if u.Opaque != "" {
		return "", fmt.Errorf("core URL %q must be an origin URL", trimmed)
	}
	if u.User != nil {
		return "", fmt.Errorf("core URL must not contain embedded userinfo credentials")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("core URL must not contain query parameters or fragments")
	}
	if u.Path != "" && u.Path != "/" {
		return "", fmt.Errorf("core URL must not contain path prefixes (got %q)", u.Path)
	}
	host := strings.Trim(strings.TrimSpace(u.Hostname()), "[]")
	if host == "" {
		return "", fmt.Errorf("core URL %q is missing a host", trimmed)
	}
	if portStr := u.Port(); portStr != "" {
		port, perr := strconv.Atoi(portStr)
		if perr != nil || port < 1 || port > 65535 {
			return "", fmt.Errorf("core URL %q has invalid port %q", trimmed, portStr)
		}
	}
	isLoopback := strings.EqualFold(host, "localhost")
	if !isLoopback {
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
			isLoopback = true
		}
	}
	if scheme == "http" && !isLoopback && !allowInsecureRemote {
		return "", fmt.Errorf("refusing cleartext non-loopback core URL %q (use https:// or opt in explicitly with --allow-insecure-core-url)", trimmed)
	}
	return fmt.Sprintf("%s://%s", scheme, u.Host), nil
}

// IsLoopbackURL reports whether raw is a valid origin-only http/https URL targeting loopback only.
func IsLoopbackURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return false
	}
	if u.Path != "" && u.Path != "/" {
		return false
	}
	host := strings.Trim(strings.TrimSpace(u.Hostname()), "[]")
	if host == "" {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

var isElevatedWindowsFn = isElevatedWindows

func discoveryCandidates(dataDir string) []string {
	var candidates []string
	seen := map[string]bool{}
	add := func(p string) {
		if p == "" {
			return
		}
		clean := filepath.Clean(p)
		key := clean
		if runtime.GOOS == "windows" {
			key = strings.ToLower(clean)
		}
		if !seen[key] {
			seen[key] = true
			candidates = append(candidates, clean)
		}
	}
	addSystem := func() {
		for _, p := range systemDescriptorCandidates() {
			add(p)
		}
	}
	if strings.TrimSpace(dataDir) != "" {
		add(filepath.Join(dataDir, "core-endpoint.json"))
	}
	if envDir := strings.TrimSpace(os.Getenv("NETWORKHELPER_DATA_DIR")); envDir != "" {
		add(filepath.Join(envDir, "core-endpoint.json"))
	}
	elevatedWin := isElevatedWindowsFn()
	if elevatedWin {
		// Probe the privileged ProgramData system service descriptor before %APPDATA% when elevated.
		addSystem()
	}
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" && runtime.GOOS != "windows" {
		add(filepath.Join(xdg, "networkhelper-core", "core-endpoint.json"))
	}
	if base, err := os.UserConfigDir(); err == nil {
		add(filepath.Join(base, "networkhelper-core", "core-endpoint.json"))
	}
	if !elevatedWin {
		addSystem()
	}
	return candidates
}

func readSafeDescriptorMeta(path string) (EndpointDescriptor, bool, bool) {
	raw, systemOnly, err := readVerifiedDescriptorBytes(path, maxDescriptorBytes)
	if err != nil || len(raw) == 0 {
		return EndpointDescriptor{}, false, false
	}
	var desc EndpointDescriptor
	if json.Unmarshal(raw, &desc) != nil || !ValidateDiscoveredEndpoint(desc) {
		return EndpointDescriptor{}, false, false
	}
	return desc, systemOnly, true
}

func readSafeDescriptor(path string) (EndpointDescriptor, bool) {
	desc, _, ok := readSafeDescriptorMeta(path)
	return desc, ok
}

func endpointReachable(desc EndpointDescriptor) bool {
	return endpointReachableWithPolicy(desc, false)
}

func endpointReachableWithPolicy(desc EndpointDescriptor, systemOnly bool) bool {
	if desc.IPCPath != "" {
		// When OS-authenticated IPC is declared, treat it as authoritative and never
		// probe/fall back to unauthenticated TCP loopback.
		ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
		conn, err := dialIPC(ctx, desc.IPCPath, systemOnly)
		cancel()
		if err == nil {
			_ = conn.Close()
			return true
		}
		return false
	}
	if desc.HTTPURL != "" {
		if u, err := url.Parse(desc.HTTPURL); err == nil && u.Hostname() != "" {
			port := u.Port()
			if port == "" {
				if strings.EqualFold(u.Scheme, "https") {
					port = "443"
				} else {
					port = "80"
				}
			}
			conn, err := net.DialTimeout("tcp", net.JoinHostPort(u.Hostname(), port), 150*time.Millisecond)
			if err == nil {
				_ = conn.Close()
				return true
			}
		}
	}
	return false
}

func discoverWithMeta(dataDir string) (EndpointDescriptor, bool, bool) {
	var firstValid *EndpointDescriptor
	firstSystemOnly := false
	for _, p := range discoveryCandidates(dataDir) {
		desc, systemOnly, ok := readSafeDescriptorMeta(p)
		if !ok {
			continue
		}
		if endpointReachableWithPolicy(desc, systemOnly) {
			return desc, systemOnly, true
		}
		if firstValid == nil {
			cp := desc
			firstValid = &cp
			firstSystemOnly = systemOnly
		}
	}
	if firstValid != nil {
		return *firstValid, firstSystemOnly, true
	}
	return EndpointDescriptor{}, false, false
}

// Discover reads core-endpoint.json from dataDir or standard OS config directories,
// preferring the first live endpoint and rejecting symlinks or non-loopback URLs.
func Discover(dataDir string) (EndpointDescriptor, bool) {
	desc, _, ok := discoverWithMeta(dataDir)
	return desc, ok
}

type errRoundTripper struct {
	err error
}

func (e errRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, e.err
}

// New constructs a Client, auto-discovering core-endpoint.json if URL/IPC are omitted.
func New(cfg Config) *Client {
	explicitSecret := strings.TrimSpace(cfg.Secret) != ""
	var desc EndpointDescriptor
	discovered := false
	systemOnly := false
	if cfg.HTTPURL == "" && cfg.IPCPath == "" {
		if d, sysOnly, ok := discoverWithMeta(cfg.DataDir); ok {
			desc = d
			discovered = true
			systemOnly = sysOnly
			cfg.HTTPURL = d.HTTPURL
			cfg.IPCPath = d.IPCPath
			if cfg.Secret == "" {
				cfg.Secret = d.Secret
			}
		}
	}
	return newWithDescriptorPolicy(cfg, desc, discovered, systemOnly, explicitSecret)
}

func newWithDescriptor(cfg Config, desc EndpointDescriptor, discovered bool) *Client {
	return newWithDescriptorPolicy(cfg, desc, discovered, false, false)
}

func newWithDescriptorPolicy(cfg Config, desc EndpointDescriptor, discovered, systemOnly, explicitSecret bool) *Client {
	var cfgErr error
	if discovered && !systemOnly && explicitSecret && isElevatedWindowsFn() {
		cfgErr = errors.New("refusing to transmit explicit Core Bearer secret to a non-system auto-discovered endpoint while elevated; pass --core-url or --core-ipc explicitly, or connect to the privileged system service endpoint")
	}
	if cfgErr == nil && cfg.HTTPURL == "" && cfg.IPCPath == "" {
		cfg.HTTPURL = "http://127.0.0.1:35566"
		if !discovered && strings.TrimSpace(cfg.Secret) != "" {
			cfgErr = errors.New("refusing to transmit Core Bearer secret to unverified default endpoint http://127.0.0.1:35566 without a discovered core-endpoint.json descriptor; start Core or pass --core-url or --core-ipc explicitly")
		}
	}
	useIPC := false
	// When OS-authenticated local IPC (Unix socket / Named Pipe) is configured or discovered,
	// treat it as authoritative and NEVER silently downgrade to unauthenticated TCP loopback.
	if strings.TrimSpace(cfg.IPCPath) != "" {
		useIPC = true
		cfg.IPCPath = strings.TrimSpace(cfg.IPCPath)
	}
	if cfgErr == nil && !useIPC && cfg.HTTPURL != "" {
		canonical, err := ValidateCoreURL(cfg.HTTPURL, cfg.AllowInsecureRemoteHTTP)
		if err != nil {
			cfgErr = err
		} else {
			cfg.HTTPURL = canonical
		}
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = defaultRequestTimeout
	}

	tr := &http.Transport{
		Proxy:           nil, // Never leak Control API Bearer tokens to ambient HTTP_PROXY/ALL_PROXY.
		MaxIdleConns:    16,
		IdleConnTimeout: 60 * time.Second,
	}
	baseURL := strings.TrimRight(cfg.HTTPURL, "/")
	if useIPC {
		baseURL = "http://127.0.0.1"
		ipcTarget := cfg.IPCPath
		sysOnly := systemOnly
		tr.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialIPC(ctx, ipcTarget, sysOnly)
		}
	}
	noRedirect := func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}

	var rt http.RoundTripper = tr
	if cfgErr != nil {
		rt = errRoundTripper{err: cfgErr}
	}

	return &Client{
		cfg:                        cfg,
		baseURL:                    baseURL,
		cfgErr:                     cfgErr,
		usingIPC:                   useIPC,
		systemOnly:                 systemOnly,
		discoveredSecretConfigured: discovered && desc.SecretConfigured,
		discoveredSecretSource:     strings.TrimSpace(desc.SecretSource),
		discoveredSecretFile:       strings.TrimSpace(desc.SecretFile),
		waitJobRetryBase:           defaultWaitJobRetryBase,
		transport:                  tr,
		httpClient: &http.Client{
			Transport:     rt,
			CheckRedirect: noRedirect,
		},
		lang: strings.TrimSpace(cfg.Language),
	}
}

// Close releases idle HTTP/IPC connections held by this client.
func (c *Client) Close() {
	if c == nil {
		return
	}
	if c.transport != nil {
		c.transport.CloseIdleConnections()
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

// Err returns any configuration validation error (e.g., rejected cleartext remote Core URL).
func (c *Client) Err() error {
	if c == nil {
		return nil
	}
	return c.cfgErr
}

// Transport returns the underlying HTTP RoundTripper (supports both HTTP and UDS/NamedPipe!).
// When client configuration validation failed (c.cfgErr != nil), it returns a fail-closed RoundTripper.
func (c *Client) Transport() http.RoundTripper {
	if c.cfgErr != nil {
		return errRoundTripper{err: c.cfgErr}
	}
	return c.transport
}

// EndpointSummary returns a human-readable connection target string.
func (c *Client) EndpointSummary() string {
	if c.usingIPC && c.cfg.IPCPath != "" {
		return "ipc://" + c.cfg.IPCPath
	}
	return c.baseURL
}

// MissingSecretHint returns an actionable hint when core-endpoint.json indicates that Core
// requires an externally supplied Bearer secret (file/env/config) but no secret was provided.
func (c *Client) MissingSecretHint() string {
	if c == nil || !c.discoveredSecretConfigured || strings.TrimSpace(c.cfg.Secret) != "" {
		return ""
	}
	switch strings.ToLower(c.discoveredSecretSource) {
	case "file":
		if c.discoveredSecretFile != "" {
			return fmt.Sprintf("Core requires a Bearer secret configured via file (%s); pass --secret-file or set NETWORKHELPER_SECRET", c.discoveredSecretFile)
		}
		return "Core requires a Bearer secret configured via --secret-file; pass --secret-file or set NETWORKHELPER_SECRET"
	case "env":
		return "Core requires a Bearer secret configured via environment variable; pass --secret-file or set NETWORKHELPER_SECRET"
	case "config":
		return "Core requires a Bearer secret configured in config.yaml; pass --secret-file or set NETWORKHELPER_SECRET"
	default:
		return "Core endpoint reports secretConfigured=true without an auto-discovered secret; pass --secret-file or set NETWORKHELPER_SECRET"
	}
}

func (c *Client) requestTimeout() time.Duration {
	if c.cfg.Timeout > 0 {
		return c.cfg.Timeout
	}
	return defaultRequestTimeout
}

func (c *Client) longRequestTimeout() time.Duration {
	if t := c.requestTimeout(); t > longRequestTimeout {
		return t
	}
	return longRequestTimeout
}

func withRequestDeadline(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if timeout <= 0 {
		return ctx, func() {}
	}
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) <= timeout {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, timeout)
}

func (c *Client) decorateUnauthorized(apiErr *APIError) *APIError {
	if apiErr != nil && apiErr.Status == http.StatusUnauthorized {
		if hint := c.MissingSecretHint(); hint != "" {
			apiErr.Message = apiErr.Message + " (" + hint + ")"
		}
	}
	return apiErr
}

func (c *Client) do(ctx context.Context, method, path string, reqBody any, dst any) error {
	return c.doWithTimeout(ctx, c.requestTimeout(), method, path, reqBody, dst)
}

func (c *Client) doWithTimeout(ctx context.Context, timeout time.Duration, method, path string, reqBody any, dst any) error {
	if c.cfgErr != nil {
		return c.cfgErr
	}
	reqCtx, cancel := withRequestDeadline(ctx, timeout)
	defer cancel()
	var rdr io.Reader
	if reqBody != nil {
		raw, err := json.Marshal(reqBody)
		if err != nil {
			return err
		}
		rdr = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(reqCtx, method, c.baseURL+path, rdr)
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

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return err
	}
	if len(body) > maxResponseBytes {
		return fmt.Errorf("Core API response exceeded %d byte limit", maxResponseBytes)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var env ErrorEnvelope
		if json.Unmarshal(body, &env) == nil && env.Error.Code != "" {
			env.Error.Status = resp.StatusCode
			return c.decorateUnauthorized(&env.Error)
		}
		msg := strings.TrimSpace(string(body))
		if msg == "" {
			msg = http.StatusText(resp.StatusCode)
		}
		return c.decorateUnauthorized(&APIError{Code: "HTTP_ERROR", Message: msg, Status: resp.StatusCode})
	}
	if dst != nil {
		if len(bytes.TrimSpace(body)) == 0 {
			if resp.StatusCode == http.StatusNoContent {
				return nil
			}
			return fmt.Errorf("unexpected empty JSON response from %s %s", method, path)
		}
		return json.Unmarshal(body, dst)
	}
	return nil
}

func (c *Client) doRaw(ctx context.Context, timeout time.Duration, method, path, accept string, limit int64) ([]byte, error) {
	if c.cfgErr != nil {
		return nil, c.cfgErr
	}
	reqCtx, cancel := withRequestDeadline(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, method, c.baseURL+path, nil)
	if err != nil {
		return nil, err
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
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
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
		var env ErrorEnvelope
		if json.Unmarshal(errBody, &env) == nil && env.Error.Code != "" {
			env.Error.Status = resp.StatusCode
			return nil, c.decorateUnauthorized(&env.Error)
		}
		msg := strings.TrimSpace(string(errBody))
		if msg == "" {
			msg = http.StatusText(resp.StatusCode)
		}
		return nil, c.decorateUnauthorized(&APIError{Code: "HTTP_ERROR", Message: msg, Status: resp.StatusCode})
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit {
		return nil, fmt.Errorf("Core API response exceeded %d byte limit", limit)
	}
	return raw, nil
}

func (c *Client) Snapshot(ctx context.Context) (Snapshot, error) {
	var out Snapshot
	return out, c.do(ctx, http.MethodGet, "/api/v1/snapshot", nil, &out)
}

func (c *Client) ListJobs(ctx context.Context) ([]JobSnapshot, error) {
	var out []JobSnapshot
	return out, c.do(ctx, http.MethodGet, "/api/v1/jobs", nil, &out)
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

func (c *Client) StartProbeWithRequest(ctx context.Context, req ProbeJobRequest) (JobSnapshot, error) {
	if strings.TrimSpace(req.Source) == "" {
		req.Source = "nhctl"
	}
	var out JobSnapshot
	return out, c.do(ctx, http.MethodPost, "/api/v1/jobs/probe", req, &out)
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

func (c *Client) StartPreviewWithRequest(ctx context.Context, req ProbeJobRequest) (JobSnapshot, error) {
	if strings.TrimSpace(req.Source) == "" {
		req.Source = "nhctl"
	}
	var out JobSnapshot
	return out, c.do(ctx, http.MethodPost, "/api/v1/apply/previews", req, &out)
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

func (c *Client) StartApplyWithRequest(ctx context.Context, req ProbeJobRequest) (JobSnapshot, error) {
	if strings.TrimSpace(req.Source) == "" {
		req.Source = "nhctl"
	}
	var out JobSnapshot
	return out, c.do(ctx, http.MethodPost, "/api/v1/hosts/apply", req, &out)
}

func (c *Client) RestoreHosts(ctx context.Context, fromBackup bool) (ApplyOutcome, error) {
	return c.RestoreHostsWithOptions(ctx, RestoreRequest{FromBackup: fromBackup})
}

func (c *Client) RestoreHostsWithOptions(ctx context.Context, req RestoreRequest) (ApplyOutcome, error) {
	var out ApplyOutcome
	return out, c.do(ctx, http.MethodPost, "/api/v1/hosts/restore", req, &out)
}

func (c *Client) FlushHosts(ctx context.Context) (FlushResult, error) {
	var out FlushResult
	return out, c.do(ctx, http.MethodPost, "/api/v1/hosts/flush", map[string]any{}, &out)
}

func (c *Client) HostsRaw(ctx context.Context) (HostsRawDocument, error) {
	var out HostsRawDocument
	return out, c.do(ctx, http.MethodGet, "/api/v1/hosts/raw", nil, &out)
}

func (c *Client) WriteHostsRaw(ctx context.Context, req HostsRawWriteRequest) (ApplyOutcome, error) {
	var out ApplyOutcome
	return out, c.do(ctx, http.MethodPut, "/api/v1/hosts/raw", req, &out)
}

func (c *Client) StartHealthCheck(ctx context.Context) (JobSnapshot, error) {
	var out JobSnapshot
	return out, c.do(ctx, http.MethodPost, "/api/v1/jobs/health", map[string]any{"source": "nhctl"}, &out)
}

func (c *Client) StartResolverBench(ctx context.Context, domain string) (JobSnapshot, error) {
	var out JobSnapshot
	return out, c.doWithTimeout(ctx, c.longRequestTimeout(), http.MethodPost, "/api/v1/jobs/resolvers", map[string]any{"domain": domain, "source": "nhctl"}, &out)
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

func (c *Client) ResetRule(ctx context.Context, id string) (RulesResponse, error) {
	var out RulesResponse
	return out, c.do(ctx, http.MethodPost, "/api/v1/rules/"+url.PathEscape(id)+"/reset", map[string]any{}, &out)
}

func (c *Client) ResetBuiltinRules(ctx context.Context) (RulesResponse, error) {
	var out RulesResponse
	return out, c.do(ctx, http.MethodPost, "/api/v1/rules/reset-builtins", map[string]any{}, &out)
}

// ApplyRuleSelection atomically replaces the enabled set against a known rules version.
func (c *Client) ApplyRuleSelection(ctx context.Context, req RuleSelectionRequest) (RulesResponse, error) {
	var out RulesResponse
	return out, c.do(ctx, http.MethodPost, "/api/v1/rules/selection", req, &out)
}

func (c *Client) ToggleGroup(ctx context.Context, group string, enabled bool) (GroupToggleResponse, error) {
	var out GroupToggleResponse
	return out, c.do(ctx, http.MethodPost, "/api/v1/rules/group-toggle", map[string]any{"group": group, "enabled": enabled}, &out)
}

// RestoreRules writes the complete custom rule batch against a known revision.
// Never retry an ambiguous response as individual upserts.
func (c *Client) RestoreRules(ctx context.Context, req RuleRestoreRequest) (RuleImportResponse, error) {
	var out RuleImportResponse
	if err := c.doWithTimeout(ctx, c.longRequestTimeout(), http.MethodPost, "/api/v1/rules/restore", req, &out); err != nil {
		return out, err
	}
	if out.Imported != len(req.Rules) {
		return out, fmt.Errorf("Core confirmed %d of %d restored rules", out.Imported, len(req.Rules))
	}
	return out, nil
}

func (c *Client) ImportRules(ctx context.Context, req RuleImportRequest) (RuleImportResponse, error) {
	var out RuleImportResponse
	return out, c.doWithTimeout(ctx, c.longRequestTimeout(), http.MethodPost, "/api/v1/rules/import", req, &out)
}

func (c *Client) ExportRulesYAML(ctx context.Context) ([]byte, error) {
	if c.cfgErr != nil {
		return nil, c.cfgErr
	}
	reqCtx, cancel := withRequestDeadline(ctx, c.requestTimeout())
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, c.baseURL+"/api/v1/rules/export", nil)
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
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
		var env ErrorEnvelope
		if json.Unmarshal(errBody, &env) == nil && env.Error.Code != "" {
			env.Error.Status = resp.StatusCode
			return nil, c.decorateUnauthorized(&env.Error)
		}
		msg := strings.TrimSpace(string(errBody))
		if msg == "" {
			msg = http.StatusText(resp.StatusCode)
		}
		return nil, c.decorateUnauthorized(&APIError{Code: "HTTP_ERROR", Message: msg, Status: resp.StatusCode})
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxExportYAMLBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxExportYAMLBytes {
		return nil, fmt.Errorf("exported rules YAML exceeded %d byte limit", maxExportYAMLBytes)
	}
	return raw, nil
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

func (c *Client) ProxyUpstreams(ctx context.Context) (ProxyUpstreamsResponse, error) {
	var out ProxyUpstreamsResponse
	return out, c.do(ctx, http.MethodGet, "/api/v1/proxy/upstreams", nil, &out)
}

func (c *Client) ProxySNICache(ctx context.Context) (ProxySNICacheResponse, error) {
	var out ProxySNICacheResponse
	return out, c.do(ctx, http.MethodGet, "/api/v1/proxy/sni-cache", nil, &out)
}

func (c *Client) ProxyStats(ctx context.Context, limit int) (ProxyDomainStatsResponse, error) {
	p := "/api/v1/proxy/stats"
	if limit > 0 {
		p += "?limit=" + strconv.Itoa(limit)
	}
	var out ProxyDomainStatsResponse
	return out, c.do(ctx, http.MethodGet, p, nil, &out)
}

func (c *Client) ResetProxyStats(ctx context.Context) error {
	return c.do(ctx, http.MethodDelete, "/api/v1/proxy/stats", nil, nil)
}

func (c *Client) DownloadCACert(ctx context.Context) ([]byte, error) {
	return c.doRaw(ctx, c.requestTimeout(), http.MethodGet, "/api/v1/ca/cert", "application/x-pem-file", maxCACertBytes)
}

func (c *Client) DownloadCABundle(ctx context.Context) ([]byte, error) {
	return c.doRaw(ctx, c.requestTimeout(), http.MethodGet, "/api/v1/ca/bundle", "application/x-pem-file", maxCABundleBytes)
}

func (c *Client) CAFirefoxPolicy(ctx context.Context) (FirefoxPolicyResponse, error) {
	var out FirefoxPolicyResponse
	return out, c.do(ctx, http.MethodGet, "/api/v1/ca/firefox-policy", nil, &out)
}

func (c *Client) ApplyFirefoxPolicy(ctx context.Context) (FirefoxPolicyApplyResponse, error) {
	var out FirefoxPolicyApplyResponse
	return out, c.do(ctx, http.MethodPost, "/api/v1/ca/firefox-policy/apply", map[string]any{}, &out)
}

func (c *Client) RemoveFirefoxPolicy(ctx context.Context) (FirefoxPolicyApplyResponse, error) {
	var out FirefoxPolicyApplyResponse
	return out, c.do(ctx, http.MethodPost, "/api/v1/ca/firefox-policy/remove", map[string]any{}, &out)
}

func (c *Client) ResolveDNS(ctx context.Context, domain string, fresh bool) (DNSResolveResponse, error) {
	q := url.Values{}
	q.Set("domain", strings.TrimSpace(domain))
	if fresh {
		q.Set("fresh", "true")
	}
	var out DNSResolveResponse
	return out, c.do(ctx, http.MethodGet, "/api/v1/dns/resolve?"+q.Encode(), nil, &out)
}

func (c *Client) ClearDNSCache(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, "/api/v1/dns/cache/clear", map[string]any{}, nil)
}

func (c *Client) ApplySystemDNS(ctx context.Context) (SystemDNSResult, error) {
	var out SystemDNSResult
	return out, c.do(ctx, http.MethodPost, "/api/v1/dns/system/apply", map[string]any{}, &out)
}

func (c *Client) RestoreSystemDNS(ctx context.Context) (SystemDNSResult, error) {
	var out SystemDNSResult
	return out, c.do(ctx, http.MethodPost, "/api/v1/dns/system/restore", map[string]any{}, &out)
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

func (c *Client) CARotate(ctx context.Context, reinstallTrust bool) (CAStatus, error) {
	var out CAStatus
	return out, c.do(ctx, http.MethodPost, "/api/v1/ca/rotate", map[string]any{"reinstallTrust": reinstallTrust}, &out)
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
	return c.CloudflareRefreshProvider(ctx, "")
}

func (c *Client) CloudflareRefreshProvider(ctx context.Context, providerID string) (CloudflarePoolStatus, error) {
	p := "/api/v1/cloudflare/refresh"
	if pid := strings.TrimSpace(providerID); pid != "" {
		p += "?provider=" + url.QueryEscape(pid)
	}
	var out CloudflarePoolStatus
	return out, c.doWithTimeout(ctx, c.longRequestTimeout(), http.MethodPost, p, map[string]any{}, &out)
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
	return out, c.doWithTimeout(ctx, c.longRequestTimeout(), http.MethodPost, "/api/v1/subscriptions/"+url.PathEscape(id)+"/sync", req, &out)
}

func (c *Client) SyncSubscriptionAsync(ctx context.Context, id string, req SubscriptionSyncRequest) (JobSnapshot, error) {
	var out JobSnapshot
	return out, c.do(ctx, http.MethodPost, "/api/v1/subscriptions/"+url.PathEscape(id)+"/sync?async=true", req, &out)
}

func (c *Client) SyncAllSubscriptions(ctx context.Context, req SubscriptionSyncRequest) ([]SubscriptionSyncResult, error) {
	var out []SubscriptionSyncResult
	return out, c.doWithTimeout(ctx, c.longRequestTimeout(), http.MethodPost, "/api/v1/subscriptions/sync-all", req, &out)
}

func (c *Client) SyncAllSubscriptionsAsync(ctx context.Context, req SubscriptionSyncRequest) (JobSnapshot, error) {
	var out JobSnapshot
	return out, c.do(ctx, http.MethodPost, "/api/v1/subscriptions/sync-all?async=true", req, &out)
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
	return out, c.doWithTimeout(ctx, c.longRequestTimeout(), http.MethodPost, "/api/v1/ip-update/run", map[string]any{}, &out)
}

func (c *Client) IPAutoUpdateRunAsync(ctx context.Context) (JobSnapshot, error) {
	var out JobSnapshot
	return out, c.do(ctx, http.MethodPost, "/api/v1/ip-update/run?async=true", map[string]any{}, &out)
}

func (c *Client) SpeedTestStatus(ctx context.Context) (SpeedTestScheduleStatus, error) {
	var out SpeedTestScheduleStatus
	return out, c.do(ctx, http.MethodGet, "/api/v1/speed-test/status", nil, &out)
}

func (c *Client) SpeedTestStart(ctx context.Context) (SpeedTestScheduleStatus, error) {
	var out SpeedTestScheduleStatus
	return out, c.do(ctx, http.MethodPost, "/api/v1/speed-test/start", map[string]any{}, &out)
}

func (c *Client) SpeedTestStop(ctx context.Context) (SpeedTestScheduleStatus, error) {
	var out SpeedTestScheduleStatus
	return out, c.do(ctx, http.MethodPost, "/api/v1/speed-test/stop", map[string]any{}, &out)
}

func (c *Client) SpeedTestRun(ctx context.Context) (JobSnapshot, error) {
	return c.SpeedTestRunWithRequest(ctx, SpeedTestRunRequest{Source: "nhctl"})
}

func (c *Client) SpeedTestRunWithRequest(ctx context.Context, req SpeedTestRunRequest) (JobSnapshot, error) {
	var out JobSnapshot
	return out, c.do(ctx, http.MethodPost, "/api/v1/speed-test/run", req, &out)
}

func (c *Client) Doctor(ctx context.Context) (DoctorReport, error) {
	var out DoctorReport
	return out, c.do(ctx, http.MethodGet, "/api/v1/doctor", nil, &out)
}

func (c *Client) DiagnoseDomain(ctx context.Context, req DomainDiagnoseRequest) (DomainDiagnoseReport, error) {
	var out DomainDiagnoseReport
	return out, c.doWithTimeout(ctx, c.longRequestTimeout(), http.MethodPost, "/api/v1/diagnostics/domain", req, &out)
}

func (c *Client) DiagnosticsHistory(ctx context.Context, limit int) (DiagnosticsHistoryResponse, error) {
	p := "/api/v1/diagnostics/history"
	if limit > 0 {
		p += "?limit=" + strconv.Itoa(limit)
	}
	var out DiagnosticsHistoryResponse
	return out, c.do(ctx, http.MethodGet, p, nil, &out)
}

func (c *Client) TestAlerts(ctx context.Context) (AlertTestResponse, error) {
	var out AlertTestResponse
	return out, c.doWithTimeout(ctx, c.longRequestTimeout(), http.MethodPost, "/api/v1/alerts/test", map[string]any{}, &out)
}

func (c *Client) Logs(ctx context.Context, level string, limit int) ([]LogEntry, error) {
	return c.LogsWithQuery(ctx, LogsQuery{
		Level: level,
		Limit: limit,
	})
}

func (c *Client) LogsWithQuery(ctx context.Context, query LogsQuery) ([]LogEntry, error) {
	q := url.Values{}
	if v := strings.TrimSpace(query.Level); v != "" {
		q.Set("level", v)
	}
	if v := strings.TrimSpace(query.MinLevel); v != "" {
		q.Set("minLevel", v)
	}
	if v := strings.TrimSpace(query.Component); v != "" {
		q.Set("component", v)
	}
	if v := strings.TrimSpace(query.Query); v != "" {
		q.Set("q", v)
	}
	if query.Limit > 0 {
		q.Set("limit", strconv.Itoa(query.Limit))
	}
	if query.SinceSeq > 0 {
		q.Set("sinceSeq", strconv.FormatInt(query.SinceSeq, 10))
	}
	p := "/api/v1/logs"
	if len(q) > 0 {
		p += "?" + q.Encode()
	}
	var out []LogEntry
	return out, c.do(ctx, http.MethodGet, p, nil, &out)
}

func (c *Client) ClearLogs(ctx context.Context) error {
	return c.do(ctx, http.MethodDelete, "/api/v1/logs", nil, nil)
}

func (c *Client) DownloadLogFile(ctx context.Context, fileName string) ([]byte, error) {
	p := "/api/v1/logs/download"
	if name := strings.TrimSpace(fileName); name != "" {
		p += "?file=" + url.QueryEscape(name)
	}
	return c.doRaw(ctx, c.longRequestTimeout(), http.MethodGet, p, "text/plain", maxLogDownloadBytes)
}

func (c *Client) ResetState(ctx context.Context) (StateResetResponse, error) {
	var out StateResetResponse
	return out, c.do(ctx, http.MethodPost, "/api/v1/state/reset", map[string]any{}, &out)
}

func (c *Client) ListNetworkInterfaces(ctx context.Context) (NetworkInterfacesResponse, error) {
	var out NetworkInterfacesResponse
	return out, c.do(ctx, http.MethodGet, "/api/v1/network/interfaces", nil, &out)
}

const (
	// MaxOutboundInterfaceNameLen matches NetworkHelper-Core's outboundInterface byte limit.
	MaxOutboundInterfaceNameLen = 64
	// MaxDomainPatternLen matches RFC 1035 / Core's exact and glob pattern length cap.
	MaxDomainPatternLen = 253
	// MaxGlobWildcards matches Core's wildcard count cap in a single glob pattern.
	MaxGlobWildcards = 3
	// MaxRegexPatternLen matches Core's RE2 regex expression length cap after "re:".
	MaxRegexPatternLen = 128
)

var ruleRegexCanaryDomains = []string{
	"unrelated-canary-1.invalid",
	"example.org",
	"a.b",
}

// ValidateOutboundInterface validates an optional outbound network interface name matching Core's policy.
// Empty/whitespace clears the override to OS default routing.
func ValidateOutboundInterface(name string) (string, error) {
	for i := 0; i < len(name); i++ {
		b := name[i]
		if b < 0x20 || b == 0x7f || b == '/' || b == '\\' {
			return "", fmt.Errorf("invalid outboundInterface %q: must not contain control characters, path separators, or null bytes", name)
		}
	}
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return "", nil
	}
	if len(trimmed) > MaxOutboundInterfaceNameLen {
		return "", fmt.Errorf("invalid outboundInterface %q: exceeds maximum length of %d bytes", trimmed, MaxOutboundInterfaceNameLen)
	}
	return trimmed, nil
}

func isReservedRuleDomain(host string) bool {
	h := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	return h == "localhost" ||
		strings.HasSuffix(h, ".localhost") ||
		strings.HasSuffix(h, ".local") ||
		strings.HasSuffix(h, ".internal")
}

func isAllRuleDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func isLegacyNumericIPv4RuleLabel(lbl string) bool {
	if lbl == "" {
		return false
	}
	if isAllRuleDigits(lbl) {
		return true
	}
	if strings.HasPrefix(lbl, "0x") && len(lbl) > 2 {
		_, err := strconv.ParseUint(lbl[2:], 16, 64)
		return err == nil
	}
	return false
}

func isValidPublicRuleDNSName(host string) bool {
	h := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if h == "" || len(h) > MaxDomainPatternLen || !strings.Contains(h, ".") {
		return false
	}
	if strings.ContainsAny(h, " \t\r\n\x00*/\\:@") {
		return false
	}
	if _, err := netip.ParseAddr(strings.Trim(h, "[]")); err == nil {
		return false
	}
	labels := strings.Split(h, ".")
	if len(labels) < 2 {
		return false
	}
	allLegacyNumeric := len(labels) <= 4
	for _, lbl := range labels {
		if len(lbl) == 0 || len(lbl) > 63 {
			return false
		}
		if lbl[0] == '-' || lbl[len(lbl)-1] == '-' {
			return false
		}
		for i := 0; i < len(lbl); i++ {
			c := lbl[i]
			if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-') {
				return false
			}
		}
		if allLegacyNumeric && !isLegacyNumericIPv4RuleLabel(lbl) {
			allLegacyNumeric = false
		}
	}
	if allLegacyNumeric {
		return false
	}
	if isAllRuleDigits(labels[len(labels)-1]) {
		return false
	}
	return true
}

// ValidateRuleDomainPattern validates and canonicalizes an exact domain, prefix wildcard
// (*.example.com), mid-label glob (cdn-*.example.com), or controlled RE2 regex (re:<expr>)
// matching NetworkHelper-Core's Phase-5 netguard.ValidateRuleDomainPattern contract.
func ValidateRuleDomainPattern(raw string) (string, error) {
	for i := 0; i < len(raw); i++ {
		if raw[i] < 0x20 || raw[i] == 0x7f {
			return "", fmt.Errorf("invalid domain pattern %q: control characters are not permitted", raw)
		}
	}
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", fmt.Errorf("invalid domain pattern %q: empty", raw)
	}

	// Controlled RE2 regex ("re:<expr>").
	if len(s) >= 3 && strings.EqualFold(s[:3], "re:") {
		expr := strings.TrimSpace(s[3:])
		if expr == "" {
			return "", fmt.Errorf("invalid regex domain pattern %q: empty expression after re:", raw)
		}
		if len(expr) > MaxRegexPatternLen {
			return "", fmt.Errorf("invalid regex domain pattern %q: expression length %d exceeds maximum of %d", raw, len(expr), MaxRegexPatternLen)
		}
		if _, err := regexp.Compile(expr); err != nil {
			return "", fmt.Errorf("invalid regex domain pattern %q: %w", raw, err)
		}
		re, err := regexp.Compile("(?i:" + expr + ")")
		if err != nil {
			return "", fmt.Errorf("invalid regex domain pattern %q: %w", raw, err)
		}
		matchedCanaries := 0
		for _, canary := range ruleRegexCanaryDomains {
			if re.MatchString(canary) {
				matchedCanaries++
			}
		}
		if matchedCanaries == len(ruleRegexCanaryDomains) {
			return "", fmt.Errorf("invalid regex domain pattern %q: overly broad catch-all regex matches unrelated canary domains", raw)
		}
		return "re:" + expr, nil
	}

	norm := strings.TrimSuffix(strings.ToLower(s), ".")
	if norm == "" || len(norm) > MaxDomainPatternLen {
		return "", fmt.Errorf("invalid domain %q: empty or exceeds %d characters", raw, MaxDomainPatternLen)
	}
	if !strings.Contains(norm, "*") {
		if isReservedRuleDomain(norm) {
			return "", fmt.Errorf("invalid domain %q: reserved local/internal domains are not permitted", raw)
		}
		if !isValidPublicRuleDNSName(norm) {
			return "", fmt.Errorf("invalid domain %q: must be a valid RFC 1035/1123 DNS hostname", raw)
		}
		return norm, nil
	}

	starCount := 0
	for i := 0; i < len(norm); i++ {
		c := norm[i]
		if c == '*' {
			starCount++
			continue
		}
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '.' || c == '-') {
			return "", fmt.Errorf("invalid wildcard domain %q: only [a-z0-9.*-] characters are permitted", raw)
		}
	}
	if starCount > MaxGlobWildcards {
		return "", fmt.Errorf("invalid wildcard domain %q: %d wildcards exceed maximum of %d", raw, starCount, MaxGlobWildcards)
	}
	if strings.Contains(norm, "**") {
		return "", fmt.Errorf("invalid wildcard domain %q: adjacent wildcards '**' are not permitted", raw)
	}
	if strings.HasPrefix(norm, ".") || strings.HasSuffix(norm, ".") || strings.Contains(norm, "..") {
		return "", fmt.Errorf("invalid wildcard domain %q: empty DNS labels are not permitted", raw)
	}
	labels := strings.Split(norm, ".")
	lastWildIdx := -1
	for i, lbl := range labels {
		if len(lbl) == 0 || len(lbl) > 63 {
			return "", fmt.Errorf("invalid wildcard domain %q: DNS label length out of bounds", raw)
		}
		if lbl[0] == '-' || lbl[len(lbl)-1] == '-' {
			return "", fmt.Errorf("invalid wildcard domain %q: labels must not start or end with '-'", raw)
		}
		if strings.Contains(lbl, "*") {
			lastWildIdx = i
		}
	}
	suffixLabels := labels[lastWildIdx+1:]
	if len(suffixLabels) < 2 {
		return "", fmt.Errorf("invalid wildcard domain %q: must end with a concrete non-wildcard suffix of at least 2 labels", raw)
	}
	suffix := strings.Join(suffixLabels, ".")
	if isReservedRuleDomain(suffix) {
		return "", fmt.Errorf("invalid wildcard domain %q: reserved local/internal suffix %q is not permitted", raw, suffix)
	}
	if !isValidPublicRuleDNSName(suffix) {
		return "", fmt.Errorf("invalid wildcard domain %q: concrete suffix %q is not a valid public DNS domain", raw, suffix)
	}
	return norm, nil
}

func (c *Client) Metrics(ctx context.Context) (string, error) {
	raw, err := c.doRaw(ctx, c.requestTimeout(), http.MethodGet, "/api/v1/metrics", "text/plain", maxMetricsBytes)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// IsValidHostsHostname enforces NetworkHelper-Core's raw hosts hostname validation rules:
// length 1..255, not ".", no "..", and strictly ASCII [A-Za-z0-9._-].
func IsValidHostsHostname(h string) bool {
	if len(h) == 0 || len(h) > 255 {
		return false
	}
	if h == "." || strings.Contains(h, "..") {
		return false
	}
	for i := 0; i < len(h); i++ {
		c := h[i]
		if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

// MaxPrivateDomains mirrors NetworkHelper-Core's maximum private/LAN DNS suffix limit.
const MaxPrivateDomains = 64

// DefaultPrivateDomains mirrors NetworkHelper-Core's default LAN/private DNS suffixes.
func DefaultPrivateDomains() []string {
	return []string{"local", "lan", "internal", "home.arpa", "localdomain", "corp", "intranet"}
}

// ValidatePrivateDomainSuffix validates and normalizes a single lowercase DNS label/suffix
// matching NetworkHelper-Core's dnsServer.privateDomains rules (no wildcards, max 253 chars, labels 1..63).
func ValidatePrivateDomainSuffix(raw string) (string, error) {
	s := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(raw)), ".")
	if s == "" || len(s) > 253 {
		return "", fmt.Errorf("invalid privateDomains entry %q: empty or exceeds 253 characters", raw)
	}
	labels := strings.Split(s, ".")
	for _, lbl := range labels {
		if len(lbl) == 0 || len(lbl) > 63 {
			return "", fmt.Errorf("invalid privateDomains entry %q: DNS label length out of bounds", raw)
		}
		if lbl[0] == '-' || lbl[len(lbl)-1] == '-' {
			return "", fmt.Errorf("invalid privateDomains entry %q: must be a lowercase DNS label/suffix", raw)
		}
		for i := 0; i < len(lbl); i++ {
			c := lbl[i]
			if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-') {
				return "", fmt.Errorf("invalid privateDomains entry %q: must be a lowercase DNS label/suffix", raw)
			}
		}
	}
	return s, nil
}

// ParsePrivateDomains parses a comma-separated list of private DNS suffixes (or "none"/"-"/"clear" to clear).
func ParsePrivateDomains(raw string) ([]string, error) {
	trimmed := strings.TrimSpace(raw)
	switch strings.ToLower(trimmed) {
	case "", "none", "-", "clear":
		return []string{}, nil
	}
	parts := strings.Split(trimmed, ",")
	seen := make(map[string]bool, len(parts))
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if strings.TrimSpace(p) == "" {
			continue
		}
		norm, err := ValidatePrivateDomainSuffix(p)
		if err != nil {
			return nil, err
		}
		if !seen[norm] {
			seen[norm] = true
			out = append(out, norm)
		}
	}
	if len(out) > MaxPrivateDomains {
		return nil, fmt.Errorf("privateDomains supports at most %d entries (got %d)", MaxPrivateDomains, len(out))
	}
	return out, nil
}

// IsLoopbackPort53 reports whether addr is a valid loopback host:port targeting port 53 (e.g. 127.0.0.1:53 or [::1]:53).
func IsLoopbackPort53(addr string) bool {
	host, portStr, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil || portStr != "53" {
		return false
	}
	host = strings.Trim(strings.TrimSpace(host), "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// StreamLogsOptions configures live SSE log streaming behavior.
type StreamLogsOptions struct {
	SinceSeq           int64
	KnownInstanceID    string
	SuppressUnanchored bool // When true (e.g. --limit 0), resync_required with lastSeq==0 re-anchors without dumping historic logs.
	OnState            func(lastSeq int64, instanceID string)
}

// StreamLogEvents connects live to GET /api/v1/events (SSE) without passing LogEntry.Seq
// as an EventBus cursor, performs a single post-connect catch-up query via GET /api/v1/logs
// when sinceLogSeq > 0 so no log entries are dropped across the handoff window, automatically
// backfills on SSE resync_required events and Core instanceId restarts, and deduplicates strictly
// by LogEntry.Seq.
func (c *Client) StreamLogEvents(ctx context.Context, sinceLogSeq int64, onEntry func(LogEntry)) error {
	return c.StreamLogEventsWithOptions(ctx, StreamLogsOptions{SinceSeq: sinceLogSeq}, onEntry)
}

// StreamLogEventsWithInstance behaves like StreamLogEvents while seeding lastInstanceID from a
// previously observed Core instanceId (e.g. Snapshot.Info.InstanceID) so Core restarts occurring
// between an initial LogsWithQuery call and the SSE connection immediately reset lastSeq and
// backfill from the new Core instance.
func (c *Client) StreamLogEventsWithInstance(ctx context.Context, sinceLogSeq int64, knownInstanceID string, onEntry func(LogEntry)) error {
	return c.StreamLogEventsWithOptions(ctx, StreamLogsOptions{
		SinceSeq:        sinceLogSeq,
		KnownInstanceID: knownInstanceID,
	}, onEntry)
}

// StreamLogEventsWithOptions connects live to GET /api/v1/events (SSE) with full cursor/resync controls.
func (c *Client) StreamLogEventsWithOptions(ctx context.Context, opts StreamLogsOptions, onEntry func(LogEntry)) error {
	if c.cfgErr != nil {
		return c.cfgErr
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/api/v1/events", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Cache-Control", "no-cache")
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

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
		var env ErrorEnvelope
		if json.Unmarshal(errBody, &env) == nil && env.Error.Code != "" {
			env.Error.Status = resp.StatusCode
			return c.decorateUnauthorized(&env.Error)
		}
		msg := strings.TrimSpace(string(errBody))
		if msg == "" {
			msg = http.StatusText(resp.StatusCode)
		}
		return c.decorateUnauthorized(&APIError{Code: "HTTP_ERROR", Message: msg, Status: resp.StatusCode})
	}

	ct := resp.Header.Get("Content-Type")
	mediaType, _, parseErr := mime.ParseMediaType(ct)
	if parseErr != nil || !strings.EqualFold(mediaType, "text/event-stream") {
		return fmt.Errorf("unexpected SSE content-type %q", ct)
	}

	var (
		eventType      string
		dataLines      []string
		dataBytes      int
		lastSeq        = opts.SinceSeq
		lastInstanceID = strings.TrimSpace(opts.KnownInstanceID)
	)
	reportState := func() {
		if opts.OnState != nil {
			opts.OnState(lastSeq, lastInstanceID)
		}
	}
	deliver := func(entry LogEntry) {
		if lastSeq > 0 && entry.Seq > 0 && entry.Seq <= lastSeq {
			return
		}
		if entry.Seq > lastSeq {
			lastSeq = entry.Seq
			reportState()
		}
		if onEntry != nil {
			onEntry(entry)
		}
	}
	backfill := func(onRestart bool) error {
		// When --limit 0 was requested and no anchor seq exists yet, do not dump 2000 historic lines
		// on resync_required; simply re-anchor lastSeq to Core's current log head instead.
		if !onRestart && opts.SuppressUnanchored && lastSeq == 0 {
			head, berr := c.LogsWithQuery(ctx, LogsQuery{Limit: 1})
			if berr != nil {
				return berr
			}
			for _, entry := range head {
				if entry.Seq > lastSeq {
					lastSeq = entry.Seq
				}
			}
			reportState()
			return nil
		}
		entries, berr := c.LogsWithQuery(ctx, LogsQuery{
			SinceSeq: lastSeq,
			Limit:    logBackfillLimit,
		})
		if berr != nil {
			return berr
		}
		for _, entry := range entries {
			deliver(entry)
			if ctx.Err() != nil {
				return ctx.Err()
			}
		}
		return nil
	}

	// Perform a single catch-up fetch after the SSE subscription is active on Core
	// so entries emitted between the caller's initial logs query and SSE connect are
	// never dropped, while overlapping SSE frames are deduplicated by LogEntry.Seq.
	if opts.SinceSeq > 0 {
		if err := backfill(false); err != nil {
			return err
		}
	}

	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)

	dispatch := func() error {
		if len(dataLines) == 0 {
			evType := strings.TrimSpace(eventType)
			eventType = ""
			dataBytes = 0
			if evType == "resync_required" {
				return backfill(false)
			}
			return nil
		}
		rawData := strings.Join(dataLines, "\n")
		dataLines = dataLines[:0]
		dataBytes = 0
		evType := strings.TrimSpace(eventType)
		eventType = ""

		var rawEnv struct {
			InstanceID string          `json:"instanceId"`
			Type       string          `json:"type"`
			Payload    json.RawMessage `json:"payload"`
		}
		if json.Unmarshal([]byte(rawData), &rawEnv) != nil {
			if evType == "resync_required" {
				return backfill(false)
			}
			return nil
		}
		didBackfill := false
		if inst := strings.TrimSpace(rawEnv.InstanceID); inst != "" {
			if lastInstanceID != "" && inst != lastInstanceID {
				lastInstanceID = inst
				lastSeq = 0
				reportState()
				if err := backfill(true); err != nil {
					return err
				}
				didBackfill = true
			} else if lastInstanceID != inst {
				lastInstanceID = inst
				reportState()
			}
		}
		typ := strings.TrimSpace(rawEnv.Type)
		if typ == "" {
			typ = evType
		}
		if typ == "resync_required" {
			if !didBackfill {
				return backfill(false)
			}
			return nil
		}
		if typ != "log.entry" || len(rawEnv.Payload) == 0 {
			return nil
		}
		var entry LogEntry
		if json.Unmarshal(rawEnv.Payload, &entry) != nil {
			return nil
		}
		deliver(entry)
		return ctx.Err()
	}

	for sc.Scan() {
		line := strings.TrimSuffix(sc.Text(), "\r")
		if line == "" {
			if err := dispatch(); err != nil {
				return err
			}
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		field, val, found := strings.Cut(line, ":")
		if !found {
			field = line
			val = ""
		} else {
			val = strings.TrimPrefix(val, " ")
		}
		switch field {
		case "event":
			eventType = val
		case "data":
			addBytes := len(val)
			if len(dataLines) > 0 {
				addBytes++ // newline added when joining dataLines
			}
			if dataBytes+addBytes > maxSSEEventBytes {
				return fmt.Errorf("SSE event payload exceeded %d byte limit", maxSSEEventBytes)
			}
			dataBytes += addBytes
			dataLines = append(dataLines, val)
		}
	}
	if err := dispatch(); err != nil {
		return err
	}

	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err := sc.Err(); err != nil {
		return err
	}
	return io.ErrUnexpectedEOF
}

// StreamEvents subscribes to GET /api/v1/events starting after cursor and invokes handler for each event.
func (c *Client) StreamEvents(ctx context.Context, cursor int64, handler func(EventEnvelope) error) error {
	return c.StreamEventsWithOptions(ctx, cursor, true, handler)
}

// StreamEventsWithOptions subscribes to GET /api/v1/events with optional log filtering (?includeLogs=false).
// When includeLogs is false, skipped sequence numbers do not trigger synthetic sequence-gap resync_required events.
func (c *Client) StreamEventsWithOptions(ctx context.Context, cursor int64, includeLogs bool, handler func(EventEnvelope) error) error {
	q := url.Values{}
	if cursor > 0 {
		q.Set("cursor", strconv.FormatInt(cursor, 10))
	}
	if !includeLogs {
		q.Set("includeLogs", "false")
	}
	p := "/api/v1/events"
	if len(q) > 0 {
		p += "?" + q.Encode()
	}
	return c.streamSSE(ctx, p, cursor, includeLogs, handler)
}

// StreamLogs subscribes to the dedicated log-only SSE stream GET /api/v1/logs/stream.
func (c *Client) StreamLogs(ctx context.Context, cursor int64, handler func(EventEnvelope) error) error {
	p := "/api/v1/logs/stream"
	if cursor > 0 {
		p += "?cursor=" + strconv.FormatInt(cursor, 10)
	}
	return c.streamSSE(ctx, p, cursor, true, handler)
}

func (c *Client) streamSSE(ctx context.Context, path string, cursor int64, detectSeqGap bool, handler func(EventEnvelope) error) error {
	if c.cfgErr != nil {
		return c.cfgErr
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Cache-Control", "no-cache")
	if cursor > 0 {
		req.Header.Set("Last-Event-ID", strconv.FormatInt(cursor, 10))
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
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
		var env ErrorEnvelope
		if json.Unmarshal(errBody, &env) == nil && env.Error.Code != "" {
			env.Error.Status = resp.StatusCode
			return c.decorateUnauthorized(&env.Error)
		}
		msg := strings.TrimSpace(string(errBody))
		if msg == "" {
			msg = http.StatusText(resp.StatusCode)
		}
		return c.decorateUnauthorized(&APIError{Code: "HTTP_ERROR", Message: msg, Status: resp.StatusCode})
	}
	ct := resp.Header.Get("Content-Type")
	mediaType, _, parseErr := mime.ParseMediaType(ct)
	if parseErr != nil || !strings.EqualFold(mediaType, "text/event-stream") {
		return fmt.Errorf("unexpected SSE content-type %q", ct)
	}

	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 64*1024), maxSSEEventBytes)
	var (
		dataLines []string
		dataBytes int
		eventType string
		eventID   int64
		hasID     bool
		lastSeq   = cursor
		hasSeq    = cursor > 0
	)
	dispatch := func() error {
		if len(dataLines) == 0 {
			eventType = ""
			eventID = 0
			hasID = false
			dataBytes = 0
			return nil
		}
		raw := strings.Join(dataLines, "\n")
		dataLines = dataLines[:0]
		dataBytes = 0
		evType := strings.TrimSpace(eventType)
		evID := eventID
		evHasID := hasID
		eventType = ""
		eventID = 0
		hasID = false

		var ev EventEnvelope
		if json.Unmarshal([]byte(raw), &ev) != nil {
			return nil
		}
		if ev.Type == "" && evType != "" {
			ev.Type = evType
		}
		if ev.Seq == 0 && evHasID && evID > 0 {
			ev.Seq = evID
		}
		if ev.Type == "resync_required" {
			if ev.Seq > lastSeq {
				lastSeq = ev.Seq
			}
			if ev.Seq > 0 {
				hasSeq = true
			}
			if handler != nil {
				return handler(ev)
			}
			return nil
		}
		if ev.Seq > 0 {
			if detectSeqGap && hasSeq && ev.Seq > lastSeq+1 && handler != nil {
				resyncEv := EventEnvelope{
					InstanceID: ev.InstanceID,
					Generation: ev.Generation,
					Seq:        ev.Seq - 1,
					Type:       "resync_required",
					Timestamp:  ev.Timestamp,
					Payload: map[string]any{
						"reason":      "sequence_gap",
						"expectedSeq": lastSeq + 1,
						"receivedSeq": ev.Seq,
					},
				}
				if herr := handler(resyncEv); herr != nil {
					return herr
				}
			}
			if ev.Seq > lastSeq {
				lastSeq = ev.Seq
			}
			hasSeq = true
		}
		if handler != nil {
			return handler(ev)
		}
		return nil
	}
	for sc.Scan() {
		line := strings.TrimSuffix(sc.Text(), "\r")
		if line == "" {
			if err := dispatch(); err != nil {
				return err
			}
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		field, val, found := strings.Cut(line, ":")
		if !found {
			field = line
			val = ""
		} else {
			val = strings.TrimPrefix(val, " ")
		}
		switch field {
		case "id":
			if parsed, perr := strconv.ParseInt(strings.TrimSpace(val), 10, 64); perr == nil && parsed > 0 {
				eventID = parsed
				hasID = true
			}
		case "event":
			eventType = val
		case "data":
			addBytes := len(val)
			if len(dataLines) > 0 {
				addBytes++
			}
			if dataBytes+addBytes > maxSSEEventBytes {
				return fmt.Errorf("SSE event payload exceeded %d byte limit", maxSSEEventBytes)
			}
			dataBytes += addBytes
			dataLines = append(dataLines, val)
		}
	}
	if err := dispatch(); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return sc.Err()
}

func (c *Client) ShutdownCore(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, "/api/v1/shutdown", map[string]any{}, nil)
}

func (c *Client) HostsBackups(ctx context.Context) ([]HostsBackupInfo, error) {
	var out []HostsBackupInfo
	return out, c.do(ctx, http.MethodGet, "/api/v1/hosts/backups", nil, &out)
}

func (c *Client) GetHostsBackup(ctx context.Context, backupID string) (HostsBackupDocument, error) {
	var out HostsBackupDocument
	return out, c.do(ctx, http.MethodGet, "/api/v1/hosts/backups/"+url.PathEscape(backupID), nil, &out)
}

func (c *Client) RestoreBackupByID(ctx context.Context, backupID string) (ApplyOutcome, error) {
	var out ApplyOutcome
	return out, c.do(ctx, http.MethodPost, "/api/v1/hosts/restore/"+url.PathEscape(backupID), map[string]any{}, &out)
}

func (c *Client) PreviewSubscription(ctx context.Context, id string) (SubscriptionPreviewResult, error) {
	var out SubscriptionPreviewResult
	return out, c.doWithTimeout(ctx, c.longRequestTimeout(), http.MethodPost, "/api/v1/subscriptions/"+url.PathEscape(id)+"/preview", map[string]any{}, &out)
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

func isTransientPollError(err error) bool {
	if err == nil {
		return false
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.Retryable || apiErr.Status == http.StatusTooManyRequests || apiErr.Status >= 500 || apiErr.Status == 0
	}
	return true
}

// WaitJob polls GET /api/v1/jobs/{id} until jobID reaches a terminal state.
// If ctx is canceled (for example via Ctrl+C), WaitJob sends CancelJob to Core so no orphan job continues running.
// Up to 4 consecutive transient poll errors are retried with bounded exponential backoff before failing.
func (c *Client) WaitJob(ctx context.Context, jobID string, onProgress func(JobSnapshot)) (JobSnapshot, error) {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	var lastSeq int64 = -1
	var lastSnap JobSnapshot
	consecutiveErrs := 0

	retryBase := c.waitJobRetryBase
	if retryBase <= 0 {
		retryBase = defaultWaitJobRetryBase
	}

	cancelRemote := func() JobSnapshot {
		cancelCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if canceledSnap, cerr := c.CancelJob(cancelCtx, jobID); cerr == nil {
			return canceledSnap
		}
		return lastSnap
	}

	for {
		snap, err := c.GetJob(ctx, jobID)
		if err != nil {
			if ctx.Err() != nil {
				return cancelRemote(), ctx.Err()
			}
			if !isTransientPollError(err) || consecutiveErrs >= maxWaitJobTransientErrors {
				return JobSnapshot{}, err
			}
			consecutiveErrs++
			delay := retryBase << (consecutiveErrs - 1)
			if delay > maxWaitJobRetryBackoff {
				delay = maxWaitJobRetryBackoff
			}
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return cancelRemote(), ctx.Err()
			case <-timer.C:
			}
			continue
		}
		consecutiveErrs = 0
		lastSnap = snap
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
			return cancelRemote(), ctx.Err()
		case <-ticker.C:
		}
	}
}
