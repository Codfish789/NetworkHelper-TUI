package webui

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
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

// Options configures the built-in WebUI server.
type Options struct {
	Listen   string
	AllowLAN bool
	Client   *client.Client
}

// Server serves the embedded WebUI SPA and proxies authenticated /api/v1/* calls to NetworkHelper-Core.
type Server struct {
	mu       sync.Mutex
	running  bool
	listen   string
	url      string
	token    string
	allowLAN bool
	cli      *client.Client
	httpSrv  *http.Server
	ln       net.Listener
}

// NewServer creates a stopped built-in WebUI server.
func NewServer(opts Options) *Server {
	addr := strings.TrimSpace(opts.Listen)
	if addr == "" {
		addr = "127.0.0.1:35567"
	}
	return &Server{
		listen:   addr,
		allowLAN: opts.AllowLAN,
		cli:      opts.Client,
	}
}

// Start binds the WebUI listener and begins serving in the background.
func (s *Server) Start() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running {
		return s.url, nil
	}

	host, port, err := net.SplitHostPort(s.listen)
	if err != nil {
		return "", fmt.Errorf("invalid WebUI listen address %q: %w", s.listen, err)
	}
	if port == "80" || port == "443" {
		return "", fmt.Errorf("WebUI refuses port %s (reserved for NetworkHelper-Core local proxy)", port)
	}
	if !s.allowLAN && !isLoopback(host) {
		return "", fmt.Errorf("WebUI must bind a loopback address (got %q); use SSH port forwarding instead", host)
	}

	var rnd [24]byte
	_, _ = rand.Read(rnd[:])
	token := hex.EncodeToString(rnd[:])

	ln, err := net.Listen("tcp", s.listen)
	if err != nil {
		return "", fmt.Errorf("listen WebUI on %s: %w", s.listen, err)
	}

	handler, err := s.buildHandler(token)
	if err != nil {
		_ = ln.Close()
		return "", err
	}

	hs := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}
	s.ln = ln
	s.httpSrv = hs
	s.token = token
	s.url = fmt.Sprintf("http://%s/#token=%s", ln.Addr().String(), token)
	s.running = true

	go func() {
		if err := hs.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.mu.Lock()
			s.running = false
			s.mu.Unlock()
		}
	}()
	return s.url, nil
}

// Stop gracefully shuts down the embedded WebUI server.
func (s *Server) Stop() error {
	s.mu.Lock()
	if !s.running {
		s.mu.Unlock()
		return nil
	}
	hs := s.httpSrv
	s.running = false
	s.url = ""
	s.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return hs.Shutdown(ctx)
}

// Running reports whether the WebUI server is active and returns its authenticated launch URL.
func (s *Server) Running() (bool, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running, s.url
}

func (s *Server) buildHandler(sessionToken string) (http.Handler, error) {
	staticSub, err := fs.Sub(embeddedStatic, "static")
	if err != nil {
		return nil, err
	}
	fileSrv := http.FileServer(http.FS(staticSub))

	target, err := url.Parse(s.cli.BaseURL())
	if err != nil {
		return nil, fmt.Errorf("parse core base URL: %w", err)
	}
	rp := httputil.NewSingleHostReverseProxy(target)
	rp.Transport = s.cli.Transport()
	rp.FlushInterval = -1 // Immediate flush for SSE streams!
	origDirector := rp.Director
	coreSecret := s.cli.Secret()
	rp.Director = func(req *http.Request) {
		origDirector(req)
		// Strip WebUI session query token and inject Core's actual Bearer secret server-side.
		q := req.URL.Query()
		q.Del("token")
		req.URL.RawQuery = q.Encode()
		req.Header.Del("Origin")
		req.Header.Del("Referer")
		if coreSecret != "" {
			req.Header.Set("Authorization", "Bearer "+coreSecret)
		} else {
			req.Header.Del("Authorization")
		}
		if req.Method != http.MethodGet && req.Method != http.MethodHead {
			req.Header.Set("X-NH-Control", "1")
		}
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// DNS rebinding guard
		if !s.allowLAN {
			host := r.Host
			if h, _, herr := net.SplitHostPort(host); herr == nil {
				host = h
			}
			if host != "" && !isLoopback(host) {
				http.Error(w, "forbidden host", http.StatusForbidden)
				return
			}
		}

		// Proxy Control API v1 requests after authenticating WebUI session token.
		if strings.HasPrefix(r.URL.Path, "/api/v1/") {
			if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
				if u, uerr := url.Parse(origin); uerr != nil || (!s.allowLAN && !isLoopback(u.Hostname())) {
					http.Error(w, "cross-origin rejected", http.StatusForbidden)
					return
				}
			}
			if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get("X-NH-Control") != "1" {
				http.Error(w, "missing X-NH-Control header", http.StatusForbidden)
				return
			}
			if !validSessionToken(r, sessionToken) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":{"code":"UNAUTHORIZED","message":"WebUI session token required (open launch URL with #token=...)"}}`))
				return
			}
			rp.ServeHTTP(w, r)
			return
		}

		// Serve static SPA assets without exposing secrets.
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		fileSrv.ServeHTTP(w, r)
	}), nil
}

func validSessionToken(r *http.Request, expected string) bool {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if strings.HasPrefix(strings.ToLower(auth), "bearer ") {
		tok := strings.TrimSpace(auth[7:])
		if subtle.ConstantTimeCompare([]byte(tok), []byte(expected)) == 1 {
			return true
		}
	}
	if r.URL.Path == "/api/v1/events" && r.Method == http.MethodGet {
		tok := strings.TrimSpace(r.URL.Query().Get("token"))
		if tok != "" && subtle.ConstantTimeCompare([]byte(tok), []byte(expected)) == 1 {
			return true
		}
	}
	return false
}

func isLoopback(host string) bool {
	host = strings.Trim(strings.TrimSpace(host), "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
