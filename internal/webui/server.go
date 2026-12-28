package webui

import (
	"bytes"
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
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Codfish789/NetworkHelper-TUI/internal/buildinfo"
	"github.com/Codfish789/NetworkHelper-TUI/internal/client"
	"github.com/Codfish789/NetworkHelper-TUI/internal/coremgr"
	"github.com/Codfish789/NetworkHelper-TUI/internal/safefs"
	"github.com/Codfish789/NetworkHelper-TUI/internal/updater"
)

//go:embed static/*
var embeddedStatic embed.FS

const (
	webUICSP = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'; object-src 'none'"

	sseTicketTTL                 = 30 * time.Second
	maxSSETickets                = 64
	sessionCookieName            = "nh_webui_session"
	maxWebUISessions             = 64
	sessionTTL                   = 24 * time.Hour
	maxLoginBodyBytes            = 4 * 1024
	maxTotalSSEStreams           = 16
	maxPerIPSSEStreams           = 4
	sseWriteDeadline             = 10 * time.Second
	defaultResponseWriteDeadline = 15 * time.Second
	maxProxyBodyBytes            = 8 << 20
	maxConfigBytes               = 64 * 1024
	maxTLSPEMBytes               = 1 * 1024 * 1024
	patchDeadline                = 15 * time.Second
	defaultBodyDeadline          = 30 * time.Second
	idleHTTPTimeout              = 60 * time.Second
	defaultUpdateCheckCacheTTL   = 60 * time.Second
	defaultUpdateRefreshCooldown = 10 * time.Second
)

var errSSETicketLimit = errors.New("too many pending SSE tickets")

type proxyClientCtxKey struct{}

type updateCheckResponse struct {
	updater.CheckResult
	Core      *updater.CheckResult `json:"core,omitempty"`
	CoreError string               `json:"coreError,omitempty"`
}

type updateCheckFlight struct {
	done chan struct{}
	res  updateCheckResponse
	err  error
}

type updateApplyRequest struct {
	Target string `json:"target"`
}

type updateApplyResponse struct {
	Target            string `json:"target"`
	PreviousVersion   string `json:"previousVersion"`
	NewVersion        string `json:"newVersion,omitempty"`
	Updated           bool   `json:"updated"`
	RestartRequired   bool   `json:"restartRequired"`
	SHA256            string `json:"sha256,omitempty"`
	SignatureVerified bool   `json:"signatureVerified,omitempty"`
	Message           string `json:"message"`
}

// CorePersistStatus reports live NetworkHelper-Core background persistence status to the WebUI.
type CorePersistStatus struct {
	Enabled          bool   `json:"enabled"`
	Active           bool   `json:"active"`
	EffectiveMode    string `json:"effectiveMode"` // "service" | "detached" | "session" | "attached" | "remote" | "stopped" | "pending"
	ServiceInstalled bool   `json:"serviceInstalled"`
	ServiceRunning   bool   `json:"serviceRunning"`
	ManagedPID       int    `json:"managedPid,omitempty"`
}

// PersistenceCommit joins a live Core transition to the durable write. The
// controller owns recovery if writing fails after the process has changed.
type PersistenceCommit func(ctx context.Context, enabled bool, commit func() error) error

// Options configures the built-in WebUI server.
// DefaultConfig() uses Listen 127.0.0.1:35567, AllowLAN false, TrustProxy false, and RequireAuth true.
type Options struct {
	Listen              string
	AllowLAN            bool
	TrustProxy          bool
	BasePath            string
	RequireAuth         bool
	Token               string
	TLSCertFile         string
	TLSKeyFile          string
	PersistCore         bool
	AutoCheckUpdates    *bool
	CoreBinary          string
	DataDir             string
	CoreIPC             string
	ConfigPath          string
	PersistedConfig     *Config // Optional base persisted config when CLI overrides are active for this run only.
	Client              *client.Client
	ClientProvider      func() *client.Client
	OnCoreUnauthorized  func()
	OnPersistCoreCommit PersistenceCommit
	OnPersistCoreChange func(ctx context.Context, enabled bool) error // legacy callback for embedders
	CorePersistStatusFn func(ctx context.Context) *CorePersistStatus
	OnRestart           func(ctx context.Context) error
}

// PublicConfig is the non-secret view of WebUI configuration returned over HTTP.
type PublicConfig struct {
	Version          string             `json:"version,omitempty"`
	Listen           string             `json:"listen,omitempty"`
	AllowLAN         bool               `json:"allowLan"`
	TrustProxy       bool               `json:"trustProxy"`
	BasePath         string             `json:"basePath,omitempty"`
	RequireAuth      bool               `json:"requireAuth"`
	AuthActive       bool               `json:"authActive"`
	Authenticated    bool               `json:"authenticated,omitempty"`
	TokenConfigured  bool               `json:"tokenConfigured"`
	TLSCertFile      string             `json:"tlsCertFile,omitempty"`
	TLSKeyFile       string             `json:"tlsKeyFile,omitempty"`
	TLSEnabled       bool               `json:"tlsEnabled"`
	PersistCore      bool               `json:"persistCore"`
	AutoCheckUpdates bool               `json:"autoCheckUpdates"`
	CorePersistence  *CorePersistStatus `json:"corePersistence,omitempty"`
	Persistable      bool               `json:"persistable"`
	RestartRequired  bool               `json:"restartRequired"`
}

type configPatchRequest struct {
	Listen           *string `json:"listen,omitempty"`
	AllowLAN         *bool   `json:"allowLan,omitempty"`
	TrustProxy       *bool   `json:"trustProxy,omitempty"`
	BasePath         *string `json:"basePath,omitempty"`
	RequireAuth      *bool   `json:"requireAuth,omitempty"`
	Token            *string `json:"token,omitempty"`
	ClearToken       bool    `json:"clearToken,omitempty"`
	TLSCertFile      *string `json:"tlsCertFile,omitempty"`
	TLSKeyFile       *string `json:"tlsKeyFile,omitempty"`
	PersistCore      *bool   `json:"persistCore,omitempty"`
	AutoCheckUpdates *bool   `json:"autoCheckUpdates,omitempty"`
}

type loginRequest struct {
	Token string `json:"token"`
}

type webUISession struct {
	seq       uint64
	createdAt time.Time
	lastUsed  time.Time
	expiresAt time.Time
}

// Server serves the embedded WebUI SPA and proxies /api/v1/* calls to NetworkHelper-Core.
type Server struct {
	mu                    sync.Mutex
	cfgMu                 sync.Mutex
	running               bool
	savedCfg              Config
	overrideCfg           *Config
	activeCfg             Config
	configPath            string
	url                   string
	sessionToken          string
	cli                   *client.Client
	cliProvider           func() *client.Client
	onCoreUnauth          func()
	onPersistCoreCommit   PersistenceCommit
	onPersistCoreChange   func(ctx context.Context, enabled bool) error
	corePersistStatusFn   func(ctx context.Context) *CorePersistStatus
	coreBin               string
	dataDir               string
	coreIPC               string
	updateCheckFn         func(context.Context) (updater.CheckResult, error)
	updateApplyFn         func(context.Context, updater.CheckResult, updater.ApplyOptions) (updater.ApplyResult, error)
	coreUpdateCheckFn     func(context.Context, string) (updater.CheckResult, error)
	coreUpdateApplyFn     func(context.Context, updater.CheckResult, updater.ApplyOptions) (updater.ApplyResult, error)
	coreStatusServiceFn   func(context.Context) coremgr.ServiceStatus
	coreStopServiceFn     func(context.Context) error
	coreStartServiceFn    func(context.Context) error
	coreStartDetachedFn   func(coremgr.LaunchOptions) (int, error)
	coreFindBinaryFn      func(string) (string, error)
	coreFindSvcBinaryFn   func(string) (string, error)
	coreVersionCmdFn      func(context.Context, string) ([]byte, error)
	restartFn             func(context.Context) error
	webuiStatusServiceFn  func(context.Context) coremgr.ServiceStatus
	webuiRestartServiceFn func(context.Context) (coremgr.ServiceStatus, error)
	restartDelay          time.Duration
	proxyBodyReadTimeout  time.Duration
	proxyMaxBodyBytes     int64
	sseWriteTimeout       time.Duration
	responseWriteTimeout  time.Duration
	httpSrv               *http.Server
	ln                    net.Listener
	baseCtx               context.Context
	baseCancel            context.CancelFunc
	doneCh                chan struct{}
	serveErr              error

	connMu   sync.Mutex
	newConns map[net.Conn]struct{}

	sseMu    sync.Mutex
	sseTotal int
	ssePerIP map[string]int

	ticketMu    sync.Mutex
	tickets     map[string]time.Time
	sessionMu   sync.Mutex
	sessionSeq  uint64
	sessions    map[string]*webUISession
	authLimiter *authRateLimiter

	warnOut               io.Writer
	updateMu              sync.Mutex
	updateCacheRes        *updateCheckResponse
	updateCacheAt         time.Time
	updateCacheTTL        time.Duration
	updateRefreshCooldown time.Duration
	updateInflight        *updateCheckFlight
	updateApplyMu         sync.Mutex
}

// NewServer creates a stopped built-in WebUI server.
func NewServer(opts Options) *Server {
	effectiveCfg := NormalizeConfig(Config{
		Listen:           opts.Listen,
		AllowLAN:         opts.AllowLAN,
		TrustProxy:       opts.TrustProxy,
		BasePath:         opts.BasePath,
		RequireAuth:      opts.RequireAuth,
		Token:            opts.Token,
		TLSCertFile:      opts.TLSCertFile,
		TLSKeyFile:       opts.TLSKeyFile,
		PersistCore:      opts.PersistCore,
		AutoCheckUpdates: opts.AutoCheckUpdates,
	})
	savedCfg := effectiveCfg
	var overrideCfg *Config
	if opts.PersistedConfig != nil {
		savedCfg = NormalizeConfig(*opts.PersistedConfig)
		if !serverConfigEqual(savedCfg, effectiveCfg) {
			cp := effectiveCfg
			overrideCfg = &cp
		}
	}
	return &Server{
		savedCfg:              savedCfg,
		overrideCfg:           overrideCfg,
		configPath:            strings.TrimSpace(opts.ConfigPath),
		cli:                   opts.Client,
		cliProvider:           opts.ClientProvider,
		onCoreUnauth:          opts.OnCoreUnauthorized,
		onPersistCoreCommit:   opts.OnPersistCoreCommit,
		onPersistCoreChange:   opts.OnPersistCoreChange,
		corePersistStatusFn:   opts.CorePersistStatusFn,
		restartFn:             opts.OnRestart,
		restartDelay:          150 * time.Millisecond,
		coreBin:               strings.TrimSpace(opts.CoreBinary),
		dataDir:               strings.TrimSpace(opts.DataDir),
		coreIPC:               strings.TrimSpace(opts.CoreIPC),
		proxyBodyReadTimeout:  defaultBodyDeadline,
		proxyMaxBodyBytes:     maxProxyBodyBytes,
		sseWriteTimeout:       sseWriteDeadline,
		responseWriteTimeout:  defaultResponseWriteDeadline,
		newConns:              make(map[net.Conn]struct{}),
		ssePerIP:              make(map[string]int),
		tickets:               make(map[string]time.Time),
		sessions:              make(map[string]*webUISession),
		authLimiter:           newAuthRateLimiter(),
		updateCacheTTL:        defaultUpdateCheckCacheTTL,
		updateRefreshCooldown: defaultUpdateRefreshCooldown,
	}
}

func (s *Server) warnWriter() io.Writer {
	if s.warnOut != nil {
		return s.warnOut
	}
	return os.Stderr
}

func (s *Server) clearUpdateCache() {
	s.updateMu.Lock()
	s.updateCacheRes = nil
	s.updateCacheAt = time.Time{}
	s.updateMu.Unlock()
}

// Config returns a copy of the saved WebUI configuration.
func (s *Server) Config() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return NormalizeConfig(s.savedCfg)
}

// ApplyConfig updates the saved listener configuration. Changes take effect
// on the next Start call. Long-lived forms should retain their original base.
func (s *Server) ApplyConfig(cfg Config) error {
	return s.ApplyConfigChanges(s.Config(), cfg)
}

// ApplyConfigChanges merges listener edits without reverting changes from a
// concurrent WebUI request or a separate nhctl process.
func (s *Server) ApplyConfigChanges(base, edit Config) error {
	base, edit = NormalizeConfig(base), NormalizeConfig(edit)
	edit.PersistCore = base.PersistCore
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	next, err := mergeConfig(base, edit, s.Config())
	if err != nil {
		return err
	}
	return s.commitConfig(context.Background(), next, false, true)
}

// SessionToken returns the active authentication token (empty when auth is disabled).
func (s *Server) SessionToken() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sessionToken
}

// Done returns a channel that is closed when the active HTTP listener goroutine exits.
func (s *Server) Done() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.doneCh
}

// Err returns the non-graceful listener error, if any, from the most recent Start().
func (s *Server) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.serveErr
}

func (s *Server) currentClient() *client.Client {
	if s.cliProvider != nil {
		if c := s.cliProvider(); c != nil {
			return c
		}
	}
	return s.cli
}

func (s *Server) bodyReadTimeout() time.Duration {
	if s.proxyBodyReadTimeout > 0 {
		return s.proxyBodyReadTimeout
	}
	return defaultBodyDeadline
}

func (s *Server) maxProxyBody() int64 {
	if s.proxyMaxBodyBytes > 0 {
		return s.proxyMaxBodyBytes
	}
	return maxProxyBodyBytes
}

func (s *Server) sseWriteDeadlineDuration() time.Duration {
	if s.sseWriteTimeout > 0 {
		return s.sseWriteTimeout
	}
	return sseWriteDeadline
}

func (s *Server) responseWriteDeadlineDuration() time.Duration {
	if s.responseWriteTimeout > 0 {
		return s.responseWriteTimeout
	}
	return defaultResponseWriteDeadline
}

func (s *Server) acquireSSESlot(remoteAddr string) (func(), bool) {
	key, _ := authRateLimitKey(remoteAddr)
	return s.acquireSSESlotForKey(key)
}

func (s *Server) acquireSSESlotForKey(key string) (func(), bool) {
	s.sseMu.Lock()
	defer s.sseMu.Unlock()
	if s.ssePerIP == nil {
		s.ssePerIP = make(map[string]int)
	}
	if s.sseTotal >= maxTotalSSEStreams || s.ssePerIP[key] >= maxPerIPSSEStreams {
		return nil, false
	}
	s.sseTotal++
	s.ssePerIP[key]++
	var once sync.Once
	return func() {
		once.Do(func() {
			s.sseMu.Lock()
			if s.sseTotal > 0 {
				s.sseTotal--
			}
			if cur := s.ssePerIP[key]; cur <= 1 {
				delete(s.ssePerIP, key)
			} else {
				s.ssePerIP[key] = cur - 1
			}
			s.sseMu.Unlock()
		})
	}, true
}

// Start binds the WebUI listener and begins serving in the background.
func (s *Server) Start() (string, error) {
	return s.start(Config{}, "")
}

func (s *Server) start(previous Config, previousToken string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running {
		return s.url, nil
	}

	cfg := NormalizeConfig(s.savedCfg)
	if s.overrideCfg != nil {
		cfg = NormalizeConfig(*s.overrideCfg)
	}
	if err := ValidateConfig(cfg); err != nil {
		return "", err
	}

	// Load and validate TLS keypair synchronously using symlink-safe bounded reads before binding.
	tlsEnabled := cfg.TLSCertFile != "" && cfg.TLSKeyFile != ""
	var tlsCfg *tls.Config
	if tlsEnabled {
		certPEM, err := safefs.ReadBoundedRegularFile(cfg.TLSCertFile, maxTLSPEMBytes)
		if err != nil {
			return "", fmt.Errorf("read WebUI TLS cert file: %w", err)
		}
		keyPEM, err := safefs.ReadBoundedPrivateFile(cfg.TLSKeyFile, maxTLSPEMBytes)
		if err != nil {
			return "", fmt.Errorf("read WebUI TLS key file: %w", err)
		}
		cert, err := tls.X509KeyPair(certPEM, keyPEM)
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
		} else if previous.RequireAuth && previous.Token == "" && previousToken != "" {
			token = previousToken
			ephemeralToken = true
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

	if cfg.AllowLAN && !tlsEnabled {
		if listenHost, _, herr := net.SplitHostPort(cfg.Listen); herr != nil || !isLoopback(listenHost) {
			_, _ = fmt.Fprintf(
				s.warnWriter(),
				"WARNING: WebUI is listening on non-loopback address %s without TLS; authentication tokens and control traffic are sent in cleartext. Configure --webui-tls-cert and --webui-tls-key or bind to loopback.\n",
				cfg.Listen,
			)
		}
	}
	if !cfg.RequireAuth && (s.cli != nil || s.cliProvider != nil) {
		_, _ = fmt.Fprintf(
			s.warnWriter(),
			"WARNING: WebUI token authentication is disabled (requireAuth=false) while proxying to NetworkHelper-Core on %s; local processes can invoke Core Control API without a WebUI token. Enable requireAuth=true (default) or remove --webui-auth=false.\n",
			cfg.Listen,
		)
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
		IdleTimeout:       idleHTTPTimeout,
		MaxHeaderBytes:    1 << 20,
		TLSConfig:         tlsCfg,
		ErrorLog:          log.New(io.Discard, "", 0),
		BaseContext:       func(net.Listener) context.Context { return baseCtx },
		ConnState: func(c net.Conn, st http.ConnState) {
			s.connMu.Lock()
			if st == http.StateNew {
				s.newConns[c] = struct{}{}
			} else {
				delete(s.newConns, c)
			}
			s.connMu.Unlock()
		},
	}

	scheme := "http"
	if tlsEnabled {
		scheme = "https"
	}
	displayAddr := formatDisplayAddr(ln.Addr().String())
	launchURL := fmt.Sprintf("%s://%s%s/", scheme, displayAddr, cfg.BasePath)
	if ephemeralToken {
		launchURL = fmt.Sprintf("%s://%s%s/#token=%s", scheme, displayAddr, cfg.BasePath, token)
	}

	s.authLimiter.reset()
	// Config edits are staged. Invalidate sessions only when a new listener
	// actually takes over with a different credential, path, or TLS policy.
	if previousToken == "" || !cfg.RequireAuth || subtle.ConstantTimeCompare([]byte(previousToken), []byte(token)) != 1 ||
		previous.BasePath != cfg.BasePath || (previous.TLSCertFile != "") != (cfg.TLSCertFile != "") {
		s.clearSessions()
	}

	doneCh := make(chan struct{})
	s.ln = ln
	s.httpSrv = hs
	s.baseCtx = baseCtx
	s.baseCancel = baseCancel
	s.activeCfg = cfg
	s.sessionToken = token
	s.url = launchURL
	s.running = true
	s.doneCh = doneCh
	s.serveErr = nil

	go func() {
		defer close(doneCh)
		var serveErr error
		if tlsEnabled {
			serveErr = hs.ServeTLS(ln, "", "")
		} else {
			serveErr = hs.Serve(ln)
		}
		if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			baseCancel()
			s.mu.Lock()
			if s.httpSrv == hs {
				s.running = false
				s.serveErr = serveErr
			}
			s.mu.Unlock()
		}
	}()
	return s.url, nil
}

// Stop gracefully shuts down the embedded WebUI server, canceling long-lived SSE streams immediately.
func (s *Server) Stop() error {
	return s.stop(false)
}

func (s *Server) stop(restarting bool) error {
	s.mu.Lock()
	if !s.running {
		s.mu.Unlock()
		return nil
	}
	hs := s.httpSrv
	cancelBase := s.baseCancel
	doneCh := s.doneCh
	s.running = false
	s.url = ""
	s.sessionToken = ""
	s.baseCtx = nil
	s.baseCancel = nil
	s.httpSrv = nil
	s.mu.Unlock()

	s.ticketMu.Lock()
	clear(s.tickets)
	s.ticketMu.Unlock()
	if !restarting {
		s.clearSessions()
	}
	s.authLimiter.reset()
	s.clearUpdateCache()

	if cancelBase != nil {
		cancelBase()
	}

	// Close idle speculative pre-connect sockets (StateNew, zero bytes received) so
	// graceful Shutdown does not block waiting on Go's 5s StateNew grace period.
	hs.SetKeepAlivesEnabled(false)
	s.connMu.Lock()
	for c := range s.newConns {
		_ = c.Close()
		delete(s.newConns, c)
	}
	s.connMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	err := hs.Shutdown(ctx)
	if err != nil {
		_ = hs.Close()
	}
	if doneCh != nil {
		select {
		case <-doneCh:
		case <-time.After(500 * time.Millisecond):
		}
	}
	return err
}

// Running reports whether the WebUI server is active and returns its launch URL.
func (s *Server) Running() (bool, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running, s.url
}

// Restart stops the active WebUI listener and starts a fresh listener using the latest saved config.
// When RequireAuth remains enabled with an ephemeral session token (no static Token configured),
// the previous session token is preserved so existing authenticated browser tabs do not lose access.
func (s *Server) Restart() (string, error) {
	s.mu.Lock()
	previous, token := s.activeCfg, s.sessionToken
	s.mu.Unlock()
	if err := s.stop(true); err != nil {
		s.clearSessions()
		return "", err
	}
	u, err := s.start(previous, token)
	if err != nil {
		s.clearSessions()
	}
	return u, err
}

// SetCorePersistence and PATCH /webui/config share a single serialized commit.
func (s *Server) SetCorePersistence(ctx context.Context, enabled bool) error {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	next := s.Config()
	next.PersistCore = enabled
	return s.commitConfig(ctx, next, true, false)
}

var errPersistenceTransition = errors.New("Core persistence transition failed")

// commitConfig runs with cfgMu held. An explicit persistence request always
// reconciles the live state, including retries with the same saved value.
func (s *Server) commitConfig(ctx context.Context, next Config, reconcile, resetOverrides bool) error {
	s.mu.Lock()
	prev, path, change, transaction := s.savedCfg, s.configPath, s.onPersistCoreChange, s.onPersistCoreCommit
	s.mu.Unlock()
	if path != "" && reconcile {
		// Reject a known invalid destination before attempting a process change.
		if _, err := LoadConfig(path); err != nil {
			return err
		}
	}
	var saveErr error
	defer func() {
		// Make the next GET or TUI prompt reflect the competing disk revision.
		// Re-reading here keeps controller commit callbacks free of server locks.
		if errors.Is(saveErr, errConfigConflict) {
			if current, err := LoadConfig(path); err == nil {
				s.mu.Lock()
				s.savedCfg = current
				s.mu.Unlock()
			}
		}
	}()
	commit := func() error {
		if path == "" {
			return nil
		}
		var saved Config
		saved, saveErr = saveConfigChanges(path, prev, next, reconcile)
		if saveErr == nil {
			next = saved
		}
		return saveErr
	}
	if reconcile && transaction != nil {
		if err := transaction(ctx, next.PersistCore, commit); err != nil {
			if saveErr != nil && errors.Is(err, saveErr) {
				return err
			}
			return fmt.Errorf("%w: %w", errPersistenceTransition, err)
		}
	} else {
		if reconcile && change != nil {
			if err := change(ctx, next.PersistCore); err != nil {
				return fmt.Errorf("%w: %w", errPersistenceTransition, err)
			}
		}
		if err := commit(); err != nil {
			if reconcile && change != nil && prev.PersistCore != next.PersistCore {
				rollbackCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
				defer cancel()
				if undoErr := change(rollbackCtx, prev.PersistCore); undoErr != nil {
					return fmt.Errorf("%w: failed to persist WebUI configuration and restore live state: %v", errPersistenceTransition, undoErr)
				}
			}
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.savedCfg = next
	if reconcile {
		s.activeCfg.PersistCore = next.PersistCore
	}
	s.activeCfg.AutoCheckUpdates = next.AutoCheckUpdates
	if resetOverrides {
		s.overrideCfg = nil
	} else if s.overrideCfg != nil {
		s.overrideCfg.PersistCore = next.PersistCore
		s.overrideCfg.AutoCheckUpdates = next.AutoCheckUpdates
	}
	return nil
}

func (s *Server) publicConfigLocked() PublicConfig {
	cfg := s.savedCfg
	restartRequired := s.running && !serverConfigEqual(cfg, s.activeCfg)
	return PublicConfig{
		Version:          buildinfo.Version,
		Listen:           cfg.Listen,
		AllowLAN:         cfg.AllowLAN,
		TrustProxy:       cfg.TrustProxy,
		BasePath:         cfg.BasePath,
		RequireAuth:      cfg.RequireAuth,
		AuthActive:       s.running && s.activeCfg.RequireAuth,
		Authenticated:    true,
		TokenConfigured:  cfg.Token != "",
		TLSCertFile:      cfg.TLSCertFile,
		TLSKeyFile:       cfg.TLSKeyFile,
		TLSEnabled:       cfg.TLSCertFile != "" && cfg.TLSKeyFile != "",
		PersistCore:      cfg.PersistCore,
		AutoCheckUpdates: cfg.AutoCheckUpdatesEnabled(),
		Persistable:      s.configPath != "",
		RestartRequired:  restartRequired,
	}
}

func (s *Server) createSession() (string, error) {
	var rnd [24]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return "", err
	}
	sid := hex.EncodeToString(rnd[:])
	now := time.Now()

	s.sessionMu.Lock()
	defer s.sessionMu.Unlock()
	if s.sessions == nil {
		s.sessions = make(map[string]*webUISession)
	}
	for k, sess := range s.sessions {
		if now.After(sess.expiresAt) {
			delete(s.sessions, k)
		}
	}
	for len(s.sessions) >= maxWebUISessions {
		var oldestKey string
		var oldestTime time.Time
		var oldestSeq uint64
		for k, sess := range s.sessions {
			if oldestKey == "" || sess.lastUsed.Before(oldestTime) || (sess.lastUsed.Equal(oldestTime) && sess.seq < oldestSeq) {
				oldestKey = k
				oldestTime = sess.lastUsed
				oldestSeq = sess.seq
			}
		}
		if oldestKey == "" {
			break
		}
		delete(s.sessions, oldestKey)
	}
	s.sessionSeq++
	s.sessions[sid] = &webUISession{
		seq:       s.sessionSeq,
		createdAt: now,
		lastUsed:  now,
		expiresAt: now.Add(sessionTTL),
	}
	return sid, nil
}

func (s *Server) validateSessionCookie(r *http.Request) bool {
	if r == nil {
		return false
	}
	c, err := r.Cookie(sessionCookieName)
	if err != nil {
		return false
	}
	sid := strings.TrimSpace(c.Value)
	if len(sid) != 48 {
		return false
	}
	now := time.Now()
	s.sessionMu.Lock()
	defer s.sessionMu.Unlock()
	sess, ok := s.sessions[sid]
	if !ok {
		return false
	}
	if now.After(sess.expiresAt) {
		delete(s.sessions, sid)
		return false
	}
	s.sessionSeq++
	sess.seq = s.sessionSeq
	sess.lastUsed = now
	return true
}

func (s *Server) deleteSessionFromRequest(r *http.Request) {
	if r == nil {
		return
	}
	c, err := r.Cookie(sessionCookieName)
	if err != nil {
		return
	}
	sid := strings.TrimSpace(c.Value)
	if sid == "" {
		return
	}
	s.sessionMu.Lock()
	delete(s.sessions, sid)
	s.sessionMu.Unlock()
}

func (s *Server) clearSessions() {
	s.sessionMu.Lock()
	clear(s.sessions)
	s.sessionMu.Unlock()
}

func sessionCookiePath(basePath string) string {
	if basePath != "" {
		return basePath
	}
	return "/"
}

func isRequestSecure(r *http.Request, trustProxy bool) bool {
	if r == nil {
		return false
	}
	if r.TLS != nil {
		return true
	}
	return trustProxy && isLoopbackRemoteAddr(r.RemoteAddr) && forwardedProto(r) == "https"
}

func resolveForwardedPrefix(r *http.Request, trustProxy bool) string {
	if r == nil || !trustProxy || !isLoopbackRemoteAddr(r.RemoteAddr) {
		return ""
	}
	vals := r.Header.Values("X-Forwarded-Prefix")
	for i := len(vals) - 1; i >= 0; i-- {
		parts := strings.Split(vals[i], ",")
		for j := len(parts) - 1; j >= 0; j-- {
			tok := strings.TrimSpace(parts[j])
			if tok == "" {
				continue
			}
			bp, err := ValidateBasePath(tok)
			if err != nil {
				return ""
			}
			return bp
		}
	}
	return ""
}

func stripBasePathFromRequest(r *http.Request, prefix string) *http.Request {
	r2 := r.Clone(r.Context())
	r2.URL.Path = strings.TrimPrefix(r.URL.Path, prefix)
	if r2.URL.Path == "" {
		r2.URL.Path = "/"
	}
	if r.URL.RawPath != "" && strings.HasPrefix(r.URL.RawPath, prefix+"/") {
		r2.URL.RawPath = strings.TrimPrefix(r.URL.RawPath, prefix)
	}
	return r2
}

func renderIndexHTML(templateBytes []byte, basePath string) []byte {
	const needle = `data-base-path=""`
	replacement := `data-base-path="` + basePath + `"`
	if bytes.Contains(templateBytes, []byte(needle)) {
		return bytes.Replace(templateBytes, []byte(needle), []byte(replacement), 1)
	}
	return bytes.Replace(templateBytes, []byte(`<html `), []byte(`<html `+replacement+` `), 1)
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
		return "", errSSETicketLimit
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

type dynamicClientTransport struct{}

func (dynamicClientTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	cli, _ := req.Context().Value(proxyClientCtxKey{}).(*client.Client)
	if cli == nil {
		return nil, errors.New("NetworkHelper-Core client unavailable")
	}
	return cli.Transport().RoundTrip(req)
}

func newCoreReverseProxy(onCoreUnauth func()) *httputil.ReverseProxy {
	return &httputil.ReverseProxy{
		Transport:     dynamicClientTransport{},
		FlushInterval: -1, // Immediate flush for SSE streams
		ErrorLog:      log.New(io.Discard, "", 0),
		Rewrite: func(pr *httputil.ProxyRequest) {
			cli, _ := pr.In.Context().Value(proxyClientCtxKey{}).(*client.Client)
			if cli == nil {
				return
			}
			target, err := url.Parse(cli.BaseURL())
			if err != nil {
				return
			}
			// SetURL rewrites pr.Out.URL AND pr.Out.Host to target.Host so Core's loopback Host check succeeds even in WebUI LAN mode.
			pr.SetURL(target)
			q := pr.Out.URL.Query()
			q.Del("token")
			q.Del("ticket")
			pr.Out.URL.RawQuery = q.Encode()

			for _, hdr := range []string{
				"Origin",
				"Referer",
				"Cookie",
				"X-Forwarded-For",
				"X-Forwarded-Host",
				"X-Forwarded-Proto",
				"Forwarded",
				"X-Real-IP",
				"Upgrade",
				"Connection",
				"Sec-Fetch-Site",
				"Sec-Fetch-Mode",
				"Sec-Fetch-Dest",
				"Sec-Fetch-User",
			} {
				pr.Out.Header.Del(hdr)
			}

			if coreSecret := cli.Secret(); coreSecret != "" {
				pr.Out.Header.Set("Authorization", "Bearer "+coreSecret)
			} else {
				pr.Out.Header.Del("Authorization")
			}
			if pr.Out.Method != http.MethodGet && pr.Out.Method != http.MethodHead {
				pr.Out.Header.Set("X-NH-Control", "1")
			}
		},
		ModifyResponse: func(resp *http.Response) error {
			// Prevent duplicating security and cache headers already enforced by the WebUI wrapper,
			// and strip upstream CORS / cookie headers so Core cannot widen WebUI browser privileges.
			for _, hdr := range []string{
				"Content-Security-Policy",
				"X-Content-Type-Options",
				"X-Frame-Options",
				"Referrer-Policy",
				"Cache-Control",
				"Pragma",
				"Access-Control-Allow-Origin",
				"Access-Control-Allow-Credentials",
				"Set-Cookie",
			} {
				resp.Header.Del(hdr)
			}
			// Map upstream Core 401 to 502 CORE_UNAUTHORIZED and refresh the Core client provider
			// so the WebUI SPA never misclassifies a stale Core secret as a WebUI auth lockout.
			if resp.StatusCode == http.StatusUnauthorized {
				if onCoreUnauth != nil {
					onCoreUnauth()
				}
				_ = resp.Body.Close()
				payload := []byte(`{"error":{"code":"CORE_UNAUTHORIZED","message":"NetworkHelper-Core rejected credentials; endpoint refreshed, please retry"}}`)
				resp.StatusCode = http.StatusBadGateway
				resp.Status = fmt.Sprintf("%d %s", http.StatusBadGateway, http.StatusText(http.StatusBadGateway))
				resp.Header.Del("Content-Encoding")
				resp.Header.Del("Transfer-Encoding")
				resp.Header.Set("Content-Type", "application/json")
				resp.ContentLength = int64(len(payload))
				resp.Header.Set("Content-Length", strconv.Itoa(len(payload)))
				resp.Body = io.NopCloser(bytes.NewReader(payload))
			}
			return nil
		},
		ErrorHandler: func(rw http.ResponseWriter, _ *http.Request, err error) {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				writeJSONError(rw, http.StatusRequestEntityTooLarge, "BODY_TOO_LARGE", "request body exceeds maximum size")
				return
			}
			writeJSONError(rw, http.StatusBadGateway, "CORE_UNREACHABLE", "NetworkHelper-Core is unreachable")
		},
	}
}

func hasUnsafeAPIPath(r *http.Request) bool {
	p := r.URL.Path
	if strings.Contains(p, `\`) || strings.Contains(p, "//") {
		return true
	}
	for i := 0; i < len(p); i++ {
		if p[i] < 0x20 || p[i] == 0x7f {
			return true
		}
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." || seg == "." {
			return true
		}
	}
	raw := strings.ToLower(r.URL.EscapedPath())
	if strings.Contains(raw, "%2e") || strings.Contains(raw, "%2f") || strings.Contains(raw, "%5c") {
		return true
	}
	cleaned := path.Clean(p)
	if cleaned != p {
		return true
	}
	if !strings.HasPrefix(cleaned, "/api/v1/") && cleaned != "/api/v1" {
		return true
	}
	return false
}

func shouldCloseOnReject(code int) bool {
	switch code {
	case http.StatusBadRequest,
		http.StatusUnauthorized,
		http.StatusForbidden,
		http.StatusNotFound,
		http.StatusMethodNotAllowed,
		http.StatusRequestEntityTooLarge,
		http.StatusTooManyRequests:
		return true
	default:
		return false
	}
}

type earlyCloseOnRejectWriter struct {
	http.ResponseWriter
	hasBody bool
}

func (w *earlyCloseOnRejectWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (w *earlyCloseOnRejectWriter) WriteHeader(code int) {
	if w.hasBody && shouldCloseOnReject(code) {
		w.Header().Set("Connection", "close")
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *earlyCloseOnRejectWriter) Flush() {
	if fl, ok := w.ResponseWriter.(http.Flusher); ok {
		fl.Flush()
	}
}

type headerTrackResponseWriter struct {
	http.ResponseWriter
	wroteHeader bool
}

func (w *headerTrackResponseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (w *headerTrackResponseWriter) WriteHeader(code int) {
	w.wroteHeader = true
	w.ResponseWriter.WriteHeader(code)
}

func (w *headerTrackResponseWriter) Write(p []byte) (int, error) {
	w.wroteHeader = true
	return w.ResponseWriter.Write(p)
}

func (w *headerTrackResponseWriter) Flush() {
	w.wroteHeader = true
	if fl, ok := w.ResponseWriter.(http.Flusher); ok {
		fl.Flush()
	}
}

func withPanicRecovery(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tw := &headerTrackResponseWriter{ResponseWriter: w}
		defer func() {
			if rec := recover(); rec != nil {
				if rec == http.ErrAbortHandler {
					panic(rec)
				}
				if !tw.wroteHeader {
					setSecurityHeaders(w)
					setNoStoreHeaders(w)
					writeJSONError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "internal server error")
				}
			}
		}()
		next.ServeHTTP(tw, r)
	})
}

func (s *Server) buildHandler(activeCfg Config, sessionToken string) (http.Handler, error) {
	staticSub, err := fs.Sub(embeddedStatic, "static")
	if err != nil {
		return nil, err
	}
	indexHTMLBytes, err := fs.ReadFile(staticSub, "index.html")
	if err != nil {
		return nil, err
	}
	fileSrv := http.FileServer(http.FS(staticSub))
	coreProxy := newCoreReverseProxy(s.onCoreUnauth)

	return withPanicRecovery(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rc := http.NewResponseController(w)
		// Clear any lingering write deadline from a previous request on a keep-alive connection.
		_ = rc.SetWriteDeadline(time.Time{})
		// Bound body reads immediately before auth/CSRF/routing checks to defeat unauthenticated slow-POST Slowloris.
		if r.ContentLength != 0 {
			_ = rc.SetReadDeadline(time.Now().Add(s.bodyReadTimeout()))
		}

		baseWriter := &earlyCloseOnRejectWriter{
			ResponseWriter: w,
			hasBody:        r.ContentLength != 0,
		}
		boundedWriter := &writeDeadlineResponseWriter{
			ResponseWriter: baseWriter,
			rc:             rc,
			timeout:        s.responseWriteDeadlineDuration(),
			keepDeadline:   true,
		}

		setSecurityHeaders(boundedWriter)

		// DNS rebinding guard: when LAN binding is disabled (default), reject empty or non-loopback Host headers,
		// unless TrustProxy is explicitly enabled AND the immediate TCP peer is loopback (local reverse proxy
		// forwarding an external Host header to loopback).
		trustedLocalProxy := activeCfg.TrustProxy && isLoopbackRemoteAddr(r.RemoteAddr)
		if !activeCfg.AllowLAN && !trustedLocalProxy {
			host := strings.TrimSpace(r.Host)
			if h, _, herr := net.SplitHostPort(host); herr == nil {
				host = h
			}
			if host == "" || !isLoopback(host) {
				http.Error(boundedWriter, "forbidden host", http.StatusForbidden)
				return
			}
		} else if trustedLocalProxy {
			host := strings.TrimSpace(r.Host)
			if host == "" || strings.ContainsAny(host, " \t\r\n\x00/@") {
				http.Error(boundedWriter, "forbidden host", http.StatusForbidden)
				return
			}
		}

		// Sub-path reverse proxy routing: honor configured BasePath or (when BasePath == "" and trustedLocalProxy)
		// a strictly validated X-Forwarded-Prefix header.
		effectiveBasePath := activeCfg.BasePath
		if effectiveBasePath != "" {
			if r.URL.Path == effectiveBasePath {
				if r.Method == http.MethodGet || r.Method == http.MethodHead {
					target := effectiveBasePath + "/"
					if r.URL.RawQuery != "" {
						target += "?" + r.URL.RawQuery
					}
					http.Redirect(boundedWriter, r, target, http.StatusFound)
					return
				}
				writeJSONError(boundedWriter, http.StatusNotFound, "NOT_FOUND", "not found")
				return
			}
			if !strings.HasPrefix(r.URL.Path, effectiveBasePath+"/") {
				http.NotFound(boundedWriter, r)
				return
			}
			r = stripBasePathFromRequest(r, effectiveBasePath)
		} else if trustedLocalProxy {
			if fwdPrefix := resolveForwardedPrefix(r, activeCfg.TrustProxy); fwdPrefix != "" {
				effectiveBasePath = fwdPrefix
				if r.URL.Path == fwdPrefix {
					if r.Method == http.MethodGet || r.Method == http.MethodHead {
						target := fwdPrefix + "/"
						if r.URL.RawQuery != "" {
							target += "?" + r.URL.RawQuery
						}
						http.Redirect(boundedWriter, r, target, http.StatusFound)
						return
					}
				} else if strings.HasPrefix(r.URL.Path, fwdPrefix+"/") {
					// Proxies may have stripped the mount already. A remaining internal
					// route must not lose another segment when the mount is /api or /webui.
					rest := strings.TrimPrefix(r.URL.Path, fwdPrefix)
					internal := func(path string) bool {
						return strings.HasPrefix(path, "/api/v1/") || strings.HasPrefix(path, "/webui/")
					}
					// Match the embedded asset itself. An API resource ID can
					// legitimately end in ".js" or ".css".
					strip := !internal(r.URL.Path) || internal(rest) || rest == "/"
					if !strip {
						file, statErr := fs.Stat(staticSub, strings.TrimPrefix(rest, "/"))
						strip = statErr == nil && !file.IsDir()
					}
					if strip {
						r = stripBasePathFromRequest(r, fwdPrefix)
					}
				}
			}
		}

		// Built-in WebUI control endpoints (/webui/login, /webui/logout, /webui/config, /webui/sse-ticket, /webui/update/*, /webui/restart)
		if strings.HasPrefix(r.URL.Path, "/webui/") {
			setNoStoreHeaders(boundedWriter)
			if !sameHostOrigin(r, activeCfg.TrustProxy) {
				writeJSONError(boundedWriter, http.StatusForbidden, "FORBIDDEN_ORIGIN", "cross-origin request rejected")
				return
			}
			if !safeFetchSite(r) {
				writeJSONError(boundedWriter, http.StatusForbidden, "FORBIDDEN_FETCH_SITE", "cross-site fetch rejected")
				return
			}
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				if r.Header.Get("X-NH-Control") != "1" {
					writeJSONError(boundedWriter, http.StatusForbidden, "MISSING_HEADER", "missing X-NH-Control header")
					return
				}
			}
			switch r.URL.Path {
			case "/webui/login":
				s.handleWebUILogin(boundedWriter, r, activeCfg.RequireAuth, activeCfg.TrustProxy, effectiveBasePath, sessionToken)
				return
			case "/webui/logout":
				s.handleWebUILogout(boundedWriter, r, activeCfg.TrustProxy, effectiveBasePath)
				return
			case "/webui/config":
				s.handleWebUIConfig(boundedWriter, r, activeCfg.RequireAuth, activeCfg.TrustProxy, effectiveBasePath, sessionToken)
				return
			case "/webui/sse-ticket":
				s.handleSSETicket(boundedWriter, r, activeCfg.RequireAuth, activeCfg.TrustProxy, sessionToken)
				return
			case "/webui/update/check":
				s.handleWebUIUpdateCheck(boundedWriter, r, activeCfg.RequireAuth, activeCfg.TrustProxy, sessionToken)
				return
			case "/webui/update/apply":
				s.handleWebUIUpdateApply(boundedWriter, r, activeCfg.RequireAuth, activeCfg.TrustProxy, sessionToken)
				return
			case "/webui/restart":
				s.handleWebUIRestart(boundedWriter, r, activeCfg.RequireAuth, activeCfg.TrustProxy, sessionToken)
				return
			default:
				writeJSONError(boundedWriter, http.StatusNotFound, "NOT_FOUND", "unknown WebUI endpoint")
				return
			}
		}

		// Proxy Control API v1 requests to the currently active NetworkHelper-Core client.
		if strings.HasPrefix(r.URL.Path, "/api/v1/") {
			setNoStoreHeaders(boundedWriter)
			if hasUnsafeAPIPath(r) {
				writeJSONError(boundedWriter, http.StatusBadRequest, "INVALID_PATH", "non-canonical or traversal API path rejected")
				return
			}
			if !sameHostOrigin(r, activeCfg.TrustProxy) {
				writeJSONError(boundedWriter, http.StatusForbidden, "FORBIDDEN_ORIGIN", "cross-origin request rejected")
				return
			}
			if !safeFetchSite(r) {
				writeJSONError(boundedWriter, http.StatusForbidden, "FORBIDDEN_FETCH_SITE", "cross-site fetch rejected")
				return
			}
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				if r.Header.Get("X-NH-Control") != "1" {
					writeJSONError(boundedWriter, http.StatusForbidden, "MISSING_HEADER", "missing X-NH-Control header")
					return
				}
			}
			if activeCfg.RequireAuth && !s.authorizeProtectedRequest(boundedWriter, r, sessionToken, activeCfg.TrustProxy, true) {
				return
			}
			s.proxyToCore(coreProxy, baseWriter, boundedWriter, r, activeCfg.TrustProxy)
			return
		}

		// Serve embedded SPA static assets strictly for GET and HEAD.
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			boundedWriter.Header().Set("Allow", "GET, HEAD")
			boundedWriter.Header().Set("Connection", "close")
			writeJSONError(boundedWriter, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "static assets only allow GET and HEAD")
			return
		}
		if r.ContentLength != 0 {
			boundedWriter.Header().Set("Connection", "close")
		}
		if r.URL.Path == "/" || r.URL.Path == "/index.html" {
			setNoStoreHeaders(boundedWriter)
			rendered := renderIndexHTML(indexHTMLBytes, effectiveBasePath)
			boundedWriter.Header().Set("Content-Type", "text/html; charset=utf-8")
			boundedWriter.Header().Set("Content-Length", strconv.Itoa(len(rendered)))
			boundedWriter.WriteHeader(http.StatusOK)
			if r.Method != http.MethodHead {
				_, _ = boundedWriter.Write(rendered)
			}
			return
		}
		fileSrv.ServeHTTP(boundedWriter, r)
	})), nil
}

func (s *Server) handleWebUILogin(w http.ResponseWriter, r *http.Request, requireAuth, trustProxy bool, basePath, sessionToken string) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "use POST")
		return
	}
	if !requireAuth {
		writeJSON(w, http.StatusOK, map[string]any{"authenticated": true})
		return
	}
	key, isLoopbackIP := s.authLimiter.clientKey(r, trustProxy)
	if !isLoopbackIP {
		if retryAfter, blocked := s.authLimiter.isBlocked(key, false, time.Now()); blocked {
			writeRateLimited(w, retryAfter)
			return
		}
	}
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(patchDeadline))
	r.Body = http.MaxBytesReader(w, r.Body, maxLoginBodyBytes)

	var req loginRequest
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeJSONError(w, http.StatusRequestEntityTooLarge, "BODY_TOO_LARGE", "login request exceeds maximum size")
			return
		}
		writeJSONError(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
		return
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		writeJSONError(w, http.StatusBadRequest, "INVALID_JSON", "unexpected trailing data in JSON payload")
		return
	}
	_ = rc.SetReadDeadline(time.Time{})

	tok := strings.TrimSpace(req.Token)
	if sessionToken == "" || subtle.ConstantTimeCompare([]byte(tok), []byte(sessionToken)) != 1 {
		now := time.Now()
		if isLoopbackIP {
			if retryAfter, blocked := s.authLimiter.isBlocked(key, true, now); blocked {
				writeRateLimited(w, retryAfter)
				return
			}
		}
		if retryAfter, blocked := s.authLimiter.recordFailure(key, isLoopbackIP, now); blocked {
			writeRateLimited(w, retryAfter)
			return
		}
		writeJSONError(w, http.StatusUnauthorized, "WEBUI_UNAUTHORIZED", "WebUI authentication token required")
		return
	}

	s.authLimiter.recordSuccess(key)
	sid, err := s.createSession()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "SESSION_ERROR", "failed to create WebUI session")
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    sid,
		Path:     sessionCookiePath(basePath),
		MaxAge:   int(sessionTTL.Seconds()),
		HttpOnly: true,
		Secure:   isRequestSecure(r, trustProxy),
		SameSite: http.SameSiteStrictMode,
	})
	writeJSON(w, http.StatusOK, map[string]any{"authenticated": true})
}

func (s *Server) handleWebUILogout(w http.ResponseWriter, r *http.Request, trustProxy bool, basePath string) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "use POST")
		return
	}
	s.deleteSessionFromRequest(r)
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     sessionCookiePath(basePath),
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   isRequestSecure(r, trustProxy),
		SameSite: http.SameSiteStrictMode,
	})
	writeJSON(w, http.StatusOK, map[string]any{"authenticated": false})
}

func (s *Server) handleWebUIConfig(w http.ResponseWriter, r *http.Request, requireAuth, trustProxy bool, effectiveBasePath, sessionToken string) {
	switch r.Method {
	case http.MethodGet:
		if r.ContentLength != 0 {
			w.Header().Set("Connection", "close")
		}
		if requireAuth {
			hasAuthHeader := strings.TrimSpace(r.Header.Get("Authorization")) != ""
			key, isLoopbackIP := s.authLimiter.clientKey(r, trustProxy)
			if !hasAuthHeader {
				if s.validateSessionCookie(r) {
					s.authLimiter.recordSuccess(key)
				} else {
					// Discovery is read-only. A delayed response deleting an old
					// cookie could otherwise erase a newer successful login.
					// Minimal unauthenticated discovery response so SPA knows to prompt for token
					// without exposing local bind addresses or filesystem TLS paths.
					writeJSON(w, http.StatusOK, PublicConfig{
						RequireAuth: true,
						AuthActive:  true,
						BasePath:    effectiveBasePath,
					})
					return
				}
			} else {
				if !isLoopbackIP {
					if retryAfter, blocked := s.authLimiter.isBlocked(key, false, time.Now()); blocked {
						writeRateLimited(w, retryAfter)
						return
					}
				}
				if !validBearerToken(r, sessionToken) {
					now := time.Now()
					if isLoopbackIP {
						if retryAfter, blocked := s.authLimiter.isBlocked(key, true, now); blocked {
							writeRateLimited(w, retryAfter)
							return
						}
					}
					if retryAfter, blocked := s.authLimiter.recordFailure(key, isLoopbackIP, now); blocked {
						writeRateLimited(w, retryAfter)
						return
					}
					writeJSONError(w, http.StatusUnauthorized, "WEBUI_UNAUTHORIZED", "WebUI authentication token required")
					return
				}
				s.authLimiter.recordSuccess(key)
			}
		}
		s.mu.Lock()
		pub := s.publicConfigLocked()
		statusFn := s.corePersistStatusFn
		s.mu.Unlock()
		if statusFn != nil {
			pub.CorePersistence = statusFn(r.Context())
		}
		writeJSON(w, http.StatusOK, pub)

	case http.MethodPatch:
		if requireAuth && !s.authorizeProtectedRequest(w, r, sessionToken, trustProxy, false) {
			return
		}
		rc := http.NewResponseController(w)
		_ = rc.SetReadDeadline(time.Now().Add(patchDeadline))
		r.Body = http.MaxBytesReader(w, r.Body, maxConfigBytes)

		var patch configPatchRequest
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		if err := dec.Decode(&patch); err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				writeJSONError(w, http.StatusRequestEntityTooLarge, "BODY_TOO_LARGE", "WebUI config patch exceeds maximum size")
				return
			}
			writeJSONError(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
			return
		}
		var trailing any
		if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
			writeJSONError(w, http.StatusBadRequest, "INVALID_JSON", "unexpected trailing data in JSON payload")
			return
		}
		_ = rc.SetReadDeadline(time.Time{})

		// Serialize read-modify-validate-save-assign to eliminate lost updates on concurrent PATCH requests.
		s.cfgMu.Lock()
		defer s.cfgMu.Unlock()

		s.mu.Lock()
		next := s.savedCfg
		s.mu.Unlock()

		// When running in unauthenticated loopback mode (e.g. explicit requireAuth=false or temporary
		// --webui-auth=false override), forbid unauthenticated HTTP callers from enabling LAN exposure,
		// rebinding a LAN-configured listener, downgrading persisted requireAuth, modifying TLS paths,
		// or setting/replacing/clearing any static authentication token.
		if !requireAuth {
			if patch.AllowLAN != nil && *patch.AllowLAN {
				writeJSONError(w, http.StatusForbidden, "FORBIDDEN_UNAUTH_CHANGE", "enabling LAN binding requires enabling token authentication first or configuring via CLI/TUI/webui.json")
				return
			}
			if patch.TrustProxy != nil && *patch.TrustProxy != next.TrustProxy {
				writeJSONError(w, http.StatusForbidden, "FORBIDDEN_UNAUTH_CHANGE", "modifying reverse proxy trust requires token authentication or configuring via CLI/TUI/webui.json")
				return
			}
			if patch.BasePath != nil && strings.TrimSpace(*patch.BasePath) != next.BasePath {
				writeJSONError(w, http.StatusForbidden, "FORBIDDEN_UNAUTH_CHANGE", "modifying reverse proxy basePath requires token authentication or configuring via CLI/TUI/webui.json")
				return
			}
			if patch.Listen != nil && strings.TrimSpace(*patch.Listen) != next.Listen && next.AllowLAN {
				writeJSONError(w, http.StatusForbidden, "FORBIDDEN_UNAUTH_CHANGE", "changing listen address while LAN binding is enabled requires token authentication or configuring via CLI/TUI/webui.json")
				return
			}
			if next.RequireAuth && patch.RequireAuth != nil && !*patch.RequireAuth {
				writeJSONError(w, http.StatusForbidden, "FORBIDDEN_UNAUTH_CHANGE", "disabling persisted token authentication requires authenticating first or configuring via CLI/TUI/webui.json")
				return
			}
			if (patch.TLSCertFile != nil && strings.TrimSpace(*patch.TLSCertFile) != next.TLSCertFile) ||
				(patch.TLSKeyFile != nil && strings.TrimSpace(*patch.TLSKeyFile) != next.TLSKeyFile) {
				writeJSONError(w, http.StatusForbidden, "FORBIDDEN_UNAUTH_CHANGE", "modifying TLS file paths requires token authentication or configuring via CLI/TUI/webui.json")
				return
			}
			if patch.ClearToken {
				writeJSONError(w, http.StatusForbidden, "FORBIDDEN_UNAUTH_CHANGE", "clearing authentication token requires token authentication or configuring via CLI/TUI/webui.json")
				return
			}
			if patch.Token != nil {
				// Reject unconditionally (using constant-time compare) so an unauthenticated caller
				// can neither plant a static token nor probe an existing token.
				_ = subtle.ConstantTimeCompare([]byte(strings.TrimSpace(*patch.Token)), []byte(next.Token))
				writeJSONError(w, http.StatusForbidden, "FORBIDDEN_UNAUTH_CHANGE", "setting or replacing authentication token requires token authentication or configuring via CLI/TUI/webui.json")
				return
			}
		}

		if patch.Listen != nil {
			next.Listen = strings.TrimSpace(*patch.Listen)
		}
		if patch.AllowLAN != nil {
			next.AllowLAN = *patch.AllowLAN
		}
		if patch.TrustProxy != nil {
			next.TrustProxy = *patch.TrustProxy
		}
		if patch.BasePath != nil {
			bp := strings.TrimSpace(*patch.BasePath)
			if strings.EqualFold(bp, "off") || bp == "-" {
				bp = ""
			}
			next.BasePath = bp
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
		if patch.PersistCore != nil {
			next.PersistCore = *patch.PersistCore
		}
		if patch.AutoCheckUpdates != nil {
			v := *patch.AutoCheckUpdates
			next.AutoCheckUpdates = &v
		}

		next = NormalizeConfig(next)
		if err := ValidateConfig(next); err != nil {
			writeJSONError(w, http.StatusBadRequest, "INVALID_CONFIG", err.Error())
			return
		}
		changesListener := patch.Listen != nil || patch.AllowLAN != nil || patch.TrustProxy != nil || patch.BasePath != nil ||
			patch.RequireAuth != nil || patch.Token != nil || patch.ClearToken || patch.TLSCertFile != nil || patch.TLSKeyFile != nil
		if err := s.commitConfig(r.Context(), next, patch.PersistCore != nil, changesListener); err != nil {
			if errors.Is(err, errConfigConflict) {
				writeJSONError(w, http.StatusConflict, "VERSION_CONFLICT", err.Error())
			} else if errors.Is(err, errPersistenceTransition) {
				writeJSONError(w, http.StatusInternalServerError, "PERSIST_TRANSITION_FAILED", err.Error())
			} else {
				writeJSONError(w, http.StatusInternalServerError, "SAVE_FAILED", "failed to persist WebUI configuration")
			}
			return
		}
		s.mu.Lock()
		pub := s.publicConfigLocked()
		statusFn := s.corePersistStatusFn
		s.mu.Unlock()
		if statusFn != nil {
			pub.CorePersistence = statusFn(r.Context())
		}
		writeJSON(w, http.StatusOK, pub)

	default:
		writeJSONError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "use GET or PATCH")
	}
}

func (s *Server) handleSSETicket(w http.ResponseWriter, r *http.Request, requireAuth, trustProxy bool, sessionToken string) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "use POST")
		return
	}
	if !requireAuth {
		writeJSONError(w, http.StatusBadRequest, "AUTH_NOT_ENABLED", "WebUI token authentication is disabled; SSE tickets are not required")
		return
	}
	if !s.authorizeProtectedRequest(w, r, sessionToken, trustProxy, false) {
		return
	}
	ticket, err := s.issueSSETicket()
	if err != nil {
		if errors.Is(err, errSSETicketLimit) {
			w.Header().Set("Retry-After", strconv.Itoa(int(sseTicketTTL.Seconds())))
			writeJSONError(w, http.StatusTooManyRequests, "RATE_LIMITED", "too many pending SSE tickets; retry later")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, "TICKET_ERROR", "failed to issue SSE ticket")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ticket":       ticket,
		"expiresInSec": int(sseTicketTTL.Seconds()),
	})
}

func (s *Server) handleWebUIUpdateCheck(w http.ResponseWriter, r *http.Request, requireAuth, trustProxy bool, sessionToken string) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "use GET")
		return
	}
	if requireAuth && !s.authorizeProtectedRequest(w, r, sessionToken, trustProxy, false) {
		return
	}
	if r.ContentLength != 0 {
		w.Header().Set("Connection", "close")
	}

	refreshParam := strings.TrimSpace(r.URL.Query().Get("refresh"))
	forceRefresh := refreshParam == "1" || strings.EqualFold(refreshParam, "true")
	ttl := s.updateCacheTTL
	if ttl <= 0 {
		ttl = defaultUpdateCheckCacheTTL
	}
	cooldown := s.updateRefreshCooldown

	var (
		flight *updateCheckFlight
		leader bool
	)
	s.updateMu.Lock()
	if s.updateCacheRes != nil {
		age := time.Since(s.updateCacheAt)
		if (!forceRefresh && age < ttl) || (forceRefresh && cooldown > 0 && age < cooldown) {
			cached := *s.updateCacheRes
			s.updateMu.Unlock()
			writeJSON(w, http.StatusOK, cached)
			return
		}
	}
	if s.updateInflight != nil {
		flight = s.updateInflight
	} else {
		flight = &updateCheckFlight{done: make(chan struct{})}
		s.updateInflight = flight
		leader = true
	}
	s.updateMu.Unlock()

	if leader {
		s.mu.Lock()
		parentCtx := s.baseCtx
		s.mu.Unlock()
		if parentCtx == nil {
			parentCtx = context.Background()
		}
		fn := s.updateCheckFn
		if fn == nil {
			fn = func(c context.Context) (updater.CheckResult, error) {
				return updater.CheckLatest(c, buildinfo.Version)
			}
		}
		coreFn := s.coreUpdateCheckFn
		cli := s.currentClient()
		go func() {
			checkCtx, cancel := context.WithTimeout(parentCtx, 15*time.Second)
			defer cancel()

			var (
				wg      sync.WaitGroup
				tuiRes  updater.CheckResult
				tuiErr  error
				coreRes *updater.CheckResult
				coreErr string
			)
			wg.Add(1)
			go func() {
				defer wg.Done()
				tuiRes, tuiErr = fn(checkCtx)
			}()
			if coreFn != nil || cli != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					coreVer := ""
					if cli != nil {
						snapCtx, snapCancel := context.WithTimeout(checkCtx, 3*time.Second)
						snap, serr := cli.Snapshot(snapCtx)
						snapCancel()
						if serr == nil {
							coreVer = strings.TrimSpace(snap.Info.Version)
						}
					}
					var (
						cr   updater.CheckResult
						cerr error
					)
					if coreFn != nil {
						cr, cerr = coreFn(checkCtx, coreVer)
					} else {
						if coreVer == "" {
							return
						}
						if _, perr := updater.ParseSemVer(coreVer); perr != nil {
							return
						}
						cr, cerr = updater.CheckLatestCore(checkCtx, coreVer)
					}
					if cerr != nil {
						coreErr = "failed to check for Core updates"
						return
					}
					cp := cr
					coreRes = &cp
				}()
			}
			wg.Wait()

			combined := updateCheckResponse{
				CheckResult: tuiRes,
				Core:        coreRes,
				CoreError:   coreErr,
			}

			s.updateMu.Lock()
			if tuiErr == nil {
				resCopy := combined
				if combined.Core != nil {
					cp := *combined.Core
					resCopy.Core = &cp
				}
				s.updateCacheRes = &resCopy
				s.updateCacheAt = time.Now()
			}
			flight.res = combined
			flight.err = tuiErr
			if s.updateInflight == flight {
				s.updateInflight = nil
			}
			close(flight.done)
			s.updateMu.Unlock()
		}()
	}

	select {
	case <-flight.done:
	case <-r.Context().Done():
		writeJSONError(w, http.StatusBadGateway, "UPDATE_CHECK_FAILED", "update check timed out; retry later")
		return
	}

	if flight.err != nil {
		msg := "failed to check for updates; verify network connectivity and retry later"
		if errors.Is(flight.err, context.DeadlineExceeded) || errors.Is(flight.err, context.Canceled) {
			msg = "update check timed out; retry later"
		}
		writeJSONError(w, http.StatusBadGateway, "UPDATE_CHECK_FAILED", msg)
		return
	}
	writeJSON(w, http.StatusOK, flight.res)
}

func (s *Server) detectCoreVersionForUpdate(ctx context.Context) (version string, running bool, err error) {
	if cli := s.currentClient(); cli != nil {
		snapCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		snap, serr := cli.Snapshot(snapCtx)
		cancel()
		if serr == nil && strings.TrimSpace(snap.Info.Version) != "" {
			return strings.TrimSpace(snap.Info.Version), true, nil
		}
	}
	findBin := s.coreFindBinaryFn
	if findBin == nil {
		findBin = coremgr.FindCoreBinary
	}
	bin, ferr := findBin(s.coreBin)
	if ferr != nil {
		return "", false, fmt.Errorf("cannot determine current Core version (Core unreachable and %w)", ferr)
	}
	vctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	runVer := s.coreVersionCmdFn
	if runVer == nil {
		runVer = func(c context.Context, path string) ([]byte, error) {
			return exec.CommandContext(c, path, "version").CombinedOutput()
		}
	}
	out, oerr := runVer(vctx, bin)
	if oerr != nil {
		return "", false, fmt.Errorf("cannot determine current Core version from %s: %w", bin, oerr)
	}
	for _, tok := range strings.Fields(string(out)) {
		clean := strings.Trim(tok, ",;()[]{}")
		if sv, perr := updater.ParseSemVer(clean); perr == nil {
			return sv.String(), false, nil
		}
	}
	return "", false, fmt.Errorf("could not parse SemVer from %s version output", bin)
}

func backupBinaryForUpdate(src string) (string, error) {
	info, err := os.Stat(src)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return "", err
	}
	in, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(src), ".networkhelper-core-backup-*.tmp")
	if err != nil {
		return "", err
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}
	if _, err := io.Copy(tmp, in); err != nil {
		cleanup()
		return "", err
	}
	_ = tmp.Chmod(info.Mode().Perm())
	if err := tmp.Sync(); err != nil {
		cleanup()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	return tmpPath, nil
}

func restoreBinaryFromUpdateBackup(backupPath, targetPath string) error {
	if strings.TrimSpace(backupPath) == "" {
		return nil
	}
	if err := os.Rename(backupPath, targetPath); err == nil {
		return nil
	}
	_ = os.Remove(targetPath)
	if err := os.Rename(backupPath, targetPath); err == nil {
		return nil
	}
	raw, err := os.ReadFile(backupPath)
	if err != nil {
		return err
	}
	if err := os.WriteFile(targetPath, raw, 0o755); err != nil {
		return err
	}
	_ = os.Remove(backupPath)
	return nil
}

func (s *Server) handleWebUIUpdateApply(w http.ResponseWriter, r *http.Request, requireAuth, trustProxy bool, sessionToken string) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "use POST")
		return
	}
	if !requireAuth {
		writeJSONError(w, http.StatusForbidden, "FORBIDDEN_UNAUTH_CHANGE", "in-WebUI binary upgrades require WebUI token authentication to be enabled")
		return
	}
	if !s.authorizeProtectedRequest(w, r, sessionToken, trustProxy, false) {
		return
	}

	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(patchDeadline))
	r.Body = http.MaxBytesReader(w, r.Body, maxConfigBytes)

	var req updateApplyRequest
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeJSONError(w, http.StatusRequestEntityTooLarge, "BODY_TOO_LARGE", "update apply request exceeds maximum size")
			return
		}
		writeJSONError(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
		return
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		writeJSONError(w, http.StatusBadRequest, "INVALID_JSON", "unexpected trailing data in JSON payload")
		return
	}
	_ = rc.SetReadDeadline(time.Time{})

	target := strings.ToLower(strings.TrimSpace(req.Target))
	if target != "tui" && target != "core" {
		writeJSONError(w, http.StatusBadRequest, "INVALID_TARGET", "target must be \"tui\" or \"core\"")
		return
	}

	s.updateApplyMu.Lock()
	defer s.updateApplyMu.Unlock()
	if err := r.Context().Err(); err != nil {
		writeJSONError(w, http.StatusRequestTimeout, "REQUEST_CANCELED", "update request canceled")
		return
	}

	applyCtx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()

	if target == "tui" {
		checkFn := s.updateCheckFn
		if checkFn == nil {
			checkFn = func(c context.Context) (updater.CheckResult, error) {
				return updater.CheckLatest(c, buildinfo.Version)
			}
		}
		check, err := checkFn(applyCtx)
		if err != nil {
			writeJSONError(w, http.StatusBadGateway, "UPDATE_APPLY_FAILED", err.Error())
			return
		}
		if check.NoReleaseYet {
			writeJSON(w, http.StatusOK, updateApplyResponse{
				Target:          "tui",
				PreviousVersion: check.CurrentVersion,
				Updated:         false,
				RestartRequired: false,
				Message:         "no stable release published yet",
			})
			return
		}
		if !check.UpdateAvailable {
			writeJSON(w, http.StatusOK, updateApplyResponse{
				Target:          "tui",
				PreviousVersion: check.CurrentVersion,
				NewVersion:      check.LatestVersion,
				Updated:         false,
				RestartRequired: false,
				Message:         "already up to date",
			})
			return
		}
		applyFn := s.updateApplyFn
		if applyFn == nil {
			applyFn = updater.ApplyChecked
		}
		res, err := applyFn(applyCtx, check, updater.ApplyOptions{
			CurrentVersion: buildinfo.Version,
		})
		if err != nil {
			writeJSONError(w, http.StatusBadGateway, "UPDATE_APPLY_FAILED", err.Error())
			return
		}
		s.clearUpdateCache()
		msg := strings.TrimSpace(res.Message)
		if msg == "" {
			if res.Updated {
				msg = fmt.Sprintf("updated nhctl v%s -> v%s (restart nhctl/WebUI to activate)", res.PreviousVersion, res.UpdatedVersion)
			} else {
				msg = "already up to date"
			}
		}
		writeJSON(w, http.StatusOK, updateApplyResponse{
			Target:            "tui",
			PreviousVersion:   res.PreviousVersion,
			NewVersion:        res.UpdatedVersion,
			Updated:           res.Updated,
			RestartRequired:   res.Updated,
			SHA256:            res.SHA256,
			SignatureVerified: res.SignatureVerified,
			Message:           msg,
		})
		return
	}

	// target == "core"
	curVer, wasRunning, err := s.detectCoreVersionForUpdate(applyCtx)
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, "UPDATE_APPLY_FAILED", err.Error())
		return
	}
	statusSvcFn := s.coreStatusServiceFn
	if statusSvcFn == nil {
		statusSvcFn = coremgr.StatusService
	}
	svcStatus := statusSvcFn(applyCtx)
	wasSvc := svcStatus.Installed && svcStatus.Running
	var targetBin string
	if wasSvc {
		findSvc := s.coreFindSvcBinaryFn
		if findSvc == nil {
			findSvc = coremgr.FindCoreBinaryForService
		}
		targetBin, err = findSvc(s.coreBin)
	} else {
		findBin := s.coreFindBinaryFn
		if findBin == nil {
			findBin = coremgr.FindCoreBinary
		}
		targetBin, err = findBin(s.coreBin)
	}
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, "UPDATE_APPLY_FAILED", err.Error())
		return
	}

	coreCheckFn := s.coreUpdateCheckFn
	if coreCheckFn == nil {
		coreCheckFn = updater.CheckLatestCore
	}
	check, err := coreCheckFn(applyCtx, curVer)
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, "UPDATE_APPLY_FAILED", err.Error())
		return
	}
	if check.NoReleaseYet {
		writeJSON(w, http.StatusOK, updateApplyResponse{
			Target:          "core",
			PreviousVersion: check.CurrentVersion,
			Updated:         false,
			RestartRequired: false,
			Message:         "no stable release published yet",
		})
		return
	}
	if !check.UpdateAvailable {
		writeJSON(w, http.StatusOK, updateApplyResponse{
			Target:          "core",
			PreviousVersion: check.CurrentVersion,
			NewVersion:      check.LatestVersion,
			Updated:         false,
			RestartRequired: false,
			Message:         "already up to date",
		})
		return
	}

	var backupPath string
	coreStopped := false
	defer func() {
		if backupPath != "" {
			_ = os.Remove(backupPath)
		}
	}()

	stopSvcFn := s.coreStopServiceFn
	if stopSvcFn == nil {
		stopSvcFn = coremgr.StopService
	}
	startSvcFn := s.coreStartServiceFn
	if startSvcFn == nil {
		startSvcFn = coremgr.StartService
	}
	startDetachedFn := s.coreStartDetachedFn
	if startDetachedFn == nil {
		startDetachedFn = coremgr.StartDetached
	}

	restartCore := func() error {
		if wasSvc {
			return startSvcFn(applyCtx)
		}
		if wasRunning {
			_, rerr := startDetachedFn(coremgr.LaunchOptions{
				CoreBinary: targetBin,
				DataDir:    s.dataDir,
				ControlIPC: s.coreIPC,
			})
			return rerr
		}
		return nil
	}

	beforeReplace := func(stopCtx context.Context) error {
		bp, berr := backupBinaryForUpdate(targetBin)
		if berr != nil {
			return fmt.Errorf("backup %s: %w", targetBin, berr)
		}
		backupPath = bp
		if wasSvc {
			if serr := stopSvcFn(stopCtx); serr != nil {
				return fmt.Errorf("stop service: %w", serr)
			}
			coreStopped = true
			return nil
		}
		if wasRunning {
			if cli := s.currentClient(); cli != nil {
				_ = cli.ShutdownCore(stopCtx)
			}
			coreStopped = true
			t := time.NewTimer(500 * time.Millisecond)
			select {
			case <-stopCtx.Done():
				t.Stop()
				return stopCtx.Err()
			case <-t.C:
			}
		}
		return nil
	}

	coreApplyFn := s.coreUpdateApplyFn
	if coreApplyFn == nil {
		coreApplyFn = updater.ApplyCoreChecked
	}
	res, err := coreApplyFn(applyCtx, check, updater.ApplyOptions{
		CurrentVersion:   curVer,
		TargetExecutable: targetBin,
		BeforeReplace:    beforeReplace,
	})
	if err != nil {
		if coreStopped {
			if restoreBinaryFromUpdateBackup(backupPath, targetBin) == nil {
				backupPath = ""
			}
			_ = restartCore()
		}
		writeJSONError(w, http.StatusBadGateway, "UPDATE_APPLY_FAILED", err.Error())
		return
	}

	if res.Updated && coreStopped {
		if rerr := restartCore(); rerr != nil {
			if restoreBinaryFromUpdateBackup(backupPath, targetBin) == nil {
				backupPath = ""
				_ = restartCore()
			}
			writeJSONError(w, http.StatusBadGateway, "UPDATE_APPLY_FAILED", fmt.Sprintf("Core restart failed (rolled back): %v", rerr))
			return
		}
		if s.onCoreUnauth != nil {
			s.onCoreUnauth()
		}
	}

	s.clearUpdateCache()
	msg := strings.TrimSpace(res.Message)
	if msg == "" {
		if res.Updated {
			msg = fmt.Sprintf("updated networkhelper-core v%s -> v%s", res.PreviousVersion, res.UpdatedVersion)
		} else {
			msg = "already up to date"
		}
	}
	if res.Updated && coreStopped {
		if wasSvc {
			msg += " (service restarted)"
		} else {
			msg += " (Core restarted)"
		}
	}
	writeJSON(w, http.StatusOK, updateApplyResponse{
		Target:            "core",
		PreviousVersion:   res.PreviousVersion,
		NewVersion:        res.UpdatedVersion,
		Updated:           res.Updated,
		RestartRequired:   false,
		SHA256:            res.SHA256,
		SignatureVerified: res.SignatureVerified,
		Message:           msg,
	})
}

type restartResponse struct {
	Restarting bool   `json:"restarting"`
	Mode       string `json:"mode"` // "hook" | "service" | "in-process"
	Message    string `json:"message"`
}

func (s *Server) handleWebUIRestart(w http.ResponseWriter, r *http.Request, requireAuth, trustProxy bool, sessionToken string) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "use POST")
		return
	}
	if !requireAuth {
		writeJSONError(w, http.StatusForbidden, "FORBIDDEN_UNAUTH_CHANGE", "restarting WebUI requires WebUI token authentication to be enabled")
		return
	}
	if !s.authorizeProtectedRequest(w, r, sessionToken, trustProxy, false) {
		return
	}

	delay := s.restartDelay
	if delay < 0 {
		delay = 0
	}

	if s.restartFn != nil {
		fn := s.restartFn
		writeJSON(w, http.StatusAccepted, restartResponse{
			Restarting: true,
			Mode:       "hook",
			Message:    "WebUI restart scheduled",
		})
		if fl, ok := w.(http.Flusher); ok {
			fl.Flush()
		}
		go func() {
			if delay > 0 {
				time.Sleep(delay)
			}
			rctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			_ = fn(rctx)
		}()
		return
	}

	statusFn := s.webuiStatusServiceFn
	if statusFn == nil {
		statusFn = coremgr.StatusWebUIService
	}
	svc := statusFn(r.Context())
	if svc.Installed && svc.Running {
		restartSvcFn := s.webuiRestartServiceFn
		if restartSvcFn == nil {
			restartSvcFn = coremgr.RestartWebUIService
		}
		writeJSON(w, http.StatusAccepted, restartResponse{
			Restarting: true,
			Mode:       "service",
			Message:    "WebUI OS service restart scheduled",
		})
		if fl, ok := w.(http.Flusher); ok {
			fl.Flush()
		}
		go func() {
			if delay > 0 {
				time.Sleep(delay)
			}
			rctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			_, _ = restartSvcFn(rctx)
		}()
		return
	}

	writeJSON(w, http.StatusAccepted, restartResponse{
		Restarting: true,
		Mode:       "in-process",
		Message:    "WebUI listener reload scheduled",
	})
	if fl, ok := w.(http.Flusher); ok {
		fl.Flush()
	}
	go func() {
		if delay > 0 {
			time.Sleep(delay)
		}
		_, _ = s.Restart()
	}()
}

func (s *Server) authorizeProtectedRequest(w http.ResponseWriter, r *http.Request, expected string, trustProxy, allowSSETicket bool) bool {
	key, isLoopbackIP := s.authLimiter.clientKey(r, trustProxy)
	if !isLoopbackIP {
		if retryAfter, blocked := s.authLimiter.isBlocked(key, false, time.Now()); blocked {
			writeRateLimited(w, retryAfter)
			return false
		}
	}
	if validBearerToken(r, expected) || s.validateSessionCookie(r) {
		s.authLimiter.recordSuccess(key)
		return true
	}
	if allowSSETicket && isSSEStreamPath(r.URL.Path) && r.Method == http.MethodGet {
		if ticket := strings.TrimSpace(r.URL.Query().Get("ticket")); ticket != "" && s.redeemSSETicket(ticket) {
			s.authLimiter.recordSuccess(key)
			return true
		}
	}
	now := time.Now()
	if isLoopbackIP {
		if retryAfter, blocked := s.authLimiter.isBlocked(key, true, now); blocked {
			writeRateLimited(w, retryAfter)
			return false
		}
	}
	if retryAfter, blocked := s.authLimiter.recordFailure(key, isLoopbackIP, now); blocked {
		writeRateLimited(w, retryAfter)
		return false
	}
	writeJSONError(w, http.StatusUnauthorized, "WEBUI_UNAUTHORIZED", "WebUI authentication token required")
	return false
}

// deadlineClearingReadCloser clears the HTTP connection read deadline as soon as the request body
// reaches EOF or is closed, preventing Go net/http's backgroundRead() from timing out long-running
// upstream Core calls (e.g. subscriptions/sync-all or ip-update/run exceeding 30s).
type deadlineClearingReadCloser struct {
	io.ReadCloser
	clear func()
}

func (d *deadlineClearingReadCloser) Read(p []byte) (int, error) {
	n, err := d.ReadCloser.Read(p)
	if err != nil {
		d.clear()
	}
	return n, err
}

func (d *deadlineClearingReadCloser) Close() error {
	d.clear()
	return d.ReadCloser.Close()
}

type writeDeadlineResponseWriter struct {
	http.ResponseWriter
	rc           *http.ResponseController
	timeout      time.Duration
	keepDeadline bool
}

func (w *writeDeadlineResponseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (w *writeDeadlineResponseWriter) WriteHeader(code int) {
	if w.keepDeadline {
		_ = w.rc.SetWriteDeadline(time.Now().Add(w.timeout))
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *writeDeadlineResponseWriter) Write(p []byte) (int, error) {
	_ = w.rc.SetWriteDeadline(time.Now().Add(w.timeout))
	n, err := w.ResponseWriter.Write(p)
	if err == nil && !w.keepDeadline {
		_ = w.rc.SetWriteDeadline(time.Time{})
	}
	return n, err
}

func (w *writeDeadlineResponseWriter) Flush() {
	_ = w.rc.SetWriteDeadline(time.Now().Add(w.timeout))
	_ = w.rc.Flush()
	if !w.keepDeadline {
		_ = w.rc.SetWriteDeadline(time.Time{})
	}
}

func (s *Server) proxyToCore(rp *httputil.ReverseProxy, baseWriter, boundedWriter http.ResponseWriter, r *http.Request, trustProxy bool) {
	cli := s.currentClient()
	if cli == nil {
		writeJSONError(boundedWriter, http.StatusServiceUnavailable, "CORE_UNAVAILABLE", "NetworkHelper-Core client is not configured")
		return
	}
	if err := cli.Err(); err != nil {
		writeJSONError(boundedWriter, http.StatusBadGateway, "BAD_CORE_URL", err.Error())
		return
	}
	if _, err := url.Parse(cli.BaseURL()); err != nil {
		writeJSONError(boundedWriter, http.StatusBadGateway, "BAD_CORE_URL", "invalid NetworkHelper-Core endpoint URL")
		return
	}
	maxBody := s.maxProxyBody()
	if r.ContentLength > maxBody {
		writeJSONError(boundedWriter, http.StatusRequestEntityTooLarge, "BODY_TOO_LARGE", "request body exceeds maximum size")
		return
	}
	if r.Body != nil && r.Body != http.NoBody {
		r.Body = http.MaxBytesReader(boundedWriter, r.Body, maxBody)
	}
	isSSEStream := isSSEStreamPath(r.URL.Path) && r.Method == http.MethodGet
	outWriter := boundedWriter
	if isSSEStream {
		key, _ := s.authLimiter.clientKey(r, trustProxy)
		release, ok := s.acquireSSESlotForKey(key)
		if !ok {
			boundedWriter.Header().Set("Retry-After", "5")
			writeJSONError(boundedWriter, http.StatusTooManyRequests, "RATE_LIMITED", "too many concurrent SSE streams")
			return
		}
		defer release()
		rc := http.NewResponseController(baseWriter)
		defer func() { _ = rc.SetWriteDeadline(time.Time{}) }()
		outWriter = &writeDeadlineResponseWriter{
			ResponseWriter: baseWriter,
			rc:             rc,
			timeout:        s.sseWriteDeadlineDuration(),
		}
	} else {
		rc := http.NewResponseController(baseWriter)
		var clearOnce sync.Once
		clearDeadline := func() {
			clearOnce.Do(func() {
				_ = rc.SetReadDeadline(time.Time{})
			})
		}
		if r.Body != nil && r.Body != http.NoBody && r.ContentLength != 0 {
			_ = rc.SetReadDeadline(time.Now().Add(s.bodyReadTimeout()))
			r.Body = &deadlineClearingReadCloser{
				ReadCloser: r.Body,
				clear:      clearDeadline,
			}
		} else {
			clearDeadline()
		}
	}
	ctx := context.WithValue(r.Context(), proxyClientCtxKey{}, cli)
	rp.ServeHTTP(outWriter, r.WithContext(ctx))
}

func isSSEStreamPath(p string) bool {
	return p == "/api/v1/events" || p == "/api/v1/logs/stream"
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

func forwardedProto(r *http.Request) string {
	vals := r.Header.Values("X-Forwarded-Proto")
	for i := len(vals) - 1; i >= 0; i-- {
		parts := strings.Split(vals[i], ",")
		for j := len(parts) - 1; j >= 0; j-- {
			p := strings.ToLower(strings.TrimSpace(parts[j]))
			if p == "http" || p == "https" {
				return p
			}
		}
	}
	return ""
}

func normalizeOriginHost(host, scheme string) string {
	host = strings.TrimSpace(host)
	if h, p, err := net.SplitHostPort(host); err == nil {
		if (strings.EqualFold(scheme, "http") && p == "80") ||
			(strings.EqualFold(scheme, "https") && p == "443") {
			if strings.Contains(h, ":") {
				return "[" + strings.ToLower(h) + "]"
			}
			return strings.ToLower(h)
		}
		return strings.ToLower(net.JoinHostPort(h, p))
	}
	return strings.ToLower(host)
}

// sameHostOrigin rejects any request carrying an Origin header whose scheme or host:port does not
// strictly match the active transport scheme and r.Host, or that includes userinfo/path/query/fragment.
// When trustProxy is true AND the immediate TCP peer is loopback (and TLS is terminated by the proxy),
// X-Forwarded-Proto ("http" or "https") is honored so HTTPS reverse proxies pass origin verification.
func sameHostOrigin(r *http.Request, trustProxy bool) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	wantScheme := "http"
	if r.TLS != nil {
		wantScheme = "https"
	} else if trustProxy && isLoopbackRemoteAddr(r.RemoteAddr) {
		if fp := forwardedProto(r); fp != "" {
			wantScheme = fp
		}
	}
	if !strings.EqualFold(u.Scheme, wantScheme) {
		return false
	}
	if u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return false
	}
	if u.Host == "" || r.Host == "" {
		return false
	}
	return normalizeOriginHost(u.Host, wantScheme) == normalizeOriginHost(r.Host, wantScheme)
}

// safeFetchSite rejects browser cross-site / same-site requests via Fetch Metadata headers.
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
