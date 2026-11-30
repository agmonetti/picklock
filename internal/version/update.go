package version

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// ErrUpdatePending means a Windows stager has taken responsibility for the
// verified binary. The caller must exit promptly; completion is reported on
// restart through ConsumeUpdateResult.
var ErrUpdatePending = errors.New("update staged; exit to complete installation")

// allowedReleaseHost validates that a redirect or download URL stays on
// GitHub's release hosts over HTTPS (or on the same host when a test passes an
// httptest server URL).
func allowedReleaseHost(target, base *url.URL) bool {
	if target == nil || base == nil {
		return false
	}
	if base.Hostname() == "github.com" {
		if target.Scheme != "https" {
			return false
		}
		switch target.Hostname() {
		case "github.com",
			"release-assets.githubusercontent.com",
			"objects.githubusercontent.com":
			return true
		}
		return false
	}
	return target.Scheme == base.Scheme && target.Host == base.Host
}

func newDownloadClient(base *url.URL) *http.Client {
	return &http.Client{
		Timeout: 5 * time.Minute,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("too many redirects")
			}
			if !allowedReleaseHost(req.URL, base) {
				return fmt.Errorf("refusing redirect to untrusted host %q", req.URL.Host)
			}
			return nil
		},
	}
}

// AssetBaseName returns the GitHub release asset filename for a GOOS/GOARCH
// pair: picklock-<os>-<arch>[.exe].
func AssetBaseName(goos, goarch string) (string, error) {
	var ext string
	if goos == "windows" {
		ext = ".exe"
	}
	switch goos {
	case "linux", "darwin", "windows":
	default:
		return "", fmt.Errorf("unsupported OS %q", goos)
	}
	switch goarch {
	case "amd64", "arm64":
	default:
		return "", fmt.Errorf("unsupported architecture %q for %s", goarch, goos)
	}
	return "picklock-" + goos + "-" + goarch + ext, nil
}

// ReleaseInfo contains the release tag, download base URL and published
// SHA-256 checksums parsed from SHA256SUMS.
type ReleaseInfo struct {
	TagName      string
	DownloadBase string
	digestByName map[string]string
	baseURL      *url.URL
}

// Digests returns a copy of the published asset checksum map.
func (r ReleaseInfo) Digests() map[string]string {
	out := make(map[string]string, len(r.digestByName))
	for k, v := range r.digestByName {
		out[k] = v
	}
	return out
}

// LatestReleaseInfo resolves the latest tag via HTTP redirect and fetches its
// published SHA256SUMS file, without calling api.github.com.
func LatestReleaseInfo(releasesBaseURL string) (ReleaseInfo, error) {
	base, err := url.Parse(releasesBaseURL)
	if err != nil || base.Scheme == "" || base.Host == "" {
		return ReleaseInfo{}, fmt.Errorf("invalid releases URL %q", releasesBaseURL)
	}
	tag, err := LatestRelease(releasesBaseURL)
	if err != nil {
		return ReleaseInfo{}, err
	}
	downloadBase := strings.TrimRight(releasesBaseURL, "/") + "/download/" + url.PathEscape(tag)
	sums, err := downloadSHA256SUMS(downloadBase+"/SHA256SUMS", base)
	if err != nil {
		return ReleaseInfo{}, fmt.Errorf("reading SHA256SUMS: %w", err)
	}
	if len(sums) == 0 {
		return ReleaseInfo{}, errors.New("SHA256SUMS contains no valid checksum entries")
	}
	return ReleaseInfo{
		TagName:      tag,
		DownloadBase: downloadBase,
		digestByName: sums,
		baseURL:      base,
	}, nil
}

func downloadSHA256SUMS(rawURL string, base *url.URL) (map[string]string, error) {
	u, err := url.Parse(rawURL)
	if err != nil || !allowedReleaseHost(u, base) {
		return nil, fmt.Errorf("refusing untrusted SHA256SUMS URL %q", rawURL)
	}
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "picklock")

	resp, err := newDownloadClient(base).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("SHA256SUMS status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	sums := map[string]string{}
	for _, line := range strings.Split(string(body), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		digest := strings.ToLower(fields[0])
		if len(digest) != 64 {
			continue
		}
		if _, err := hex.DecodeString(digest); err != nil {
			continue
		}
		name := filepath.Base(strings.TrimPrefix(fields[1], "*"))
		if name == "" || name == "." || name == ".." {
			continue
		}
		sums[name] = digest
	}
	return sums, nil
}

// DownloadFile streams rawURL to dest via a temporary file in dest's directory.
func DownloadFile(rawURL, dest string, base *url.URL, progress func(string)) error {
	u, err := url.Parse(rawURL)
	if err != nil || !allowedReleaseHost(u, base) {
		return fmt.Errorf("refusing untrusted download URL %q", rawURL)
	}
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "picklock")
	resp, err := newDownloadClient(base).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: HTTP %d", rawURL, resp.StatusCode)
	}

	tmp, err := os.CreateTemp(filepath.Dir(dest), ".picklock-update-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())

	total := resp.ContentLength
	var written int64
	buf := make([]byte, 32*1024)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := tmp.Write(buf[:n]); werr != nil {
				tmp.Close()
				return werr
			}
			written += int64(n)
			if progress != nil && total > 0 {
				pct := float64(written) / float64(total) * 100
				progress(fmt.Sprintf("\rDownloading %s: %.1f%% (%.1f/%.1f MB)",
					filepath.Base(dest), pct, float64(written)/1e6, float64(total)/1e6))
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			tmp.Close()
			return rerr
		}
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if progress != nil && total > 0 {
		progress("\n")
	}
	return os.Rename(tmp.Name(), dest)
}

// VerifySHA256 checks that file's SHA-256 hex digest equals expectHex.
func VerifySHA256(file, expectHex string) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	got := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(got, strings.TrimSpace(expectHex)) {
		return fmt.Errorf("checksum mismatch: got %s, want %s", got, strings.TrimSpace(expectHex))
	}
	return nil
}

// VerifyFileSHA256 verifies file against the checksum published for name.
func (r ReleaseInfo) VerifyFileSHA256(file, name string) error {
	digest, ok := r.digestByName[filepath.Base(name)]
	if !ok {
		return fmt.Errorf("no published SHA-256 checksum for %s", filepath.Base(name))
	}
	return VerifySHA256(file, digest)
}

// UpdateCmd downloads, verifies (SHA-256 + build identity), and atomically
// installs the newer release binary, leaving the existing binary untouched on
// any error.
func (r ReleaseInfo) UpdateCmd(current, selfExe string, confirm func(string) bool, progress func(string)) (bool, error) {
	if Compare(current, r.TagName) >= 0 {
		return false, nil
	}
	assetName, err := AssetBaseName(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return false, err
	}
	if r.digestByName[assetName] == "" {
		return false, fmt.Errorf("release %s lacks SHA-256 checksum for %s", r.TagName, assetName)
	}
	// Verify ownership, identity, symlinks and writable directory before
	// prompting or downloading.
	self, err := prepareUpdateTarget(selfExe, current)
	if err != nil {
		return false, err
	}
	if confirm != nil && !confirm(fmt.Sprintf("Release %s available. Update picklock?", r.TagName)) {
		if progress != nil {
			progress("Update cancelled.\n")
		}
		return false, nil
	}

	tmp, err := os.CreateTemp("", "picklock-new-*")
	if err != nil {
		return false, err
	}
	tmp.Close()
	defer os.Remove(tmp.Name())

	if progress != nil {
		progress(fmt.Sprintf("Downloading %s...\n", assetName))
	}
	assetURL := r.DownloadBase + "/" + url.PathEscape(assetName)
	if err := DownloadFile(assetURL, tmp.Name(), r.baseURL, nil); err != nil {
		return false, err
	}
	if err := r.VerifyFileSHA256(tmp.Name(), assetName); err != nil {
		return false, err
	}
	if err := checkBinaryIdentity(tmp.Name(), r.TagName); err != nil {
		return false, fmt.Errorf("release %s contains an invalid picklock build: %w", r.TagName, err)
	}
	if progress != nil {
		progress("Installing...\n")
	}
	if err := installBinary(self, tmp.Name()); err != nil {
		return false, err
	}
	if progress != nil {
		progress(fmt.Sprintf("Updated to %s.\n", r.TagName))
	}
	return true, nil
}
