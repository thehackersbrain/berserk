package installer

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/thehackersbrain/berserk/internal/registry"
)

// GitHubWeb is GitHub's website. It tells the latest release without counting
// against the API's limit. A variable so tests can replace it.
var GitHubWeb = "https://github.com"

// Upstream is what a project offers now. A tool that follows a branch has a
// commit, any other a version.
type Upstream struct {
	Version string
	Commit  string
}

func (u Upstream) String() string {
	switch {
	case u.Version != "":
		return u.Version
	case len(u.Commit) > 7:
		return u.Commit[:7]
	case u.Commit != "":
		return u.Commit
	}
	return "unknown"
}

// HasUpstream reports whether Latest can look for a new version of a tool.
func HasUpstream(tool registry.Tool) bool {
	switch tool.Installer {
	case "binary", "custom", "pipx", "cargo":
		return tool.Repo != ""
	}
	return tool.Compiled
}

// Latest looks up what an update would bring. For a binary or custom tool
// that's the latest release. A custom tool uses the newest version tag if there
// are no releases, or the last commit of `branch` if its entry sets one. pipx
// and cargo install the last commit of a repo, and so does everything that's
// compiled because the user chose that.
func Latest(tool registry.Tool) (Upstream, error) {
	if tool.Installer == "pipx" {
		commit, err := LastCommit(gitCloneURL(tool), "HEAD")
		return Upstream{Commit: commit}, err
	}
	if tool.Compiled || tool.Installer == "cargo" || tool.Installer == "custom" && tool.Branch != "" {
		url, branch := gitCloneURL(tool), tool.Branch
		if tool.Installer == "go" {
			url = tool.GoRepo()
			if _, version, _ := strings.Cut(tool.Package, "@"); branch == "" && version != "latest" {
				branch = version
			}
		}
		ref := "HEAD"
		if branch != "" {
			ref = "refs/heads/" + branch
		}
		commit, err := LastCommit(url, ref)
		return Upstream{Commit: commit}, err
	}
	var tag string
	var err error
	if url := gitCloneURL(tool); url == "https://github.com/"+tool.Repo {
		tag, err = latestRelease(tool.Repo)
	}
	if err == nil && tag == "" && tool.Installer == "custom" {
		tag, err = newestTag(gitCloneURL(tool))
	}
	if err == nil && tag == "" {
		err = fmt.Errorf("%s has no releases", tool.Repo)
	}
	return Upstream{Version: tag}, err
}

var releaseClient = &http.Client{
	Timeout: 30 * time.Second,
	// The answer is where it points to. Only a renamed repo is followed.
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if p := req.URL.Path; strings.Contains(p, "/releases/tag/") || strings.HasSuffix(p, "/releases") {
			return http.ErrUseLastResponse
		}
		if len(via) >= 10 {
			return errors.New("too many redirects")
		}
		return nil
	},
}

// latestRelease returns the tag of a repo's latest release, or "" if it has
// none.
func latestRelease(repo string) (string, error) {
	resp, err := releaseClient.Head(GitHubWeb + "/" + repo + "/releases/latest")
	if err != nil {
		return "", fmt.Errorf("looking up the latest release: %w", err)
	}
	resp.Body.Close() //nolint:errcheck
	to, err := resp.Location()
	if err != nil {
		return "", fmt.Errorf("looking up the latest release of %s: GitHub returned %d", repo, resp.StatusCode)
	}
	_, tag, _ := strings.Cut(to.Path, "/releases/tag/")
	return tag, nil
}

// versionTag leaves out release candidates, nightlies and the like.
var versionTag = regexp.MustCompile(`^v?\d+(\.\d+)+$`)

func newestTag(url string) (string, error) {
	out, err := lsRemote("--tags", "--refs", url)
	if err != nil {
		return "", err
	}
	var newest string
	var highest []int
	for _, l := range strings.Split(out, "\n") {
		_, tag, _ := strings.Cut(l, "refs/tags/")
		if !versionTag.MatchString(tag) {
			continue
		}
		var v []int
		for _, part := range strings.Split(strings.TrimPrefix(tag, "v"), ".") {
			n, _ := strconv.Atoi(part)
			v = append(v, n)
		}
		if newest == "" || slices.Compare(v, highest) > 0 {
			newest, highest = tag, v
		}
	}
	if newest == "" {
		return "", fmt.Errorf("%s has no releases or version tags; its catalog entry needs a branch", url)
	}
	return newest, nil
}

// LastCommit asks a git repo which commit a ref such as HEAD is at.
func LastCommit(url, ref string) (string, error) {
	out, err := lsRemote(url, ref)
	if err != nil {
		return "", err
	}
	commit, _, _ := strings.Cut(out, "\t")
	if commit == "" {
		return "", fmt.Errorf("%s has no %s", url, ref)
	}
	return commit, nil
}

func lsRemote(args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"ls-remote"}, args...)...)
	// GitHub asks for a login when a repo doesn't exist.
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	return outputOf(cmd)
}
