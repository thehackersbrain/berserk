package installer

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/thehackersbrain/berserk/internal/registry"
)

// GitHubAPI is where releases are looked up. A variable so tests can replace it.
var GitHubAPI = "https://api.github.com"

// httpClient bounds every GitHub fetch/download. A long-running install
// holding open a stalled HTTPS connection is a real problem under
// `parallel: true`, where one bad release server stalls the whole batch.
var httpClient = &http.Client{Timeout: 5 * time.Minute}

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
	// (NewRequest err, non-200 download). The explicit Close after
	// io.Copy below is still needed because we have to flush before
	// extractTarGz/extractZip/moveFile reads the file back.
	defer tmp.Close() //nolint:errcheck
	defer os.Remove(tmpPath)

	dlReq, err := http.NewRequest("GET", downloadURL, nil)
	if err != nil {
		return "", err
	}
	if githubToken != "" {
		dlReq.Header.Set("Authorization", "Bearer "+githubToken)
	}

	dlResp, err := httpClient.Do(dlReq)
	if err != nil {
		return "", fmt.Errorf("downloading %s: %w", assetName, err)
	}
	defer dlResp.Body.Close()

	if dlResp.StatusCode != 200 {
		return "", fmt.Errorf("downloading %s: HTTP %d", assetName, dlResp.StatusCode)
	}

	if _, err := io.Copy(tmp, dlResp.Body); err != nil {
		tmp.Close() //nolint:errcheck
		return "", fmt.Errorf("writing download: %w", err)
	}
	// Capture the close error — ENOSPC and late flush failures only surface
	// here, not from io.Copy (which returns once the user-space write loop
	// finishes). Without this, a full disk produced a truncated tmp file
	// that extractTarGz happily read as a valid archive header.
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("flushing download: %w", err)
	}

	finalDest := filepath.Join(installDir, tool.Name)

	// If we can't write to installDir, stage the binary in a writable temp
	// location and use `sudo install` to place it. This keeps things simple
	// for the common /usr/local/bin case.
	stagingDest := finalDest
	needsSudo := !canWrite(installDir)
	if !needsSudo {
		if err := os.MkdirAll(installDir, 0o755); err != nil {
			return "", err
		}
	}
	if needsSudo {
		staging, err := os.CreateTemp("", "berserk-staged-"+tool.Name+"-*")
		if err != nil {
			return "", err
		}
		staging.Close()
		stagingDest = staging.Name()
		defer os.Remove(stagingDest)
	}

	switch {
	case strings.HasSuffix(assetName, ".tar.gz") || strings.HasSuffix(assetName, ".tgz"):
		if err := extractTarGz(tmpPath, tool.Name, stagingDest); err != nil {
			return "", fmt.Errorf("extracting %s: %w", assetName, err)
		}
	case strings.HasSuffix(assetName, ".zip"):
		if err := extractZip(tmpPath, tool.Name, stagingDest); err != nil {
			return "", fmt.Errorf("extracting %s: %w", assetName, err)
		}
	default:
		if err := moveFile(tmpPath, stagingDest); err != nil {
			return "", err
		}
	}

	if err := os.Chmod(stagingDest, 0o755); err != nil {
		return "", fmt.Errorf("chmod %s: %w", stagingDest, err)
	}

	if needsSudo {
		if err := runCmd("sudo", "install", "-D", "-m", "0755", stagingDest, finalDest); err != nil {
			return "", err
		}
	}
	return release.Tag, nil
}

// pickAsset scores every asset whose name contains pattern and returns the
// best (download URL, name) pair, preferring real binaries / archives over
// signatures, checksums, source bundles, and provenance files. Returns
// ("", "") if nothing matches at all.
func pickAsset(assets []ghAsset, pattern string) (string, string) {
	skipSuffixes := []string{
		".sha256", ".sha512", ".sha1", ".md5", ".asc", ".sig", ".pem",
		".pub", ".cert", ".intoto.jsonl", ".sbom", ".sbom.json", ".prov",
	}
	skipPatterns := []string{
		"-checksums", ".checksums", "checksums.txt", "SHA256SUMS",
		".source.", "-source-", ".srpm",
	}

	preferredSuffixes := []string{
		".tar.gz", ".tgz", ".zip", ".tar.xz", ".tar.bz2", ".tar.zst",
	}

	type candidate struct {
		url, name string
		score     int
	}
	var best candidate
	best.score = -1

	for _, a := range assets {
		if !strings.Contains(a.Name, pattern) {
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

// extractTarGz finds the first file named `binaryName` inside a .tar.gz and
// writes it to dest. If no exact match, it picks the first regular file.
//
//nolint:errcheck
func extractTarGz(archivePath, binaryName, dest string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	return extractFromTar(tr, binaryName, dest)
}

func extractFromTar(tr *tar.Reader, binaryName, dest string) error {
	var firstEntry string

	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		base := filepath.Base(hdr.Name)
		if base == binaryName || strings.TrimSuffix(base, ".exe") == binaryName {
			return writeTarEntry(tr, dest)
		}
		if firstEntry == "" {
			firstEntry = hdr.Name
		}
	}
	if firstEntry != "" {
		return fmt.Errorf("binary %q not found in archive (first entry: %s)", binaryName, firstEntry)
	}
	return fmt.Errorf("binary %q not found in archive", binaryName)
}

// writeTarEntry copies r into dest. The deferred Close error is captured
// because that's where ENOSPC and other late write failures actually
// surface — io.Copy returns success for buffered bytes, and the final
// flush only happens in Close. Without this, a full disk would silently
// produce a truncated binary that downstream code happily marks installed.
func writeTarEntry(r io.Reader, dest string) (err error) {
	out, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := out.Close(); cerr != nil && err == nil {
			err = fmt.Errorf("closing %s: %w", dest, cerr)
		}
	}()
	_, err = io.Copy(out, r)
	return err
}

//nolint:errcheck
func extractZip(archivePath, binaryName, dest string) error {
	r, err := zip.OpenReader(archivePath)
	if err != nil {
		return err
	}
	defer r.Close()

	for _, f := range r.File {
		base := filepath.Base(f.Name)
		if base == binaryName || strings.TrimSuffix(base, ".exe") == binaryName {
			rc, err := f.Open()
			if err != nil {
				return err
			}
			defer rc.Close()
			return writeTarEntry(rc, dest)
		}
	}
	return fmt.Errorf("binary %q not found in zip archive", binaryName)
}

func moveFile(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	return copyFile(src, dst)
}

// copyFile mirrors writeTarEntry's Close-error handling. See its comment
// for why the deferred Close is captured rather than silently dropped.
func copyFile(src, dst string) (err error) {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close() //nolint:errcheck

	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := out.Close(); cerr != nil && err == nil {
			err = fmt.Errorf("closing %s: %w", dst, cerr)
		}
	}()

	_, err = io.Copy(out, in)
	return err
}
