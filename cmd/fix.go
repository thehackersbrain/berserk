package cmd

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/pterm/pterm"
	"github.com/spf13/cobra"
	"github.com/thehackersbrain/berserk/internal/installer"
)

// The pacman database lock, and the Berserk Arch package signing key
// ("BerserkArch Linux (Berserk Arch Main)"). The key ships in berserk-keyring;
// its fingerprint is pinned here so a broken keyring can be repaired from a
// keyserver without trusting anything else.
const (
	pacmanDBLock       = "/var/lib/pacman/db.lck"
	pacmanGnupgDir     = "/etc/pacman.d/gnupg"
	berserkarchKeyFpr  = "E5B40954BD3C98D9BB0F70C805DB3DDFA247469A"
	berserkarchKeysrv  = "hkps://keyserver.ubuntu.com"
	keyExpiryWarnAhead = 30 * 24 * time.Hour
)

var (
	fixKeyring bool
	fixDBLock  bool
	fixDryRun  bool
)

var fixCmd = &cobra.Command{
	Use:   "fix",
	Short: "Repair common pacman problems (stale database lock, signing keys)",
	Long: `Repair common pacman problems.

  --db-lck   remove a stale /var/lib/pacman/db.lck (refused while pacman runs)
  --keyring  rebuild pacman's keyring: clear a stale lock, init and populate
             the keyrings, make sure the Berserk Arch signing key is trusted,
             then update archlinux-keyring and berserk-keyring.
             --gpg is the same flag (btweak's name for it).

Commands that need root run through sudo.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if !fixKeyring && !fixDBLock {
			return cmd.Help()
		}
		assumeYes := false
		if f := rootCmd.PersistentFlags().Lookup("yes"); f != nil {
			assumeYes, _ = strconv.ParseBool(f.Value.String())
		}
		r := fixRunner{dryRun: fixDryRun}

		if err := fixStaleLock(r, pacmanDBLock, pacmanRunning); err != nil {
			return err
		}
		if !fixKeyring {
			return nil
		}
		return fixPacmanKeyring(r, assumeYes)
	},
}

func init() {
	fixCmd.Flags().BoolVarP(&fixKeyring, "keyring", "k", false, "rebuild pacman's keyring and trust the Berserk Arch key")
	fixCmd.Flags().BoolVarP(&fixKeyring, "gpg", "g", false, "same as --keyring")
	fixCmd.Flags().BoolVar(&fixDBLock, "db-lck", false, "remove a stale pacman database lock")
	fixCmd.Flags().BoolVarP(&fixDryRun, "dry-run", "n", false, "print the commands instead of running them")
	rootCmd.AddCommand(fixCmd)
}

// fixRunner runs a command attached to the terminal, or only prints it.
type fixRunner struct {
	dryRun bool
}

func (r fixRunner) run(name string, args ...string) error {
	line := name + " " + strings.Join(args, " ")
	if r.dryRun {
		pterm.Println(pterm.Gray("would run: ") + line)
		return nil
	}
	pterm.Println(pterm.Gray("$ ") + line)
	c := installer.Command(name, args...)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := c.Run(); err != nil {
		return fmt.Errorf("%s: %w", line, err)
	}
	return nil
}

// lockState says what to do about the pacman database lock.
type lockState int

const (
	lockAbsent lockState = iota
	lockStale
	lockInUse
)

func dbLockState(path string, running func() bool) (lockState, error) {
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return lockAbsent, nil
		}
		return lockAbsent, fmt.Errorf("checking %s: %w", path, err)
	}
	if running() {
		return lockInUse, nil
	}
	return lockStale, nil
}

// pacmanRunning reports whether a pacman process holds (or may hold) the lock.
func pacmanRunning() bool {
	return exec.Command("pgrep", "-x", "pacman").Run() == nil
}

func fixStaleLock(r fixRunner, path string, running func() bool) error {
	st, err := dbLockState(path, running)
	if err != nil {
		return err
	}
	switch st {
	case lockInUse:
		return fmt.Errorf("pacman is running and holds %s; let it finish first", path)
	case lockStale:
		pterm.Info.Printfln("removing stale lock %s", path)
		return r.run("sudo", "rm", "-f", path)
	}
	pterm.Success.Println("no pacman database lock; nothing to remove")
	return nil
}

func fixPacmanKeyring(r fixRunner, assumeYes bool) error {
	steps := [][]string{
		{"sudo", "pacman-key", "--init"},
		{"sudo", "pacman-key", "--populate"},
	}
	for _, s := range steps {
		if err := r.run(s[0], s[1:]...); err != nil {
			return err
		}
	}

	// berserk-keyring normally provides the key through --populate. If it
	// is missing (keyring package removed or damaged), fetch the pinned
	// fingerprint and sign it locally so berserk-keyring can be installed.
	if r.dryRun || keyStatus(berserkarchKeyFpr).trusted() {
		if r.dryRun {
			pterm.Println(pterm.Gray("would check that the Berserk Arch key is trusted, and fetch it from " + berserkarchKeysrv + " if not"))
		}
	} else {
		pterm.Warning.Println("the Berserk Arch signing key is missing; fetching it by fingerprint")
		if err := r.run("sudo", "pacman-key", "--keyserver", berserkarchKeysrv, "--recv-keys", berserkarchKeyFpr); err != nil {
			return err
		}
		if err := r.run("sudo", "pacman-key", "--lsign-key", berserkarchKeyFpr); err != nil {
			return err
		}
	}

	// The Arch-sanctioned way to update keyrings ahead of an upgrade: the
	// keyring packages have no library dependencies, so this is safe before
	// the full -Su that follows.
	args := []string{"pacman", "-Sy", "--needed"}
	if assumeYes {
		args = append(args, "--noconfirm")
	}
	args = append(args, "archlinux-keyring", "berserk-keyring")
	if err := r.run("sudo", args...); err != nil {
		return err
	}
	if !r.dryRun {
		pterm.Success.Println("keyring repaired")
	}
	pterm.Info.Println("finish the upgrade with: sudo pacman -Su")
	return nil
}

// signingKey is what doctor needs to know about a key in pacman's keyring.
type signingKey struct {
	present    bool
	validity   string    // gpg's validity field: f/u = trusted, e = expired, r = revoked
	subExpires time.Time // latest-expiring signing subkey; zero if none expires
	hasSigning bool      // has a usable (not expired/revoked) signing subkey
}

func (k signingKey) trusted() bool {
	return k.present && (k.validity == "f" || k.validity == "u")
}

// keyStatus reads pacman's keyring without root: pubring.gpg is world-readable.
func keyStatus(fpr string) signingKey {
	out, err := exec.Command("gpg", "--homedir", pacmanGnupgDir, "--no-permission-warning",
		"--with-colons", "--list-keys", fpr).Output()
	if err != nil {
		return signingKey{}
	}
	return parseKeyColons(string(out))
}

// parseKeyColons reads gpg --with-colons output for one key.
func parseKeyColons(out string) signingKey {
	var k signingKey
	neverExpires := false
	for _, line := range strings.Split(out, "\n") {
		f := strings.Split(line, ":")
		if len(f) < 12 {
			continue
		}
		switch f[0] {
		case "pub", "sub":
			if f[0] == "pub" {
				k.present = true
				k.validity = f[1]
			}
			// Lowercase "s" in the capability field: this key itself signs.
			if !strings.Contains(f[11], "s") || f[1] == "e" || f[1] == "r" {
				continue
			}
			k.hasSigning = true
			if f[6] == "" {
				neverExpires = true
				continue
			}
			if secs, err := strconv.ParseInt(f[6], 10, 64); err == nil {
				if t := time.Unix(secs, 0); t.After(k.subExpires) {
					k.subExpires = t
				}
			}
		}
	}
	if neverExpires {
		k.subExpires = time.Time{}
	}
	return k
}

// pacmanHealthItems is doctor's view of pacman: a stale lock and the
// Berserk Arch signing key. Both point at `berserk fix`.
func pacmanHealthItems(now time.Time) []pterm.BulletListItem {
	var items []pterm.BulletListItem

	switch st, err := dbLockState(pacmanDBLock, pacmanRunning); {
	case err != nil:
		items = append(items, bulletItem(false, fmt.Sprintf("pacman %v", err)))
	case st == lockStale:
		items = append(items, bulletItem(false,
			fmt.Sprintf("pacman stale lock %s — run %s", pacmanDBLock, pterm.Bold.Sprint("berserk fix --db-lck"))))
	case st == lockInUse:
		items = append(items, bulletItem(true, fmt.Sprintf("pacman %s", pterm.Gray("running (database locked)"))))
	default:
		items = append(items, bulletItem(true, fmt.Sprintf("pacman %s", pterm.Gray("database not locked"))))
	}

	if _, err := os.Stat(pacmanGnupgDir); err != nil {
		return append(items, bulletItem(false,
			fmt.Sprintf("keys   no pacman keyring — run %s", pterm.Bold.Sprint("berserk fix --keyring"))))
	}
	k := keyStatus(berserkarchKeyFpr)
	switch {
	case !k.trusted():
		items = append(items, bulletItem(false,
			fmt.Sprintf("keys   Berserk Arch signing key missing or untrusted — run %s",
				pterm.Bold.Sprint("berserk fix --keyring"))))
	case !k.hasSigning:
		items = append(items, bulletItem(false,
			fmt.Sprintf("keys   Berserk Arch signing subkey expired — update berserk-keyring (%s)",
				pterm.Bold.Sprint("berserk fix --keyring"))))
	case !k.subExpires.IsZero() && k.subExpires.Sub(now) < keyExpiryWarnAhead:
		items = append(items, bulletItem(false,
			fmt.Sprintf("keys   Berserk Arch signing subkey expires %s — keep berserk-keyring updated",
				k.subExpires.Format("2006-01-02"))))
	default:
		items = append(items, bulletItem(true, fmt.Sprintf("keys   %s", pterm.Gray("Berserk Arch signing key trusted"))))
	}
	return items
}
