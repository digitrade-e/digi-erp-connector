package link

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/hashicorp/yamux"

	"github.com/digitrade-e/digi-erp-connector/pkg/linkproto"
)

// --- test doubles ------------------------------------------------------------------------------------------------

type memSecrets struct {
	mu sync.Mutex
	m  map[string][]byte
}

func (s *memSecrets) Get(k string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.m[k]
	if !ok {
		return nil, ErrNoSecret
	}
	return append([]byte(nil), v...), nil
}

func (s *memSecrets) Set(k string, v []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m == nil {
		s.m = map[string][]byte{}
	}
	s.m[k] = append([]byte(nil), v...)
	return nil
}

type testLog struct {
	mu    sync.Mutex
	lines []string
}

func (l *testLog) add(s string)  { l.mu.Lock(); l.lines = append(l.lines, s); l.mu.Unlock() }
func (l *testLog) Info(m string) { l.add("INFO " + m) }
func (l *testLog) Warn(m string) { l.add("WARN " + m) }
func (l *testLog) Error(m string, err error) {
	l.add(fmt.Sprintf("ERROR %s: %v", m, err))
}
func (l *testLog) has(sub string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, s := range l.lines {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

type fakeRunner struct {
	mu    sync.Mutex
	calls [][]string
	stdin [][]byte
}

func (r *fakeRunner) Run(_ context.Context, argv []string, stdin []byte, _ int) ([]byte, int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, argv)
	r.stdin = append(r.stdin, stdin)
	return []byte(`{"command":"` + argv[0] + `","ok":true}`), 0, nil
}

func (r *fakeRunner) count() int { r.mu.Lock(); defer r.mu.Unlock(); return len(r.calls) }

// --- a fake relay that speaks the protocol ------------------------------------------------------------------------

type relayConn struct {
	box   string
	epoch int64
	sess  *yamux.Session
	ctl   net.Conn
	// goAway is closed when the box sends this connection a GOAWAY, at goAwayAt (unix ns): seen on the wire
	// (yamuxSniffer), not inferred.
	goAway   chan struct{}
	goAwayAt atomic.Int64
}

type fakeRelay struct {
	t         *testing.T
	srv       *httptest.Server
	name      string // the public name a TLS stand-in answers for (commands_relay_test.go); "" = its address
	mu        sync.Mutex
	codes     map[string]string // normalized pair code → box id
	hold      chan struct{}     // when set, a handshake waits until it is closed
	pending   map[string]linkproto.BoxPublic
	confirmed map[string]linkproto.BoxPublic
	conns     chan *relayConn
	hellos    atomic.Int64
	reqs      atomic.Int64 // every HTTP request, the preflight's included
	current   atomic.Bool  // what a liveness answer says
	answer    atomic.Bool  // whether liveness is answered at all
	currentAt atomic.Int64 // when it first answered current:true (unix ns)
}

func newRelay(t *testing.T) *fakeRelay {
	r := makeRelay(t)
	r.srv = httptest.NewServer(http.HandlerFunc(r.handle))
	t.Cleanup(r.srv.Close)
	return r
}

func makeRelay(t *testing.T) *fakeRelay {
	r := &fakeRelay{t: t, codes: map[string]string{}, pending: map[string]linkproto.BoxPublic{},
		confirmed: map[string]linkproto.BoxPublic{}, conns: make(chan *relayConn, 16)}
	r.current.Store(true)
	r.answer.Store(true)
	return r
}

func (r *fakeRelay) url() string {
	if r.name != "" {
		return "wss://" + r.name + "/link"
	}
	return "ws" + strings.TrimPrefix(r.srv.URL, "http") + "/link"
}

func (r *fakeRelay) handle(w http.ResponseWriter, req *http.Request) {
	r.reqs.Add(1)
	if req.URL.Path == "/healthz" { // what the preflight asks first, like connector-link
		_, _ = w.Write([]byte("ok"))
		return
	}
	c, err := websocket.Accept(w, req, nil)
	if err != nil {
		return
	}
	r.mu.Lock()
	hold := r.hold
	r.mu.Unlock()
	if hold != nil {
		<-hold
	}
	ctx := context.Background()
	ch, _ := linkproto.NewChallenge(rand.Reader, "relay-1")
	_ = wsjson.Write(ctx, c, ch)
	var h linkproto.Hello
	if err := wsjson.Read(ctx, c, &h); err != nil {
		return
	}
	r.hellos.Add(1)
	pub, err := linkproto.VerifyHello(h, ch)
	welcome := func(w linkproto.Welcome) { w.V, w.Relay = linkproto.Version, "relay-1"; _ = wsjson.Write(ctx, c, w) }
	if err != nil {
		welcome(linkproto.Welcome{Code: err.(*linkproto.Refusal).Code})
		_ = c.CloseNow()
		return
	}
	r.mu.Lock()
	if h.PairCode != "" {
		n, _ := linkproto.NormalizePairCode(h.PairCode)
		id, ok := r.codes[n]
		delete(r.codes, n)
		if ok {
			r.pending[id] = pub
		}
		r.mu.Unlock()
		if !ok {
			welcome(linkproto.Welcome{Code: linkproto.CodePairExpired})
		} else {
			welcome(linkproto.Welcome{Code: linkproto.CodePending, Box: id})
		}
		_ = c.CloseNow()
		return
	}
	known, ok := r.confirmed[h.Box]
	_, isPending := r.pending[h.Box]
	r.mu.Unlock()
	switch {
	case isPending && !ok:
		welcome(linkproto.Welcome{Code: linkproto.CodePending, Box: h.Box})
		_ = c.CloseNow()
		return
	case !ok:
		welcome(linkproto.Welcome{Code: linkproto.CodeBoxUnknown})
		_ = c.CloseNow()
		return
	case !known.Equal(pub):
		welcome(linkproto.Welcome{Code: linkproto.CodeBoxKeyChanged})
		_ = c.CloseNow()
		return
	}
	epoch := time.Now().UnixNano()
	welcome(linkproto.Welcome{OK: true, Box: h.Box, Epoch: epoch})
	c.SetReadLimit(8 << 20)
	rc := &relayConn{box: h.Box, epoch: epoch, goAway: make(chan struct{})}
	var once sync.Once
	sniff := &yamuxSniffer{Conn: websocket.NetConn(context.Background(), c, websocket.MessageBinary), goAway: func() {
		once.Do(func() { rc.goAwayAt.Store(time.Now().UnixNano()); close(rc.goAway) })
	}}
	sess, err := yamux.Client(sniff, YamuxConfig())
	if err != nil {
		return
	}
	ctl, err := sess.AcceptStream()
	if err != nil {
		return
	}
	var kind [1]byte
	if _, err := io.ReadFull(ctl, kind[:]); err != nil || kind[0] != linkproto.StreamControl {
		r.t.Errorf("the box's first stream is not its control stream")
		return
	}
	rc.sess, rc.ctl = sess, ctl
	go func() {
		for {
			var m linkproto.Control
			if err := linkproto.ReadJSONFrame(ctl, linkproto.MaxControlFrame, &m); err != nil {
				return
			}
			if m.T == linkproto.CtlLiveQuery && r.answer.Load() {
				cur := r.current.Load()
				if cur {
					r.currentAt.CompareAndSwap(0, time.Now().UnixNano())
				}
				_ = linkproto.WriteJSONFrame(ctl, linkproto.Control{T: linkproto.CtlLive, Epoch: m.Epoch, Current: &cur})
			}
		}
	}()
	r.conns <- rc
	<-sess.CloseChan()
}

// yamuxSniffer passes a box's bytes to the relay's yamux session unchanged and calls goAway at each GOAWAY frame in
// them (yamux's 12-byte header: version, type, flags, stream id, length; type 3 is GOAWAY, and only a data frame, type
// 0, carries length bytes after its header).
type yamuxSniffer struct {
	net.Conn
	goAway func()
	hdr    [12]byte
	n      int    // header bytes read so far
	skip   uint32 // a data frame's bytes still to pass
}

func (s *yamuxSniffer) Read(p []byte) (int, error) {
	n, err := s.Conn.Read(p)
	for b := p[:n]; len(b) > 0; {
		if s.skip > 0 {
			k := min(uint32(len(b)), s.skip)
			s.skip -= k
			b = b[k:]
			continue
		}
		k := copy(s.hdr[s.n:], b)
		s.n += k
		b = b[k:]
		if s.n < len(s.hdr) {
			continue
		}
		s.n = 0
		switch s.hdr[1] {
		case 0:
			s.skip = uint32(s.hdr[8])<<24 | uint32(s.hdr[9])<<16 | uint32(s.hdr[10])<<8 | uint32(s.hdr[11])
		case 3:
			s.goAway()
		}
	}
	return n, err
}

func (r *fakeRelay) confirm(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.confirmed[id] = r.pending[id]
	delete(r.pending, id)
}

func (r *fakeRelay) next(t *testing.T) *relayConn {
	t.Helper()
	select {
	case c := <-r.conns:
		return c
	case <-time.After(5 * time.Second):
		t.Fatal("the box did not connect")
	}
	return nil
}

// --- the box under test -------------------------------------------------------------------------------------------

type box struct {
	link   *Link
	store  *Store
	keys   linkproto.BoxKeys
	runner *fakeRunner
	log    *testLog
	cancel context.CancelFunc
	done   chan struct{}
}

func startBox(t *testing.T, r *fakeRelay, st State, team linkproto.Keyring, api string, tune func(*Config)) *box {
	t.Helper()
	store := &Store{Dir: t.TempDir(), Secrets: &memSecrets{}}
	keys, _, err := store.Keys(func() (linkproto.BoxKeys, error) { return linkproto.NewBoxKeys(rand.Reader) })
	if err != nil {
		t.Fatal(err)
	}
	st.Relay = r.url()
	if err := store.SaveState(st); err != nil {
		t.Fatal(err)
	}
	return startBoxOn(t, store, keys, team, api, tune)
}

// startBoxOn starts a link on a store the test prepared: its link.yaml and its keys.
func startBoxOn(t *testing.T, store *Store, keys linkproto.BoxKeys, team linkproto.Keyring, api string, tune func(*Config)) *box {
	t.Helper()
	b := &box{store: store, keys: keys, runner: &fakeRunner{}, log: &testLog{}, done: make(chan struct{})}
	cfg := Config{Store: store, Keys: keys, Team: team, Build: "test", Host: "SQLSRV", Domain: "b4l.local", DomainRole: 3,
		APIAddr: api, Runner: b.runner, InstallDir: t.TempDir(), Log: b.log, PendingRetry: 50 * time.Millisecond,
		RotateEvery: time.Hour, LiveEvery: time.Hour}
	if tune != nil {
		tune(&cfg)
	}
	b.link = New(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	b.cancel = cancel
	go func() { _ = b.link.Run(ctx); close(b.done) }()
	t.Cleanup(func() { cancel(); <-b.done })
	return b
}

// pairedBox makes a box already confirmed at the relay as id.
func pairedBox(t *testing.T, r *fakeRelay, id string, team linkproto.Keyring, api string, tune func(*Config)) (*box, *relayConn) {
	t.Helper()
	code := "ABCDE-FGHJK"
	n, _ := linkproto.NormalizePairCode(code)
	r.mu.Lock()
	r.codes[n] = id
	r.mu.Unlock()
	b := startBox(t, r, State{PairCode: code}, team, api, tune)
	deadline := time.Now().Add(5 * time.Second)
	for {
		st, _ := b.store.LoadState()
		if st.Box == id {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the pairing code was never redeemed")
		}
		time.Sleep(10 * time.Millisecond)
	}
	r.confirm(id)
	return b, r.next(t)
}

func team(t *testing.T, epoch int) (ed25519.PrivateKey, linkproto.Keyring) {
	t.Helper()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	return priv, linkproto.Keyring{{ID: fmt.Sprintf("team-%d", epoch), Epoch: epoch, Pub: pub}}
}

// send runs one command over a fresh command stream and returns stdout and the verified answer.
func send(t *testing.T, rc *relayConn, signed []byte, stdin []byte) ([]byte, linkproto.SignedAnswer) {
	t.Helper()
	st, err := rc.sess.OpenStream()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	_, _ = st.Write([]byte{linkproto.StreamCommand})
	_ = linkproto.WriteFrame(st, signed)
	_ = linkproto.WriteFrame(st, stdin)
	_ = st.SetReadDeadline(time.Now().Add(5 * time.Second))
	stdout, err := linkproto.ReadFrame(st, linkproto.MaxPayload)
	if err != nil {
		t.Fatalf("no stdout frame: %v", err)
	}
	raw, err := linkproto.ReadFrame(st, linkproto.MaxControlFrame)
	if err != nil {
		t.Fatalf("no answer frame: %v", err)
	}
	var sa linkproto.SignedAnswer
	_ = json.Unmarshal(raw, &sa)
	return stdout, sa
}

func envelope(priv ed25519.PrivateKey, keyID, box, command string, args []string, stdin []byte, now time.Time) ([]byte, linkproto.Envelope) {
	e := linkproto.Envelope{Box: box, Command: command, Args: args, StdinSHA256: linkproto.SHA256Hex(stdin),
		Nonce: linkproto.RandomNonce(16), IssuedAt: now.Unix(), ExpiresAt: now.Add(4 * time.Minute).Unix(), By: "ilya"}
	s, _ := linkproto.SignEnvelope(priv, keyID, e)
	raw, _ := json.Marshal(s)
	return raw, e
}

// --- the tests ----------------------------------------------------------------------------------------------------

func TestPairingSavesTheBoxAndWaitsForConfirmation(t *testing.T) {
	r := newRelay(t)
	_, kr := team(t, 1)
	b, rc := pairedBox(t, r, "bfl-read", kr, "127.0.0.1:1", nil)
	st, _ := b.store.LoadState()
	if st.PairCode != "" {
		t.Fatal("the pairing code stayed in link.yaml after it was redeemed")
	}
	if rc.box != "bfl-read" {
		t.Fatalf("connected as %q", rc.box)
	}
	if !b.log.has(b.keys.Public().Fingerprint()) {
		t.Fatal("the fingerprint a human compares was never logged")
	}
}

func TestADataStreamReachesTheLocalAPI(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		_, _ = fmt.Fprintf(w, "pong %s %s", req.URL.Path, req.Header.Get("Authorization"))
	}))
	defer api.Close()
	r := newRelay(t)
	_, kr := team(t, 1)
	_, rc := pairedBox(t, r, "bfl-read", kr, api.Listener.Addr().String(), nil)

	st, err := rc.sess.OpenStream()
	if err != nil {
		t.Fatal(err)
	}
	_, _ = st.Write([]byte{linkproto.StreamData})
	_, _ = st.Write([]byte("GET /api/ping HTTP/1.1\r\nHost: 127.0.0.1\r\nAuthorization: Bearer x\r\nConnection: close\r\n\r\n"))
	resp, err := http.ReadResponse(bufio.NewReader(st), nil)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "pong /api/ping Bearer x" {
		t.Fatalf("got %q", body)
	}
}

func TestACommandRunsProvisionAndTheAnswerIsSigned(t *testing.T) {
	r := newRelay(t)
	priv, kr := team(t, 1)
	b, rc := pairedBox(t, r, "bfl-read", kr, "127.0.0.1:1", nil)
	stdin := []byte(`{"db":{"user":"sa"}}`)
	raw, e := envelope(priv, "team-1", "bfl-read", "discover", nil, stdin, time.Now())
	stdout, sa := send(t, rc, raw, stdin)
	a, err := linkproto.VerifyAnswer(b.keys.Public(), sa, "bfl-read", e.Nonce, digestOf(raw), stdout)
	if err != nil {
		t.Fatalf("the answer does not verify with the box's key: %v", err)
	}
	if a.Refusal != "" || a.Exit != 0 {
		t.Fatalf("answer %+v", a)
	}
	if b.runner.count() != 1 || strings.Join(b.runner.calls[0], " ") != "discover --spec -" || !bytes.Equal(b.runner.stdin[0], stdin) {
		t.Fatalf("provision ran %v with %q", b.runner.calls, b.runner.stdin)
	}
	if !b.log.has(`command "discover"`) {
		t.Fatal("the command was not logged")
	}
}

func TestCommandRefusals(t *testing.T) {
	r := newRelay(t)
	priv, kr := team(t, 1)
	other, _ := team(t, 1)
	b, rc := pairedBox(t, r, "bfl-read", kr, "127.0.0.1:1", nil)
	now := time.Now()
	stdin := []byte(`{}`)
	replayRaw, _ := envelope(priv, "team-1", "bfl-read", "verify", nil, stdin, now)
	send(t, rc, replayRaw, stdin) // spends the nonce
	before := b.runner.count()

	cases := []struct {
		name   string
		raw    func() []byte
		stdin  []byte
		wanted string
	}{
		{"a key this release does not trust", func() []byte { x, _ := envelope(other, "team-9", "bfl-read", "verify", nil, stdin, now); return x }, stdin, linkproto.CodeKeyUnknown},
		{"forged with another key under our key's id", func() []byte { x, _ := envelope(other, "team-1", "bfl-read", "verify", nil, stdin, now); return x }, stdin, linkproto.CodeBadSignature},
		{"another box's envelope", func() []byte { x, _ := envelope(priv, "team-1", "bfl-write", "verify", nil, stdin, now); return x }, stdin, linkproto.CodeWrongBox},
		{"expired", func() []byte {
			x, _ := envelope(priv, "team-1", "bfl-read", "verify", nil, stdin, now.Add(-10*time.Minute))
			return x
		}, stdin, linkproto.CodeExpired},
		{"a replay", func() []byte { return replayRaw }, stdin, linkproto.CodeReplay},
		{"a command outside the fixed set", func() []byte { x, _ := envelope(priv, "team-1", "bfl-read", "powershell", nil, stdin, now); return x }, stdin, linkproto.CodeCommandUnknown},
		{"arguments a fixed command takes none of", func() []byte {
			x, _ := envelope(priv, "team-1", "bfl-read", "discover", []string{"--spec", "C:\\x"}, stdin, now)
			return x
		}, stdin, linkproto.CodeMalformed},
		{"restore with a change-set that is not one", func() []byte {
			x, _ := envelope(priv, "team-1", "bfl-read", "restore", []string{"x & calc"}, stdin, now)
			return x
		}, stdin, linkproto.CodeMalformed},
		{"a changed stdin", func() []byte { x, _ := envelope(priv, "team-1", "bfl-read", "verify", nil, stdin, now); return x }, []byte(`{"other":1}`), linkproto.CodeBodyMismatch},
		{"not JSON", func() []byte { return []byte("nope") }, stdin, linkproto.CodeMalformed},
	}
	// before the signature verified, an answer names no nonce and no envelope: it says nothing about a command
	unbound := map[string]bool{linkproto.CodeKeyUnknown: true, linkproto.CodeBadSignature: true, linkproto.CodeWrongBox: true,
		linkproto.CodeExpired: true, linkproto.CodeMalformed + " (not JSON)": true}
	for _, c := range cases {
		raw := c.raw()
		stdout, sa := send(t, rc, raw, c.stdin)
		var a linkproto.Answer
		_ = json.Unmarshal(sa.Body, &a)
		if a.Refusal != c.wanted {
			t.Errorf("%s: refusal %q, want %q", c.name, a.Refusal, c.wanted)
		}
		key := c.wanted
		if c.name == "not JSON" {
			key += " (not JSON)"
		}
		if bound := a.Nonce != "" || a.Env != ""; bound == unbound[key] {
			t.Errorf("%s: nonce %q env %q — bound %v, want %v", c.name, a.Nonce, a.Env, bound, !unbound[key])
		}
		if !unbound[key] && a.Env != digestOf(raw) {
			t.Errorf("%s: the answer is bound to another envelope", c.name)
		}
		if len(stdout) != 0 {
			t.Errorf("%s: stdout %q from a refused command", c.name, stdout)
		}
	}
	if n := b.runner.count(); n != before {
		t.Fatalf("provision ran %d more times for refused envelopes", n-before)
	}
}

func TestTheClientsOffSwitch(t *testing.T) {
	r := newRelay(t)
	priv, kr := team(t, 1)
	b, rc := pairedBox(t, r, "bfl-read", kr, "127.0.0.1:1", nil)
	st, _ := b.store.LoadState()
	off := false
	st.Admin = &off
	_ = b.store.SaveState(st)
	stdin := []byte(`{}`)
	raw, _ := envelope(priv, "team-1", "bfl-read", "verify", nil, stdin, time.Now())
	_, sa := send(t, rc, raw, stdin)
	var a linkproto.Answer
	_ = json.Unmarshal(sa.Body, &a)
	if a.Refusal != "admin_off" || b.runner.count() != 0 {
		t.Fatalf("admin: false did not stop a command: %+v, %d runs", a, b.runner.count())
	}
}

func TestARetiredKeyStaysRetired(t *testing.T) {
	r := newRelay(t)
	priv1, kr1 := team(t, 1)
	priv2, kr2 := team(t, 2)
	kr := append(kr1, kr2...)
	b, rc := pairedBox(t, r, "bfl-read", kr, "127.0.0.1:1", nil)
	stdin := []byte(`{}`)
	raw, _ := envelope(priv2, "team-2", "bfl-read", "verify", nil, stdin, time.Now())
	if _, sa := send(t, rc, raw, stdin); answerOf(sa).Refusal != "" {
		t.Fatalf("epoch 2: %+v", answerOf(sa))
	}
	raw, _ = envelope(priv1, "team-1", "bfl-read", "verify", nil, stdin, time.Now())
	if _, sa := send(t, rc, raw, stdin); answerOf(sa).Refusal != linkproto.CodeKeyRevoked {
		t.Fatalf("an epoch-1 key after epoch 2 was seen: %+v", answerOf(sa))
	}
	if b.store.MinEpoch(CompiledMinEpoch) != 2 {
		t.Fatal("the highest epoch seen was not recorded")
	}
}

func TestASealedSecretIsOpenedOnTheBoxOnly(t *testing.T) {
	r := newRelay(t)
	priv, kr := team(t, 1)
	b, rc := pairedBox(t, r, "bfl-read", kr, "127.0.0.1:1", nil)
	plain := []byte(`{"db":{"user":"sa","password":"correct horse"}}`)
	sealed, err := linkproto.Seal(b.keys.Public().Seal, plain)
	if err != nil {
		t.Fatal(err)
	}
	e := linkproto.Envelope{Box: "bfl-read", Command: "apply", StdinSHA256: linkproto.SHA256Hex(sealed), Sealed: true,
		Nonce: linkproto.RandomNonce(16), IssuedAt: time.Now().Unix(), ExpiresAt: time.Now().Add(time.Minute).Unix()}
	s, _ := linkproto.SignEnvelope(priv, "team-1", e)
	raw, _ := json.Marshal(s)
	_, sa := send(t, rc, raw, sealed)
	if a := answerOf(sa); a.Refusal != "" {
		t.Fatalf("refused: %+v", a)
	}
	if !bytes.Equal(b.runner.stdin[0], plain) {
		t.Fatal("provision did not get the opened secret")
	}
	if b.log.has("correct horse") {
		t.Fatal("the secret reached the log")
	}
}

func TestHashesAreAnsweredByTheLink(t *testing.T) {
	r := newRelay(t)
	priv, kr := team(t, 1)
	install := t.TempDir()
	_ = os.WriteFile(filepath.Join(install, "digi-erp-connectord.exe"), []byte("daemon"), 0o600)
	b, rc := pairedBox(t, r, "bfl-read", kr, "127.0.0.1:1", func(c *Config) { c.InstallDir = install })
	raw, _ := envelope(priv, "team-1", "bfl-read", CommandHashes, nil, nil, time.Now())
	stdout, sa := send(t, rc, raw, nil)
	if answerOf(sa).Refusal != "" || b.runner.count() != 0 {
		t.Fatalf("hashes: %+v, %d provision runs", answerOf(sa), b.runner.count())
	}
	if !strings.Contains(string(stdout), linkproto.SHA256Hex([]byte("daemon"))) {
		t.Fatalf("hashes: %s", stdout)
	}
}

func TestGoAwayMovesToANewConnectionFirst(t *testing.T) {
	r := newRelay(t)
	_, kr := team(t, 1)
	_, old := pairedBox(t, r, "bfl-read", kr, "127.0.0.1:1", nil)
	_ = linkproto.WriteJSONFrame(old.ctl, linkproto.Control{T: linkproto.CtlGoAway, Reason: "test"})
	next := r.next(t)
	if next.epoch == old.epoch {
		t.Fatal("no new connection")
	}
	select {
	case <-old.sess.CloseChan():
	case <-time.After(5 * time.Second):
		t.Fatal("the old connection was not let go after the move")
	}
}

func TestNotCurrentAndSilenceBothReconnect(t *testing.T) {
	for _, c := range []struct {
		name    string
		current bool
		answer  bool
	}{{"the relay says not current", false, true}, {"the relay says nothing", true, false}} {
		t.Run(c.name, func(t *testing.T) {
			r := newRelay(t)
			_, kr := team(t, 1)
			_, first := pairedBox(t, r, "bfl-read", kr, "127.0.0.1:1", func(cfg *Config) {
				cfg.LiveEvery, cfg.LiveTimeout = 100*time.Millisecond, 300*time.Millisecond
			})
			r.current.Store(c.current)
			r.answer.Store(c.answer)
			second := r.next(t)
			if second.epoch == first.epoch {
				t.Fatal("no new connection")
			}
		})
	}
}

func answerOf(sa linkproto.SignedAnswer) linkproto.Answer {
	var a linkproto.Answer
	_ = json.Unmarshal(sa.Body, &a)
	return a
}

// The fixed command set: adding one is a reviewed change here, never a relay's choice.
func TestTheFixedCommandSet(t *testing.T) {
	want := map[string]string{
		"version": "version", "discover": "discover --spec -", "apply-check": "apply --check --spec -",
		"apply": "apply --spec -", "options-check": "options --check --spec -", "options": "options --spec -",
		"verify": "verify --spec -",
		// plan 086 (B2)
		"logs": "logs --spec -", "state": "state --spec -",
	}
	if len(commands) != len(want)+1+len(provisionCommands086)+len(provisionCommands087)+len(provisionCommandsV1032)+len(provisionCommandsMasofon) { // + restore, + plan 086 B1's (commands_086_provision_test.go), + plan 087's (commands_087_test.go), + v1.0.32's (commands_v1032_test.go), + masofon-profile (commands_masofon_test.go)
		t.Fatalf("the command set has %d entries", len(commands))
	}
	for name, line := range want {
		argv, err := Argv(linkproto.Envelope{Command: name})
		if err != nil || strings.Join(argv, " ") != line {
			t.Errorf("%s: %v %v", name, argv, err)
		}
	}
	if argv, err := Argv(linkproto.Envelope{Command: "restore", Args: []string{"cs-bfl-0001", "--assume-idle"}}); err != nil || strings.Join(argv, " ") != "restore cs-bfl-0001 --assume-idle" {
		t.Errorf("restore: %v %v", argv, err)
	}
	// the ones the link answers itself
	var self []string
	for name := range selfCommands {
		self = append(self, name)
	}
	slices.Sort(self)
	if strings.Join(self, " ") != "hashes link-status relay-move shell upgrade upgrade-result" { // shell: plan 094; relay-move: plan 103
		t.Errorf("the link answers %v itself", self)
	}
}

// Installed but not paired: the code `pair` stores later (setup's page, or the person at the
// server) is picked up within 15 s, not after a long sleep.
func TestAnUnpairedLinkLooksAgainSoon(t *testing.T) {
	l := New(Config{Store: &Store{Dir: t.TempDir(), Secrets: &memSecrets{}}, Log: &testLog{}})
	_, wait, err := l.connect(context.Background(), State{}, true)
	if !errors.Is(err, errNotPaired) || wait <= 0 || wait > 15*time.Second {
		t.Fatalf("an unpaired box: %v, next look in %s", err, wait)
	}
}

// pairPoll makes a link look at link.yaml every 20 ms while it waits to dial again, and wait a minute for a redeemed
// code's confirmation: once a test's code is redeemed the relay sees no further Hello, so a count of them is exact.
func pairPoll(c *Config) { c.PairPoll, c.PendingRetry = 20*time.Millisecond, time.Minute }

// Plan 103 (B3.6): a relay that refuses a pairing code keeps the link away for 10 minutes. While it waits, the link
// reads link.yaml every PairPoll, and a code stored there since (pair run again; setup's second run) is tried at
// once. The file as it was wakes nothing, however often it is written again with the same code and relay, and neither
// does a file that does not parse or one that holds no code: the relay sees one Hello per refused code.
func TestACorrectedPairingCodeIsTriedWithoutWaitingOutTheRefusal(t *testing.T) {
	r := newRelay(t) // it made no code: whatever the box sends is refused pair_code_expired
	_, kr := team(t, 1)
	b := startBox(t, r, State{PairCode: "ZZZZZ-ZZZZZ"}, kr, "127.0.0.1:1", pairPoll)
	waitFor(t, "the refused code's Hello", func() bool { return r.hellos.Load() == 1 })
	refused, err := b.store.LoadState()
	if err != nil {
		t.Fatal(err)
	}
	for i := range 6 { // 300 ms: fifteen looks at link.yaml
		switch i % 3 {
		case 0:
			err = b.store.SaveState(refused)
		case 1:
			err = os.WriteFile(b.store.statePath(), []byte("relay: [\n"), 0o600)
		case 2:
			err = b.store.SaveState(State{Relay: refused.Relay})
		}
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if got, woke := r.hellos.Load(), b.log.has("link.yaml changed while the link waited"); got != 1 || woke {
		t.Fatalf("link.yaml held nothing new to try, and the link stopped waiting: %d Hellos, its own line logged: %v", got, woke)
	}

	r.mu.Lock()
	r.codes["ABCDEFGHJK"] = "bfl-read"
	r.mu.Unlock()
	if err := b.store.SaveState(State{Relay: refused.Relay, PairCode: "ABCDE-FGHJK"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the corrected code to be redeemed", func() bool { st, _ := b.store.LoadState(); return st.Box == "bfl-read" })
	if got := r.hellos.Load(); got != 2 {
		t.Fatalf("%d Hellos, want two: the refused code's and the corrected one's", got)
	}
}

// Setup starts the link first and runs pair a moment later, so the new code can land while the old one is still on
// its way to the relay. The link compares link.yaml with what it sent, not with what the file held when the wait
// began: that code is not missed.
func TestAPairingCodeStoredWhileTheOldOneIsOnItsWayIsNotMissed(t *testing.T) {
	r := newRelay(t)
	hold := make(chan struct{})
	r.mu.Lock()
	r.hold = hold
	r.codes["ABCDEFGHJK"] = "bfl-read"
	r.mu.Unlock()
	_, kr := team(t, 1)
	b := startBox(t, r, State{PairCode: "ZZZZZ-ZZZZZ"}, kr, "127.0.0.1:1", pairPoll)
	waitFor(t, "the link to dial with the old code", func() bool { return r.reqs.Load() == 1 })
	st, err := b.store.LoadState()
	if err != nil {
		t.Fatal(err)
	}
	st.PairCode = "ABCDE-FGHJK"
	if err := b.store.SaveState(st); err != nil {
		t.Fatal(err)
	}
	close(hold) // the relay now reads the Hello, which carries the old code, and refuses it
	waitFor(t, "the code stored during the refused dial to be redeemed", func() bool {
		st, _ := b.store.LoadState()
		return st.Box == "bfl-read"
	})
	if got := r.hellos.Load(); got != 2 {
		t.Fatalf("%d Hellos, want two: the old code's and the new one's", got)
	}
}

// What bounds the early try: link.yaml then holds what was tried. A second code the relay refuses too gets one Hello,
// and the 10 minutes start over.
func TestACorrectedCodeTheRelayRefusesTooIsTriedOnce(t *testing.T) {
	r := newRelay(t)
	_, kr := team(t, 1)
	b := startBox(t, r, State{PairCode: "ZZZZZ-ZZZZZ"}, kr, "127.0.0.1:1", pairPoll)
	waitFor(t, "the first refused code's Hello", func() bool { return r.hellos.Load() == 1 })
	st, err := b.store.LoadState()
	if err != nil {
		t.Fatal(err)
	}
	st.PairCode = "YYYYY-YYYYY"
	if err := b.store.SaveState(st); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the second refused code's Hello", func() bool { return r.hellos.Load() == 2 })
	time.Sleep(300 * time.Millisecond)
	if got := r.hellos.Load(); got != 2 {
		t.Fatalf("a second refused code was sent again inside its wait: %d Hellos", got)
	}
}

// Rule 2's other half: a box id put into link.yaml (a file brought back by hand) ends the wait too, and the link
// dials as that box.
func TestABoxIdPutIntoLinkYamlEndsTheWaitToo(t *testing.T) {
	r := newRelay(t)
	_, kr := team(t, 1)
	b := startBox(t, r, State{PairCode: "ZZZZZ-ZZZZZ"}, kr, "127.0.0.1:1", pairPoll)
	waitFor(t, "the refused code's Hello", func() bool { return r.hellos.Load() == 1 })
	st, err := b.store.LoadState()
	if err != nil {
		t.Fatal(err)
	}
	if err := b.store.SaveState(State{Relay: st.Relay, Box: "bfl-read"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the link to dial as the box", func() bool { return b.log.has(`"box_unknown"`) })
	if got := r.hellos.Load(); got != 2 {
		t.Fatalf("%d Hellos, want two: the refused code's and the box's", got)
	}
}

// With nothing new in link.yaml the wait is waited out: the link looks at the file every PairPoll and goes on
// waiting until the wait's own timer ends it.
func TestWaitToRetryWaitsTheWholeWaitWhenNothingChanges(t *testing.T) {
	store := &Store{Dir: t.TempDir(), Secrets: &memSecrets{}}
	st := State{PairCode: "X"}
	if err := store.SaveState(st); err != nil {
		t.Fatal(err)
	}
	log := &testLog{}
	l := New(Config{Store: store, Log: log, PairPoll: 20 * time.Millisecond})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	start := time.Now()
	l.waitToRetry(ctx, st, 100*time.Millisecond)
	if took := time.Since(start); took < 100*time.Millisecond || ctx.Err() != nil {
		t.Fatalf("a 100 ms wait with link.yaml unchanged took %s (the 10 s limit: %v)", took, ctx.Err())
	}
	if log.has("link.yaml changed while the link waited") {
		t.Fatal("the link says link.yaml changed, and it did not")
	}
}

// New gives a link the 15 s look; a zero or a negative PairPoll never reaches the ticker.
func TestNewDefaultsPairPollTo15Seconds(t *testing.T) {
	for _, given := range []time.Duration{0, -time.Second} {
		if got := New(Config{PairPoll: given}).cfg.PairPoll; got != 15*time.Second {
			t.Errorf("New with PairPoll %s gives %s, want 15 s", given, got)
		}
	}
}

// A Link that New did not build has no PairPoll. Its wait is the plain sleep: a ticker of zero panics.
func TestWaitToRetryWithoutAPairPollIsThePlainSleep(t *testing.T) {
	l := &Link{cfg: Config{Store: &Store{Dir: t.TempDir(), Secrets: &memSecrets{}}, Log: &testLog{}}}
	start := time.Now()
	l.waitToRetry(context.Background(), State{PairCode: "X"}, 50*time.Millisecond)
	if took := time.Since(start); took < 50*time.Millisecond {
		t.Fatalf("a 50 ms wait took %s", took)
	}
}

// A paired box's refusals (box_unknown, box_key_changed, box_disabled) are waited out as before: pair cannot change
// them, so a pairCode line someone adds by hand wakes nothing.
func TestAPairedBoxStillWaitsOutARefusal(t *testing.T) {
	r := newRelay(t) // it knows no box: box_unknown
	_, kr := team(t, 1)
	b := startBox(t, r, State{Box: "bfl-read"}, kr, "127.0.0.1:1", pairPoll)
	waitFor(t, "the unknown box's Hello", func() bool { return r.hellos.Load() == 1 })
	st, err := b.store.LoadState()
	if err != nil {
		t.Fatal(err)
	}
	st.PairCode = "ABCDE-FGHJK"
	if err := b.store.SaveState(st); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if got := r.hellos.Load(); got != 1 {
		t.Fatalf("a paired box dialled again inside its refusal's wait: %d Hellos", got)
	}
}

// The link writes link.yaml itself when a code is redeemed (the box id in, the code out). That is not a person's
// pair: the wait for a human to confirm the fingerprint stays PendingRetry.
func TestARedeemedCodeStillWaitsThePendingRetry(t *testing.T) {
	r := newRelay(t)
	r.mu.Lock()
	r.codes["ABCDEFGHJK"] = "bfl-read"
	r.mu.Unlock()
	_, kr := team(t, 1)
	b := startBox(t, r, State{PairCode: "ABCDE-FGHJK"}, kr, "127.0.0.1:1", pairPoll)
	waitFor(t, "the code to be redeemed", func() bool { st, _ := b.store.LoadState(); return st.Box == "bfl-read" })
	time.Sleep(300 * time.Millisecond)
	if got := r.hellos.Load(); got != 1 {
		t.Fatalf("the link dialled again before PendingRetry: %d Hellos", got)
	}
}

func digestOf(raw []byte) string {
	var s linkproto.Signed
	_ = json.Unmarshal(raw, &s)
	return linkproto.EnvelopeDigest(s)
}

// The review's attack (2026-11-15): a relay first delivers a tampered copy of E to collect a signed refusal for E's
// nonce, then the real E, then hands digi-mcp the refusal. The tampered copy's refusal now names no nonce, so it
// answers nothing; a second delivery of the real E gets replayed_nonce bound to E — "it reached the box before".
func TestARelayCannotPassOffARefusalAsTheAnswer(t *testing.T) {
	r := newRelay(t)
	priv, kr := team(t, 1)
	b, rc := pairedBox(t, r, "bfl-read", kr, "127.0.0.1:1", nil)
	stdin := []byte(`{}`)
	raw, e := envelope(priv, "team-1", "bfl-read", "options", nil, stdin, time.Now()) // apply must be sealed (review m5)
	var s linkproto.Signed
	_ = json.Unmarshal(raw, &s)
	sig := []byte(s.Sig)
	sig[3] ^= 1
	s.Sig = string(sig)
	tampered, _ := json.Marshal(s)

	_, pre := send(t, rc, tampered, stdin)
	if _, err := linkproto.VerifyAnswer(b.keys.Public(), pre, "bfl-read", e.Nonce, digestOf(raw), nil); err == nil {
		t.Fatal("a refusal of a tampered copy verifies as the answer to the real envelope")
	}
	stdout, real := send(t, rc, raw, stdin)
	a, err := linkproto.VerifyAnswer(b.keys.Public(), real, "bfl-read", e.Nonce, digestOf(raw), stdout)
	if err != nil || a.Refusal != "" || b.runner.count() != 1 {
		t.Fatalf("the real envelope: %v %+v, %d runs", err, a, b.runner.count())
	}
	_, again := send(t, rc, raw, stdin)
	a, err = linkproto.VerifyAnswer(b.keys.Public(), again, "bfl-read", e.Nonce, digestOf(raw), nil)
	if err != nil || a.Refusal != linkproto.CodeReplay || b.runner.count() != 1 {
		t.Fatalf("a second delivery: %v %+v, %d runs", err, a, b.runner.count())
	}
}

// A changed stdin spends the nonce: the real envelope cannot run after the relay collected body_mismatch for it, so
// that answer stays true.
func TestABodyMismatchSpendsTheNonce(t *testing.T) {
	r := newRelay(t)
	priv, kr := team(t, 1)
	b, rc := pairedBox(t, r, "bfl-read", kr, "127.0.0.1:1", nil)
	stdin := []byte(`{}`)
	raw, _ := envelope(priv, "team-1", "bfl-read", "apply", nil, stdin, time.Now())
	send(t, rc, raw, []byte(`{"other":1}`))
	_, sa := send(t, rc, raw, stdin)
	var a linkproto.Answer
	_ = json.Unmarshal(sa.Body, &a)
	if a.Refusal != linkproto.CodeReplay || b.runner.count() != 0 {
		t.Fatalf("the real envelope after a body mismatch: %+v, %d runs", a, b.runner.count())
	}
}

// A nonce file that will not read refuses commands; a misspelt off switch refuses commands (review 2026-11-15).
func TestStateFailsClosed(t *testing.T) {
	r := newRelay(t)
	priv, kr := team(t, 1)
	b, rc := pairedBox(t, r, "bfl-read", kr, "127.0.0.1:1", nil)
	stdin := []byte(`{}`)
	if err := os.MkdirAll(filepath.Dir(b.store.noncePath()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b.store.noncePath(), []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	b.store.nonces = nil // as after a restart
	raw, _ := envelope(priv, "team-1", "bfl-read", "verify", nil, stdin, time.Now())
	_, sa := send(t, rc, raw, stdin)
	var a linkproto.Answer
	_ = json.Unmarshal(sa.Body, &a)
	if a.Refusal != "state_unreadable" || b.runner.count() != 0 {
		t.Fatalf("an unreadable nonce file: %+v, %d runs", a, b.runner.count())
	}
	_ = os.Remove(b.store.noncePath())
	b.store.nonces = nil
	st, _ := b.store.LoadState()
	y := "box: " + st.Box + "\nAdmin: false\n"
	_ = os.WriteFile(filepath.Join(b.store.Dir, "link.yaml"), []byte(y), 0o600)
	raw, _ = envelope(priv, "team-1", "bfl-read", "verify", nil, stdin, time.Now())
	_, sa = send(t, rc, raw, stdin)
	_ = json.Unmarshal(sa.Body, &a)
	if a.Refusal != "state_unreadable" || b.runner.count() != 0 {
		t.Fatalf("a misspelt off switch: %+v, %d runs", a, b.runner.count())
	}
}
