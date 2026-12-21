package cmd

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDBLockState(t *testing.T) {
	dir := t.TempDir()
	lock := filepath.Join(dir, "db.lck")
	yes := func() bool { return true }
	no := func() bool { return false }

	if st, err := dbLockState(lock, no); err != nil || st != lockAbsent {
		t.Fatalf("no lock file: got %v, %v; want lockAbsent", st, err)
	}
	if err := os.WriteFile(lock, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if st, err := dbLockState(lock, no); err != nil || st != lockStale {
		t.Fatalf("lock, pacman idle: got %v, %v; want lockStale", st, err)
	}
	if st, err := dbLockState(lock, yes); err != nil || st != lockInUse {
		t.Fatalf("lock, pacman running: got %v, %v; want lockInUse", st, err)
	}
}

func TestFixStaleLockRefusesWhilePacmanRuns(t *testing.T) {
	lock := filepath.Join(t.TempDir(), "db.lck")
	if err := os.WriteFile(lock, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := fixStaleLock(fixRunner{dryRun: true}, lock, func() bool { return true }); err == nil {
		t.Fatal("expected an error while pacman holds the lock")
	}
	if err := fixStaleLock(fixRunner{dryRun: true}, lock, func() bool { return false }); err != nil {
		t.Fatalf("stale lock, dry run: %v", err)
	}
	if _, err := os.Stat(lock); err != nil {
		t.Fatal("dry run must not remove the lock")
	}
}

func TestParseKeyColons(t *testing.T) {
	// Trimmed from the real Berserk Arch key: certify-only primary, one
	// signing subkey expiring 2027-05-16.
	const real = `tru::1:1796621243:1801559305:3:1:5
pub:f:255:22:05DB3DDFA247469A:1778950206:::-:::cSC:::::ed25519::1778953753:1 x:
fpr:::::::::E5B40954BD3C98D9BB0F70C805DB3DDFA247469A:
sub:f:255:22:7D999AF69E69098F:1778950507:1810486507:::::s:::::ed25519::
`
	k := parseKeyColons(real)
	if !k.trusted() || !k.hasSigning {
		t.Fatalf("got %+v; want trusted with a signing subkey", k)
	}
	if want := time.Unix(1810486507, 0); !k.subExpires.Equal(want) {
		t.Fatalf("subExpires = %v, want %v", k.subExpires, want)
	}

	expired := parseKeyColons(`pub:f:255:22:05DB3DDFA247469A:1778950206:::-:::cSC::::::
sub:e:255:22:7D999AF69E69098F:1778950507:1778950600:::::s::::::
`)
	if !expired.trusted() || expired.hasSigning {
		t.Fatalf("expired subkey: got %+v; want trusted primary, no signing key", expired)
	}

	if (parseKeyColons("")).trusted() {
		t.Fatal("empty output must not count as a trusted key")
	}
	if (parseKeyColons("pub:-:255:22:X:1::::::cSC::::::\n")).trusted() {
		t.Fatal("unknown validity must not count as trusted")
	}

	never := parseKeyColons(`pub:u:255:22:A:1:::-:::scSC::::::
sub:u:255:22:B:1:1810486507:::::s::::::
`)
	if !never.hasSigning || !never.subExpires.IsZero() {
		t.Fatalf("signing primary without expiry: got %+v; want no expiry", never)
	}
}
