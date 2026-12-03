package link

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/digitrade-e/digi-erp-connector/internal/platform/atomicfile"
	"github.com/digitrade-e/digi-erp-connector/pkg/linkproto"
)

// A shell lock keeps the remote shell on for this box and lets only Digitrade turn it off (DIG-1760). The box holds
// at most one, the highest seq it has accepted, in link\shell-lock.json (the signed bytes, so the file verifies
// itself). Its seq floor lives in the secret store, so deleting the file cannot replay an older unlock.
//
// Enforcement is split: checkShell verifies the held lock's team-key signature before it honours it (authoritative).
// The `shell off` command refuses on the file's decoded Locked flag alone — the data directory admits only SYSTEM and
// the administrators, and a forged file could only keep the shell on, never silently off; the box's own run is always
// signature-gated.

func (s *Store) shellLockPath() string { return filepath.Join(s.Dir, "link", "shell-lock.json") }

// loadShellLockRaw reads link\shell-lock.json; absent is (zero, false, nil).
func (s *Store) loadShellLockRaw() (linkproto.SignedShellLock, bool, error) {
	b, err := os.ReadFile(s.shellLockPath())
	if errors.Is(err, os.ErrNotExist) {
		return linkproto.SignedShellLock{}, false, nil
	}
	if err != nil {
		return linkproto.SignedShellLock{}, false, err
	}
	var sl linkproto.SignedShellLock
	if err := json.Unmarshal(b, &sl); err != nil {
		return linkproto.SignedShellLock{}, false, fmt.Errorf("link\\shell-lock.json does not parse: %w", err)
	}
	return sl, true, nil
}

// saveShellLock writes link\shell-lock.json (the signed bytes).
func (s *Store) saveShellLock(sl linkproto.SignedShellLock) error {
	b, err := json.Marshal(sl)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.shellLockPath()), 0o700); err != nil {
		return err
	}
	return atomicfile.Write(s.shellLockPath(), b, 0o600)
}

// shellLockFloor reads the highest shell-lock seq ever accepted; 0 when none, an error when it cannot be read (the
// caller fails closed on accepting, never on enforcing an already-held lock).
func (s *Store) shellLockFloor() (int64, error) {
	if s.Secrets == nil {
		return 0, errors.New("no secrets store for the shell-lock floor")
	}
	b, err := s.Secrets.Get(secretShellLockFloor)
	if errors.Is(err, ErrNoSecret) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	var seq int64
	if err := json.Unmarshal(b, &seq); err != nil {
		return 0, fmt.Errorf("the shell-lock floor does not parse: %w", err)
	}
	return seq, nil
}

func (s *Store) raiseShellLockFloor(seq int64) error {
	b, _ := json.Marshal(seq)
	return s.Secrets.Set(secretShellLockFloor, b)
}

// ShellLockedLocally reports whether link\shell-lock.json decodes to a Locked lock for box. It does not verify the
// signature (checkShell does): `shell off` uses it to refuse, where erring toward "locked" is safe.
func (s *Store) ShellLockedLocally(box string) bool {
	sl, present, err := s.loadShellLockRaw()
	if !present || err != nil {
		return false
	}
	var l linkproto.ShellLock
	if json.Unmarshal(sl.Lock, &l) != nil {
		return false
	}
	return l.Locked && l.Names(box)
}

// shellLocked reports whether this box holds a valid, team-key-signed lock with Locked true: checkShell's
// authoritative read. A file that does not verify, names another box or is below the seq floor is not a lock.
func (l *Link) shellLocked() (locked bool, lock linkproto.ShellLock) {
	st, err := l.cfg.Store.LoadState()
	if err != nil || st.Box == "" {
		return false, linkproto.ShellLock{}
	}
	sl, present, err := l.cfg.Store.loadShellLockRaw()
	if !present || err != nil {
		return false, linkproto.ShellLock{}
	}
	minEpoch, err := l.cfg.Store.MinEpochStrict(CompiledMinEpoch)
	if err != nil {
		return false, linkproto.ShellLock{}
	}
	got, _, err := l.cfg.Team.VerifySignedShellLock(sl, minEpoch)
	if err != nil || !got.Names(st.Box) {
		return false, linkproto.ShellLock{}
	}
	floor, err := l.cfg.Store.shellLockFloor()
	if err != nil || got.Seq < floor {
		return false, linkproto.ShellLock{}
	}
	return got.Locked, got
}

// acceptShellLocks takes the highest-seq valid lock a delivery names for box, above the seq floor, and writes it.
// changed says the held lock changed. It never lowers the floor; a stale or equal seq is ignored.
func (l *Link) acceptShellLocks(box string, locks []linkproto.SignedShellLock, minEpoch int) (changed bool, err error) {
	if len(locks) == 0 {
		return false, nil
	}
	valid := shellLocksForBoxRaw(locks, box, l.cfg.Team, minEpoch)
	if len(valid) == 0 {
		return false, nil
	}
	top := valid[len(valid)-1] // highest seq
	floor, err := l.cfg.Store.shellLockFloor()
	if err != nil {
		return false, err
	}
	if top.lock.Seq <= floor {
		return false, nil
	}
	if err := l.cfg.Store.saveShellLock(top.signed); err != nil {
		return false, err
	}
	if err := l.cfg.Store.raiseShellLockFloor(top.lock.Seq); err != nil {
		return false, err
	}
	return true, nil
}

type verifiedLock struct {
	signed linkproto.SignedShellLock
	lock   linkproto.ShellLock
}

// shellLocksForBoxRaw verifies each lock, keeps those naming box, sorted by seq ascending.
func shellLocksForBoxRaw(locks []linkproto.SignedShellLock, box string, keys linkproto.Keyring, minEpoch int) []verifiedLock {
	var out []verifiedLock
	for _, s := range locks {
		got, _, err := keys.VerifySignedShellLock(s, minEpoch)
		if err == nil && got.Names(box) {
			out = append(out, verifiedLock{signed: s, lock: got})
		}
	}
	for i := 1; i < len(out); i++ { // insertion sort by seq (few items)
		for j := i; j > 0 && out[j-1].lock.Seq > out[j].lock.Seq; j-- {
			out[j-1], out[j] = out[j], out[j-1]
		}
	}
	return out
}
