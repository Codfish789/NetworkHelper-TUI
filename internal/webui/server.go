package webui

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Codfish789/NetworkHelper-TUI/internal/client"
)

//go:embed static/*
var embeddedStatic embed.FS

const (
	webUICSP = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; base-uri 'none'; frame-ancestors 'none'; object-src 'none'"

	sseTicketTTL   = 30 * time.Second
	maxSSETickets  = 64
	maxConfigBytes = 64 * 1024
)

// Options configures the built-in WebUI server.
// By default, Listen is 127.0.0.1:35567, AllowLAN is false, and RequireAuth is false.
type Options struct {
	Listen         string
	AllowLAN       bool
	RequireAuth    bool
	Token          string
	TLSCertFile    string
	TLSKeyFile     string
	ConfigPath     string
	Client         *client.Client
	ClientProvider func() *client.Client
}

// PublicConfig is the non-secret view of WebUI configuration returned over HTTP.
type PublicConfig struct {
	Listen          string `json:"listen,omitempty"`
	AllowLAN        bool   `json:"allowLan"`
	RequireAuth     bool   `json:"requireAuth"`
	AuthActive      bool   `json:"authActive"`
	TokenConfigured bool   `json:"tokenConfigured"`
	TLSCertFile     string `json:"tlsCertFile,omitempty"`
	TLSKeyFile      string `json:"tlsKeyFile,omitempty"`
	TLSEnabled      bool   `json:"tlsEnabled"`
	Persistable     bool   `json:"persistable"`
	RestartRequired bool   `json:"restartRequired"`
}

type configPatchRequest struct {
	Listen      *string `json:"listen,omitempty"`
	AllowLAN    *bool   `json:"allowLan,omitempty"`
	RequireAuth *bool   `json:"requireAuth,omitempty"`
	Token       *string `json:"token,omitempty"`
	ClearToken  bool    `json:"clearToken,omitempty"`
	TLSCertFile *string `json:"tlsCertFile,omitempty"`
	TLSKeyFile  *string `json:"tlsKeyFile,omitempty"`
}

// Server serves the embedded WebUI SPA and proxies /api/v1/* calls to NetworkHelper-Core.
type Server struct {
	mu           sync.Mutex
	cfgMu        sync.Mutex
	running      bool
	savedCfg     Config
	activeCfg    Config
	configPath   string
	url          string
	sessionToken string
	cli          *client.Client
	cliProvider  func() *client.Client
	httpSrv      *http.Server
	ln           net.Listener
	baseCancel   context.CancelFunc

	ticketMu sync.Mutex
	tickets  map[string]time.Time
}

// NewServer creates a stopped built-in WebUI server.
func NewServer(opts Options) *Server {
	cfg := NormalizeConfig(Config{
		Listen:      opts.Listen,
		AllowLAN:    opts.AllowLAN,
		RequireAuth: opts.RequireAuth,
		Token:       opts.Token,
		TLSCertFile: opts.TLSCertFile,
		TLSKeyFile:  opts.TLSKeyFile,
	})
	return &Server{
		savedCfg:    cfg,
		configPath:  strings.TrimSpace(opts.ConfigPath),
		cli:         opts.Client,
		cliProvider: opts.ClientProvider,
		tickets:     make(map[string]time.Time),
	}
}

// Config returns a copy of the saved WebUI configuration.
func (s *Server) Config() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.savedCfg
}

// ApplyConfig updates the saved WebUI configuration (and persists it if ConfigPath is set).
// Changes take effect on the next Start() call.
func (s *Server) ApplyConfig(cfg Config) error {
	cfg = NormalizeConfig(cfg)
	if err := ValidateConfig(cfg); err != nil {
		return err
	}
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()

	s.mu.Lock()
	configPath := s.configPath
	s.mu.Unlock()

	if configPath != "" {
		if err := SaveConfig(configPath, cfg); err != nil {
			return err
		}
	}
	s.mu.Lock()
	s.savedCfg = cfg
	s.mu.Unlock()
	return nil
}

// SessionToken returns the active authentication token (empty when auth is disabled).
func (s *Server) SessionToken() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sessionToken
}

func (s *Server) currentClient() *client.Client {
	if s.cliProvider != nil {
		if c := s.cliProvider(); c != nil {
			return c
		}
	}
	return s.cli
}

// Start binds the WebUI listener and begins serving in the background.
func (s *Server) Start() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running {
		return s.url, nil
	}

	cfg := NormalizeConfig(s.savedCfg)
	if err := ValidateConfig(cfg); err != nil {
		return "", err
	}

	// Load and validate TLS keypair synchronously before binding/starting the background server.
	tlsEnabled := cfg.TLSCertFile != "" && cfg.TLSKeyFile != ""
	var tlsCfg *tls.Config
	if tlsEnabled {
		cert, err := tls.LoadX509KeyPair(cfg.TLSCertFile, cfg.TLSKeyFile)
		if err != nil {
			return "", fmt.Errorf("load WebUI TLS keypair: %w", err)
		}
		tlsCfg = &tls.Config{
			MinVersion:   tls.VersionTLS12,
			Certificates: []tls.Certificate{cert},
		}
	}

	token := ""
	ephemeralToken := false
	if cfg.RequireAuth {
		if cfg.Token != "" {
			token = cfg.Token
		} else {
			var rnd [24]byte
			if _, err := rand.Read(rnd[:]); err != nil {
				return "", fmt.Errorf("generate WebUI session token: %w", err)
			}
			token = hex.EncodeToString(rnd[:])
			ephemeralToken = true
		}
	}

	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return "", fmt.Errorf("listen WebUI on %s: %w", cfg.Listen, err)
	}

	handler, err := s.buildHandler(cfg, token)
	if err != nil {
		_ = ln.Close()
		return "", err
	}

	baseCtx, baseCancel := context.WithCancel(context.Background())
	hs := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		TLSConfig:         tlsCfg,
		BaseContext:       func(net.Listener) context.Context { return baseCtx },
	}

	scheme := "http"
	if tlsEnabled {
		scheme = "https"
	}
	displayAddr := formatDisplayAddr(ln.Addr().String())
	launchURL := fmt.Sprintf("%s://%s/", scheme, displayAddr)
	if ephemeralToken {
		launchURL = fmt.Sprintf("%s://%s/#token=%s", scheme, displayAddr, token)
	}

	s.ln = ln
	s.httpSrv = hs
	s.baseCancel = baseCancel
	s.activeCfg = cfg
	s.sessionToken = token
	s.url = launchURL
	s.running = true

	go func() {
		var serveErr error
		if tlsEnabled {
			serveErr = hs.ServeTLS(ln, "", "")
		} else {
			serveErr = hs.Serve(ln)
		}
		if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			s.mu.Lock()
			s.running = false
			s.mu.Unlock()
		}
	}()
	return s.url, nil
}

// Stop gracefully shuts down the embedded WebUI server, canceling long-lived SSE streams immediately.
func (s *Server) Stop() error {
	s.mu.Lock()
	if !s.running {
		s.mu.Unlock()
		return nil
	}
	hs := s.httpSrv
	cancelBase := s.baseCancel
	s.running = false
	s.url = ""
	s.sessionToken = ""
	s.baseCancel = nil
	s.mu.Unlock()

	s.ticketMu.Lock()
	clear(s.tickets)
	s.ticketMu.Unlock()

	if cancelBase != nil {
		cancelBase()
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := hs.Shutdown(ctx); err != nil {
		_ = hs.Close()
		return err
	}
	return nil
}

// Running reports whether the WebUI server is active and returns its launch URL.
func (s *Server) Running() (bool, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running, s.url
}

func (s *Server) publicConfigLocked() PublicConfig {
	cfg := s.savedCfg
	restartRequired := s.running && (cfg != s.activeCfg)
	return PublicConfig{
		Listen:          cfg.Listen,
		AllowLAN:        cfg.AllowLAN,
		RequireAuth:     cfg.RequireAuth,
		AuthActive:      s.running && s.activeCfg.RequireAuth,
		TokenConfigured: cfg.Token != "",
		TLSCertFile:     cfg.TLSCertFile,
		TLSKeyFile:      cfg.TLSKeyFile,
		TLSEnabled:      cfg.TLSCertFile != "" && cfg.TLSKeyFile != "",
		Persistable:     s.configPath != "",
		RestartRequired: restartRequired,
	}
}

func (s *Server) issueSSETicket() (string, error) {
	var rnd [24]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return "", err
	}
	ticket := hex.EncodeToString(rnd[:])
	now := time.Now()

	s.ticketMu.Lock()
	defer s.ticketMu.Unlock()
	for k, exp := range s.tickets {
		if now.After(exp) {
			delete(s.tickets, k)
		}
	}
	if len(s.tickets) >= maxSSETickets {
		var oldestKey string
		var oldestTime time.Time
		for k, exp := range s.tickets {
			if oldestKey == "" || exp.Before(oldestTime) {
				oldestKey = k
				oldestTime = exp
			}
		}
		if oldestKey != "" {
			delete(s.tickets, oldestKey)
		}
	}
	s.tickets[ticket] = now.Add(sseTicketTTL)
	return ticket, nil
}

func (s *Server) redeemSSETicket(ticket string) bool {
	ticket = strings.TrimSpace(ticket)
	if ticket == "" {
		return false
	}
	now := time.Now()
	s.ticketMu.Lock()
	defer s.ticketMu.Unlock()
	exp, ok := s.tickets[ticket]
	if !ok {
		return false
	}
	delete(s.tickets, ticket)
	return !now.After(exp)
}

func (s *Server) buildHandler(activeCfg Config, sessionToken string) (http.Handler, error) {
	staticSub, err := fs.Sub(embeddedStatic, "static")
	if err != nil {
		return nil, err
	}
	fileSrv := http.FileServer(http.FS(staticSub))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setSecurityHeaders(w)

		// DNS rebinding guard: when LAN binding is disabled (default), reject empty or non-loopback Host headers.
		if !activeCfg.AllowLAN {
			host := strings.TrimSpace(r.Host)
			if h, _, herr := net.SplitHostPort(host); herr == nil {
				host = h
			}
			if host == "" || !isLoopback(host) {
				http.Error(w, "forbidden host", http.StatusForbidden)
				return
			}
		}

		// Built-in WebUI control endpoints (/webui/config, /webui/sse-ticket)
		if strings.HasPrefix(r.URL.Path, "/webui/") {
			setNoStoreHeaders(w)
			if !sameHostOrigin(r) {
				writeJSONError(w, http.StatusForbidden, "FORBIDDEN_ORIGIN", "cross-origin request rejected")
				return
			}
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				if !safeFetchSite(r) {
					writeJSONError(w, http.StatusForbidden, "FORBIDDEN_FETCH_SITE", "cross-site fetch rejected")
					return
				}
				if r.Header.Get("X-NH-Control") != "1" {
					writeJSONError(w, http.StatusForbidden, "MISSING_HEADER", "missing X-NH-Control header")
					return
				}
			}
			switch r.URL.Path {
			case "/webui/config":
				s.handleWebUIConfig(w, r, activeCfg.RequireAuth, sessionToken)
				return
			case "/webui/sse-ticket":
				s.handleSSETicket(w, r, activeCfg.RequireAuth, sessionToken)
				return
			default:
				writeJSONError(w, http.StatusNotFound, "NOT_FOUND", "unknown WebUI endpoint")
				return
			}
		}

		// Proxy Control API v1 requests to the currently active NetworkHelper-Core client.
		if strings.HasPrefix(r.URL.Path, "/api/v1/") {
			setNoStoreHeaders(w)
			if !sameHostOrigin(r) {
				writeJSONError(w, http.StatusForbidden, "FORBIDDEN_ORIGIN", "cross-origin request rejected")
				return
			}
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				if !safeFetchSite(r) {
					writeJSONError(w, http.StatusForbidden, "FORBIDDEN_FETCH_SITE", "cross-site fetch rejected")
					return
				}
				if r.Header.Get("X-NH-Control") != "1" {
					writeJSONError(w, http.StatusForbidden, "MISSING_HEADER", "missing X-NH-Control header")
					return
				}
			}
			if activeCfg.RequireAuth && !s.authorizeAPIRequest(r, sessionToken) {
				writeJSONError(w, http.StatusUnauthorized, "UNAUTHORIZED", "WebUI authentication token required")
				return
			}
			s.proxyToCore(w, r)
			return
		}

		// Serve embedded SPA static assets.
		fileSrv.ServeHTTP(w, r)
	}), nil
}

func (s *Server) handleWebUIConfig(w http.ResponseWriter, r *http.Request, requireAuth bool, sessionToken string) {
	switch r.Method {
	case http.MethodGet:
		if requireAuth && !validBearerToken(r, sessionToken) {
			// Minimal unauthenticated discovery response so SPA knows to prompt for token
			// without exposing local bind addresses or filesystem TLS paths.
			writeJSON(w, http.StatusOK, PublicConfig{
				RequireAuth: true,
				AuthActive:  true,
			})
			return
		}
		s.mu.Lock()
		pub := s.publicConfigLocked()
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, pub)

	case http.MethodPatch:
		if requireAuth && !validBearerToken(r, sessionToken) {
			writeJSONError(w, http.StatusUnauthorized, "UNAUTHORIZED", "WebUI authentication token required")
			return
		}
		var patch configPatchRequest
		dec := json.NewDecoder(io.LimitReader(r.Body, maxConfigBytes))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&patch); err != nil {
			writeJSONError(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
			return
		}

		// When running in default local unauthenticated mode, prevent unauthenticated HTTP callers
		// from enabling LAN exposure or specifying arbitrary server TLS file paths.
		if !requireAuth {
			if patch.AllowLAN != nil && *patch.AllowLAN {
				writeJSONError(w, http.StatusForbidden, "FORBIDDEN_UNAUTH_CHANGE", "enabling LAN binding requires enabling token authentication first or configuring via CLI/TUI/webui.json")
				return
			}
			if (patch.TLSCertFile != nil && strings.TrimSpace(*patch.TLSCertFile) != "") ||
				(patch.TLSKeyFile != nil && strings.TrimSpace(*patch.TLSKeyFile) != "") {
				writeJSONError(w, http.StatusForbidden, "FORBIDDEN_UNAUTH_CHANGE", "setting TLS file paths requires token authentication or configuring via CLI/TUI/webui.json")
				return
			}
		}

		// Serialize read-modify-validate-save-assign to eliminate lost updates on concurrent PATCH requests.
		s.cfgMu.Lock()
		defer s.cfgMu.Unlock()

		s.mu.Lock()
		next := s.savedCfg
		configPath := s.configPath
		s.mu.Unlock()

		if patch.Listen != nil {
			next.Listen = strings.TrimSpace(*patch.Listen)
		}
		if patch.AllowLAN != nil {
			next.AllowLAN = *patch.AllowLAN
		}
		if patch.RequireAuth != nil {
			next.RequireAuth = *patch.RequireAuth
		}
		if patch.ClearToken {
			next.Token = ""
		} else if patch.Token != nil {
			next.Token = strings.TrimSpace(*patch.Token)
		}
		if patch.TLSCertFile != nil {
			next.TLSCertFile = strings.TrimSpace(*patch.TLSCertFile)
		}
		if patch.TLSKeyFile != nil {
			next.TLSKeyFile = strings.TrimSpace(*patch.TLSKeyFile)
		}

		next = NormalizeConfig(next)
		if err := ValidateConfig(next); err != nil {
			writeJSONError(w, http.StatusBadRequest, "INVALID_CONFIG", err.Error())
			return
		}
		if configPath != "" {
			if err := SaveConfig(configPath, next); err != nil {
				writeJSONError(w, http.StatusInternalServerError, "SAVE_FAILED", "failed to persist WebUI configuration")
				return
			}
		}

		s.mu.Lock()
		s.savedCfg = next
		pub := s.publicConfigLocked()
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, pub)

	default:
		writeJSONError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "use GET or PATCH")
	}
}

func (s *Server) handleSSETicket(w http.ResponseWriter, r *http.Request, requireAuth bool, sessionToken string) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "use POST")
		return
	}
	if requireAuth && !validBearerToken(r, sessionToken) {
		writeJSONError(w, http.StatusUnauthorized, "UNAUTHORIZED", "WebUI authentication token required")
		return
	}
	ticket, err := s.issueSSETicket()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "TICKET_ERROR", "failed to issue SSE ticket")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ticket":       ticket,
		"expiresInSec": int(sseTicketTTL.Seconds()),
	})
}

func (s *Server) authorizeAPIRequest(r *http.Request, expected string) bool {
	if validBearerToken(r, expected) {
		return true
	}
	if r.URL.Path == "/api/v1/events" && r.Method == http.MethodGet {
		if ticket := strings.TrimSpace(r.URL.Query().Get("ticket")); ticket != "" {
			return s.redeemSSETicket(ticket)
		}
	}
	return false
}

func (s *Server) proxyToCore(w http.ResponseWriter, r *http.Request) {
	cli := s.currentClient()
	if cli == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "CORE_UNAVAILABLE", "NetworkHelper-Core client is not configured")
		return
	}
	target, err := url.Parse(cli.BaseURL())
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, "BAD_CORE_URL", "invalid NetworkHelper-Core endpoint URL")
		return
	}
	coreSecret := cli.Secret()
	rp := &httputil.ReverseProxy{
		Transport:     cli.Transport(),
		FlushInterval: -1, // Immediate flush for SSE streams
		Rewrite: func(pr *httputil.ProxyRequest) {
			// SetURL rewrites pr.Out.URL AND pr.Out.Host to target.Host so Core's loopback Host check succeeds even in WebUI LAN mode.
			pr.SetURL(target)
			q := pr.Out.URL.Query()
			q.Del("token")
			q.Del("ticket")
			pr.Out.URL.RawQuery = q.Encode()
			pr.Out.Header.Del("Origin")
			pr.Out.Header.Del("Referer")
			pr.Out.Header.Del("Cookie")
			pr.Out.Header.Del("X-Forwarded-For")
			pr.Out.Header.Del("X-Forwarded-Host")
			pr.Out.Header.Del("X-Forwarded-Proto")
			if coreSecret != "" {
				pr.Out.Header.Set("Authorization", "Bearer "+coreSecret)
			} else {
				pr.Out.Header.Del("Authorization")
			}
			if pr.Out.Method != http.MethodGet && pr.Out.Method != http.MethodHead {
				pr.Out.Header.Set("X-NH-Control", "1")
			}
		},
		ModifyResponse: func(resp *http.Response) error {
			// Prevent duplicating security and cache headers already enforced by the WebUI wrapper.
			for _, hdr := range []string{
				"Content-Security-Policy",
				"X-Content-Type-Options",
				"X-Frame-Options",
				"Referrer-Policy",
				"Cache-Control",
				"Pragma",
			} {
				resp.Header.Del(hdr)
			}
			return nil
		},
		ErrorHandler: func(rw http.ResponseWriter, _ *http.Request, _ error) {
			writeJSONError(rw, http.StatusBadGateway, "CORE_UNREACHABLE", "NetworkHelper-Core is unreachable")
		},
	}
	rp.ServeHTTP(w, r)
}

func setSecurityHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Security-Policy", webUICSP)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
}

func setNoStoreHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Pragma", "no-cache")
}

// sameHostOrigin rejects any request carrying an Origin header whose host:port does not exactly match r.Host.
func sameHostOrigin(r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	if u.Host == "" || r.Host == "" {
		return false
	}
	return strings.EqualFold(u.Host, r.Host)
}

// safeFetchSite rejects browser cross-site / same-site state-changing requests via Fetch Metadata headers.
func safeFetchSite(r *http.Request) bool {
	sfs := strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))
	if sfs == "" {
		return true
	}
	return strings.EqualFold(sfs, "same-origin") || strings.EqualFold(sfs, "none")
}

func validBearerToken(r *http.Request, expected string) bool {
	if expected == "" {
		return false
	}
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if !strings.HasPrefix(strings.ToLower(auth), "bearer ") {
		return false
	}
	tok := strings.TrimSpace(auth[7:])
	return subtle.ConstantTimeCompare([]byte(tok), []byte(expected)) == 1
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeJSONError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{
		"error": map[string]any{
			"code":    code,
			"message": msg,
		},
	})
}

func formatDisplayAddr(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	switch host {
	case "0.0.0.0", "":
		return net.JoinHostPort("127.0.0.1", port)
	case "::":
		return net.JoinHostPort("::1", port)
	default:
		return addr
	}
}

func isLoopback(host string) bool {
	host = strings.Trim(strings.TrimSpace(host), "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
