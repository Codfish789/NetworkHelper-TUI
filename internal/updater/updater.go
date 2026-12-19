package updater

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultRepoOwner             = "Codfish789"
	DefaultRepoName              = "NetworkHelper-TUI"
	DefaultLatestReleaseURL      = "https://api.github.com/repos/Codfish789/NetworkHelper-TUI/releases/latest"
	DefaultRepoReleasesPath      = "/Codfish789/NetworkHelper-TUI/releases/"
	DefaultRepoAPIReleasesPrefix = "/repos/Codfish789/NetworkHelper-TUI/releases"

	CoreRepoName              = "NetworkHelper-Core"
	CoreLatestReleaseURL      = "https://api.github.com/repos/Codfish789/NetworkHelper-Core/releases/latest"
	CoreRepoReleasesPath      = "/Codfish789/NetworkHelper-Core/releases/"
	CoreRepoAPIReleasesPrefix = "/repos/Codfish789/NetworkHelper-Core/releases"

	UpdatePubKeyEnv = "NH_UPDATE_PUBKEY"

	MaxReleaseJSONBytes = 2 << 20   // 2 MiB
	MaxChecksumsBytes   = 1 << 20   // 1 MiB
	MaxSignatureBytes   = 4 << 10   // 4 KiB
	MaxBinaryBytes      = 100 << 20 // 100 MiB
	MaxRedirects        = 5
	maxReleaseNotesLen  = 4096
)

var (
	// ErrChecksumMismatch is returned when the downloaded release binary fails SHA-256 verification.
	ErrChecksumMismatch = errors.New("downloaded binary SHA-256 checksum mismatch")
	// ErrUntrustedURL is returned when an initial or redirected URL violates the HTTPS GitHub allowlist.
	ErrUntrustedURL = errors.New("untrusted update URL rejected")
	// ErrSignatureMissing is returned when Ed25519 verification is configured but SHA256SUMS.txt.sig is absent.
	ErrSignatureMissing = errors.New("release SHA256SUMS.txt.sig signature missing")
	// ErrSignatureInvalid is returned when SHA256SUMS.txt fails Ed25519 signature verification.
	ErrSignatureInvalid = errors.New("release SHA256SUMS.txt Ed25519 signature verification failed")

	// PinnedPublicKey is an optional compile-time Ed25519 public key (hex, base64, or PKIX PEM)
	// injected via -ldflags "-X github.com/Codfish789/NetworkHelper-TUI/internal/updater.PinnedPublicKey=...".
	// Left empty by default so unsigned releases continue to verify via SHA-256 until signing is enabled.
	PinnedPublicKey = ""
	// CorePinnedPublicKey is an optional separate compile-time Ed25519 public key for NetworkHelper-Core releases.
	// Falls back to PinnedPublicKey when empty.
	CorePinnedPublicKey = ""
)

var defaultAllowedHosts = map[string]bool{
	"api.github.com":                       true,
	"github.com":                           true,
	"objects.githubusercontent.com":        true,
	"release-assets.githubusercontent.com": true,
}

// SemVer represents a parsed Semantic Version (major.minor.patch[-prerelease]).
type SemVer struct {
	Major        int
	Minor        int
	Patch        int
	Prerelease   bool
	PrereleaseID string
}

func (v SemVer) String() string {
	base := fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch)
	if v.Prerelease && v.PrereleaseID != "" {
		return base + "-" + v.PrereleaseID
	}
	return base
}

// CheckResult describes the outcome of checking GitHub Releases for a newer version.
type CheckResult struct {
	CurrentVersion     string `json:"currentVersion"`
	LatestVersion      string `json:"latestVersion,omitempty"`
	UpdateAvailable    bool   `json:"updateAvailable"`
	NoReleaseYet       bool   `json:"noReleaseYet,omitempty"`
	ReleaseURL         string `json:"releaseUrl,omitempty"`
	ReleaseNotes       string `json:"releaseNotes,omitempty"`
	PublishedAt        string `json:"publishedAt,omitempty"`
	AssetName          string `json:"assetName,omitempty"`
	AssetURL           string `json:"assetUrl,omitempty"`
	AssetSize          int64  `json:"assetSize,omitempty"`
	ChecksumsURL       string `json:"checksumsUrl,omitempty"`
	SHA256Available    bool   `json:"sha256Available"`
	SignatureURL       string `json:"signatureUrl,omitempty"`
	SignatureAvailable bool   `json:"signatureAvailable,omitempty"`
}

// ApplyOptions configures an ApplyUpdate run.
type ApplyOptions struct {
	CurrentVersion   string
	TargetExecutable string // Optional override; defaults to current os.Executable().
	GOOS             string // Optional override; defaults to runtime.GOOS.
	GOARCH           string // Optional override; defaults to runtime.GOARCH.
	PublicKey        string // Optional Ed25519 public key (hex, base64, or PKIX PEM); overrides NH_UPDATE_PUBKEY and pinned key.
	// BeforeReplace is an optional hook invoked AFTER manifest signature verification,
	// binary download, and constant-time SHA-256 verification succeed, right before
	// replacing TargetExecutable.
	BeforeReplace func(context.Context) error
}

// ApplyResult describes the outcome of applying a self-update.
type ApplyResult struct {
	PreviousVersion   string `json:"previousVersion"`
	UpdatedVersion    string `json:"updatedVersion"`
	Updated           bool   `json:"updated"`
	NoReleaseYet      bool   `json:"noReleaseYet,omitempty"`
	ExecutablePath    string `json:"executablePath,omitempty"`
	AssetName         string `json:"assetName,omitempty"`
	SHA256            string `json:"sha256,omitempty"`
	SignatureVerified bool   `json:"signatureVerified,omitempty"`
	ReleaseURL        string `json:"releaseUrl,omitempty"`
	Message           string `json:"message,omitempty"`
}

// client holds internal update transport & policy settings; test overrides are strictly unexported.
type client struct {
	latestURL             string
	repoReleasesPath      string
	repoAPIReleasesPrefix string
	binaryPrefix          string
	pinnedPublicKey       string
	isCore                bool
	allowedHosts          map[string]bool
	allowInsecureHTTP     bool
	transport             http.RoundTripper
	userAgent             string
}

func defaultClient(currentVersion string) *client {
	uaVer := strings.TrimSpace(currentVersion)
	if uaVer == "" {
		uaVer = "unknown"
	}
	return &client{
		latestURL:             DefaultLatestReleaseURL,
		repoReleasesPath:      DefaultRepoReleasesPath,
		repoAPIReleasesPrefix: DefaultRepoAPIReleasesPrefix,
		binaryPrefix:          "nhctl",
		allowedHosts:          defaultAllowedHosts,
		userAgent:             "NetworkHelper-TUI/" + uaVer,
	}
}

func defaultCoreClient(currentVersion string) *client {
	uaVer := strings.TrimSpace(currentVersion)
	if uaVer == "" {
		uaVer = "unknown"
	}
	return &client{
		latestURL:             CoreLatestReleaseURL,
		repoReleasesPath:      CoreRepoReleasesPath,
		repoAPIReleasesPrefix: CoreRepoAPIReleasesPrefix,
		binaryPrefix:          "networkhelper-core",
		isCore:                true,
		allowedHosts:          defaultAllowedHosts,
		userAgent:             "NetworkHelper-TUI/" + uaVer,
	}
}

func (c *client) effectiveReleasesPath() string {
	if strings.TrimSpace(c.repoReleasesPath) != "" {
		return c.repoReleasesPath
	}
	return DefaultRepoReleasesPath
}

func (c *client) effectiveAPIPrefix() string {
	if strings.TrimSpace(c.repoAPIReleasesPrefix) != "" {
		return c.repoAPIReleasesPrefix
	}
	return DefaultRepoAPIReleasesPrefix
}

func (c *client) effectiveBinaryPrefix() string {
	if strings.TrimSpace(c.binaryPrefix) != "" {
		return c.binaryPrefix
	}
	return "nhctl"
}

func (c *client) resolvePublicKey(explicit string) string {
	if k := strings.TrimSpace(explicit); k != "" {
		return k
	}
	if k := strings.TrimSpace(os.Getenv(UpdatePubKeyEnv)); k != "" {
		return k
	}
	if k := strings.TrimSpace(c.pinnedPublicKey); k != "" {
		return k
	}
	if c.isCore {
		if k := strings.TrimSpace(CorePinnedPublicKey); k != "" {
			return k
		}
	}
	return strings.TrimSpace(PinnedPublicKey)
}

func expectedAssetNameForPrefix(prefix, goos, goarch string) string {
	ext := ""
	if strings.EqualFold(goos, "windows") {
		ext = ".exe"
	}
	return fmt.Sprintf("%s-%s-%s%s", prefix, strings.ToLower(strings.TrimSpace(goos)), strings.ToLower(strings.TrimSpace(goarch)), ext)
}

// ExpectedAssetName returns the canonical nhctl release binary filename for (goos, goarch).
func ExpectedAssetName(goos, goarch string) string {
	return expectedAssetNameForPrefix("nhctl", goos, goarch)
}

// ExpectedCoreAssetName returns the canonical networkhelper-core release binary filename for (goos, goarch).
func ExpectedCoreAssetName(goos, goarch string) string {
	return expectedAssetNameForPrefix("networkhelper-core", goos, goarch)
}

// ParseEd25519PublicKey parses a 32-byte Ed25519 public key encoded as hex, base64, or PKIX PEM.
func ParseEd25519PublicKey(raw string) (ed25519.PublicKey, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, errors.New("empty Ed25519 public key")
	}
	if strings.Contains(s, "BEGIN ") {
		block, _ := pem.Decode([]byte(s))
		if block == nil {
			return nil, errors.New("invalid PEM-encoded Ed25519 public key")
		}
		pubAny, err := x509.ParsePKIXPublicKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("parse PKIX Ed25519 public key: %w", err)
		}
		pub, ok := pubAny.(ed25519.PublicKey)
		if !ok || len(pub) != ed25519.PublicKeySize {
			return nil, errors.New("PEM key is not an Ed25519 public key")
		}
		return pub, nil
	}
	if len(s) == ed25519.PublicKeySize*2 {
		if b, err := hex.DecodeString(s); err == nil && len(b) == ed25519.PublicKeySize {
			return ed25519.PublicKey(b), nil
		}
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(s); err == nil && len(b) == ed25519.PublicKeySize {
			return ed25519.PublicKey(b), nil
		}
	}
	return nil, errors.New("Ed25519 public key must be 32 bytes encoded as hex, base64, or PKIX PEM")
}

// ParseEd25519Signature parses a 64-byte raw Ed25519 signature encoded as hex or base64.
func ParseEd25519Signature(raw []byte) ([]byte, error) {
	s := strings.TrimSpace(string(raw))
	if s == "" {
		return nil, errors.New("empty Ed25519 signature")
	}
	if len(s) == ed25519.SignatureSize*2 {
		if b, err := hex.DecodeString(s); err == nil && len(b) == ed25519.SignatureSize {
			return b, nil
		}
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(s); err == nil && len(b) == ed25519.SignatureSize {
			return b, nil
		}
	}
	return nil, errors.New("Ed25519 signature must be 64 bytes encoded as hex or base64")
}

// VerifyEd25519Signature verifies a raw Ed25519 signature (hex or base64) over message using pubKeyStr.
func VerifyEd25519Signature(message, sigRaw []byte, pubKeyStr string) error {
	pub, err := ParseEd25519PublicKey(pubKeyStr)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrSignatureInvalid, err)
	}
	sig, err := ParseEd25519Signature(sigRaw)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrSignatureInvalid, err)
	}
	if !ed25519.Verify(pub, message, sig) {
		return ErrSignatureInvalid
	}
	return nil
}

func isASCIIOnlyDigits(s string) bool {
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

func validatePrerelease(pre, raw string) error {
	if pre == "" {
		return fmt.Errorf("malformed prerelease suffix in version %q", raw)
	}
	parts := strings.Split(pre, ".")
	for _, id := range parts {
		if id == "" {
			return fmt.Errorf("empty prerelease identifier in version %q", raw)
		}
		allDigits := true
		for i := 0; i < len(id); i++ {
			ch := id[i]
			isDigit := ch >= '0' && ch <= '9'
			isAlpha := (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z')
			if !isDigit && !isAlpha && ch != '-' {
				return fmt.Errorf("invalid prerelease character %q in version %q", ch, raw)
			}
			if !isDigit {
				allDigits = false
			}
		}
		if allDigits && len(id) > 1 && id[0] == '0' {
			return fmt.Errorf("leading zero not allowed in numeric prerelease identifier %q of version %q", id, raw)
		}
	}
	return nil
}

// ParseSemVer parses a strict major.minor.patch[-prerelease] version string (with optional leading "v").
func ParseSemVer(raw string) (SemVer, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return SemVer{}, fmt.Errorf("empty version string")
	}
	if strings.HasPrefix(s, "v") || strings.HasPrefix(s, "V") {
		s = s[1:]
	}
	if strings.Contains(s, "+") {
		return SemVer{}, fmt.Errorf("unsupported build metadata in version %q", raw)
	}
	prerelease := false
	prereleaseID := ""
	if idx := strings.IndexByte(s, '-'); idx >= 0 {
		pre := s[idx+1:]
		if err := validatePrerelease(pre, raw); err != nil {
			return SemVer{}, err
		}
		prerelease = true
		prereleaseID = pre
		s = s[:idx]
	}
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return SemVer{}, fmt.Errorf("version %q must have major.minor.patch components", raw)
	}
	nums := make([]int, 3)
	for i, p := range parts {
		if len(p) == 0 || len(p) > 9 {
			return SemVer{}, fmt.Errorf("invalid version component %q in %q", p, raw)
		}
		if len(p) > 1 && p[0] == '0' {
			return SemVer{}, fmt.Errorf("leading zero not allowed in version %q", raw)
		}
		for j := 0; j < len(p); j++ {
			if p[j] < '0' || p[j] > '9' {
				return SemVer{}, fmt.Errorf("non-digit in version %q", raw)
			}
		}
		n, err := strconv.Atoi(p)
		if err != nil {
			return SemVer{}, fmt.Errorf("parse version %q: %w", raw, err)
		}
		nums[i] = n
	}
	return SemVer{
		Major:        nums[0],
		Minor:        nums[1],
		Patch:        nums[2],
		Prerelease:   prerelease,
		PrereleaseID: prereleaseID,
	}, nil
}

func compareNumericString(a, b string) int {
	if len(a) != len(b) {
		if len(a) < len(b) {
			return -1
		}
		return 1
	}
	return strings.Compare(a, b)
}

func comparePrerelease(a, b string) int {
	if a == b {
		return 0
	}
	aParts := strings.Split(a, ".")
	bParts := strings.Split(b, ".")
	minLen := len(aParts)
	if len(bParts) < minLen {
		minLen = len(bParts)
	}
	for i := 0; i < minLen; i++ {
		ap, bp := aParts[i], bParts[i]
		if ap == bp {
			continue
		}
		aNum := isASCIIOnlyDigits(ap)
		bNum := isASCIIOnlyDigits(bp)
		switch {
		case aNum && bNum:
			if cmp := compareNumericString(ap, bp); cmp != 0 {
				return cmp
			}
		case aNum && !bNum:
			return -1
		case !aNum && bNum:
			return 1
		default:
			if cmp := strings.Compare(ap, bp); cmp != 0 {
				return cmp
			}
		}
	}
	if len(aParts) < len(bParts) {
		return -1
	}
	if len(aParts) > len(bParts) {
		return 1
	}
	return 0
}

// CompareSemVer compares two parsed versions according to SemVer 2.0.0 precedence,
// returning -1 if a < b, 0 if a == b, or 1 if a > b.
func CompareSemVer(a, b SemVer) int {
	if a.Major != b.Major {
		if a.Major < b.Major {
			return -1
		}
		return 1
	}
	if a.Minor != b.Minor {
		if a.Minor < b.Minor {
			return -1
		}
		return 1
	}
	if a.Patch != b.Patch {
		if a.Patch < b.Patch {
			return -1
		}
		return 1
	}
	if a.Prerelease != b.Prerelease {
		if a.Prerelease {
			return -1
		}
		return 1
	}
	if a.Prerelease && b.Prerelease {
		return comparePrerelease(a.PrereleaseID, b.PrereleaseID)
	}
	return 0
}

// ValidateGitHubURL enforces the strict HTTPS-only GitHub host & NetworkHelper-TUI repository path allowlist.
func ValidateGitHubURL(rawURL string) (*url.URL, error) {
	return validateURLWithRepoPolicy(rawURL, defaultAllowedHosts, false, DefaultRepoReleasesPath, DefaultRepoAPIReleasesPrefix)
}

// ValidateCoreGitHubURL enforces the strict HTTPS-only GitHub host & NetworkHelper-Core repository path allowlist.
func ValidateCoreGitHubURL(rawURL string) (*url.URL, error) {
	return validateURLWithRepoPolicy(rawURL, defaultAllowedHosts, false, CoreRepoReleasesPath, CoreRepoAPIReleasesPrefix)
}

func hasUnsafeURLPath(u *url.URL) bool {
	if strings.Contains(u.Path, `\`) {
		return true
	}
	for _, seg := range strings.Split(u.Path, "/") {
		if seg == ".." || seg == "." {
			return true
		}
	}
	raw := strings.ToLower(u.EscapedPath())
	return strings.Contains(raw, "%2e") || strings.Contains(raw, "%2f") || strings.Contains(raw, "%5c")
}

func validateURLWithPolicy(rawURL string, allowedHosts map[string]bool, allowInsecureHTTP bool) (*url.URL, error) {
	return validateURLWithRepoPolicy(rawURL, allowedHosts, allowInsecureHTTP, DefaultRepoReleasesPath, DefaultRepoAPIReleasesPrefix)
}

func validateURLWithRepoPolicy(rawURL string, allowedHosts map[string]bool, allowInsecureHTTP bool, repoReleasesPath, repoAPIReleasesPrefix string) (*url.URL, error) {
	if repoReleasesPath == "" {
		repoReleasesPath = DefaultRepoReleasesPath
	}
	if repoAPIReleasesPrefix == "" {
		repoAPIReleasesPrefix = DefaultRepoAPIReleasesPrefix
	}
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" || strings.ContainsAny(trimmed, " \t\r\n\x00") {
		return nil, fmt.Errorf("%w: empty or malformed URL", ErrUntrustedURL)
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUntrustedURL, err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "https" && !(allowInsecureHTTP && scheme == "http") {
		return nil, fmt.Errorf("%w: scheme %q is not allowed (HTTPS required)", ErrUntrustedURL, u.Scheme)
	}
	if u.User != nil || u.Opaque != "" {
		return nil, fmt.Errorf("%w: embedded userinfo or opaque URL rejected", ErrUntrustedURL)
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" || !allowedHosts[host] {
		return nil, fmt.Errorf("%w: host %q is not in the GitHub release allowlist", ErrUntrustedURL, host)
	}
	if !allowInsecureHTTP {
		if port := u.Port(); port != "" && port != "443" {
			return nil, fmt.Errorf("%w: non-standard HTTPS port %q rejected", ErrUntrustedURL, port)
		}
		if host == "github.com" {
			if hasUnsafeURLPath(u) || !strings.HasPrefix(u.Path, repoReleasesPath) {
				return nil, fmt.Errorf("%w: github.com path %q must be scoped under %s", ErrUntrustedURL, u.Path, repoReleasesPath)
			}
		}
		if host == "api.github.com" {
			if hasUnsafeURLPath(u) || !strings.HasPrefix(u.Path, repoAPIReleasesPrefix) {
				return nil, fmt.Errorf("%w: api.github.com path %q must be scoped under %s", ErrUntrustedURL, u.Path, repoAPIReleasesPrefix)
			}
		}
	}
	return u, nil
}

// validateInitialReleaseURL restricts initial release HTML, asset, and checksum URLs to
// https://github.com/<owner>/<repo>/releases/ in production (while CheckRedirect
// continues to allow redirects to GitHub CDN hosts such as objects.githubusercontent.com).
func (c *client) validateInitialReleaseURL(rawURL string) (*url.URL, error) {
	relPath := c.effectiveReleasesPath()
	u, err := validateURLWithRepoPolicy(rawURL, c.allowedHosts, c.allowInsecureHTTP, relPath, c.effectiveAPIPrefix())
	if err != nil {
		return nil, err
	}
	if !c.allowInsecureHTTP {
		host := strings.ToLower(strings.TrimSpace(u.Hostname()))
		if host != "github.com" || hasUnsafeURLPath(u) || !strings.HasPrefix(u.Path, relPath) {
			return nil, fmt.Errorf("%w: initial release URL %q must be under https://github.com%s", ErrUntrustedURL, rawURL, relPath)
		}
	}
	return u, nil
}

func (c *client) httpClient(timeout time.Duration) *http.Client {
	tr := c.transport
	if tr == nil {
		tr = &http.Transport{
			Proxy: http.ProxyFromEnvironment,
			DialContext: (&net.Dialer{
				Timeout:   10 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          4,
			IdleConnTimeout:       30 * time.Second,
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: 20 * time.Second,
			TLSClientConfig: &tls.Config{
				MinVersion: tls.VersionTLS12,
			},
		}
	}
	allowed := c.allowedHosts
	allowHTTP := c.allowInsecureHTTP
	relPath := c.effectiveReleasesPath()
	apiPrefix := c.effectiveAPIPrefix()
	ua := c.userAgent
	return &http.Client{
		Transport: tr,
		Timeout:   timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= MaxRedirects {
				return fmt.Errorf("%w: exceeded maximum of %d redirects", ErrUntrustedURL, MaxRedirects)
			}
			if _, err := validateURLWithRepoPolicy(req.URL.String(), allowed, allowHTTP, relPath, apiPrefix); err != nil {
				return fmt.Errorf("redirect blocked: %w", err)
			}
			if len(via) > 0 && !strings.EqualFold(req.URL.Hostname(), via[len(via)-1].URL.Hostname()) {
				req.Header.Del("Authorization")
				req.Header.Del("Cookie")
			}
			if ua != "" {
				req.Header.Set("User-Agent", ua)
			}
			return nil
		},
	}
}

type githubRelease struct {
	TagName     string        `json:"tag_name"`
	Name        string        `json:"name"`
	Draft       bool          `json:"draft"`
	Prerelease  bool          `json:"prerelease"`
	HTMLURL     string        `json:"html_url"`
	Body        string        `json:"body"`
	PublishedAt string        `json:"published_at"`
	Assets      []githubAsset `json:"assets"`
}

type githubAsset struct {
	Name               string `json:"name"`
	Size               int64  `json:"size"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

// CheckLatest queries GitHub Releases for the latest stable NetworkHelper-TUI release.
func CheckLatest(ctx context.Context, currentVersion string) (CheckResult, error) {
	return defaultClient(currentVersion).checkLatestForPlatform(ctx, currentVersion, runtime.GOOS, runtime.GOARCH)
}

// CheckLatestCore queries GitHub Releases for the latest stable NetworkHelper-Core release.
func CheckLatestCore(ctx context.Context, currentVersion string) (CheckResult, error) {
	return defaultCoreClient(currentVersion).checkLatestForPlatform(ctx, currentVersion, runtime.GOOS, runtime.GOARCH)
}

func (c *client) checkLatestForPlatform(ctx context.Context, currentVersion, goos, goarch string) (CheckResult, error) {
	curClean := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(currentVersion), "v"), "V")
	curSV, err := ParseSemVer(currentVersion)
	if err != nil {
		return CheckResult{CurrentVersion: curClean}, fmt.Errorf("parse current version %q: %w", currentVersion, err)
	}
	res := CheckResult{
		CurrentVersion: curSV.String(),
		AssetName:      expectedAssetNameForPrefix(c.effectiveBinaryPrefix(), goos, goarch),
	}

	u, err := validateURLWithRepoPolicy(c.latestURL, c.allowedHosts, c.allowInsecureHTTP, c.effectiveReleasesPath(), c.effectiveAPIPrefix())
	if err != nil {
		return res, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return res, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", c.userAgent)

	hc := c.httpClient(20 * time.Second)
	resp, err := hc.Do(req)
	if err != nil {
		return res, fmt.Errorf("fetch latest release: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		res.NoReleaseYet = true
		return res, nil
	}
	if resp.StatusCode != http.StatusOK {
		return res, fmt.Errorf("github release check returned HTTP %d", resp.StatusCode)
	}

	body, err := readBounded(resp.Body, MaxReleaseJSONBytes)
	if err != nil {
		return res, fmt.Errorf("read release metadata: %w", err)
	}
	var rel githubRelease
	if err := json.Unmarshal(body, &rel); err != nil {
		return res, fmt.Errorf("decode release metadata: %w", err)
	}
	if rel.Draft || rel.Prerelease {
		res.NoReleaseYet = true
		return res, nil
	}

	latestSV, err := ParseSemVer(rel.TagName)
	if err != nil || latestSV.Prerelease {
		res.NoReleaseYet = true
		return res, nil
	}

	res.LatestVersion = latestSV.String()
	res.UpdateAvailable = CompareSemVer(latestSV, curSV) > 0
	res.PublishedAt = strings.TrimSpace(rel.PublishedAt)

	if strings.TrimSpace(rel.HTMLURL) != "" {
		if validHTML, verr := c.validateInitialReleaseURL(rel.HTMLURL); verr == nil {
			res.ReleaseURL = validHTML.String()
		}
	}
	notes := strings.TrimSpace(rel.Body)
	if len(notes) > maxReleaseNotesLen {
		notes = truncateUTF8(notes, maxReleaseNotesLen) + "…"
	}
	res.ReleaseNotes = notes

	for _, asset := range rel.Assets {
		name := strings.TrimSpace(asset.Name)
		switch name {
		case res.AssetName:
			if validAsset, verr := c.validateInitialReleaseURL(asset.BrowserDownloadURL); verr == nil {
				res.AssetURL = validAsset.String()
				res.AssetSize = asset.Size
			}
		case "SHA256SUMS.txt":
			if validSums, verr := c.validateInitialReleaseURL(asset.BrowserDownloadURL); verr == nil {
				res.ChecksumsURL = validSums.String()
				res.SHA256Available = true
			}
		case "SHA256SUMS.txt.sig":
			if validSig, verr := c.validateInitialReleaseURL(asset.BrowserDownloadURL); verr == nil {
				res.SignatureURL = validSig.String()
				res.SignatureAvailable = true
			}
		}
	}
	return res, nil
}

// ParseSHA256Sums extracts the expected SHA-256 hex digest for assetName from a SHA256SUMS.txt payload.
func ParseSHA256Sums(content, assetName string) (string, error) {
	target := strings.TrimSpace(assetName)
	if target == "" {
		return "", errors.New("empty asset name")
	}
	var found string
	sc := bufio.NewScanner(strings.NewReader(content))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		digest := strings.ToLower(strings.TrimSpace(fields[0]))
		rawName := strings.TrimPrefix(strings.TrimSpace(fields[1]), "*")
		cleanName := strings.TrimPrefix(rawName, "./")
		matched := cleanName == target || cleanName == "dist/"+target || (path.Base(cleanName) == target && !strings.Contains(cleanName, ".."))
		if !matched {
			continue
		}
		if len(digest) != 64 {
			return "", fmt.Errorf("invalid SHA-256 digest length for %s", target)
		}
		if _, err := hex.DecodeString(digest); err != nil {
			return "", fmt.Errorf("invalid SHA-256 hex digest for %s: %w", target, err)
		}
		if found != "" && found != digest {
			return "", fmt.Errorf("conflicting SHA-256 entries for %s", target)
		}
		found = digest
	}
	if err := sc.Err(); err != nil {
		return "", err
	}
	if found == "" {
		return "", fmt.Errorf("asset %q not found in SHA256SUMS.txt", target)
	}
	return found, nil
}

// ApplyUpdate checks for a newer stable GitHub Release, downloads the platform binary and
// SHA256SUMS.txt, verifies SHA-256 in constant time (fail-closed), and atomically replaces the binary.
func ApplyUpdate(ctx context.Context, opts ApplyOptions) (ApplyResult, error) {
	return defaultClient(opts.CurrentVersion).applyUpdate(ctx, opts)
}

// ApplyChecked downloads, SHA-256-verifies, and atomically installs an already-fetched and
// user-confirmed CheckResult without re-querying /releases/latest (eliminating the check-to-apply TOCTOU window).
func ApplyChecked(ctx context.Context, check CheckResult, opts ApplyOptions) (ApplyResult, error) {
	curVer := strings.TrimSpace(opts.CurrentVersion)
	if curVer == "" {
		curVer = strings.TrimSpace(check.CurrentVersion)
	}
	return defaultClient(curVer).applyChecked(ctx, check, opts)
}

// ApplyCoreUpdate checks for a newer stable NetworkHelper-Core release, verifies SHA-256
// (and optional Ed25519 signature when configured), and atomically replaces the target Core binary.
func ApplyCoreUpdate(ctx context.Context, opts ApplyOptions) (ApplyResult, error) {
	return defaultCoreClient(opts.CurrentVersion).applyUpdate(ctx, opts)
}

// ApplyCoreChecked downloads, verifies, and atomically installs an already-fetched Core CheckResult.
func ApplyCoreChecked(ctx context.Context, check CheckResult, opts ApplyOptions) (ApplyResult, error) {
	curVer := strings.TrimSpace(opts.CurrentVersion)
	if curVer == "" {
		curVer = strings.TrimSpace(check.CurrentVersion)
	}
	return defaultCoreClient(curVer).applyChecked(ctx, check, opts)
}

func (c *client) applyUpdate(ctx context.Context, opts ApplyOptions) (ApplyResult, error) {
	goos := strings.TrimSpace(opts.GOOS)
	if goos == "" {
		goos = runtime.GOOS
	}
	goarch := strings.TrimSpace(opts.GOARCH)
	if goarch == "" {
		goarch = runtime.GOARCH
	}

	check, err := c.checkLatestForPlatform(ctx, opts.CurrentVersion, goos, goarch)
	if err != nil {
		return ApplyResult{PreviousVersion: check.CurrentVersion}, err
	}
	return c.applyChecked(ctx, check, opts)
}

func (c *client) applyChecked(ctx context.Context, check CheckResult, opts ApplyOptions) (ApplyResult, error) {
	goos := strings.TrimSpace(opts.GOOS)
	if goos == "" {
		goos = runtime.GOOS
	}
	goarch := strings.TrimSpace(opts.GOARCH)
	if goarch == "" {
		goarch = runtime.GOARCH
	}

	curVerRaw := strings.TrimSpace(opts.CurrentVersion)
	if curVerRaw == "" {
		curVerRaw = strings.TrimSpace(check.CurrentVersion)
	}
	curSV, err := ParseSemVer(curVerRaw)
	if err != nil {
		return ApplyResult{PreviousVersion: curVerRaw}, fmt.Errorf("parse current version %q: %w", curVerRaw, err)
	}

	targetPath, err := resolveTargetExecutable(opts.TargetExecutable)
	if err != nil {
		return ApplyResult{PreviousVersion: curSV.String(), UpdatedVersion: check.LatestVersion}, err
	}

	res := ApplyResult{
		PreviousVersion: curSV.String(),
		UpdatedVersion:  check.LatestVersion,
		NoReleaseYet:    check.NoReleaseYet,
		ExecutablePath:  targetPath,
		AssetName:       check.AssetName,
		ReleaseURL:      check.ReleaseURL,
	}
	if check.NoReleaseYet {
		res.Message = "no stable release published yet"
		return res, nil
	}
	if !check.UpdateAvailable {
		res.Message = "already up to date"
		return res, nil
	}

	latestSV, err := ParseSemVer(check.LatestVersion)
	if err != nil || latestSV.Prerelease {
		return res, fmt.Errorf("invalid target release version %q", check.LatestVersion)
	}
	if CompareSemVer(latestSV, curSV) <= 0 {
		res.UpdatedVersion = latestSV.String()
		res.Message = "already up to date"
		return res, nil
	}
	res.UpdatedVersion = latestSV.String()

	expectedAsset := expectedAssetNameForPrefix(c.effectiveBinaryPrefix(), goos, goarch)
	assetName := strings.TrimSpace(check.AssetName)
	if assetName == "" {
		assetName = expectedAsset
	}
	if assetName != expectedAsset {
		return res, fmt.Errorf("confirmed release asset %q does not match expected platform asset %q", assetName, expectedAsset)
	}
	res.AssetName = assetName

	if check.AssetURL == "" {
		return res, fmt.Errorf("release v%s does not contain asset %s", res.UpdatedVersion, assetName)
	}
	if check.ChecksumsURL == "" {
		return res, fmt.Errorf("release v%s is missing SHA256SUMS.txt (fail-closed)", res.UpdatedVersion)
	}
	if check.AssetSize < 0 || check.AssetSize > MaxBinaryBytes {
		return res, fmt.Errorf("release asset %s exceeds maximum allowed size (%d > %d bytes)", assetName, check.AssetSize, MaxBinaryBytes)
	}

	// 1. Download and parse SHA256SUMS.txt from the confirmed release.
	sumsBytes, err := c.fetchBytes(ctx, check.ChecksumsURL, MaxChecksumsBytes, 30*time.Second)
	if err != nil {
		return res, fmt.Errorf("download SHA256SUMS.txt: %w", err)
	}
	if pubKey := c.resolvePublicKey(opts.PublicKey); pubKey != "" {
		if strings.TrimSpace(check.SignatureURL) == "" {
			return res, fmt.Errorf("release v%s: %w (fail-closed)", res.UpdatedVersion, ErrSignatureMissing)
		}
		sigBytes, serr := c.fetchBytes(ctx, check.SignatureURL, MaxSignatureBytes, 30*time.Second)
		if serr != nil {
			return res, fmt.Errorf("download SHA256SUMS.txt.sig: %w", serr)
		}
		if verr := VerifyEd25519Signature(sumsBytes, sigBytes, pubKey); verr != nil {
			return res, verr
		}
		res.SignatureVerified = true
	}
	expectedHex, err := ParseSHA256Sums(string(sumsBytes), assetName)
	if err != nil {
		return res, err
	}
	expectedDigest, err := hex.DecodeString(expectedHex)
	if err != nil {
		return res, err
	}

	// 2. Download binary to a temp file in the target binary's directory and hash while streaming.
	tmpPath, actualDigest, err := c.downloadAndHashToTemp(ctx, check.AssetURL, filepath.Dir(targetPath))
	if err != nil {
		return res, err
	}

	// 3. Constant-time SHA-256 verification (fail-closed, delete temp file immediately on mismatch).
	if subtle.ConstantTimeCompare(actualDigest, expectedDigest) != 1 {
		_ = os.Remove(tmpPath)
		return res, fmt.Errorf("%w for %s (expected %s, got %s)", ErrChecksumMismatch, assetName, expectedHex, hex.EncodeToString(actualDigest))
	}

	// 4. Optional pre-replacement hook (e.g. stop running Core right before swapping binaries so
	// download/signature/checksum traffic can continue using the active Core acceleration).
	if opts.BeforeReplace != nil {
		if err := opts.BeforeReplace(ctx); err != nil {
			_ = os.Remove(tmpPath)
			return res, fmt.Errorf("prepare target executable %s: %w", targetPath, err)
		}
	}

	// 5. Atomically replace the executable.
	if err := replaceExecutable(tmpPath, targetPath); err != nil {
		_ = os.Remove(tmpPath)
		return res, fmt.Errorf("replace executable %s: %w", targetPath, err)
	}

	res.Updated = true
	res.SHA256 = expectedHex
	res.Message = fmt.Sprintf("updated %s v%s -> v%s", c.effectiveBinaryPrefix(), res.PreviousVersion, res.UpdatedVersion)
	return res, nil
}

func resolveTargetExecutable(override string) (string, error) {
	p := strings.TrimSpace(override)
	if p == "" {
		exe, err := os.Executable()
		if err != nil {
			return "", fmt.Errorf("resolve current executable path: %w", err)
		}
		p = exe
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", fmt.Errorf("resolve absolute executable path %s: %w", p, err)
	}
	info, lerr := os.Lstat(abs)
	if lerr != nil {
		if !errors.Is(lerr, os.ErrNotExist) {
			return "", fmt.Errorf("stat target executable %s: %w", abs, lerr)
		}
		return abs, nil
	}
	if info.Mode()&os.ModeSymlink != 0 {
		realPath, err := filepath.EvalSymlinks(abs)
		if err != nil {
			return "", fmt.Errorf("resolve symlinked target executable %s: %w", abs, err)
		}
		return realPath, nil
	}
	if realPath, err := filepath.EvalSymlinks(abs); err == nil {
		abs = realPath
	}
	return abs, nil
}

func (c *client) fetchBytes(ctx context.Context, rawURL string, limit int64, timeout time.Duration) ([]byte, error) {
	u, err := c.validateInitialReleaseURL(rawURL)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.userAgent)

	resp, err := c.httpClient(timeout).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d from %s", resp.StatusCode, u.Host)
	}
	return readBounded(resp.Body, limit)
}

func (c *client) downloadAndHashToTemp(ctx context.Context, rawURL, destDir string) (string, []byte, error) {
	u, err := c.validateInitialReleaseURL(rawURL)
	if err != nil {
		return "", nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", nil, err
	}
	req.Header.Set("User-Agent", c.userAgent)

	resp, err := c.httpClient(5 * time.Minute).Do(req)
	if err != nil {
		return "", nil, fmt.Errorf("download release binary: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", nil, fmt.Errorf("download release binary returned HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > MaxBinaryBytes {
		return "", nil, fmt.Errorf("release binary exceeds maximum allowed size (%d > %d bytes)", resp.ContentLength, MaxBinaryBytes)
	}

	tmp, err := os.CreateTemp(destDir, "."+c.effectiveBinaryPrefix()+"-update-*.tmp")
	if err != nil {
		return "", nil, fmt.Errorf("create temp update file in %s: %w", destDir, err)
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}

	hasher := sha256.New()
	limited := io.LimitReader(resp.Body, MaxBinaryBytes+1)
	written, err := io.Copy(io.MultiWriter(tmp, hasher), limited)
	if err != nil {
		cleanup()
		return "", nil, fmt.Errorf("write release binary: %w", err)
	}
	if written > MaxBinaryBytes {
		cleanup()
		return "", nil, fmt.Errorf("release binary exceeded maximum allowed size of %d bytes", MaxBinaryBytes)
	}
	if written == 0 {
		cleanup()
		return "", nil, errors.New("downloaded release binary is empty")
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return "", nil, fmt.Errorf("sync temp update file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", nil, fmt.Errorf("close temp update file: %w", err)
	}
	return tmpPath, hasher.Sum(nil), nil
}

func readBounded(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("response exceeded %d byte limit", limit)
	}
	return data, nil
}

func truncateUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	n := maxBytes
	for n > 0 && (s[n]&0xc0) == 0x80 {
		n--
	}
	return s[:n]
}
