package cmd

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/pterm/pterm"
	"github.com/thehackersbrain/berserk/internal/installer"
	"github.com/thehackersbrain/berserk/internal/news"
	"github.com/thehackersbrain/berserk/internal/state"
)

// pacmanLog is a variable so tests can use their own.
var pacmanLog = "/var/log/pacman.log"

const maxNews = 8

// updateSystem shows the news, then runs a full pacman update. It returns
// false when the user stops after reading the news.
func updateSystem(opts installer.Options) (bool, error) {
	if opts.DryRun {
		pterm.Println("[dry-run] would show the news since the last update")
		pterm.Println("[dry-run] would run: sudo pacman -Syu")
		return true, nil
	}
	if !showNews(opts.AssumeYes) {
		return false, nil
	}
	installer.AskForSudo()
	return true, installer.SystemUpgrade(opts.AssumeYes)
}

// showNews prints what was announced since the last update and lets the user
// stop. Not being able to fetch it is no reason to hold an update back.
func showNews(assumeYes bool) bool {
	now := time.Now()
	items, err := news.Since(newsSince(now))
	if err != nil {
		printWarn("Could not read all of the news: %v", err)
	}
	if len(items) == 0 {
		if err == nil {
			markNewsSeen(now)
			printOK("No news since the last update")
		}
		return true
	}
	printInfo("News since the last update:")
	for i, it := range items {
		if i == maxNews {
			pterm.Printfln("  ... and %d older", len(items)-maxNews)
			break
		}
		pterm.Printfln("  %s  %s: %s", it.Date.Format("2006-01-02"), it.Source, it.Title)
		pterm.Println("              " + pterm.Gray(it.Link))
	}
	if !assumeYes && isInteractive() && !confirm(promptIn, "Continue with the update?", true) {
		return false
	}
	if err == nil {
		markNewsSeen(now)
	}
	return true
}

// newsSince is when berserk last showed the news. Before the first time, it's
// the last full update in pacman's log, or else a month ago.
func newsSince(now time.Time) time.Time {
	if path, err := newsStampPath(); err == nil {
		if b, err := os.ReadFile(path); err == nil {
			if t, err := time.Parse(time.RFC3339, strings.TrimSpace(string(b))); err == nil {
				return t
			}
		}
	}
	since := now.AddDate(0, -1, 0)
	f, err := os.Open(pacmanLog)
	if err != nil {
		return since
	}
	defer f.Close() //nolint:errcheck
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		stamp, rest, ok := strings.Cut(strings.TrimPrefix(sc.Text(), "["), "]")
		if !ok || !strings.Contains(rest, "starting full system upgrade") {
			continue
		}
		if t, err := time.Parse("2006-01-02T15:04:05-0700", stamp); err == nil {
			since = t
		}
	}
	return since
}

func markNewsSeen(t time.Time) {
	path, err := newsStampPath()
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err == nil {
		// Losing this only means seeing the same news again.
		_ = os.WriteFile(path, []byte(t.Format(time.RFC3339)+"\n"), 0o644)
	}
}

func newsStampPath() (string, error) {
	p, err := state.Path()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(p), "news-seen"), nil
}
