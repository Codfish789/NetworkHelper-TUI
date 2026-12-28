package webui

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Codfish789/NetworkHelper-TUI/internal/safefs"
)

// DefaultListen is the default loopback-only WebUI bind address.
const DefaultListen = "127.0.0.1:35567"

const minStaticTokenLen = 16

// Config holds persisted user customization for the built-in WebUI server.
// By default, WebUI listens only on 127.0.0.1 and requires Bearer token authentication
// (auto-generating a 192-bit ephemeral token when no static token is configured);
// all fields can be customized via webui.json, CLI flags, TUI, or the WebUI Settings view.
type Config struct {
	Listen           string `json:"listen"`
	AllowLAN         bool   `json:"allowLan"`
	TrustProxy       bool   `json:"trustProxy"`
	BasePath         string `json:"basePath,omitempty"`
	RequireAuth      bool   `json:"requireAuth"`
	Token            string `json:"token,omitempty"`
	TLSCertFile      string `json:"tlsCertFile,omitempty"`
	TLSKeyFile       string `json:"tlsKeyFile,omitempty"`
	PersistCore      bool   `json:"persistCore,omitempty"`
	AutoCheckUpdates *bool  `json:"autoCheckUpdates,omitempty"`
}

// AutoCheckUpdatesEnabled reports whether automatic WebUI startup update checks are enabled (default true).
func (c Config) AutoCheckUpdatesEnabled() bool {
	if c.AutoCheckUpdates == nil {
		return true
	}
	return *c.AutoCheckUpdates
}

// DefaultConfig returns the default WebUI settings (127.0.0.1 loopback only, token auth enabled, trustProxy disabled).
func DefaultConfig() Config {
	return Config{
		Listen:      DefaultListen,
		AllowLAN:    false,
		TrustProxy:  false,
		RequireAuth: true,
	}
}

func serverConfigEqual(a, b Config) bool {
	return a.Listen == b.Listen &&
		a.AllowLAN == b.AllowLAN &&
		a.TrustProxy == b.TrustProxy &&
		a.BasePath == b.BasePath &&
		a.RequireAuth == b.RequireAuth &&
		subtle.ConstantTimeCompare([]byte(a.Token), []byte(b.Token)) == 1 &&
		a.TLSCertFile == b.TLSCertFile &&
		a.TLSKeyFile == b.TLSKeyFile
}

// ValidateBasePath strictly validates and normalizes an optional WebUI reverse-proxy sub-path.
// Empty string (or "/") represents root mounting. Non-empty paths must match ^/[A-Za-z0-9/_-]{1,64}$
// after stripping a single trailing slash, with no "..", no "//", and no control characters.
func ValidateBasePath(raw string) (string, error) {
	for i := 0; i < len(raw); i++ {
		if raw[i] < 0x20 || raw[i] == 0x7f {
			return "", fmt.Errorf("invalid WebUI basePath %q: control characters are not permitted", raw)
		}
	}
	s := strings.TrimSpace(raw)
	if s == "" || s == "/" {
		return "", nil
	}
	if strings.Contains(s, "..") || strings.Contains(s, "//") {
		return "", fmt.Errorf("invalid WebUI basePath %q: must not contain '..' or '//'", raw)
	}
	if !strings.HasPrefix(s, "/") {
		return "", fmt.Errorf("invalid WebUI basePath %q: must start with '/'", raw)
	}
	s = strings.TrimSuffix(s, "/")
	if s == "" {
		return "", nil
	}
	rest := s[1:]
	if len(rest) == 0 || len(rest) > 64 {
		return "", fmt.Errorf("invalid WebUI basePath %q: path length must be 1..64 characters after '/'", raw)
	}
	for i := 0; i < len(rest); i++ {
		c := rest[i]
		ok := (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '/' || c == '_' || c == '-'
		if !ok {
			return "", fmt.Errorf("invalid WebUI basePath %q: only [A-Za-z0-9/_-] characters are permitted", raw)
		}
	}
	for _, seg := range strings.Split(rest, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", fmt.Errorf("invalid WebUI basePath %q: invalid path segment", raw)
		}
	}
	return s, nil
}

func configEqual(a, b Config) bool {
	return serverConfigEqual(a, b) &&
		a.PersistCore == b.PersistCore &&
		a.AutoCheckUpdatesEnabled() == b.AutoCheckUpdatesEnabled()
}

func isValidStaticToken(tok string) bool {
	if len(tok) < minStaticTokenLen {
		return false
	}
	for i := 0; i < len(tok); i++ {
		if tok[i] < 0x21 || tok[i] > 0x7e {
			return false
		}
	}
	return true
}

// ValidateConfig checks listen address, port safety, LAN binding policy, token strength, and TLS pairing.
func ValidateConfig(cfg Config) error {
	listen := strings.TrimSpace(cfg.Listen)
	if listen == "" {
		return errors.New("WebUI listen address must not be empty")
	}
	host, portStr, err := net.SplitHostPort(listen)
	if err != nil {
		return fmt.Errorf("invalid WebUI listen address %q: %w", listen, err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 0 || port > 65535 {
		return fmt.Errorf("invalid WebUI port %q", portStr)
	}
	if port == 80 || port == 443 {
		return fmt.Errorf("WebUI refuses port %d (reserved for NetworkHelper-Core local proxy)", port)
	}
	if !cfg.AllowLAN && !isLoopback(host) {
		return fmt.Errorf("WebUI is restricted to loopback addresses by default (got %q); enable allowLan (with requireAuth) or use SSH port forwarding", host)
	}
	if cfg.AllowLAN && !cfg.RequireAuth {
		return errors.New("WebUI allowLan=true requires requireAuth=true to prevent unauthenticated LAN exposure")
	}
	if cfg.Token != "" {
		if !isValidStaticToken(cfg.Token) {
			return fmt.Errorf("WebUI custom static token must be at least %d printable non-whitespace ASCII characters", minStaticTokenLen)
		}
	}
	if _, err := ValidateBasePath(cfg.BasePath); err != nil {
		return err
	}
	cert := strings.TrimSpace(cfg.TLSCertFile)
	key := strings.TrimSpace(cfg.TLSKeyFile)
	if strings.ContainsAny(cert, "\r\n\x00") || strings.ContainsAny(key, "\r\n\x00") {
		return errors.New("WebUI TLS file paths must not contain control characters")
	}
	if (cert == "") != (key == "") {
		return errors.New("WebUI TLS requires both tlsCertFile and tlsKeyFile")
	}
	return nil
}

// NormalizeConfig fills missing defaults without mutating explicit choices.
func NormalizeConfig(cfg Config) Config {
	cfg.Listen = strings.TrimSpace(cfg.Listen)
	if cfg.Listen == "" {
		cfg.Listen = DefaultListen
	}
	cfg.Token = strings.TrimSpace(cfg.Token)
	if normBP, err := ValidateBasePath(cfg.BasePath); err == nil {
		cfg.BasePath = normBP
	} else {
		cfg.BasePath = strings.TrimSpace(cfg.BasePath)
	}
	cfg.TLSCertFile = strings.TrimSpace(cfg.TLSCertFile)
	cfg.TLSKeyFile = strings.TrimSpace(cfg.TLSKeyFile)
	if cfg.AutoCheckUpdates != nil {
		v := *cfg.AutoCheckUpdates
		cfg.AutoCheckUpdates = &v
	}
	return cfg
}

// LoadConfig loads WebUI configuration from path, returning DefaultConfig when absent.
// Unknown JSON fields, trailing JSON data, symlinks, non-private file permissions, or invalid
// configs return an error so callers fail closed.
func LoadConfig(path string) (Config, error) {
	cfg := DefaultConfig()
	if strings.TrimSpace(path) == "" {
		return cfg, nil
	}
	raw, err := safefs.ReadBoundedPrivateFile(path, maxConfigBytes)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return cfg, nil
		}
		return DefaultConfig(), fmt.Errorf("read WebUI config %s: %w", path, err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		return DefaultConfig(), fmt.Errorf("parse WebUI config %s: %w", path, err)
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return DefaultConfig(), fmt.Errorf("parse WebUI config %s: unexpected trailing data", path)
	}
	cfg = NormalizeConfig(cfg)
	if err := ValidateConfig(cfg); err != nil {
		return DefaultConfig(), err
	}
	return cfg, nil
}

var errConfigConflict = errors.New("WebUI configuration changed in another session, reload before saving")

// Keep the lock on a stable companion file: the config itself is replaced by
// rename. Closing the handle releases the lock even if a writer exits early.
func lockConfig(path string) (*os.File, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("WebUI config path is not configured")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	f, err := safefs.OpenAppendRegularNoFollow(path+".lock", 0600)
	if err != nil {
		return nil, err
	}
	// The append-only Windows handle cannot take an exclusive byte-range lock.
	if err := f.Close(); err != nil {
		return nil, err
	}
	f, err = safefs.OpenRegularFileNoFollow(path + ".lock")
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		ok, lockErr := tryConfigLock(f)
		if ok {
			return f, nil
		}
		if lockErr != nil || time.Now().After(deadline) {
			_ = f.Close()
			if lockErr != nil {
				return nil, lockErr
			}
			return nil, errors.New("another process is saving the WebUI configuration")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func mergeField[T comparable](base, edit T, current *T) bool {
	if base == edit || *current == edit {
		return true
	}
	if *current != base {
		return false
	}
	*current = edit
	return true
}

func mergeConfig(base, edit, current Config) (Config, error) {
	if !mergeField(base.Listen, edit.Listen, &current.Listen) ||
		!mergeField(base.AllowLAN, edit.AllowLAN, &current.AllowLAN) ||
		!mergeField(base.TrustProxy, edit.TrustProxy, &current.TrustProxy) ||
		!mergeField(base.BasePath, edit.BasePath, &current.BasePath) ||
		!mergeField(base.RequireAuth, edit.RequireAuth, &current.RequireAuth) ||
		!mergeField(base.Token, edit.Token, &current.Token) ||
		!mergeField(base.TLSCertFile, edit.TLSCertFile, &current.TLSCertFile) ||
		!mergeField(base.TLSKeyFile, edit.TLSKeyFile, &current.TLSKeyFile) ||
		!mergeField(base.PersistCore, edit.PersistCore, &current.PersistCore) {
		return Config{}, errConfigConflict
	}
	if base.AutoCheckUpdatesEnabled() != edit.AutoCheckUpdatesEnabled() || (base.AutoCheckUpdates == nil && edit.AutoCheckUpdates != nil && current.AutoCheckUpdates == nil) {
		current.AutoCheckUpdates = edit.AutoCheckUpdates
	}
	current = NormalizeConfig(current)
	if err := ValidateConfig(current); err != nil {
		return Config{}, err
	}
	return current, nil
}

// SaveConfigChanges merges only the fields changed since base. Both reads and
// the atomic replacement share one lock with other CLI/TUI/WebUI writers.
func SaveConfigChanges(path string, base, edited Config) (Config, error) {
	return saveConfigChanges(path, base, edited, false)
}

// SaveCorePersistence explicitly sets the background preference, even on a
// same-value retry. It preserves all other fields written in another process.
func SaveCorePersistence(path string, base Config, enabled bool) (Config, error) {
	edited := base
	edited.PersistCore = enabled
	return saveConfigChanges(path, base, edited, true)
}

func saveConfigChanges(path string, base, edited Config, forcePersist bool) (Config, error) {
	lock, err := lockConfig(path)
	if err != nil {
		return Config{}, err
	}
	defer lock.Close()
	current := base
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		if err != nil {
			return Config{}, err
		}
		current, err = LoadConfig(path)
		if err != nil {
			return Config{}, err
		}
	}
	next, err := mergeConfig(base, edited, current)
	if err != nil {
		return Config{}, err
	}
	if forcePersist {
		next.PersistCore = edited.PersistCore
	}
	if err := saveConfigLocked(path, next); err != nil {
		return Config{}, err
	}
	return next, nil
}

// SaveConfig validates and atomically persists WebUI configuration with owner-only permissions.
func SaveConfig(path string, cfg Config) error {
	lock, err := lockConfig(path)
	if err != nil {
		return err
	}
	defer lock.Close()
	return saveConfigLocked(path, cfg)
}

func saveConfigLocked(path string, cfg Config) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("WebUI config path is not configured")
	}
	cfg = NormalizeConfig(cfg)
	if err := ValidateConfig(cfg); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	return writePrivateConfigAtomic(path, raw)
}
