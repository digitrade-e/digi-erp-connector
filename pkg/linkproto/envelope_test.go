package linkproto

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"testing"
	"time"
)

func audFixture() (ed25519.PrivateKey, Keyring) {
	priv := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{7}, 32))
	return priv, Keyring{{ID: "team-1", Epoch: 1, Pub: priv.Public().(ed25519.PublicKey)}}
}

func codeOf(err error) string {
	var r *Refusal
	if errors.As(err, &r) {
		return r.Code
	}
	return ""
}

// The bytes below were produced by v1.0.53 (before Aud existed). The Hub relay decodes strictly with that
// linkproto, so a request without an audience must serialize exactly as it did.
func TestAdminRequestWithoutAudSerializesAsBefore(t *testing.T) {
	priv, _ := audFixture()
	s, err := SignAdmin(priv, "team-1", AdminRequest{Op: OpBoxesList, Nonce: "AAAAAAAAAAAAAAAAAAAAAA==", IssuedAt: 1700000000, ExpiresAt: 1700000060, By: "ilya"}, []byte("{}"))
	if err != nil {
		t.Fatal(err)
	}
	const body = `{"v":1,"op":"boxes.list","bodySha256":"44136fa355b3678a1146ad16f7e8649e94fb4fc21fe77e8310c060f61caaff8a","nonce":"AAAAAAAAAAAAAAAAAAAAAA==","iat":1700000000,"exp":1700000060,"by":"ilya"}`
	const sig = "voDNywuBgFYv9R4EdWRxzu+BNrLnK2AG4dpWTbFqLX+5qlN1Uv64JLo3JkUcGSno0A6QB5d8004P4TWqe0+QBw=="
	if string(s.Body) != body {
		t.Fatalf("body changed:\n got %s\nwant %s", s.Body, body)
	}
	if s.Sig != sig {
		t.Fatalf("signature changed: %s", s.Sig)
	}
}

func signAud(t *testing.T, priv ed25519.PrivateKey, aud string, now time.Time) Signed {
	t.Helper()
	s, err := SignAdmin(priv, "team-1", AdminRequest{Op: OpBoxesList, Nonce: RandomNonce(16), IssuedAt: now.Unix(), ExpiresAt: now.Add(time.Minute).Unix(), Aud: aud}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestVerifyAdminForBindsTheAudience(t *testing.T) {
	priv, kr := audFixture()
	now := time.Now()
	const host = "l-abcd1234.relay.digitrade-admin.org"

	r, k, err := kr.VerifyAdminFor(signAud(t, priv, host, now), now, OpBoxesList, nil, 0, host)
	if err != nil || r.Aud != host || k.ID != "team-1" {
		t.Fatalf("matching audience: %+v %+v %v", r, k, err)
	}
	for name, c := range map[string]struct {
		signed Signed
		aud    string
		code   string
	}{
		"request without aud":    {signAud(t, priv, "", now), host, CodeAudienceRequired},
		"relay without its name": {signAud(t, priv, host, now), "", CodeAudienceRequired},
		"another relay":          {signAud(t, priv, "l-other000.relay.digitrade-admin.org", now), host, CodeWrongAudience},
	} {
		if _, _, err := kr.VerifyAdminFor(c.signed, now, OpBoxesList, nil, 0, c.aud); codeOf(err) != c.code {
			t.Errorf("%s: want %s, got %v", name, c.code, err)
		}
	}
}

func TestVerifyAdminRefusesAnAudience(t *testing.T) {
	priv, kr := audFixture()
	now := time.Now()
	if _, _, err := kr.VerifyAdmin(signAud(t, priv, "l-x.relay.digitrade-admin.org", now), now, OpBoxesList, nil, 0); codeOf(err) != CodeWrongAudience {
		t.Fatalf("want wrong_audience, got %v", err)
	}
	if _, _, err := kr.VerifyAdmin(signAud(t, priv, "", now), now, OpBoxesList, nil, 0); err != nil {
		t.Fatalf("no audience must still verify: %v", err)
	}
}
