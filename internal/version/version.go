// Package version centralizes the app version and self-update logic.
package version

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Version is the current build version. It defaults to "dev" and is overridden
// at build time via:
//
//	go build -ldflags "-X github.com/agmonetti/picklock/internal/version.Version=v0.4.2" ./cmd/picklock
var Version = "dev"

// GithubReleasesURL is the web releases base URL (not api.github.com), so
// update checks follow the /latest redirect and fetch SHA256SUMS without
// hitting the rate-limited GitHub REST API.
const GithubReleasesURL = "https://github.com/agmonetti/picklock/releases"

// redirectClient resolves /releases/latest without following the redirect or
// downloading the release HTML page.
var redirectClient = &http.Client{
	Timeout: 10 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

// Compare compares two semantic version strings (e.g. "v1.2.3") and returns
// -1, 0 or 1. Segments are compared numerically, and "dev" sorts before every
// release.
func Compare(a, b string) int {
	av, bv := parse(a), parse(b)
	for i := range av {
		if av[i] < bv[i] {
			return -1
		}
		if av[i] > bv[i] {
			return 1
		}
	}
	return 0
}

func parse(s string) [3]int {
	s = strings.TrimPrefix(s, "v")
	if s == "" || s == "dev" {
		return [3]int{}
	}
	var v [3]int
	for i, part := range strings.SplitN(s, ".", 3) {
		part, _, _ = strings.Cut(part, "-")
		part, _, _ = strings.Cut(part, "+")
		n, _ := strconv.Atoi(part)
		v[i] = n
	}
	return v
}

// LatestRelease discovers the latest release tag by reading the redirect from
// <releasesBaseURL>/latest -> .../tag/<tag>, avoiding api.github.com limits.
func LatestRelease(releasesBaseURL string) (string, error) {
	base, err := url.Parse(releasesBaseURL)
	if err != nil || base.Scheme == "" || base.Host == "" {
		return "", fmt.Errorf("invalid releases URL %q", releasesBaseURL)
	}
	latestURL := strings.TrimRight(releasesBaseURL, "/") + "/latest"
	req, err := http.NewRequest(http.MethodGet, latestURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "picklock")

	resp, err := redirectClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 300 || resp.StatusCode >= 400 {
		return "", fmt.Errorf("releases/latest: unexpected HTTP %d", resp.StatusCode)
	}
	loc := resp.Header.Get("Location")
	if loc == "" {
		return "", errors.New("releases/latest: missing redirect Location")
	}
	target, err := req.URL.Parse(loc)
	if err != nil {
		return "", fmt.Errorf("releases/latest: invalid redirect: %w", err)
	}
	if !allowedReleaseHost(target, base) {
		return "", fmt.Errorf("releases/latest: refusing redirect to untrusted host %q", target.Host)
	}

	_, after, ok := strings.Cut(target.Path, "/tag/")
	if !ok {
		return "", errors.New("releases/latest: no release tag found")
	}
	tag, err := url.PathUnescape(strings.TrimSuffix(after, "/"))
	if err != nil || tag == "" || strings.ContainsAny(tag, "/\\ \t\r\n") || tag == "." || tag == ".." {
		return "", fmt.Errorf("releases/latest: invalid tag %q", after)
	}
	return tag, nil
}
