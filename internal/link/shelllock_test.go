package link

import (
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"testing"
	"time"

	"github.com/digitrade-e/digi-erp-connector/pkg/linkproto"
)

func shellLock(t *testing.T, priv ed25519.PrivateKey, keyID, box string, seq int64, locked bool) linkproto.SignedShellLock {
	t.Helper()
	s, err := linkproto.SignShellLock(priv, keyID, linkproto.ShellLock{Box: box, Seq: seq, Locked: locked, IssuedAt: time.Now(), By: "ilya"})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// DIG-1760: a signed per-box lock keeps the shell on even on a domain controller with the opt-in off, a higher-seq
// unlock removes it, a replayed lower seq is stale, and a lock signed by a non-team key is ignored.
func TestShellLock_Enforcement(t *testing.T) {
	sb := newShellBox(t, 5, false) // role 5: a domain controller; opt-in off
	l := sb.link
	env := linkproto.Envelope{ReplyKey: "x"}

	// Off and a domain controller: refused, as before the lock.
	if code := l.checkShell(env); code != CodeShellRefusedDC {
		t.Fatalf("before the lock: %q, want %s", code, CodeShellRefusedDC)
	}

	// A team-signed lock arrives.
	changed, err := l.acceptShellLocks("bfl-read", []linkproto.SignedShellLock{shellLock(t, sb.teamPriv, "team-1", "bfl-read", 1, true)}, 0)
	if err != nil || !changed {
		t.Fatalf("accept lock: changed=%v err=%v", changed, err)
	}
	if locked, _ := l.shellLocked(); !locked {
		t.Fatal("the lock is not held")
	}
	if code := l.checkShell(env); code != "" {
		t.Fatalf("locked, on a domain controller, opt-in off: %q, want allowed", code)
	}
	// The CLI reads this to refuse shell off while locked (TestShellOffRefusedUnderALock in the cmd package).
	if !l.cfg.Store.ShellLockedLocally("bfl-read") {
		t.Fatal("ShellLockedLocally is false under a lock")
	}

	// A replayed lower/equal seq is stale: still locked.
	if changed, _ := l.acceptShellLocks("bfl-read", []linkproto.SignedShellLock{shellLock(t, sb.teamPriv, "team-1", "bfl-read", 1, false)}, 0); changed {
		t.Fatal("a replayed seq 1 was accepted")
	}
	if locked, _ := l.shellLocked(); !locked {
		t.Fatal("a replay removed the lock")
	}

	// A higher-seq unlock removes it.
	if changed, err := l.acceptShellLocks("bfl-read", []linkproto.SignedShellLock{shellLock(t, sb.teamPriv, "team-1", "bfl-read", 2, false)}, 0); err != nil || !changed {
		t.Fatalf("unlock: changed=%v err=%v", changed, err)
	}
	if locked, _ := l.shellLocked(); locked {
		t.Fatal("the unlock did not take")
	}
	if code := l.checkShell(env); code != CodeShellRefusedDC {
		t.Fatalf("after the unlock: %q, want %s", code, CodeShellRefusedDC)
	}

	// A lock for another box, and one signed by a stranger, are ignored.
	other := shellLock(t, sb.teamPriv, "team-1", "other-box", 3, true)
	strangerPriv, _ := genKey(t)
	stranger := shellLock(t, strangerPriv, "team-1", "bfl-read", 3, true)
	if changed, _ := l.acceptShellLocks("bfl-read", []linkproto.SignedShellLock{other, stranger}, 0); changed {
		t.Fatal("a lock for another box or by a stranger was accepted")
	}
	if locked, _ := l.shellLocked(); locked {
		t.Fatal("still locked after only foreign/stranger locks")
	}
}

func genKey(t *testing.T) (ed25519.PrivateKey, ed25519.PublicKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return priv, pub
}

// The floor in the secret store means a deleted file cannot replay an old lock: after an unlock at seq 2, deleting
// the file and re-delivering seq 1 does nothing.
func TestShellLock_FloorSurvivesAFileDelete(t *testing.T) {
	sb := newShellBox(t, 3, false)
	l := sb.link
	if _, err := l.acceptShellLocks("bfl-read", []linkproto.SignedShellLock{shellLock(t, sb.teamPriv, "team-1", "bfl-read", 5, true)}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := l.acceptShellLocks("bfl-read", []linkproto.SignedShellLock{shellLock(t, sb.teamPriv, "team-1", "bfl-read", 6, false)}, 0); err != nil {
		t.Fatal(err)
	}
	// Someone deletes the file.
	_ = os.Remove(l.cfg.Store.shellLockPath())
	if changed, _ := l.acceptShellLocks("bfl-read", []linkproto.SignedShellLock{shellLock(t, sb.teamPriv, "team-1", "bfl-read", 5, true)}, 0); changed {
		t.Fatal("a seq below the floor was accepted after the file was deleted")
	}
	if locked, _ := l.shellLocked(); locked {
		t.Fatal("a replay re-locked after a delete")
	}
}
