package webui

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
)

// DefaultListen is the default loopback-only WebUI bind address.
const DefaultListen = "127.0.0.1:35567"

const minStaticTokenLen = 16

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

func readBoundedRegularFile(path string, maxBytes int64) ([]byte, error) {
	f, err := openRegularFileNoFollow(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s must be a regular file", path)
	}
	if info.Size() > maxBytes {
		return nil, fmt.Errorf("%s exceeds maximum size (%d bytes)", path, maxBytes)
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > maxBytes {
		return nil, fmt.Errorf("%s exceeds maximum size (%d bytes)", path, maxBytes)
	}
	return raw, nil
}

// LoadConfig loads WebUI configuration from path, returning DefaultConfig when absent.
// Unknown JSON fields, trailing JSON data, symlinks, or invalid configs return an error so callers fail closed.
func LoadConfig(path string) (Config, error) {
	cfg := DefaultConfig()
	if strings.TrimSpace(path) == "" {
		return cfg, nil
	}
	raw, err := readBoundedRegularFile(path, maxConfigBytes)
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

// SaveConfig validates and atomically persists WebUI configuration with owner-only permissions.
func SaveConfig(path string, cfg Config) error {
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
