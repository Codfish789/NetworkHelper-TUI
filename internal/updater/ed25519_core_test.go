package updater

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestEd25519SignatureVerification(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	msg := []byte("abc123  nhctl-linux-amd64\n")
	sig := ed25519.Sign(priv, msg)
	sigHex := []byte(hex.EncodeToString(sig) + "\n")
	sigB64 := []byte(base64.StdEncoding.EncodeToString(sig))

	pkix, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	pubPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pkix}))
	pubHex := hex.EncodeToString(pub)
	pubB64 := base64.StdEncoding.EncodeToString(pub)

	for name, pk := range map[string]string{"hex": pubHex, "b64": pubB64, "pem": pubPEM} {
		if err := VerifyEd25519Signature(msg, sigHex, pk); err != nil {
			t.Errorf("verify hex sig with %s key failed: %v", name, err)
		}
		if err := VerifyEd25519Signature(msg, sigB64, pk); err != nil {
			t.Errorf("verify b64 sig with %s key failed: %v", name, err)
		}
	}

	if err := VerifyEd25519Signature([]byte("tampered"), sigHex, pubHex); !errors.Is(err, ErrSignatureInvalid) {
		t.Fatalf("expected ErrSignatureInvalid on tampered message, got %v", err)
	}
	if err := VerifyEd25519Signature(msg, []byte("not-a-sig"), pubHex); !errors.Is(err, ErrSignatureInvalid) {
		t.Fatalf("expected ErrSignatureInvalid on malformed sig, got %v", err)
	}
	if err := VerifyEd25519Signature(msg, sigHex, "not-a-key"); !errors.Is(err, ErrSignatureInvalid) {
		t.Fatalf("expected ErrSignatureInvalid on malformed key, got %v", err)
	}
}

func TestCoreUpdaterAndApplySignatureEnforcement(t *testing.T) {
	if got := ExpectedCoreAssetName("linux", "arm64"); got != "networkhelper-core-linux-arm64" {
		t.Fatalf("ExpectedCoreAssetName = %q", got)
	}
	if got := ExpectedCoreAssetName("windows", "amd64"); got != "networkhelper-core-windows-amd64.exe" {
		t.Fatalf("ExpectedCoreAssetName(win) = %q", got)
	}
	if _, err := ValidateCoreGitHubURL("https://github.com/Codfish789/NetworkHelper-Core/releases/download/v1.5.0/SHA256SUMS.txt"); err != nil {
		t.Fatalf("ValidateCoreGitHubURL valid failed: %v", err)
	}
	if _, err := ValidateCoreGitHubURL("https://github.com/Codfish789/NetworkHelper-TUI/releases/tag/v1.5.0"); !errors.Is(err, ErrUntrustedURL) {
		t.Fatalf("expected ValidateCoreGitHubURL to reject TUI repo, got %v", err)
	}

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pubHex := hex.EncodeToString(pub)
	binBytes := []byte("new-core-binary-v1.5.0")
	sum := sha256.Sum256(binBytes)
	assetName := "networkhelper-core-linux-amd64"
	sumsTxt := []byte(fmt.Sprintf("%s  %s\n", hex.EncodeToString(sum[:]), assetName))
	sigHex := hex.EncodeToString(ed25519.Sign(priv, sumsTxt)) + "\n"

	includeSig := true
	corruptSig := false
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest":
			assets := []githubAsset{
				{Name: assetName, Size: int64(len(binBytes)), BrowserDownloadURL: srv.URL + "/bin"},
				{Name: "SHA256SUMS.txt", Size: int64(len(sumsTxt)), BrowserDownloadURL: srv.URL + "/sums"},
			}
			if includeSig {
				assets = append(assets, githubAsset{Name: "SHA256SUMS.txt.sig", Size: int64(len(sigHex)), BrowserDownloadURL: srv.URL + "/sig"})
			}
			_ = json.NewEncoder(w).Encode(githubRelease{
				TagName: "v1.5.0",
				HTMLURL: srv.URL + "/rel",
				Assets:  assets,
			})
		case "/sums":
			_, _ = w.Write(sumsTxt)
		case "/sig":
			if corruptSig {
				_, _ = w.Write([]byte("00" + sigHex[2:]))
				return
			}
			_, _ = w.Write([]byte(sigHex))
		case "/bin":
			_, _ = w.Write(binBytes)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := newTestClient(srv, "/latest")
	c.binaryPrefix = "networkhelper-core"
	c.isCore = true
	target := filepath.Join(t.TempDir(), "networkhelper-core")
	if err := os.WriteFile(target, []byte("old-core"), 0o700); err != nil {
		t.Fatal(err)
	}

	// Missing signature fails closed when PublicKey is supplied and never triggers BeforeReplace.
	includeSig = false
	beforeCalled := 0
	if _, err := c.applyUpdate(context.Background(), ApplyOptions{
		CurrentVersion:   "1.4.0",
		TargetExecutable: target,
		GOOS:             "linux",
		GOARCH:           "amd64",
		PublicKey:        pubHex,
		BeforeReplace: func(context.Context) error {
			beforeCalled++
			return nil
		},
	}); !errors.Is(err, ErrSignatureMissing) {
		t.Fatalf("expected ErrSignatureMissing, got %v", err)
	}
	if beforeCalled != 0 {
		t.Fatalf("BeforeReplace must not be called when signature is missing (called %d times)", beforeCalled)
	}

	// Corrupt signature fails closed when PublicKey is supplied and never triggers BeforeReplace.
	includeSig = true
	corruptSig = true
	if _, err := c.applyUpdate(context.Background(), ApplyOptions{
		CurrentVersion:   "1.4.0",
		TargetExecutable: target,
		GOOS:             "linux",
		GOARCH:           "amd64",
		PublicKey:        pubHex,
		BeforeReplace: func(context.Context) error {
			beforeCalled++
			return nil
		},
	}); !errors.Is(err, ErrSignatureInvalid) {
		t.Fatalf("expected ErrSignatureInvalid, got %v", err)
	}
	if beforeCalled != 0 {
		t.Fatalf("BeforeReplace must not be called when signature is invalid (called %d times)", beforeCalled)
	}

	// Failing BeforeReplace aborts replacement and preserves existing binary.
	corruptSig = false
	beforeErr := errors.New("stop failed")
	if _, err := c.applyUpdate(context.Background(), ApplyOptions{
		CurrentVersion:   "1.4.0",
		TargetExecutable: target,
		GOOS:             "linux",
		GOARCH:           "amd64",
		PublicKey:        pubHex,
		BeforeReplace: func(context.Context) error {
			beforeCalled++
			if got, rerr := os.ReadFile(target); rerr != nil || string(got) != "old-core" {
				t.Errorf("expected old binary to remain intact during BeforeReplace, got %q (err=%v)", string(got), rerr)
			}
			return beforeErr
		},
	}); !errors.Is(err, beforeErr) {
		t.Fatalf("expected BeforeReplace error, got %v", err)
	}
	if beforeCalled != 1 {
		t.Fatalf("expected BeforeReplace called once, got %d", beforeCalled)
	}
	if got, rerr := os.ReadFile(target); rerr != nil || string(got) != "old-core" {
		t.Fatalf("expected target untouched after BeforeReplace error, got %q (err=%v)", string(got), rerr)
	}

	// Valid signature succeeds, runs BeforeReplace right before swap, and sets SignatureVerified=true.
	beforeCalled = 0
	res, err := c.applyUpdate(context.Background(), ApplyOptions{
		CurrentVersion:   "1.4.0",
		TargetExecutable: target,
		GOOS:             "linux",
		GOARCH:           "amd64",
		PublicKey:        pubHex,
		BeforeReplace: func(context.Context) error {
			beforeCalled++
			if got, rerr := os.ReadFile(target); rerr != nil || string(got) != "old-core" {
				t.Errorf("expected old binary intact when BeforeReplace runs, got %q (err=%v)", string(got), rerr)
			}
			return nil
		},
	})
	if err != nil {
		t.Fatalf("applyUpdate with valid sig failed: %v", err)
	}
	if beforeCalled != 1 {
		t.Fatalf("expected BeforeReplace called once, got %d", beforeCalled)
	}
	if !res.Updated || !res.SignatureVerified || res.UpdatedVersion != "1.5.0" {
		t.Fatalf("unexpected ApplyResult: %+v", res)
	}
	if got, rerr := os.ReadFile(target); rerr != nil || string(got) != string(binBytes) {
		t.Fatalf("expected updated binary written after BeforeReplace, got %q (err=%v)", string(got), rerr)
	}
}
