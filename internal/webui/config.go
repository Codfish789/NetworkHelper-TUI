package webui

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// DefaultListen is the default loopback-only WebUI bind address.
const DefaultListen = "127.0.0.1:35567"

// Config holds persisted user customization for the built-in WebUI server.
// By default, WebUI listens only on 127.0.0.1 and does not require token login;
// all fields can be customized via webui.json, CLI flags, TUI, or the WebUI Settings view.
type Config struct {
	Listen      string `json:"listen"`
	AllowLAN    bool   `json:"allowLan"`
	RequireAuth bool   `json:"requireAuth"`
	Token       string `json:"token,omitempty"`
	TLSCertFile string `json:"tlsCertFile,omitempty"`
	TLSKeyFile  string `json:"tlsKeyFile,omitempty"`
}

// DefaultConfig returns the default WebUI settings (127.0.0.1 only, no token auth required).
func DefaultConfig() Config {
	return Config{
		Listen:      DefaultListen,
		AllowLAN:    false,
		RequireAuth: false,
	}
}

// ValidateConfig checks listen address, port safety, LAN binding policy, and TLS pairing.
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
		return fmt.Errorf("WebUI is restricted to loopback addresses by default (got %q); enable allowLan or use SSH port forwarding", host)
	}
	if strings.ContainsAny(cfg.Token, "\r\n\x00") {
		return errors.New("WebUI token must not contain control characters")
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
	cfg.TLSCertFile = strings.TrimSpace(cfg.TLSCertFile)
	cfg.TLSKeyFile = strings.TrimSpace(cfg.TLSKeyFile)
	return cfg
}

// LoadConfig loads WebUI configuration from path, returning DefaultConfig when absent.
func LoadConfig(path string) (Config, error) {
	cfg := DefaultConfig()
	if strings.TrimSpace(path) == "" {
		return cfg, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return cfg, fmt.Errorf("read WebUI config %s: %w", path, err)
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return DefaultConfig(), fmt.Errorf("parse WebUI config %s: %w", path, err)
	}
	cfg = NormalizeConfig(cfg)
	if err := ValidateConfig(cfg); err != nil {
		return DefaultConfig(), err
	}
	return cfg, nil
}

// SaveConfig validates and atomically persists WebUI configuration with owner-only permissions.
func SaveConfig(path string, cfg Config) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("WebUI config path is not configured")
	}
	cfg = NormalizeConfig(cfg)
	if err := ValidateConfig(cfg); err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create WebUI config dir: %w", err)
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')

	tmp, err := os.CreateTemp(dir, ".webui-config-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp WebUI config: %w", err)
	}
	tmpName := tmp.Name()
	_ = tmp.Chmod(0o600)
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return fmt.Errorf("write temp WebUI config: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return fmt.Errorf("sync temp WebUI config: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		// Windows os.Rename fails if target exists; remove-then-rename fallback.
		_ = os.Remove(path)
		if err2 := os.Rename(tmpName, path); err2 != nil {
			_ = os.Remove(tmpName)
			return fmt.Errorf("replace WebUI config: %w", err2)
		}
	}
	_ = os.Chmod(path, 0o600)
	return nil
}
