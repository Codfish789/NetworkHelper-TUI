package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestParseAndCompareSemVer(t *testing.T) {
	a, err := ParseSemVer("1.4.2")
	if err != nil || a.String() != "1.4.2" || a.Prerelease {
		t.Fatalf("ParseSemVer(1.4.2) = (%+v, %v)", a, err)
	}
	b, err := ParseSemVer("v1.4.3")
	if err != nil || b.String() != "1.4.3" {
		t.Fatalf("ParseSemVer(v1.4.3) = (%+v, %v)", b, err)
	}
	if CompareSemVer(b, a) <= 0 || CompareSemVer(a, b) >= 0 {
		t.Fatalf("expected 1.4.3 > 1.4.2")
	}

	// Numeric comparison: 1.10.0 > 1.9.9
	v10, _ := ParseSemVer("v1.10.0")
	v9, _ := ParseSemVer("1.9.9")
	if CompareSemVer(v10, v9) <= 0 {
		t.Fatalf("expected 1.10.0 > 1.9.9")
	}

	// Stable > prerelease of same version, and SemVer 2.0.0 prerelease precedence ordering.
	pre, err := ParseSemVer("1.4.3-rc.1")
	if err != nil || !pre.Prerelease || pre.PrereleaseID != "rc.1" || pre.String() != "1.4.3-rc.1" {
		t.Fatalf("ParseSemVer(1.4.3-rc.1) = (%+v, %v)", pre, err)
	}
	if CompareSemVer(b, pre) <= 0 {
		t.Fatalf("expected 1.4.3 > 1.4.3-rc.1")
	}
	ordered := []string{
		"1.4.3-1",
		"1.4.3-alpha",
		"1.4.3-alpha.1",
		"1.4.3-alpha.beta",
		"1.4.3-beta",
		"1.4.3-beta.2",
		"1.4.3-beta.11",
		"1.4.3-rc.1",
		"1.4.3-rc.2",
		"1.4.3-rc.10",
		"1.4.3",
	}
	for i := 0; i < len(ordered)-1; i++ {
		left, err := ParseSemVer(ordered[i])
		if err != nil {
			t.Fatalf("ParseSemVer(%q): %v", ordered[i], err)
		}
		right, err := ParseSemVer(ordered[i+1])
		if err != nil {
			t.Fatalf("ParseSemVer(%q): %v", ordered[i+1], err)
		}
		if CompareSemVer(left, right) >= 0 || CompareSemVer(right, left) <= 0 {
			t.Fatalf("expected %s < %s per SemVer precedence", ordered[i], ordered[i+1])
		}
	}

	for _, bad := range []string{"", "dev", "1.2", "1.2.3.4", "01.2.3", "1.02.3", "1.2.3+build", "1.2.3-", "1.2.3-rc..1", "1.2.3-rc.01", "1.2.3-rc!1", "1.-2.3", "v1.2.x"} {
		if _, err := ParseSemVer(bad); err == nil {
			t.Errorf("expected ParseSemVer(%q) to fail", bad)
		}
	}
}

func TestValidateGitHubURLAllowlist(t *testing.T) {
	for _, okURL := range []string{
		"https://api.github.com/repos/Codfish789/NetworkHelper-TUI/releases/latest",
		"https://github.com/Codfish789/NetworkHelper-TUI/releases/tag/v1.4.3",
		"https://objects.githubusercontent.com/github-production-release-asset-123/nhctl-linux-amd64",
		"https://release-assets.githubusercontent.com/github-production-release-asset-123/nhctl-windows-amd64.exe",
		"https://api.github.com:443/repos/Codfish789/NetworkHelper-TUI/releases/latest",
	} {
		if _, err := ValidateGitHubURL(okURL); err != nil {
			t.Errorf("expected ValidateGitHubURL(%q) to succeed, got %v", okURL, err)
		}
	}

	for _, badURL := range []string{
		"",
		"http://api.github.com/repos/Codfish789/NetworkHelper-TUI/releases/latest",
		"http://github.com/Codfish789/NetworkHelper-TUI/releases/latest",
		"https://evil.github.com/asset",
		"https://github.com.evil.example/asset",
		"https://user:pass@github.com/Codfish789/NetworkHelper-TUI",
		"https://api.github.com:8443/repos/Codfish789/NetworkHelper-TUI/releases/latest",
		"https://127.0.0.1/latest",
		"file:///etc/passwd",
		"https://github.com/bad\nheader",
	} {
		if _, err := ValidateGitHubURL(badURL); err == nil || !errors.Is(err, ErrUntrustedURL) {
			t.Errorf("expected ValidateGitHubURL(%q) to fail with ErrUntrustedURL, got %v", badURL, err)
		}
	}
}

func newTestClient(srv *httptest.Server, latestPath string) *client {
	u, _ := url.Parse(srv.URL)
	return &client{
		latestURL:         srv.URL + latestPath,
		allowedHosts:      map[string]bool{strings.ToLower(u.Hostname()): true},
		allowInsecureHTTP: true,
		transport:         srv.Client().Transport,
		userAgent:         "NetworkHelper-TUI/test",
	}
}

func TestCheckLatest404DraftPrereleaseAndSemVer(t *testing.T) {
	var mode string
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode {
		case "404":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"Not Found"}`))
		case "draft":
			_ = json.NewEncoder(w).Encode(githubRelease{TagName: "v2.0.0", Draft: true})
		case "prerelease":
			_ = json.NewEncoder(w).Encode(githubRelease{TagName: "v2.0.0", Prerelease: true})
		case "prerelease-tag":
			_ = json.NewEncoder(w).Encode(githubRelease{TagName: "v2.0.0-beta.1"})
		case "stable":
			assetName := ExpectedAssetName("linux", "amd64")
			_ = json.NewEncoder(w).Encode(githubRelease{
				TagName:     "v1.5.0",
				HTMLURL:     srv.URL + "/releases/tag/v1.5.0",
				Body:        "Release notes for v1.5.0",
				PublishedAt: "2026-12-06T12:00:00Z",
				Assets: []githubAsset{
					{Name: assetName, Size: 1234, BrowserDownloadURL: srv.URL + "/download/" + assetName},
					{Name: "SHA256SUMS.txt", Size: 128, BrowserDownloadURL: srv.URL + "/download/SHA256SUMS.txt"},
				},
			})
		}
	}))
	defer srv.Close()

	cli := newTestClient(srv, "/releases/latest")

	// 1. HTTP 404 -> graceful NoReleaseYet
	mode = "404"
	res, err := cli.checkLatestForPlatform(context.Background(), "1.4.3", "linux", "amd64")
	if err != nil || !res.NoReleaseYet || res.UpdateAvailable {
		t.Fatalf("404 check = (%+v, %v), want NoReleaseYet=true err=nil", res, err)
	}

	// 2. Draft, prerelease flag, and prerelease tag all skipped gracefully.
	for _, m := range []string{"draft", "prerelease", "prerelease-tag"} {
		mode = m
		res, err = cli.checkLatestForPlatform(context.Background(), "1.4.3", "linux", "amd64")
		if err != nil || !res.NoReleaseYet || res.UpdateAvailable {
			t.Fatalf("mode %s check = (%+v, %v), want NoReleaseYet=true UpdateAvailable=false", m, res, err)
		}
	}

	// 3. Stable v1.5.0 vs current 1.4.3 -> UpdateAvailable=true + SHA256Available=true
	mode = "stable"
	res, err = cli.checkLatestForPlatform(context.Background(), "1.4.3", "linux", "amd64")
	if err != nil || !res.UpdateAvailable || res.NoReleaseYet || res.LatestVersion != "1.5.0" || !res.SHA256Available || res.AssetName != "nhctl-linux-amd64" {
		t.Fatalf("stable update check = (%+v, %v)", res, err)
	}

	// 4. Already at 1.5.0 -> UpdateAvailable=false
	res, err = cli.checkLatestForPlatform(context.Background(), "1.5.0", "linux", "amd64")
	if err != nil || res.UpdateAvailable {
		t.Fatalf("up-to-date check = (%+v, %v), want UpdateAvailable=false", res, err)
	}

	// 5. Prerelease current version (1.5.0-rc.1) vs stable v1.5.0 -> preserves prerelease suffix & UpdateAvailable=true!
	res, err = cli.checkLatestForPlatform(context.Background(), "1.5.0-rc.1", "linux", "amd64")
	if err != nil || !res.UpdateAvailable || res.CurrentVersion != "1.5.0-rc.1" || res.LatestVersion != "1.5.0" {
		t.Fatalf("prerelease->stable check = (%+v, %v), want CurrentVersion=1.5.0-rc.1 UpdateAvailable=true", res, err)
	}
}

func TestRedirectAllowlistAndHopLimit(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/redirect-evil":
			http.Redirect(w, r, "https://evil.example/nhctl", http.StatusFound)
		case "/redirect-loop":
			http.Redirect(w, r, srv.URL+"/redirect-loop", http.StatusFound)
		case "/redirect-ok-1":
			http.Redirect(w, r, srv.URL+"/redirect-ok-2", http.StatusFound)
		case "/redirect-ok-2":
			_ = json.NewEncoder(w).Encode(githubRelease{TagName: "v1.4.3"})
		}
	}))
	defer srv.Close()

	// Disallowed redirect host rejected.
	cEvil := newTestClient(srv, "/redirect-evil")
	if _, err := cEvil.checkLatestForPlatform(context.Background(), "1.4.3", "linux", "amd64"); err == nil || !errors.Is(err, ErrUntrustedURL) {
		t.Fatalf("expected disallowed redirect to fail with ErrUntrustedURL, got %v", err)
	}

	// Redirect loop exceeding 5 hops rejected.
	cLoop := newTestClient(srv, "/redirect-loop")
	if _, err := cLoop.checkLatestForPlatform(context.Background(), "1.4.3", "linux", "amd64"); err == nil || !errors.Is(err, ErrUntrustedURL) {
		t.Fatalf("expected >5 redirects to fail with ErrUntrustedURL, got %v", err)
	}

	// Redirect within allowed host succeeds.
	cOk := newTestClient(srv, "/redirect-ok-1")
	res, err := cOk.checkLatestForPlatform(context.Background(), "1.4.3", "linux", "amd64")
	if err != nil || res.LatestVersion != "1.4.3" {
		t.Fatalf("expected allowlisted redirect to succeed, got (%+v, %v)", res, err)
	}
}

func TestApplyUpdateSHA256VerifiedAndMismatchFailClosed(t *testing.T) {
	newBin := []byte("#!/bin/sh\necho new-binary-v1.5.0\n")
	sumArr := sha256.Sum256(newBin)
	goodHex := hex.EncodeToString(sumArr[:])
	badHex := strings.Repeat("a", 64)

	assetName := ExpectedAssetName(runtime.GOOS, runtime.GOARCH)
	serveBadSum := false
	omitChecksums := false

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/latest":
			assets := []githubAsset{
				{Name: assetName, Size: int64(len(newBin)), BrowserDownloadURL: srv.URL + "/redirect-bin"},
			}
			if !omitChecksums {
				assets = append(assets, githubAsset{Name: "SHA256SUMS.txt", Size: 120, BrowserDownloadURL: srv.URL + "/sums"})
			}
			_ = json.NewEncoder(w).Encode(githubRelease{
				TagName: "v1.5.0",
				HTMLURL: srv.URL + "/releases/tag/v1.5.0",
				Assets:  assets,
			})
		case "/sums":
			h := goodHex
			if serveBadSum {
				h = badHex
			}
			_, _ = fmt.Fprintf(w, "%s  %s\n", h, assetName)
		case "/redirect-bin":
			http.Redirect(w, r, srv.URL+"/bin", http.StatusFound)
		case "/bin":
			_, _ = w.Write(newBin)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cli := newTestClient(srv, "/releases/latest")

	// 1. Missing SHA256SUMS.txt fails closed.
	tmpDir := t.TempDir()
	targetBin := filepath.Join(tmpDir, assetName)
	origBytes := []byte("old-binary-v1.4.3")
	if err := os.WriteFile(targetBin, origBytes, 0o755); err != nil {
		t.Fatal(err)
	}
	omitChecksums = true
	if _, err := cli.applyUpdate(context.Background(), ApplyOptions{
		CurrentVersion:   "1.4.3",
		TargetExecutable: targetBin,
	}); err == nil || !strings.Contains(err.Error(), "SHA256SUMS.txt") {
		t.Fatalf("expected fail-closed error when SHA256SUMS.txt missing, got %v", err)
	}
	omitChecksums = false

	// 2. SHA-256 mismatch fails closed, deletes temp file, and preserves original binary untouched.
	serveBadSum = true
	if _, err := cli.applyUpdate(context.Background(), ApplyOptions{
		CurrentVersion:   "1.4.3",
		TargetExecutable: targetBin,
	}); !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("expected ErrChecksumMismatch, got %v", err)
	}
	gotOrig, err := os.ReadFile(targetBin)
	if err != nil || string(gotOrig) != string(origBytes) {
		t.Fatalf("original binary modified after checksum mismatch: got %q err=%v", string(gotOrig), err)
	}
	entries, _ := os.ReadDir(tmpDir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".nhctl-update-") {
			t.Fatalf("expected temp file %s to be deleted on checksum mismatch", e.Name())
		}
	}

	// 3. Valid SHA-256 succeeds and atomically replaces target binary!
	serveBadSum = false
	res, err := cli.applyUpdate(context.Background(), ApplyOptions{
		CurrentVersion:   "1.4.3",
		TargetExecutable: targetBin,
	})
	if err != nil || !res.Updated || res.UpdatedVersion != "1.5.0" || res.SHA256 != goodHex {
		t.Fatalf("ApplyUpdate valid failed: res=%+v err=%v", res, err)
	}
	gotNew, err := os.ReadFile(targetBin)
	if err != nil || string(gotNew) != string(newBin) {
		t.Fatalf("target binary content after update = %q, want %q (err=%v)", string(gotNew), string(newBin), err)
	}
	entries, _ = os.ReadDir(tmpDir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".nhctl-update-") {
			t.Fatalf("unexpected leftover temp file %s after successful update", e.Name())
		}
	}

	// 4. Already up-to-date returns Updated=false cleanly.
	res2, err := cli.applyUpdate(context.Background(), ApplyOptions{
		CurrentVersion:   "1.5.0",
		TargetExecutable: targetBin,
	})
	if err != nil || res2.Updated {
		t.Fatalf("expected already-up-to-date no-op, got res=%+v err=%v", res2, err)
	}
}

func TestApplyCheckedSingleFetchNoTOCTOU(t *testing.T) {
	v15Bin := []byte("#!/bin/sh\necho confirmed-v1.5.0\n")
	v15Sum := sha256.Sum256(v15Bin)
	v15Hex := hex.EncodeToString(v15Sum[:])

	assetName := ExpectedAssetName(runtime.GOOS, runtime.GOARCH)
	latestHits := 0
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/latest":
			latestHits++
			if latestHits == 1 {
				_ = json.NewEncoder(w).Encode(githubRelease{
					TagName: "v1.5.0",
					HTMLURL: srv.URL + "/releases/tag/v1.5.0",
					Assets: []githubAsset{
						{Name: assetName, Size: int64(len(v15Bin)), BrowserDownloadURL: srv.URL + "/v1.5.0/" + assetName},
						{Name: "SHA256SUMS.txt", Size: 120, BrowserDownloadURL: srv.URL + "/v1.5.0/SHA256SUMS.txt"},
					},
				})
				return
			}
			// Any second call to /releases/latest simulates a TOCTOU swap and MUST NOT happen during applyChecked!
			t.Errorf("unexpected second request to /releases/latest during applyChecked")
			_ = json.NewEncoder(w).Encode(githubRelease{TagName: "v9.9.9"})
		case "/v1.5.0/SHA256SUMS.txt":
			_, _ = fmt.Fprintf(w, "%s  %s\n", v15Hex, assetName)
		case "/v1.5.0/" + assetName:
			_, _ = w.Write(v15Bin)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cli := newTestClient(srv, "/releases/latest")
	check, err := cli.checkLatestForPlatform(context.Background(), "1.4.3", runtime.GOOS, runtime.GOARCH)
	if err != nil || !check.UpdateAvailable || latestHits != 1 {
		t.Fatalf("checkLatestForPlatform = (%+v, %v) hits=%d", check, err, latestHits)
	}

	targetBin := filepath.Join(t.TempDir(), assetName)
	if err := os.WriteFile(targetBin, []byte("old-v1.4.3"), 0o755); err != nil {
		t.Fatal(err)
	}
	res, err := cli.applyChecked(context.Background(), check, ApplyOptions{
		CurrentVersion:   "1.4.3",
		TargetExecutable: targetBin,
	})
	if err != nil || !res.Updated || res.UpdatedVersion != "1.5.0" || res.SHA256 != v15Hex {
		t.Fatalf("applyChecked failed: res=%+v err=%v", res, err)
	}
	if latestHits != 1 {
		t.Fatalf("expected exactly 1 /releases/latest request total, got %d", latestHits)
	}
	got, err := os.ReadFile(targetBin)
	if err != nil || string(got) != string(v15Bin) {
		t.Fatalf("updated binary = %q, want %q (err=%v)", string(got), string(v15Bin), err)
	}
}

func TestHardeningUpdaterURLScopingSymlinkFailClosedAndStaleOldCleanup(t *testing.T) {
	// 1. Repo-scoped GitHub URL validation rejects other repos, non-release paths, and traversal.
	for _, bad := range []string{
		"https://github.com/other/repo/releases/download/v1.0.0/nhctl-linux-amd64",
		"https://github.com/Codfish789/NetworkHelper-TUI/issues/1",
		"https://github.com/Codfish789/NetworkHelper-TUI/releases/../blob/main/README.md",
		"https://github.com/Codfish789/NetworkHelper-TUI/releases/%2e%2e/evil",
		"https://api.github.com/repos/other/repo/releases/latest",
		"https://api.github.com/users/Codfish789",
	} {
		if _, err := ValidateGitHubURL(bad); err == nil || !errors.Is(err, ErrUntrustedURL) {
			t.Errorf("expected ValidateGitHubURL(%q) to fail with ErrUntrustedURL, got %v", bad, err)
		}
	}

	// 2. Initial release/asset/checksum URLs must be under https://github.com/Codfish789/NetworkHelper-TUI/releases/,
	//    while CDN redirect hosts remain allowed in ValidateGitHubURL (CheckRedirect).
	prodCli := defaultClient("1.4.3")
	if _, err := prodCli.validateInitialReleaseURL("https://github.com/Codfish789/NetworkHelper-TUI/releases/download/v1.5.0/nhctl-linux-amd64"); err != nil {
		t.Fatalf("expected repo release download URL to pass validateInitialReleaseURL, got: %v", err)
	}
	for _, nonInitial := range []string{
		"https://objects.githubusercontent.com/github-production-release-asset-123/nhctl-linux-amd64",
		"https://release-assets.githubusercontent.com/github-production-release-asset-123/nhctl-windows-amd64.exe",
		"https://api.github.com/repos/Codfish789/NetworkHelper-TUI/releases/latest",
	} {
		if _, err := prodCli.validateInitialReleaseURL(nonInitial); err == nil || !errors.Is(err, ErrUntrustedURL) {
			t.Errorf("expected validateInitialReleaseURL(%q) to fail with ErrUntrustedURL, got %v", nonInitial, err)
		}
		if _, err := ValidateGitHubURL(nonInitial); err != nil {
			t.Errorf("expected ValidateGitHubURL(%q) (redirect allowlist) to succeed, got %v", nonInitial, err)
		}
	}

	// 3. resolveTargetExecutable fails closed on a dangling symlink.
	tmp := t.TempDir()
	dangling := filepath.Join(tmp, "nhctl-link")
	if err := os.Symlink(filepath.Join(tmp, "does-not-exist"), dangling); err == nil {
		if _, err := resolveTargetExecutable(dangling); err == nil {
			t.Fatalf("expected resolveTargetExecutable on dangling symlink %s to fail closed", dangling)
		}
	} else {
		t.Logf("skipping dangling symlink test (symlink privilege unavailable): %v", err)
	}

	// 4.  (Windows): replaceExecutable uses randomized .old suffix and removes stale *.old files.
	if runtime.GOOS == "windows" {
		target := filepath.Join(tmp, "nhctl.exe")
		stale1 := target + ".old"
		stale2 := target + ".deadbeef01020304.old"
		if err := os.WriteFile(target, []byte("old-exe"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(stale1, []byte("stale1"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(stale2, []byte("stale2"), 0o600); err != nil {
			t.Fatal(err)
		}
		newTmp := filepath.Join(tmp, ".nhctl-update-test.tmp")
		if err := os.WriteFile(newTmp, []byte("new-exe"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := replaceExecutable(newTmp, target); err != nil {
			t.Fatalf("replaceExecutable: %v", err)
		}
		if got, err := os.ReadFile(target); err != nil || string(got) != "new-exe" {
			t.Fatalf("target content = %q err=%v, want new-exe", string(got), err)
		}
		for _, stale := range []string{stale1, stale2} {
			if _, err := os.Stat(stale); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("expected stale backup %s to be cleaned up, stat err=%v", stale, err)
			}
		}
	}
}
