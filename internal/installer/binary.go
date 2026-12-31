package installer

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/thehackersbrain/berserk/internal/registry"
)

// GitHubAPI is where releases are looked up. A variable so tests can replace it.
var GitHubAPI = "https://api.github.com"

// httpClient is for GitHub's API. Downloads have no limit in total, see download.
var httpClient = &http.Client{Timeout: time.Minute}

// downloadStall is how long a download may go without receiving anything. Under
// `parallel: true` one bad server would otherwise hold up the whole batch. A
// variable so tests can replace it; it has to stay a plain string for that.
var downloadStall = "1m"

type ghRelease struct {
	Tag    string    `json:"tag_name"`
	Assets []ghAsset `json:"assets"`
}

type ghAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

// rateLimitHint explains a refused request when it's GitHub's rate limit.
func rateLimitHint(resp *http.Response, token string) string {
	if resp.Header.Get("X-RateLimit-Remaining") != "0" {
		return ""
	}
	when := ""
	if at, err := strconv.ParseInt(resp.Header.Get("X-RateLimit-Reset"), 10, 64); err == nil {
		when = " until " + time.Unix(at, 0).Format("15:04")
	}
	if token != "" {
		return ": the hourly limit of your github_token is used up" + when
	}
	return ": it allows 60 requests an hour without a token, and they're used up" + when +
		". Set github_token in ~/.config/berserk/config.yaml, or the GITHUB_TOKEN variable, for more"
}

// Binary installs a tool from its latest GitHub release, and returns the tag.
//
//nolint:errcheck
func Binary(tool registry.Tool, installDir, githubToken string) (tag string, err error) {
	if tool.Repo == "" {
		return "", fmt.Errorf("binary installer: no repo defined for %s", tool.Name)
	}

	url := fmt.Sprintf("%s/repos/%s/releases/latest", GitHubAPI, tool.Repo)
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	if githubToken != "" {
		req.Header.Set("Authorization", "Bearer "+githubToken)
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("fetching release for %s: %w", tool.Name, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		return "", fmt.Errorf("GitHub API returned %d for %s%s", resp.StatusCode, tool.Repo, rateLimitHint(resp, githubToken))
	}

	var release ghRelease
	if err := json.NewDecoder(resp.Body).Decode(&release); err != nil {
		return "", fmt.Errorf("decoding release: %w", err)
	}

	pattern := tool.AssetPattern
	if pattern == "" {
		pattern = tool.Name
	}

	// Pick the best asset name match, preferring runnable artifacts over
	// auxiliary files. A simple `strings.Contains` would happily download
	// `tool-linux-amd64.sha256` before `tool-linux-amd64` if the upstream
	// happens to list it first.
	downloadURL, assetName := pickAsset(release.Assets, pattern)
	if downloadURL == "" {
		return "", fmt.Errorf("no asset matching %q found for %s", pattern, tool.Name)
	}

	tmp, err := os.CreateTemp("", "berserk-*-"+assetName)
	if err != nil {
		return "", err
	}
	tmpPath := tmp.Name()
	// Defer Close so the FD doesn't leak on early-return error paths
	// (a failed download). The explicit Close after download below is still needed because we have to flush before
	// unpack reads the file back.
	defer tmp.Close() //nolint:errcheck
	defer os.Remove(tmpPath)

	if err := download(downloadURL, githubToken, tmp); err != nil {
		return "", fmt.Errorf("downloading %s: %w", assetName, err)
	}
	// Capture the close error — ENOSPC and late flush failures only surface
	// here, not from download (which returns once the user-space write loop
	// finishes). Without this, a full disk produced a truncated tmp file
	// that unpack happily read as a valid archive header.
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("flushing download: %w", err)
	}

	// Unpack everything before touching what's installed. Next to its
	// destination, a file can be moved there in one step, also over a program
	// that's running. In root's folder, `sudo install` does the same.
	needsSudo, stagingIn := !canWrite(installDir), ""
	if !needsSudo {
		if err := os.MkdirAll(installDir, 0o755); err != nil {
			return "", err
		}
		stagingIn = installDir
	}
	staging, err := os.MkdirTemp(stagingIn, ".berserk-"+tool.Name+"-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(staging)

	bins := binaryBins(tool)
	if err := unpack(tmpPath, assetName, bins, staging); err != nil {
		return "", fmt.Errorf("extracting %s: %w", assetName, err)
	}
	for _, bin := range bins {
		from, to := filepath.Join(staging, bin), filepath.Join(installDir, bin)
		if hasEnv(tool) {
			if err := putProgram(from, programPath(tool, bin)); err != nil {
				return "", err
			}
			if err := os.WriteFile(from, []byte(startScript(tool, bin)), 0o755); err != nil {
				return "", err
			}
		}
		if needsSudo {
			err = runCmd("sudo", "install", "-D", "-m", "0755", from, to)
		} else {
			err = os.Rename(from, to)
		}
		if err != nil {
			return "", err
		}
	}
	return release.Tag, nil
}

// download writes what's at url to w. However long that takes: some AppImages are
// 200 MB, and not every connection is fast. It only gives up when nothing arrives
// any more.
func download(url, token string, w io.Writer) error {
	limit, err := time.ParseDuration(downloadStall)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	watchdog := time.AfterFunc(limit, func() {
		cancel(fmt.Errorf("the server sent nothing for %s", limit))
	})
	defer watchdog.Stop()

	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		if cause := context.Cause(ctx); cause != nil {
			return cause
		}
		return err
	}
	defer resp.Body.Close() //nolint:errcheck
	if resp.StatusCode != 200 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	_, err = io.Copy(w, readerFunc(func(p []byte) (int, error) {
		n, err := resp.Body.Read(p)
		watchdog.Reset(limit)
		return n, err
	}))
	if cause := context.Cause(ctx); err != nil && cause != nil {
		return cause
	}
	return err
}

type readerFunc func(p []byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

// pickAsset scores every asset whose name fits pattern and returns the
// best (download URL, name) pair, preferring real binaries / archives over
// signatures, checksums, source bundles, and provenance files. Returns
// ("", "") if nothing matches at all.
func pickAsset(assets []ghAsset, pattern string) (string, string) {
	skipSuffixes := []string{
		".sha256", ".sha512", ".sha1", ".md5", ".asc", ".sig", ".pem",
		".pub", ".cert", ".intoto.jsonl", ".sbom", ".sbom.json", ".prov",
		".sha256sum", ".sha512sum", ".minisig", ".sigstore", ".sigstore.json",
		// Packages berserk doesn't unpack.
		".deb", ".rpm", ".apk", ".snap", ".flatpak", ".7z", ".rar",
	}
	skipPatterns := []string{
		"-checksums", ".checksums", "checksums.txt", "SHA256SUMS",
		".source.", "-source-", ".srpm",
	}

	preferredSuffixes := []string{
		".tar.gz", ".tgz", ".zip", ".tar.xz", ".txz", ".tar.bz2", ".tar.zst",
	}
	matches := assetMatcher(pattern)

	type candidate struct {
		url, name string
		score     int
	}
	var best candidate
	best.score = -1

	for _, a := range assets {
		if !matches(a.Name) {
			continue
		}

		// Hard skip: signatures, checksums, sources.
		skip := false
		lower := strings.ToLower(a.Name)
		for _, s := range skipSuffixes {
			if strings.HasSuffix(lower, s) {
				skip = true
				break
			}
		}
		if !skip {
			for _, s := range skipPatterns {
				if strings.Contains(lower, strings.ToLower(s)) {
					skip = true
					break
				}
			}
		}
		if skip {
			continue
		}

		score := 1
		for _, s := range preferredSuffixes {
			if strings.HasSuffix(lower, s) {
				score = 10
				break
			}
		}

		if score > best.score {
			best = candidate{url: a.BrowserDownloadURL, name: a.Name, score: score}
		}
	}

	return best.url, best.name
}

// binaryBins is what to install from a release: the commands in `bins`, or else
// the one named like the tool.
func binaryBins(tool registry.Tool) []string {
	if len(tool.Bins) > 0 {
		return tool.Bins
	}
	return []string{tool.Name}
}

// assetMatcher returns whether an asset's name fits the pattern. One with a *
// has to fit the whole name, any other can be a part of it.
func assetMatcher(pattern string) func(name string) bool {
	if !strings.Contains(pattern, "*") {
		return func(name string) bool { return strings.Contains(name, pattern) }
	}
	parts := strings.Split(pattern, "*")
	for i := range parts {
		parts[i] = regexp.QuoteMeta(parts[i])
	}
	return regexp.MustCompile("^" + strings.Join(parts, ".*") + "$").MatchString
}
