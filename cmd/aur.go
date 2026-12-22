package cmd

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/pterm/pterm"
	"github.com/thehackersbrain/berserk/internal/aur"
	"github.com/thehackersbrain/berserk/internal/installer"
)

// runningAsRoot is a variable so tests don't depend on who runs them.
var runningAsRoot = func() bool { return os.Geteuid() == 0 }

// checkParu makes sure AUR packages can be built: by paru, and as a normal
// user, because a PKGBUILD is a script that runs with the builder's rights.
func checkParu() error {
	if runningAsRoot() {
		return errors.New("AUR packages are never built as root; run berserk as your normal user, without sudo")
	}
	if _, err := exec.LookPath("paru"); err != nil {
		return errors.New("AUR packages need paru; install it with: sudo pacman -S paru")
	}
	if out, err := exec.Command("paru", "--version").CombinedOutput(); err != nil {
		return fmt.Errorf("paru doesn't run (%s); it may need a rebuild for the current pacman: %w", strings.TrimSpace(string(out)), err)
	}
	return nil
}

// confirmAUR shows where a package comes from and asks. --yes never answers
// this one: nobody reviews AUR packages before they are published.
func confirmAUR(p aur.Package) bool {
	maintainer := p.Maintainer
	if maintainer == "" {
		maintainer = "nobody (orphaned)"
	}
	updated := time.Unix(p.LastModified, 0).Format("2006-01-02")
	if p.OutOfDate != 0 {
		updated += ", flagged out of date"
	}
	printWarn("%s is only in the AUR: user-submitted, not reviewed by Arch or Berserk Arch", p.Name)
	pterm.Printfln("  %s %s: %s", p.Name, p.Version, printable(p.Description))
	pterm.Printfln("  maintainer %s, %d votes, updated %s", printable(maintainer), p.Votes, updated)
	pterm.Printfln("  %s", p.URL())
	return confirm(promptIn, "Build and install it from the AUR?", false)
}

func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f || (r >= 0x80 && r < 0xa0) {
			return -1
		}
		return r
	}, s)
}

// installAUR hands a confirmed package to paru, which shows the PKGBUILD and
// asks again before building. It never gets --noconfirm.
func installAUR(name string) error {
	return installer.RunCmd("paru", "-S", "--aur", "--", name)
}

// updateAUR updates the installed AUR packages, always asking first.
func updateAUR(dryRun bool) error {
	if dryRun {
		fmt.Println("[dry-run] would run, after asking: paru -Sua")
		return nil
	}
	if err := checkParu(); err != nil {
		printWarn("Skipping AUR updates: %v", err)
		return nil
	}
	// Exits 1 when there's nothing to update, like pacman -Qu.
	var stderr strings.Builder
	c := exec.Command("paru", "-Qua")
	c.Stderr = &stderr
	out, err := c.Output()
	pending := strings.Split(strings.TrimSpace(string(out)), "\n")
	pending = slices.DeleteFunc(pending, func(l string) bool { return strings.TrimSpace(l) == "" })
	if len(pending) == 0 {
		if err != nil && strings.Contains(strings.ToLower(stderr.String()), "error") {
			return fmt.Errorf("checking for AUR updates: %s", strings.TrimSpace(stderr.String()))
		}
		printOK("No AUR updates")
		return nil
	}
	printInfo("%d AUR package(s) can be updated:", len(pending))
	for _, l := range pending {
		pterm.Println("  " + l)
	}
	if !isInteractive() {
		printInfo("AUR updates always ask first, and there's no terminal here. Run: paru -Sua")
		return nil
	}
	if !confirm(promptIn, "Build and install these from the AUR?", false) {
		printInfo("Skipped the AUR updates.")
		return nil
	}
	return installer.RunCmd("paru", "-Sua")
}
