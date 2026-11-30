package version

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCompare(t *testing.T) {
	tests := []struct {
		a, b string
		want int
	}{
		{"v0.4.1", "v0.4.1", 0},
		{"v0.4.1", "v0.5.0", -1},
		{"v0.5.0", "v0.4.1", 1},
		{"v1.9.0", "v1.10.0", -1},
		{"dev", "v0.0.1", -1},
		{"v0.5.0-beta.1", "v0.5.0", 0},
		{"v0.5.0+build1", "v0.5.0", 0},
		{"v0.4.1-dev", "v0.5.0", -1},
	}
	for _, tt := range tests {
		if got := Compare(tt.a, tt.b); got != tt.want {
			t.Errorf("Compare(%q, %q) = %d, want %d", tt.a, tt.b, got, tt.want)
		}
	}
}

func TestLatestReleaseRedirect(t *testing.T) {
	t.Run("absolute redirect", func(t *testing.T) {
		var srv *httptest.Server
		srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/releases/latest" {
				http.NotFound(w, r)
				return
			}
			http.Redirect(w, r, srv.URL+"/releases/tag/v0.5.0", http.StatusFound)
		}))
		defer srv.Close()

		got, err := LatestRelease(srv.URL + "/releases")
		if err != nil {
			t.Fatalf("LatestRelease error: %v", err)
		}
		if got != "v0.5.0" {
			t.Errorf("LatestRelease = %q, want v0.5.0", got)
		}
	})

	t.Run("relative redirect", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Location", "/agmonetti/picklock/releases/tag/v1.2.3")
			w.WriteHeader(http.StatusFound)
		}))
		defer srv.Close()

		got, err := LatestRelease(srv.URL + "/agmonetti/picklock/releases")
		if err != nil {
			t.Fatalf("LatestRelease error: %v", err)
		}
		if got != "v1.2.3" {
			t.Errorf("LatestRelease = %q, want v1.2.3", got)
		}
	})

	t.Run("rejects redirect to untrusted host", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "https://evil.example.com/releases/tag/v9.9.9", http.StatusFound)
		}))
		defer srv.Close()

		if _, err := LatestRelease(srv.URL + "/releases"); err == nil {
			t.Fatal("expected error for untrusted redirect host")
		}
	})

	t.Run("rejects redirect without tag", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Location", "/releases")
			w.WriteHeader(http.StatusFound)
		}))
		defer srv.Close()

		if _, err := LatestRelease(srv.URL + "/releases"); err == nil {
			t.Fatal("expected error when redirect has no /tag/")
		}
	})

	t.Run("rejects non-redirect status", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		if _, err := LatestRelease(srv.URL + "/releases"); err == nil {
			t.Fatal("expected error on HTTP 200")
		}
	})
}

func TestLatestReleaseInfoAndUpdateUnix(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix atomic swap test")
	}

	assetName, err := AssetBaseName(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		t.Fatalf("AssetBaseName: %v", err)
	}
	newPayload := []byte("#!/bin/sh\necho new-picklock-v99.0.0\n")
	sum := sha256.Sum256(newPayload)
	sumHex := hex.EncodeToString(sum[:])

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/latest":
			http.Redirect(w, r, srv.URL+"/releases/tag/v99.0.0", http.StatusFound)
		case "/releases/download/v99.0.0/SHA256SUMS":
			fmt.Fprintf(w, "%s  %s\n", sumHex, assetName)
		case "/releases/download/v99.0.0/" + assetName:
			_, _ = w.Write(newPayload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	origCheck := checkBinaryIdentity
	t.Cleanup(func() { checkBinaryIdentity = origCheck })
	checkBinaryIdentity = func(string, string) error { return nil }

	info, err := LatestReleaseInfo(srv.URL + "/releases")
	if err != nil {
		t.Fatalf("LatestReleaseInfo: %v", err)
	}
	if info.TagName != "v99.0.0" {
		t.Fatalf("TagName = %q, want v99.0.0", info.TagName)
	}
	if got := info.Digests()[assetName]; got != sumHex {
		t.Fatalf("digest = %q, want %q", got, sumHex)
	}

	dir := t.TempDir()
	realBin := filepath.Join(dir, "picklock")
	if err := os.WriteFile(realBin, []byte("old-binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "picklock-link")
	if err := os.Symlink(realBin, link); err != nil {
		t.Fatal(err)
	}

	// Cancel leaves original binary untouched.
	updated, err := info.UpdateCmd("dev", link, func(string) bool { return false }, nil)
	if err != nil || updated {
		t.Fatalf("cancelled UpdateCmd = (%v, %v), want (false, nil)", updated, err)
	}

	// Up-to-date version is a no-op.
	updated, err = info.UpdateCmd("v99.0.0", link, func(string) bool { return true }, nil)
	if err != nil || updated {
		t.Fatalf("up-to-date UpdateCmd = (%v, %v), want (false, nil)", updated, err)
	}

	// Confirmed update swaps the binary atomically through the symlink.
	updated, err = info.UpdateCmd("dev", link, func(string) bool { return true }, nil)
	if err != nil || !updated {
		t.Fatalf("UpdateCmd = (%v, %v), want (true, nil)", updated, err)
	}
	gotBytes, err := os.ReadFile(realBin)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotBytes) != string(newPayload) {
		t.Errorf("installed content = %q, want %q", gotBytes, newPayload)
	}
}

func TestUpdateCmdRejectsChecksumMismatch(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix swap test")
	}

	assetName, err := AssetBaseName(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		t.Fatal(err)
	}
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/latest":
			http.Redirect(w, r, srv.URL+"/releases/tag/v99.0.0", http.StatusFound)
		case "/releases/download/v99.0.0/SHA256SUMS":
			fmt.Fprintf(w, "%s  %s\n", strings.Repeat("0", 64), assetName)
		case "/releases/download/v99.0.0/" + assetName:
			_, _ = w.Write([]byte("tampered-binary"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	origCheck := checkBinaryIdentity
	t.Cleanup(func() { checkBinaryIdentity = origCheck })
	checkBinaryIdentity = func(string, string) error { return nil }

	dir := t.TempDir()
	bin := filepath.Join(dir, "picklock")
	if err := os.WriteFile(bin, []byte("original"), 0o755); err != nil {
		t.Fatal(err)
	}

	info, err := LatestReleaseInfo(srv.URL + "/releases")
	if err != nil {
		t.Fatalf("LatestReleaseInfo: %v", err)
	}
	updated, err := info.UpdateCmd("dev", bin, nil, nil)
	if updated || err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("UpdateCmd = (%v, %v), want checksum mismatch error", updated, err)
	}
	got, _ := os.ReadFile(bin)
	if string(got) != "original" {
		t.Fatalf("binary modified on checksum mismatch: %q", got)
	}
}

func TestStripUpdateResultArg(t *testing.T) {
	in := []string{"--read-only", "--update-result=/tmp/picklock-update-result-12345678.txt", "./demo.db"}
	got := StripUpdateResultArg(in)
	if len(got) != 2 || got[0] != "--read-only" || got[1] != "./demo.db" {
		t.Fatalf("StripUpdateResultArg = %v, want [--read-only ./demo.db]", got)
	}
}
