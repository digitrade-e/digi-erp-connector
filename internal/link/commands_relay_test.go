package link

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitrade-e/digi-erp-connector/pkg/linkproto"
)

// relay-move (plan 103 D7) runs against TLS stand-ins that answer for the relays' real public names: a dialer of the
// test's maps link.digitrade-admin.org and l-*.link.digitrade-admin.org to them, so the target checks are the real ones.

const (
	hubName = "link.digitrade-admin.org"
	vmName  = "l-groopy.link.digitrade-admin.org"
)

// moveNet is the stand-ins' network: one certificate for the relays' names, their addresses, and every dial and DNS
// lookup the box makes (a refused target must reach nothing).
type moveNet struct {
	cert tls.Certificate
	pool *x509.CertPool

	mu      sync.Mutex
	addrs   map[string]string // public name → stand-in address
	dials   []string          // every host:port the box dialled (the link and its preflight)
	lookups []string
}

func newMoveNet(t *testing.T) *moveNet {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(103), Subject: pkix.Name{CommonName: hubName, Organization: []string{"Digitrade test"}},
		Issuer: pkix.Name{Organization: []string{"Digitrade test"}}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		DNSNames: []string{hubName, "*." + hubName}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, _ := x509.ParseCertificate(der)
	pool := x509.NewCertPool()
	pool.AddCert(leaf)
	return &moveNet{cert: tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}, pool: pool, addrs: map[string]string{}}
}

// relay starts a TLS stand-in answering for name.
func (n *moveNet) relay(t *testing.T, name string) *fakeRelay {
	t.Helper()
	r := makeRelay(t)
	r.name = name
	srv := httptest.NewUnstartedServer(http.HandlerFunc(r.handle))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{n.cert}}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	r.srv = srv
	n.mu.Lock()
	n.addrs[name] = srv.Listener.Addr().String()
	n.mu.Unlock()
	return r
}

func (n *moveNet) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	n.mu.Lock()
	n.dials = append(n.dials, addr)
	host, port, _ := net.SplitHostPort(addr)
	if a, ok := n.addrs[host]; ok && port == "443" {
		addr = a
	}
	n.mu.Unlock()
	return (&net.Dialer{}).DialContext(ctx, network, addr)
}

func (n *moveNet) touched() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append(append([]string(nil), n.dials...), n.lookups...)
}

func (n *moveNet) forget() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.dials, n.lookups = nil, nil
}

// tune points a box's link and its relay-move preflight at the stand-ins.
func (n *moveNet) tune(more func(*Config)) func(*Config) {
	return func(c *Config) {
		c.HTTPClient = &http.Client{Transport: &http.Transport{DialContext: n.dial, TLSClientConfig: &tls.Config{RootCAs: n.pool}}}
		c.MovePreflight = func(e *PreflightEnv) {
			e.Dial, e.RootCAs, e.TrustedIssuers, e.Timeout = n.dial, n.pool, []string{"Digitrade test"}, 3*time.Second
			e.Resolve = func(_ context.Context, host string) ([]string, error) {
				n.mu.Lock()
				defer n.mu.Unlock()
				n.lookups = append(n.lookups, host)
				return []string{"127.0.0.1"}, nil
			}
			e.Proxy = &ProxyFinder{Explicit: e.State.Proxy, Env: func(*http.Request) (*url.URL, error) { return nil, nil },
				Machine: func(string) (ProxyChoice, error) { return ProxyChoice{Source: "direct"}, nil }}
		}
		if more != nil {
			more(c)
		}
	}
}

// movePaired is pairedBox on a stand-in, returned once the link serves that connection (the relay sees it a moment
// before Run makes it current).
func movePaired(t *testing.T, n *moveNet, r *fakeRelay, kr linkproto.Keyring, more func(*Config)) (*box, *relayConn) {
	t.Helper()
	b, rc := pairedBox(t, r, "groopy-tsdc-link", kr, "127.0.0.1:1", n.tune(more))
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if c := b.link.current(); c != nil && c.epoch == rc.epoch {
			return b, rc
		}
		if time.Now().After(deadline) {
			t.Fatal("the link never served its connection")
		}
	}
}

// knows makes r know the box id with the key it paired with at from.
func (r *fakeRelay) knows(from *fakeRelay, id string) {
	from.mu.Lock()
	pub := from.confirmed[id]
	from.mu.Unlock()
	r.mu.Lock()
	r.confirmed[id] = pub
	r.mu.Unlock()
}

// relayMoveOn sends relay-move to target over rc's command stream and returns its answer and exit code, waiting as long
// as a move can take (the 5 s of send() is shorter than the move's own 3 s settle plus a preflight).
func relayMoveOn(t *testing.T, rc *relayConn, priv ed25519.PrivateKey, box *box, id, target string) (moveResult, int) {
	t.Helper()
	res, exit, err := tryRelayMove(rc, priv, box, id, target)
	if err != nil {
		t.Fatal(err)
	}
	return res, exit
}

// tryRelayMove is relayMoveOn for a goroutine of a test's own.
func tryRelayMove(rc *relayConn, priv ed25519.PrivateKey, box *box, id, target string) (moveResult, int, error) {
	stdin, _ := json.Marshal(map[string]string{"relay": target})
	raw, e := envelope(priv, "team-1", id, CommandRelayMove, nil, stdin, time.Now())
	st, err := rc.sess.OpenStream()
	if err != nil {
		return moveResult{}, 0, err
	}
	defer func() { _ = st.Close() }()
	_, _ = st.Write([]byte{linkproto.StreamCommand})
	_ = linkproto.WriteFrame(st, raw)
	_ = linkproto.WriteFrame(st, stdin)
	_ = st.SetReadDeadline(time.Now().Add(2 * time.Minute))
	stdout, err := linkproto.ReadFrame(st, linkproto.MaxPayload)
	if err != nil {
		return moveResult{}, 0, fmt.Errorf("no stdout frame: %w", err)
	}
	ansRaw, err := linkproto.ReadFrame(st, linkproto.MaxControlFrame)
	if err != nil {
		return moveResult{}, 0, fmt.Errorf("no answer frame: %w", err)
	}
	var sa linkproto.SignedAnswer
	_ = json.Unmarshal(ansRaw, &sa)
	a, err := linkproto.VerifyAnswer(box.keys.Public(), sa, id, e.Nonce, digestOf(raw), stdout)
	if err != nil {
		return moveResult{}, 0, fmt.Errorf("the answer does not verify: %w", err)
	}
	if a.Refusal != "" {
		return moveResult{}, 0, fmt.Errorf("relay-move refused before it ran: %q", a.Refusal)
	}
	var res moveResult
	if err := json.Unmarshal(stdout, &res); err != nil {
		return moveResult{}, 0, fmt.Errorf("relay-move's answer %q: %w", stdout, err)
	}
	return res, a.Exit, nil
}

// stayedOn checks that the box is where it was: link.yaml names relay, the link serves old's connection, which got no
// GOAWAY and is open, and link-status and the session marker both say old's epoch, connected.
func stayedOn(t *testing.T, b *box, old *relayConn, relay string) {
	t.Helper()
	if st, err := b.store.LoadState(); err != nil || st.RelayURL() != relay {
		t.Errorf("link.yaml names %q (%v), want %q", st.RelayURL(), err, relay)
	}
	if cur := b.link.current(); cur == nil || cur.epoch != old.epoch {
		t.Errorf("the link serves %+v, want epoch %d", cur, old.epoch)
	}
	select {
	case <-old.goAway:
		t.Error("the old connection got a GOAWAY")
	case <-old.sess.CloseChan():
		t.Error("the old connection was closed")
	default:
	}
	if s := b.link.Status().Connection; !s.Connected || s.Epoch != old.epoch {
		t.Errorf("link-status says %+v, want epoch %d connected", s, old.epoch)
	}
	if m, err := ReadSessionMarker(b.store.Dir); err != nil || !m.Connected || m.Epoch != old.epoch {
		t.Errorf("the session marker says %+v (%v), want epoch %d connected", m, err, old.epoch)
	}
}

func closedSoon(t *testing.T, rc *relayConn, what string) {
	t.Helper()
	select {
	case <-rc.sess.CloseChan():
	case <-time.After(15 * time.Second):
		t.Fatalf("%s was not closed", what)
	}
}

// The move itself: the new relay says current:true before the old one gets GOAWAY, and the GOAWAY comes at least 3 s
// later; link.yaml names the new relay; the answer comes back over the old relay's command stream, which drain waits for.
func TestRelayMoveMakesBeforeBreak(t *testing.T) {
	t.Parallel()
	n := newMoveNet(t)
	hub, vm := n.relay(t, hubName), n.relay(t, vmName)
	priv, kr := team(t, 1)
	b, old := movePaired(t, n, hub, kr, nil)
	vm.knows(hub, "groopy-tsdc-link")

	res, exit := relayMoveOn(t, old, priv, b, "groopy-tsdc-link", "wss://"+vmName+"/link")
	if !res.Moved || res.Code != "" || exit != 0 {
		t.Fatalf("answer %+v, exit %d", res, exit)
	}
	next := vm.next(t)
	if res.From != hub.url() || res.To != vm.url() || res.Epoch != next.epoch {
		t.Errorf("answer %+v, want from %s to %s epoch %d", res, hub.url(), vm.url(), next.epoch)
	}
	select {
	case <-old.goAway:
	case <-time.After(5 * time.Second):
		t.Fatal("the old connection never got a GOAWAY")
	}
	cur, away := vm.currentAt.Load(), old.goAwayAt.Load()
	if cur == 0 {
		t.Fatal("the new relay was never asked whether the connection is current")
	}
	if gap := time.Duration(away - cur); gap < moveSettle {
		t.Fatalf("GOAWAY %s after the new relay said current:true, want at least %s", gap, moveSettle)
	}
	if st, _ := b.store.LoadState(); st.Relay != vm.url() {
		t.Errorf("link.yaml names %q", st.Relay)
	}
	if c := b.link.current(); c == nil || c.epoch != next.epoch {
		t.Errorf("the link serves %+v after the move", c)
	}
	if s := b.link.Status().Connection; !s.Connected || s.Epoch != next.epoch {
		t.Errorf("link-status says %+v", s)
	}
	closedSoon(t, old, "the old connection, once the answer was read (drain)")
}

// Review focus 5: a relay that answers but refuses the box. The box stays, link.yaml does not change, and the move is
// never tried again on its own (the failed-move re-queue is 5 s, the move throttle 30 s: 40 s covers both).
func TestRelayMoveRefusedByTheNewRelayStaysPut(t *testing.T) {
	t.Parallel()
	n := newMoveNet(t)
	hub, vm := n.relay(t, hubName), n.relay(t, vmName) // vm does not know the box: box_unknown
	priv, kr := team(t, 1)
	b, old := movePaired(t, n, hub, kr, nil)

	res, exit := relayMoveOn(t, old, priv, b, "groopy-tsdc-link", "wss://"+vmName+"/link")
	if res.Moved || res.Code != linkproto.CodeBoxUnknown || exit != 1 {
		t.Fatalf("answer %+v, exit %d", res, exit)
	}
	if vm.hellos.Load() != 1 {
		t.Fatalf("%d handshakes at the new relay, want the move's one", vm.hellos.Load())
	}
	stayedOn(t, b, old, hub.url())
	time.Sleep(40 * time.Second)
	if h := vm.hellos.Load(); h != 1 {
		t.Fatalf("the box dialled the refusing relay again on its own: %d handshakes", h)
	}
	stayedOn(t, b, old, hub.url())
}

// A relay that takes the box but never says current:true: after 10 s the new connection is closed and the box stays.
func TestRelayMoveWithoutCurrentStaysPut(t *testing.T) {
	t.Parallel()
	n := newMoveNet(t)
	hub, vm := n.relay(t, hubName), n.relay(t, vmName)
	vm.current.Store(false)
	priv, kr := team(t, 1)
	b, old := movePaired(t, n, hub, kr, nil)
	vm.knows(hub, "groopy-tsdc-link")

	start := time.Now()
	res, exit := relayMoveOn(t, old, priv, b, "groopy-tsdc-link", "wss://"+vmName+"/link")
	if res.Moved || res.Code != CodeNotCurrent || exit != 1 {
		t.Fatalf("answer %+v, exit %d", res, exit)
	}
	if took := time.Since(start); took < moveLiveWait {
		t.Errorf("gave up after %s, want the whole %s", took, moveLiveWait)
	}
	closedSoon(t, vm.next(t), "the new connection")
	stayedOn(t, b, old, hub.url())
}

// Only the relays' own names, as wss on 443 with the path /link and nothing else: anything else is refused before the
// box dials or looks up anything.
func TestRelayMoveRefusesAHostOutsideTheSuffix(t *testing.T) {
	t.Parallel()
	n := newMoveNet(t)
	hub := n.relay(t, hubName)
	priv, kr := team(t, 1)
	b, old := movePaired(t, n, hub, kr, nil)
	n.forget()
	reqs := hub.reqs.Load()
	for _, target := range []string{
		"wss://evil.example/link",
		"ws://link.digitrade-admin.org/link",
		"wss://link.digitrade-admin.org.evil.com/link",
		"wss://a.b.link.digitrade-admin.org/link",
		"wss://l-groopy.link.digitrade-admin.org/link?x=1",
		"wss://l-groopy.link.digitrade-admin.org/link#x",
		"wss://u:p@l-groopy.link.digitrade-admin.org/link",
		"wss://l-groopy.link.digitrade-admin.org:8443/link",
		"wss://l-groopy.link.digitrade-admin.org/other",
		"wss://xlink.digitrade-admin.org/link",
		"",
	} {
		res, exit := relayMoveOn(t, old, priv, b, "groopy-tsdc-link", target)
		if res.Moved || res.Code != CodeMoveTargetRefused || exit != 1 {
			t.Errorf("%q: answer %+v, exit %d", target, res, exit)
		}
	}
	if got := n.touched(); len(got) != 0 {
		t.Fatalf("a refused target was dialled or looked up: %v", got)
	}
	if hub.reqs.Load() != reqs {
		t.Fatal("a refused target reached a relay")
	}
	stayedOn(t, b, old, hub.url())
}

func TestValidMoveTarget(t *testing.T) {
	for raw, want := range map[string]string{
		"wss://link.digitrade-admin.org/link":                                 "wss://link.digitrade-admin.org/link",
		"wss://link.digitrade-admin.org:443/link":                             "wss://link.digitrade-admin.org/link",
		"wss://l-groopy.link.digitrade-admin.org/link":                        "wss://l-groopy.link.digitrade-admin.org/link",
		"wss://0.link.digitrade-admin.org/link":                               "wss://0.link.digitrade-admin.org/link",
		"wss://-x.link.digitrade-admin.org/link":                              "",
		"wss://x-.link.digitrade-admin.org/link":                              "",
		"wss://L-GROOPY.link.digitrade-admin.org/link":                        "",
		"wss://link.digitrade-admin.org./link":                                "",
		"wss://link.digitrade-admin.org/link/":                                "",
		"wss://link.digitrade-admin.org/link?":                                "",
		"wss://link.digitrade-admin.org/link#":                                "",
		"wss://link.digitrade-admin.org:0443/link":                            "",
		"https://link.digitrade-admin.org/link":                               "",
		"wss:link.digitrade-admin.org/link":                                   "",
		"wss://" + strings.Repeat("a", 64) + ".link.digitrade-admin.org/link": "",
	} {
		got, err := validMoveTarget(raw)
		if want == "" {
			if err == nil {
				t.Errorf("%q accepted as %q", raw, got)
			}
			continue
		}
		if err != nil || got != want {
			t.Errorf("%q: %q %v, want %q", raw, got, err, want)
		}
	}
}

// Review focus 5: a success that comes after the command gave up (move_timeout) never saves link.yaml, and the box stays.
func TestRelayMoveTimeoutNeverSavesLate(t *testing.T) {
	t.Parallel()
	t.Run("the command stops waiting", func(t *testing.T) {
		n := newMoveNet(t)
		hub, vm := n.relay(t, hubName), n.relay(t, vmName)
		vm.answer.Store(false) // takes the box, says nothing about it yet
		priv, kr := team(t, 1)
		b, old := movePaired(t, n, hub, kr, func(c *Config) { c.MoveWait = 2 * time.Second })
		vm.knows(hub, "groopy-tsdc-link")

		res, exit := relayMoveOn(t, old, priv, b, "groopy-tsdc-link", "wss://"+vmName+"/link")
		if res.Moved || res.Code != CodeMoveTimeout || exit != 1 {
			t.Fatalf("answer %+v, exit %d", res, exit)
		}
		vm.answer.Store(true) // the late "current:true"
		closedSoon(t, vm.next(t), "the new connection")
		time.Sleep(moveSettle + time.Second)
		stayedOn(t, b, old, hub.url())
		if h := vm.hellos.Load(); h != 1 {
			t.Fatalf("%d handshakes at the new relay", h)
		}
	})
	// The serve loop's side, without the race: the new relay says current:true at once, but the command has already
	// answered move_timeout (it holds the claim). Nothing is saved, the new connection is closed, the box stays.
	t.Run("current:true after the command gave up", func(t *testing.T) {
		n := newMoveNet(t)
		hub, vm := n.relay(t, hubName), n.relay(t, vmName)
		_, kr := team(t, 1)
		b, old := movePaired(t, n, hub, kr, nil)
		vm.knows(hub, "groopy-tsdc-link")
		req := &moveReq{ctx: context.Background(), url: vm.url(), reason: CommandRelayMove, done: make(chan moveResult, 1)}
		if !req.claim() {
			t.Fatal("a fresh request was claimed")
		}
		b.link.current().move <- req
		select {
		case res := <-req.done:
			if res.Moved || res.Code != CodeMoveTimeout {
				t.Fatalf("answer %+v", res)
			}
		case <-time.After(time.Minute):
			t.Fatal("no answer")
		}
		if vm.currentAt.Load() == 0 {
			t.Fatal("the new relay was never asked: the test's premise")
		}
		closedSoon(t, vm.next(t), "the new connection")
		time.Sleep(moveSettle + time.Second)
		stayedOn(t, b, old, hub.url())
	})
}

// The command's side of the claim: once the serve loop is saving link.yaml, the command's time running out does not
// answer move_timeout — it waits for the move's own answer; and once the command gave up, the serve loop cannot claim.
func TestRelayMoveTimeoutAndASaveAreExclusive(t *testing.T) {
	t.Parallel()
	l := New(Config{Store: &Store{Dir: t.TempDir(), Secrets: &memSecrets{}}, Log: &testLog{}, MoveWait: 100 * time.Millisecond})
	for _, c := range []struct {
		name      string
		loopFirst bool
		want      moveResult
	}{
		{"the serve loop claimed first", true, moveResult{Moved: true, To: "wss://" + vmName + "/link", Epoch: 7}},
		{"the command gave up first", false, moveResult{Code: CodeMoveTimeout, To: "wss://" + vmName + "/link"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			cur := &conn{move: make(chan *moveReq, 1)}
			loop := make(chan bool, 1)
			go func() { // the serve loop
				req := <-cur.move
				claimed := c.loopFirst && req.claim()
				<-req.ctx.Done() // the command's time ran out
				if !c.loopFirst {
					claimed = req.claim()
				}
				loop <- claimed
				if claimed {
					req.done <- moveResult{Moved: true, To: req.url, Epoch: 7}
				} else {
					req.done <- moveResult{Code: CodeMoveTimeout, To: req.url}
				}
			}()
			got := l.handOverMove(cur, moveResult{To: "wss://" + vmName + "/link"})
			if claimed := <-loop; claimed != c.loopFirst {
				t.Fatalf("the serve loop claimed: %v", claimed)
			}
			if got.Moved != c.want.Moved || got.Code != c.want.Code || got.Epoch != c.want.Epoch {
				t.Fatalf("answer %+v, want %+v", got, c.want)
			}
		})
	}
}

// link.yaml cannot be written: the new connection is closed, and link-status and the session marker say the old
// epoch again (connect had made them say the new one).
func TestRelayMoveSaveFailureRestoresTheStatus(t *testing.T) {
	t.Parallel()
	n := newMoveNet(t)
	hub, vm := n.relay(t, hubName), n.relay(t, vmName)
	vm.current.Store(false) // held until link.yaml is broken
	priv, kr := team(t, 1)
	b, old := movePaired(t, n, hub, kr, nil)
	vm.knows(hub, "groopy-tsdc-link")

	type answered struct {
		res  moveResult
		exit int
		err  error
	}
	done := make(chan answered, 1)
	go func() {
		res, exit, err := tryRelayMove(old, priv, b, "groopy-tsdc-link", "wss://"+vmName+"/link")
		done <- answered{res, exit, err}
	}()
	next := vm.next(t)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		m, _ := ReadSessionMarker(b.store.Dir)
		if m.Epoch == next.epoch {
			break // connect wrote the new epoch: what the failed save must undo
		}
		if time.Now().After(deadline) {
			t.Fatalf("the marker says epoch %d while the new connection waits, want %d (the test's premise)", m.Epoch, next.epoch)
		}
	}
	path := filepath.Join(b.store.Dir, "link.yaml")
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// a folder in link.yaml's place: neither read nor replaced, on Windows as on Linux
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(path, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(path); _ = os.WriteFile(path, saved, 0o600) })
	vm.current.Store(true)

	var a answered
	select {
	case a = <-done:
	case <-time.After(time.Minute):
		t.Fatal("no answer")
	}
	if a.err != nil {
		t.Fatal(a.err)
	}
	if a.res.Moved || a.res.Code != CodeStateWriteFailed || a.exit != 1 {
		t.Fatalf("answer %+v, exit %d", a.res, a.exit)
	}
	closedSoon(t, next, "the new connection")
	_ = os.RemoveAll(path)
	if err := os.WriteFile(path, saved, 0o600); err != nil {
		t.Fatal(err)
	}
	stayedOn(t, b, old, hub.url())
}

// After a move the box comes back to the new relay when it starts again (link.yaml), and a second relay-move to it
// answers already_there without a dial.
func TestRelayMoveSurvivesARestart(t *testing.T) {
	t.Parallel()
	n := newMoveNet(t)
	hub, vm := n.relay(t, hubName), n.relay(t, vmName)
	priv, kr := team(t, 1)
	b, old := movePaired(t, n, hub, kr, nil)
	vm.knows(hub, "groopy-tsdc-link")
	if res, exit := relayMoveOn(t, old, priv, b, "groopy-tsdc-link", "wss://"+vmName+"/link"); !res.Moved || exit != 0 {
		t.Fatalf("answer %+v, exit %d", res, exit)
	}
	first := vm.next(t)

	cfg := b.link.cfg
	b.cancel()
	<-b.done
	closedSoon(t, first, "the connection of the stopped link")
	hubConns := hub.hellos.Load()
	l2 := New(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() { _ = l2.Run(ctx); close(stopped) }()
	t.Cleanup(func() { cancel(); <-stopped })
	again := vm.next(t)
	if again.epoch == first.epoch {
		t.Fatal("no new connection to the new relay")
	}
	if hub.hellos.Load() != hubConns {
		t.Fatal("the restarted link dialled the old relay")
	}
	if s := l2.Status(); s.Relay != vm.url() || s.Connection.Epoch != again.epoch {
		t.Fatalf("link-status after the restart: relay %s epoch %d", s.Relay, s.Connection.Epoch)
	}

	b.link = l2
	hellos := vm.hellos.Load()
	res, exit := relayMoveOn(t, again, priv, b, "groopy-tsdc-link", "wss://"+vmName+":443/link")
	if res.Moved || res.Code != CodeAlreadyThere || exit != 0 {
		t.Fatalf("a second move to the same relay: %+v, exit %d", res, exit)
	}
	if vm.hellos.Load() != hellos {
		t.Fatal("already_there dialled")
	}
}

// relay-move is the link's own command, so the upgrade check that guards provision's commands does not cover it: it
// checks a running ticket itself, before it dials anything.
func TestRelayMoveWhileUpgradeRunsIsRefused(t *testing.T) {
	t.Parallel()
	n := newMoveNet(t)
	hub, vm := n.relay(t, hubName), n.relay(t, vmName)
	priv, kr := team(t, 1)
	b, old := movePaired(t, n, hub, kr, nil)
	vm.knows(hub, "groopy-tsdc-link")
	tdir := filepath.Join(b.store.Dir, upgradeDirs.tickets, strings.Repeat("ab", 16))
	if err := os.MkdirAll(tdir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tdir, jobFile), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	n.forget()

	res, exit := relayMoveOn(t, old, priv, b, "groopy-tsdc-link", "wss://"+vmName+"/link")
	if res.Moved || res.Code != CodeUpgradeRunning || exit != 1 {
		t.Fatalf("answer %+v, exit %d", res, exit)
	}
	if got := n.touched(); len(got) != 0 || vm.reqs.Load() != 0 {
		t.Fatalf("dialled during an upgrade: %v, %d requests at the new relay", got, vm.reqs.Load())
	}
	stayedOn(t, b, old, hub.url())
}

// The undo of plan 103 §2 step 4: a box on a client's VM relay moves back to the Hub's.
func TestRelayMoveBackToTheHubWorks(t *testing.T) {
	t.Parallel()
	n := newMoveNet(t)
	hub, vm := n.relay(t, hubName), n.relay(t, vmName)
	priv, kr := team(t, 1)
	b, old := movePaired(t, n, vm, kr, nil)
	hub.knows(vm, "groopy-tsdc-link")

	res, exit := relayMoveOn(t, old, priv, b, "groopy-tsdc-link", DefaultRelay)
	if !res.Moved || exit != 0 || res.From != vm.url() || res.To != DefaultRelay {
		t.Fatalf("answer %+v, exit %d", res, exit)
	}
	next := hub.next(t)
	if st, _ := b.store.LoadState(); st.RelayURL() != DefaultRelay {
		t.Errorf("link.yaml names %q", st.RelayURL())
	}
	if c := b.link.current(); c == nil || c.epoch != next.epoch {
		t.Errorf("the link serves %+v after the move", c)
	}
	select {
	case <-old.goAway:
	case <-time.After(5 * time.Second):
		t.Fatal("the VM relay's connection never got a GOAWAY")
	}
	closedSoon(t, old, "the VM relay's connection")
}
