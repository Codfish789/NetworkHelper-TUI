package webui

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// SelfSignedTLSResult describes a generated self-signed WebUI TLS certificate & key pair.
type SelfSignedTLSResult struct {
	CertPath          string    `json:"certPath"`
	KeyPath           string    `json:"keyPath"`
	FingerprintSHA256 string    `json:"fingerprintSha256"`
	Hosts             []string  `json:"hosts"`
	NotBefore         time.Time `json:"notBefore"`
	NotAfter          time.Time `json:"notAfter"`
}

func isValidTLSDNSName(h string) bool {
	h = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(h)), ".")
	if h == "" || len(h) > 253 {
		return false
	}
	for _, label := range strings.Split(h, ".") {
		if len(label) == 0 || len(label) > 63 {
			return false
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			ok := (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || (c == '-' && i > 0 && i < len(label)-1)
			if !ok {
				return false
			}
		}
	}
	return true
}

func formatColonFingerprint(sum [32]byte) string {
	const hexDigits = "0123456789ABCDEF"
	var b strings.Builder
	b.Grow(32*3 - 1)
	for i, v := range sum {
		if i > 0 {
			b.WriteByte(':')
		}
		b.WriteByte(hexDigits[v>>4])
		b.WriteByte(hexDigits[v&0x0f])
	}
	return b.String()
}

func writePublicCertAtomic(path string, data []byte) error {
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return fmt.Errorf("refusing to overwrite non-regular or symlink TLS cert %s", path)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect TLS cert path %s: %w", path, err)
	}
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".webui-cert-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp TLS cert: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("write temp TLS cert: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("sync temp TLS cert: %w", err)
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		cleanup()
		return fmt.Errorf("replace TLS cert: %w", err)
	}
	return nil
}

// GenerateSelfSignedTLS creates an ECDSA P-256 self-signed TLS certificate and private key
// inside dir (webui-cert.pem with 0644 perms and webui-key.pem with owner-private 0600 / Windows DACL perms),
// rejecting symlinks on both directory and target files.
func GenerateSelfSignedTLS(dir string, hosts []string) (SelfSignedTLSResult, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return SelfSignedTLSResult{}, errors.New("TLS output directory must not be empty")
	}
	if strings.ContainsAny(dir, "\r\n\x00") {
		return SelfSignedTLSResult{}, errors.New("TLS output directory must not contain control characters")
	}

	absDir, err := filepath.Abs(dir)
	if err != nil {
		return SelfSignedTLSResult{}, fmt.Errorf("resolve TLS output directory: %w", err)
	}
	if info, err := os.Lstat(absDir); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return SelfSignedTLSResult{}, fmt.Errorf("refusing symlink TLS output directory %s", absDir)
		}
		if !info.IsDir() {
			return SelfSignedTLSResult{}, fmt.Errorf("TLS output path %s is not a directory", absDir)
		}
	} else if errors.Is(err, os.ErrNotExist) {
		if mkErr := os.MkdirAll(absDir, 0o700); mkErr != nil {
			return SelfSignedTLSResult{}, fmt.Errorf("create TLS output directory: %w", mkErr)
		}
	} else {
		return SelfSignedTLSResult{}, fmt.Errorf("inspect TLS output directory: %w", err)
	}

	rawHosts := hosts
	if len(rawHosts) == 0 {
		rawHosts = []string{"127.0.0.1", "::1", "localhost"}
	}
	seen := make(map[string]bool, len(rawHosts))
	var (
		normHosts []string
		ips       []net.IP
		dnsNames  []string
	)
	for _, raw := range rawHosts {
		h := strings.Trim(strings.TrimSpace(raw), "[]")
		if h == "" {
			continue
		}
		if strings.ContainsAny(h, " \t\r\n\x00/\\") {
			return SelfSignedTLSResult{}, fmt.Errorf("invalid TLS host %q", raw)
		}
		key := strings.ToLower(h)
		if seen[key] {
			continue
		}
		if ip := net.ParseIP(h); ip != nil {
			seen[key] = true
			ips = append(ips, ip)
			normHosts = append(normHosts, ip.String())
			continue
		}
		if !isValidTLSDNSName(h) {
			return SelfSignedTLSResult{}, fmt.Errorf("invalid TLS host %q: must be an IP address or DNS hostname", raw)
		}
		cleanDNS := strings.TrimSuffix(strings.ToLower(h), ".")
		seen[cleanDNS] = true
		dnsNames = append(dnsNames, cleanDNS)
		normHosts = append(normHosts, cleanDNS)
	}
	if len(normHosts) == 0 {
		return SelfSignedTLSResult{}, errors.New("at least one valid TLS host or IP address is required")
	}

	certPath := filepath.Join(absDir, "webui-cert.pem")
	keyPath := filepath.Join(absDir, "webui-key.pem")
	for _, p := range []string{certPath, keyPath} {
		if info, lerr := os.Lstat(p); lerr == nil {
			if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
				return SelfSignedTLSResult{}, fmt.Errorf("refusing non-regular or symlink TLS target %s", p)
			}
		} else if !errors.Is(lerr, os.ErrNotExist) {
			return SelfSignedTLSResult{}, fmt.Errorf("inspect TLS target %s: %w", p, lerr)
		}
	}

	privKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return SelfSignedTLSResult{}, fmt.Errorf("generate ECDSA P-256 key: %w", err)
	}
	serialLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	serialNum, err := rand.Int(rand.Reader, serialLimit)
	if err != nil {
		return SelfSignedTLSResult{}, fmt.Errorf("generate certificate serial: %w", err)
	}

	now := time.Now().UTC()
	notBefore := now.Add(-5 * time.Minute)
	notAfter := now.Add(825 * 24 * time.Hour)
	commonName := "NetworkHelper WebUI"
	if len(dnsNames) > 0 {
		commonName = dnsNames[0]
	} else if len(normHosts) > 0 {
		commonName = normHosts[0]
	}

	tmpl := &x509.Certificate{
		SerialNumber: serialNum,
		Subject: pkix.Name{
			CommonName:   commonName,
			Organization: []string{"NetworkHelper"},
		},
		NotBefore:             notBefore,
		NotAfter:              notAfter,
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  false,
		DNSNames:              dnsNames,
		IPAddresses:           ips,
	}

	derBytes, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &privKey.PublicKey, privKey)
	if err != nil {
		return SelfSignedTLSResult{}, fmt.Errorf("create self-signed certificate: %w", err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(privKey)
	if err != nil {
		return SelfSignedTLSResult{}, fmt.Errorf("marshal PKCS#8 private key: %w", err)
	}

	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: derBytes})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})

	if err := writePrivateConfigAtomic(keyPath, keyPEM); err != nil {
		return SelfSignedTLSResult{}, fmt.Errorf("write TLS private key: %w", err)
	}
	if err := writePublicCertAtomic(certPath, certPEM); err != nil {
		_ = os.Remove(keyPath)
		return SelfSignedTLSResult{}, fmt.Errorf("write TLS certificate: %w", err)
	}

	fp := sha256.Sum256(derBytes)
	return SelfSignedTLSResult{
		CertPath:          certPath,
		KeyPath:           keyPath,
		FingerprintSHA256: formatColonFingerprint(fp),
		Hosts:             normHosts,
		NotBefore:         notBefore,
		NotAfter:          notAfter,
	}, nil
}
