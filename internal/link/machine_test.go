package link

import (
	"bytes"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/digitrade-e/digi-erp-connector/internal/config"
	"github.com/digitrade-e/digi-erp-connector/pkg/linkproto"
)

func testMachine(t *testing.T) Machine {
	return Machine{DataDir: t.TempDir(), InstallDir: t.TempDir(), Secrets: &memSecrets{},
		LoadDaemon: func() (config.Config, error) { c := config.Default(); c.APIListen = "[::]:8082"; return c, nil }}
}

// linkYaml is link.yaml's bytes, nil when the file does not exist.
func linkYaml(t *testing.T, m Machine) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(m.DataDir, "link.yaml"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return b
}

// noSecrets fails when the machine's secret store holds anything: a refused pair makes no key.
func noSecrets(t *testing.T, m Machine) {
	t.Helper()
	s := m.Secrets.(*memSecrets)
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.m) != 0 {
		t.Fatalf("the secret store holds %d entries: a refused pair made a key", len(s.m))
	}
}

// pairRefused checks err is a *PairRefusal with code, and returns it.
func pairRefused(t *testing.T, err error, code string) *PairRefusal {
	t.Helper()
	var r *PairRefusal
	if !errors.As(err, &r) {
		t.Fatalf("err = %v, want the refusal %s", err, code)
	}
	if r.Code != code {
		t.Fatalf("refused %s (%s), want %s", r.Code, r.Message, code)
	}
	return r
}

func TestPairStoresTheCodeAndShowsTheFingerprint(t *testing.T) {
	m := testMachine(t)
	p, err := m.Pair("abcde fghjk")
	if err != nil {
		t.Fatal(err)
	}
	st, _ := m.Store().LoadState()
	if st.PairCode != "ABCDE-FGHJK" {
		t.Fatalf("stored %q", st.PairCode)
	}
	k, _ := m.Keys()
	if k.Public().Fingerprint() != p.Fingerprint {
		t.Fatal("pair showed a fingerprint that is not the box's key")
	}
	if p.Relay != DefaultRelay || p.Replaced != "" {
		t.Fatalf("a bare code on a new server: %+v", p)
	}
	if b := linkYaml(t, m); bytes.Contains(b, []byte("relay:")) {
		t.Fatalf("a bare code wrote a relay line:\n%s", b)
	}
	_, err = m.Pair("ABCDE")
	if r := pairRefused(t, err, linkproto.CodeBadPairCode); r.Message != "that is not a pairing code: ten letters and digits, like ABCDE-FGHJK, "+
		"or ABCDE-FGHJK@<relay name> exactly as Digitrade sent it; nothing was stored" {
		t.Fatalf("a short code: %q", r.Message)
	}
	st.Box = "bfl-read"
	_ = m.Store().SaveState(st)
	_, err = m.Pair("ABCDE-FGHJK")
	if r := pairRefused(t, err, CodeAlreadyPaired); r.Message != "this server is already paired as bfl-read; remove link.yaml's box only on "+
		"Digitrade's request (a paired server moves to another relay only on Digitrade's signed command)" {
		t.Fatalf("a paired box: %q", r.Message)
	}
	k2, _ := m.Keys()
	if !k2.Public().Equal(k.Public()) {
		t.Fatal("the box's keys changed between calls")
	}
}

// Plan 103: CODE@<relay host> names the relay the code was made at.
func TestPairWithARelayNamesItInLinkYaml(t *testing.T) {
	const relay = "wss://l-groopy.relay.digitrade-admin.org/link"
	m := testMachine(t)
	p, err := m.Pair("abcde-fghjk@L-Groopy.relay.digitrade-admin.org")
	if err != nil {
		t.Fatal(err)
	}
	st, _ := m.Store().LoadState()
	if st.PairCode != "ABCDE-FGHJK" || st.Relay != relay {
		t.Fatalf("link.yaml: %+v", st)
	}
	if p.Relay != relay || p.Replaced != "" {
		t.Fatalf("pair said %+v", p)
	}
	if b := linkYaml(t, m); bytes.Contains(b, []byte("@")) {
		t.Fatalf("link.yaml holds the token, not the bare code:\n%s", b)
	}
	// the same relay written another way is not another relay: nothing was replaced, and the line is the relay's own
	st.Relay, st.PairCode = "wss://l-groopy.relay.digitrade-admin.org:443/link", ""
	_ = m.Store().SaveState(st)
	p, err = m.Pair("ABCDE-FGHJK@l-groopy.relay.digitrade-admin.org")
	if err != nil {
		t.Fatal(err)
	}
	if st, _ = m.Store().LoadState(); st.PairCode != "ABCDE-FGHJK" || st.Relay != relay || p.Relay != relay || p.Replaced != "" {
		t.Fatalf("the same relay again: link.yaml %+v, pair said %+v", st, p)
	}
}

func TestPairBareKeepsTheRelayInLinkYaml(t *testing.T) {
	const relay = "wss://l-groopy.relay.digitrade-admin.org/link"
	m := testMachine(t)
	_ = m.Store().SaveState(State{Relay: relay})
	p, err := m.Pair("ABCDE-FGHJK")
	if err != nil {
		t.Fatal(err)
	}
	st, _ := m.Store().LoadState()
	if st.Relay != relay || st.PairCode != "ABCDE-FGHJK" {
		t.Fatalf("link.yaml: %+v", st)
	}
	if p.Relay != relay || p.Replaced != "" {
		t.Fatalf("pair said %+v", p)
	}
}

func TestPairReplacesAnotherRelayOnAnUnpairedServer(t *testing.T) {
	const old, proxy = "wss://l-old.relay.digitrade-admin.org/link", "http://proxy.b4l.local:3128"
	m := testMachine(t)
	off := false
	_ = m.Store().SaveState(State{Relay: old, PairCode: "ZZZZZ-ZZZZZ", Admin: &off, AutoUpgrade: &off, Proxy: proxy})
	p, err := m.Pair("ABCDE-FGHJK@l-new.relay.digitrade-admin.org")
	if err != nil {
		t.Fatal(err)
	}
	st, _ := m.Store().LoadState()
	if st.Relay != "wss://l-new.relay.digitrade-admin.org/link" || st.PairCode != "ABCDE-FGHJK" {
		t.Fatalf("link.yaml: %+v", st)
	}
	if st.AdminOn() || st.AutoUpgradeOn() || st.Proxy != proxy || st.Box != "" {
		t.Fatalf("pair changed more than the relay and the code: %+v", st)
	}
	if p.Relay != st.Relay || p.Replaced != old {
		t.Fatalf("pair said %+v", p)
	}
}

// A paired server (or one that redeemed a code and waits for confirmation) moves only by the signed relay-move.
func TestPairRefusesAPairedServerAndWritesNothing(t *testing.T) {
	m := testMachine(t)
	_ = m.Store().SaveState(State{Box: "bfl-read", Relay: DefaultRelay})
	before := linkYaml(t, m)
	for _, token := range []string{"ABCDE-FGHJK@l-new.relay.digitrade-admin.org", "ABCDE-FGHJK"} {
		_, err := m.Pair(token)
		pairRefused(t, err, CodeAlreadyPaired)
		if after := linkYaml(t, m); !bytes.Equal(before, after) {
			t.Fatalf("%s: a refused pair rewrote link.yaml:\n%s", token, after)
		}
		noSecrets(t, m)
	}
}

func TestPairRefusesAWrongRelayAndWritesNothing(t *testing.T) {
	m := testMachine(t)
	_, err := m.Pair("ABCDE-FGHJK@evil.example")
	r := pairRefused(t, err, CodePairRelayRefused)
	if r.Message != "the relay named after the @ is not Digitrade's (link.digitrade-admin.org, or one name under relay.digitrade-admin.org): "+
		"copy the pairing code exactly as Digitrade sent it; nothing was stored" {
		t.Fatalf("a wrong relay: %q", r.Message)
	}
	// a token whose code part is no pairing code stops at the same place: before anything is read or made
	_, err = m.Pair("ABCDE@l-new.relay.digitrade-admin.org")
	pairRefused(t, err, linkproto.CodeBadPairCode)
	if b := linkYaml(t, m); b != nil {
		t.Fatalf("a refused pair wrote link.yaml:\n%s", b)
	}
	noSecrets(t, m)
}

// Ruling R5: the rewrite would drop a key this build does not know (a misspelt off switch), so nothing is stored.
func TestPairRefusesALinkYamlWithAKeyItDoesNotKnow(t *testing.T) {
	m := testMachine(t)
	before := []byte("Admin: false\n")
	if err := os.WriteFile(filepath.Join(m.DataDir, "link.yaml"), before, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{"ABCDE-FGHJK", "ABCDE-FGHJK@l-new.relay.digitrade-admin.org"} {
		_, err := m.Pair(token)
		r := pairRefused(t, err, codeStateUnreadable)
		if r.Message != "link.yaml names a key this build does not know: correct or remove that line, then pair again "+
			"(storing the code would rewrite the file without it); nothing was stored" {
			t.Fatalf("%s: %q", token, r.Message)
		}
		if after := linkYaml(t, m); !bytes.Equal(before, after) {
			t.Fatalf("%s: a refused pair rewrote link.yaml:\n%s", token, after)
		}
		noSecrets(t, m)
	}
}

func TestPairGivesTheReadErrorOfALinkYamlThatDoesNotParse(t *testing.T) {
	m := testMachine(t)
	before := []byte("relay: [\n")
	if err := os.WriteFile(filepath.Join(m.DataDir, "link.yaml"), before, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{"ABCDE-FGHJK", "ABCDE-FGHJK@l-new.relay.digitrade-admin.org"} {
		_, err := m.Pair(token)
		var r *PairRefusal
		if err == nil || errors.As(err, &r) || !strings.Contains(err.Error(), "link.yaml does not parse") {
			t.Fatalf("%s: err = %v, want the read error", token, err)
		}
		if after := linkYaml(t, m); !bytes.Equal(before, after) {
			t.Fatalf("%s: a failed pair rewrote link.yaml:\n%s", token, after)
		}
		noSecrets(t, m)
	}
}

// A relay line written by hand may carry a user and a password: what pair says back never does.
func TestPairNeverShowsTheCredentialsOfARelayLine(t *testing.T) {
	m := testMachine(t)
	_ = m.Store().SaveState(State{Relay: "wss://user:s3cret@relay.example/link"})
	p, err := m.Pair("ABCDE-FGHJK")
	if err != nil {
		t.Fatal(err)
	}
	if p.Relay != "wss://relay.example/link" || p.Replaced != "" {
		t.Fatalf("a bare code: %+v", p)
	}
	p, err = m.Pair("ABCDE-FGHJK@l-new.relay.digitrade-admin.org")
	if err != nil {
		t.Fatal(err)
	}
	if p.Relay != "wss://l-new.relay.digitrade-admin.org/link" || p.Replaced != "wss://relay.example/link" {
		t.Fatalf("a token: %+v", p)
	}
}

func TestConfigReachesTheDaemonOnLoopback(t *testing.T) {
	m := testMachine(t)
	cfg, err := m.Config()
	if err != nil {
		t.Fatal(err)
	}
	if ts := cfg.Daemon.Targets(); len(ts) != 1 || ts[0].Addr != "127.0.0.1:8082" || ts[0].TLS {
		t.Fatalf("targets %+v", ts)
	}
	for in, want := range map[string]string{"0.0.0.0:8083": "127.0.0.1:8083", "127.0.0.1:8080": "127.0.0.1:8080", "192.168.0.5:8082": "192.168.0.5:8082"} {
		if got := LocalAddr(in); got != want {
			t.Errorf("LocalAddr(%q) = %q", in, got)
		}
	}
}

func TestHTTPClientProxy(t *testing.T) {
	c, err := HTTPClient("http://proxy.b4l.local:3128")
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest(http.MethodGet, "https://link.digitrade-admin.org/link", nil)
	u, _ := c.Transport.(*http.Transport).Proxy(req)
	if u == nil || u.Host != "proxy.b4l.local:3128" {
		t.Fatalf("proxy %v", u)
	}
	if _, err := HTTPClient("not a url"); err == nil {
		t.Fatal("a bad proxy was accepted")
	}
}
