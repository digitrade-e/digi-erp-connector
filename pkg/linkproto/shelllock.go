package linkproto

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
	"time"
)

// A shell lock keeps the remote shell on for one box and lets only Digitrade turn it off (DIG-1760, the owner's
// decision 2026-12-03). It rides the same signed policy channel as an upgrade policy but is a separate object with its
// own signing domain and its own box store, so the two never share a seq floor (an upgrade hold and a shell lock for
// one box must both stand). It is per box only: no "all" scope — a mistake cannot reach every client at once.
//
// While a box holds a lock with Locked true, its link runs the shell whatever link\shell.yaml says (even off, even on
// a domain controller), and `shell off` on the server is refused. Digitrade turns it off with a higher-seq lock whose
// Locked is false. A lock has no expiry: it must outlast clocks and reboots; ordering and replay are the seq alone,
// floored in the box's secret store so deleting the file cannot reset it.

const (
	// PolicyKindShellLock is a shell lock's kind.
	PolicyKindShellLock = "shell-lock"
	// domainShellLock separates a shell lock's signature from a policy's and a report's: a signature over one never
	// verifies as another.
	domainShellLock = "digi-link-shell-v1\x00"
	// MaxDeliveredShellLocks bounds a delivery's shell locks (a box has one; a delivery may name a few by mistake).
	MaxDeliveredShellLocks = 8
)

// ShellLock is what a signed shell lock carries.
type ShellLock struct {
	V        int       `json:"v"`
	Kind     string    `json:"kind"`
	Box      string    `json:"box"` // the one box it names; the box refuses another id
	Seq      int64     `json:"seq"` // monotonic per box (1..2^63-1); a higher seq replaces, the same or lower is stale
	Locked   bool      `json:"locked"`
	IssuedAt time.Time `json:"issuedAt"` // for the record only; never judged against a clock (a lock has no expiry)
	By       string    `json:"by"`       // who set it, as digi-mcp knows them
}

// SignedShellLock is a shell lock as it travels and is stored: Lock is the exact bytes signed, Sig the team key's
// Ed25519 signature over them, domain-separated.
type SignedShellLock struct {
	Lock  []byte `json:"lock"`
	KeyID string `json:"keyId"`
	Sig   string `json:"sig"`
}

func (l ShellLock) check() error {
	switch {
	case l.V != Version:
		return refuse(CodeVersion)
	case l.Kind != PolicyKindShellLock:
		return policyRefusal(CodeMalformed, `kind is not "`+PolicyKindShellLock+`"`)
	case !ValidBoxID(l.Box):
		return policyRefusal(CodeMalformed, "box is not a box id")
	case l.Seq < 1:
		return policyRefusal(CodeMalformed, "seq is below 1")
	}
	return nil
}

// Names reports whether the lock is for box.
func (l ShellLock) Names(box string) bool { return l.Box == box }

// SignShellLock signs l with a team key (digi-mcp's side). It sets v and kind, puts the time in UTC whole seconds, and
// refuses a lock a box would refuse for its shape.
func SignShellLock(priv ed25519.PrivateKey, keyID string, l ShellLock) (SignedShellLock, error) {
	if len(priv) != ed25519.PrivateKeySize {
		return SignedShellLock{}, errors.New("linkproto: not an Ed25519 private key")
	}
	l.V = Version
	if l.Kind == "" {
		l.Kind = PolicyKindShellLock
	}
	l.IssuedAt = l.IssuedAt.UTC().Truncate(time.Second)
	if err := l.check(); err != nil {
		return SignedShellLock{}, err
	}
	b, err := json.Marshal(l)
	if err != nil {
		return SignedShellLock{}, err
	}
	sig := ed25519.Sign(priv, append([]byte(domainShellLock), b...))
	return SignedShellLock{Lock: b, KeyID: keyID, Sig: base64.StdEncoding.EncodeToString(sig)}, nil
}

// VerifySignedShellLock checks a signed shell lock: a trusted key at or above minEpoch, the signature over the exact
// bytes, the canonical encoding, then the shape. It does not judge the scope against a box (Names) — that is the box's.
func (kr Keyring) VerifySignedShellLock(s SignedShellLock, minEpoch int) (ShellLock, TeamKey, error) {
	if len(s.Lock) == 0 || len(s.Lock) > maxPolicyBytes {
		return ShellLock{}, TeamKey{}, refuse(CodeMalformed)
	}
	k, err := kr.verify(Signed{Key: s.KeyID, Body: s.Lock, Sig: s.Sig}, domainShellLock, minEpoch)
	if err != nil {
		return ShellLock{}, TeamKey{}, err
	}
	var head struct {
		V int `json:"v"`
	}
	if json.Unmarshal(s.Lock, &head) != nil {
		return ShellLock{}, TeamKey{}, refuse(CodeMalformed)
	}
	if head.V != Version {
		return ShellLock{}, TeamKey{}, refuse(CodeVersion)
	}
	var l ShellLock
	if err := strictUnmarshal(s.Lock, &l); err != nil {
		return ShellLock{}, TeamKey{}, err
	}
	if again, err := json.Marshal(l); err != nil || !bytes.Equal(again, s.Lock) {
		return ShellLock{}, TeamKey{}, policyRefusal(CodeMalformed, "the shell lock is not in its canonical encoding")
	}
	if err := l.check(); err != nil {
		return ShellLock{}, TeamKey{}, err
	}
	return l, k, nil
}

// VerifyShellLock is VerifySignedShellLock with any key of keys, whatever its epoch (digi-mcp's and the relay's check;
// a box passes its epoch floor).
func VerifyShellLock(s SignedShellLock, keys Keyring) (ShellLock, error) {
	l, _, err := keys.VerifySignedShellLock(s, 0)
	return l, err
}

// shellLocksForBox keeps the valid locks a delivery names for box, by seq ascending; the highest is the box's.
func shellLocksForBox(locks []SignedShellLock, box string, keys Keyring, minEpoch int) []ShellLock {
	var out []ShellLock
	for _, s := range locks {
		l, _, err := keys.VerifySignedShellLock(s, minEpoch)
		if err == nil && l.Names(box) {
			out = append(out, l)
		}
	}
	slices.SortFunc(out, func(a, b ShellLock) int { return int(a.Seq - b.Seq) })
	return out
}
