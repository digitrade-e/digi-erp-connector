package link

import (
	"context"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/digitrade-e/digi-erp-connector/pkg/linkproto"
)

// fakeRelayFront answers /healthz and sends a challenge on /link, like connector-link; ws false = a proxy that
// lets HTTPS through but not the WebSocket upgrade.
func fakeRelayFront(ws bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/healthz":
			_, _ = w.Write([]byte("ok"))
		case "/link":
			if !ws {
				http.Error(w, "upgrade not allowed", http.StatusForbidden)
				return
			}
			c, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer func() { _ = c.CloseNow() }()
			_ = wsjson.Write(r.Context(), c, linkproto.Challenge{Nonce: "n"})
			_, _, _ = c.Read(r.Context())
		default:
			http.NotFound(w, r)
		}
	})
}

func tlsRelay(t *testing.T, ws bool) (string, *x509.CertPool) {
	t.Helper()
	srv := httptest.NewTLSServer(fakeRelayFront(ws))
	t.Cleanup(srv.Close)
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	return "wss://" + srv.Listener.Addr().String() + "/link", pool
}

func checks(cs []Check) map[string]Check {
	m := map[string]Check{}
	for _, c := range cs {
		m[c.Name] = c
	}
	return m
}

func runPreflight(t *testing.T, env PreflightEnv) (map[string]Check, []Check) {
	t.Helper()
	env.Timeout = 3 * time.Second
	if env.Proxy == nil {
		env.Proxy = &ProxyFinder{Explicit: env.State.Proxy, Env: func(*http.Request) (*url.URL, error) { return nil, nil },
			Machine: func(string) (ProxyChoice, error) { return ProxyChoice{Source: "direct"}, nil }}
	}
	cs := Preflight(context.Background(), env)
	t.Log("\n" + FormatChecks(cs))
	return checks(cs), cs
}

func TestPreflightReady(t *testing.T) {
	relay, roots := tlsRelay(t, true)
	m, cs := runPreflight(t, PreflightEnv{State: State{Relay: relay}, RootCAs: roots, TrustedIssuers: []string{"Acme Co"},
		Elevated: func() (bool, error) { return true, nil }, OS: func() (string, bool) { return "Windows 10.0.17763", true },
		Daemon: func() (string, error) { return "0.0.0.0:8082", nil }})
	for _, name := range []string{"administrator", "Windows", "this server", "proxy", "DNS", "outbound 443", "HTTPS", "TLS", "clock", "WebSocket"} {
		if m[name].Level != CheckOK {
			t.Errorf("%s: %+v", name, m[name])
		}
	}
	if PreflightExit(cs) != 0 || !strings.Contains(m["this server"].Detail, "0.0.0.0:8082") {
		t.Fatalf("exit %d, %+v", PreflightExit(cs), m["this server"])
	}
}

// A TLS-inspecting proxy whose CA this server does not trust: the plain-words STOP of plan 083 §10 rule 5.
func TestPreflightUntrustedInspection(t *testing.T) {
	relay, _ := tlsRelay(t, true)
	m, cs := runPreflight(t, PreflightEnv{State: State{Relay: relay}})
	if c := m["HTTPS"]; c.Level != CheckStop || !strings.Contains(c.Fix, "Trusted Root Certification Authorities") || !strings.Contains(c.Fix, "Acme Co") {
		t.Fatalf("HTTPS: %+v", c)
	}
	if _, ran := m["WebSocket"]; ran || PreflightExit(cs) != 1 {
		t.Fatal("checks ran after a STOP, or the exit code is not 1")
	}
}

// Trusted, but not the relay's issuer: inspected on the way. A warning, not a stop.
func TestPreflightTrustedInspection(t *testing.T) {
	relay, roots := tlsRelay(t, true)
	m, cs := runPreflight(t, PreflightEnv{State: State{Relay: relay}, RootCAs: roots})
	if m["TLS"].Level != CheckWarn || !strings.Contains(m["TLS"].Detail, "inspected") || m["WebSocket"].Level != CheckOK || PreflightExit(cs) != 3 {
		t.Fatalf("TLS %+v, WebSocket %+v, exit %d", m["TLS"], m["WebSocket"], PreflightExit(cs))
	}
}

func TestPreflightClock(t *testing.T) {
	relay, roots := tlsRelay(t, true)
	for skew, want := range map[time.Duration]string{0: CheckOK, 90 * time.Second: CheckOK, 3 * time.Minute: CheckStop, -3 * time.Minute: CheckStop} {
		m, _ := runPreflight(t, PreflightEnv{State: State{Relay: relay}, RootCAs: roots, TrustedIssuers: []string{"Acme Co"},
			Now: func() time.Time { return time.Now().Add(skew) }})
		if m["clock"].Level != want || (want == CheckStop && !strings.Contains(m["clock"].Fix, "w32tm")) {
			t.Errorf("skew %s: %+v", skew, m["clock"])
		}
	}
}

func TestPreflightNoOutbound(t *testing.T) {
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := l.Addr().String()
	_ = l.Close()
	m, cs := runPreflight(t, PreflightEnv{State: State{Relay: "wss://" + addr + "/link"}})
	if c := m["outbound 443"]; c.Level != CheckStop || !strings.Contains(c.Fix, "outbound TCP 443") || !strings.Contains(c.Fix, "nothing inbound") {
		t.Fatalf("outbound: %+v", c)
	}
	if _, ran := m["HTTPS"]; ran || PreflightExit(cs) != 1 {
		t.Fatal("HTTPS ran after the port was closed")
	}
	if !strings.Contains(FormatChecks(cs), "The connector itself installs and works without it") {
		t.Fatal("the summary does not say the connector still works")
	}
}

func TestPreflightWebSocketBlocked(t *testing.T) {
	relay, roots := tlsRelay(t, false)
	m, _ := runPreflight(t, PreflightEnv{State: State{Relay: relay}, RootCAs: roots, TrustedIssuers: []string{"Acme Co"}})
	if m["HTTPS"].Level != CheckOK || m["WebSocket"].Level != CheckStop || !strings.Contains(m["WebSocket"].Fix, "HTTP Upgrade") {
		t.Fatalf("HTTPS %+v, WebSocket %+v", m["HTTPS"], m["WebSocket"])
	}
}

// A proxy that wants a login: the service, LocalSystem, has no user to give it.
func TestPreflightProxyWantsALogin(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusProxyAuthRequired)
	}))
	defer proxy.Close()
	m, _ := runPreflight(t, PreflightEnv{
		State: State{Relay: "ws://link.example.invalid/link", Proxy: proxy.URL},
		Resolve: func(context.Context, string) ([]string, error) {
			return nil, &net.DNSError{Err: "no such host", IsNotFound: true}
		},
	})
	if m["proxy"].Level != CheckOK || !strings.Contains(m["proxy"].Detail, "link.yaml") {
		t.Fatalf("proxy: %+v", m["proxy"])
	}
	if m["DNS"].Level != CheckWarn || m["proxy reachable"].Level != CheckOK {
		t.Fatalf("DNS %+v, proxy reachable %+v", m["DNS"], m["proxy reachable"])
	}
	if c := m["HTTPS"]; c.Level != CheckStop || !strings.Contains(c.Fix, "proxy authentication") {
		t.Fatalf("HTTPS: %+v", c)
	}
	// Over TLS the same 407 comes back as CONNECT's error.
	m, _ = runPreflight(t, PreflightEnv{
		State: State{Relay: "wss://link.example.invalid/link", Proxy: proxy.URL},
		Resolve: func(context.Context, string) ([]string, error) {
			return nil, &net.DNSError{Err: "no such host", IsNotFound: true}
		},
	})
	if c := m["HTTPS"]; c.Level != CheckStop || !strings.Contains(c.Fix, "proxy authentication") {
		t.Fatalf("HTTPS over CONNECT: %+v", c)
	}
}

// The administrator's browser goes through a proxy the service will not see (O5).
func TestPreflightNamesTheUsersOwnProxy(t *testing.T) {
	relay, roots := tlsRelay(t, true)
	m, _ := runPreflight(t, PreflightEnv{State: State{Relay: relay}, RootCAs: roots, TrustedIssuers: []string{"Acme Co"},
		UserProxy: func() string { return "PAC file http://wpad.b4l.local/proxy.pac" }})
	if c := m["proxy"]; c.Level != CheckWarn || !strings.Contains(c.Detail, "LocalSystem") || !strings.Contains(c.Fix, "netsh winhttp import proxy source=ie") {
		t.Fatalf("proxy: %+v", c)
	}
}

func TestPreflightHostChecks(t *testing.T) {
	relay, roots := tlsRelay(t, true)
	m, cs := runPreflight(t, PreflightEnv{State: State{Relay: relay, Box: "bfl-read"}, RootCAs: roots, TrustedIssuers: []string{"Acme Co"},
		Elevated: func() (bool, error) { return false, nil }, OS: func() (string, bool) { return "Windows 6.3.9600", false }})
	if m["administrator"].Level != CheckStop || m["Windows"].Level != CheckStop || PreflightExit(cs) != 1 {
		t.Fatalf("admin %+v, Windows %+v", m["administrator"], m["Windows"])
	}
	if !strings.Contains(m["this server"].Detail, "bfl-read") {
		t.Fatalf("this server: %+v", m["this server"])
	}
}

// A web filter answering for the relay (403, a block page): a STOP, not a pass.
func TestPreflightAFilterAnswersInstead(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "blocked by policy", http.StatusForbidden)
	}))
	defer srv.Close()
	m, _ := runPreflight(t, PreflightEnv{State: State{Relay: "ws://" + srv.Listener.Addr().String() + "/link"}})
	if c := m["HTTPS"]; c.Level != CheckStop || !strings.Contains(c.Detail, "403") {
		t.Fatalf("HTTPS: %+v", c)
	}
	if _, ran := m["WebSocket"]; ran {
		t.Fatal("WebSocket ran after the filter answered")
	}
}

// relayAddr is a test relay's host:port, the address preflight dials and the name its lines show.
func relayAddr(relay string) string {
	return strings.TrimSuffix(strings.TrimPrefix(relay, "wss://"), "/link")
}

// dialLog is a PreflightEnv.Dial that records every address it is asked for.
type dialLog struct {
	mu    sync.Mutex
	addrs []string
}

func (d *dialLog) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	d.mu.Lock()
	d.addrs = append(d.addrs, addr)
	d.mu.Unlock()
	return (&net.Dialer{}).DialContext(ctx, network, addr)
}

// onlyTo fails the test unless something was dialled and every dial went to addr.
func (d *dialLog) onlyTo(t *testing.T, addr string) {
	t.Helper()
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.addrs) == 0 {
		t.Error("preflight dialled nothing")
	}
	for _, a := range d.addrs {
		if a != addr {
			t.Errorf("preflight dialled %s, not the relay it was given (%s)", a, addr)
		}
	}
}

// noNetwork is a PreflightEnv for a test that names real relays: no name resolves, which stops the checks at DNS, and
// a dial fails the test.
func noNetwork(t *testing.T, env PreflightEnv) PreflightEnv {
	env.Resolve = func(_ context.Context, host string) ([]string, error) {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	env.Dial = func(_ context.Context, _, addr string) (net.Conn, error) {
		t.Errorf("preflight dialled %s", addr)
		return nil, errors.New("this test reaches no network")
	}
	return env
}

const (
	pairedKept   = "paired with Digitrade as bfl-read: a reinstall keeps the pairing"
	pairedUnused = "leave the pairing code empty; Digitrade moves a paired server to another relay itself"
)

// fixedClockRelay is tlsRelay whose answers carry at as their Date: with Now at the same instant, the clock line is
// the same text on every run.
func fixedClockRelay(t *testing.T, at time.Time) (string, *x509.CertPool) {
	t.Helper()
	front := fakeRelayFront(true)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Date", at.UTC().Format(http.TimeFormat))
		front.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	return "wss://" + srv.Listener.Addr().String() + "/link", pool
}

// Plan 103: preflight --relay checks the relay it is given, the one a pairing token names. link.yaml's relay is left
// alone: never dialled, and not read as a URL either, so one that is no URL stops nothing.
func TestPreflightChecksTheRelayItIsGiven(t *testing.T) {
	relay, roots := tlsRelay(t, true)
	for _, inFile := range []string{"wss://127.0.0.1:1/link", "://nope"} {
		var dials dialLog
		m, cs := runPreflight(t, PreflightEnv{State: State{Relay: inFile}, PairRelay: relay, RootCAs: roots,
			TrustedIssuers: []string{"Acme Co"}, Dial: dials.dial})
		for _, name := range []string{"DNS", "outbound 443", "HTTPS", "TLS", "clock", "WebSocket"} {
			if m[name].Level != CheckOK {
				t.Errorf("link.yaml relay %q: %s: %+v", inFile, name, m[name])
			}
		}
		if _, stopped := m["relay"]; stopped || PreflightExit(cs) != 0 {
			t.Errorf("link.yaml relay %q: exit %d, relay %+v", inFile, PreflightExit(cs), m["relay"])
		}
		dials.onlyTo(t, relayAddr(relay))
	}
}

// A server paired at one relay and given a pairing code for another: pair refuses a paired server, so the line says
// the code will not be used. The network checks still run, against the relay given.
func TestPreflightWarnsAPairedServerGivenAnotherRelay(t *testing.T) {
	a, _ := tlsRelay(t, true)
	b, roots := tlsRelay(t, true)
	var dials dialLog
	m, cs := runPreflight(t, PreflightEnv{State: State{Relay: a, Box: "bfl-read"}, PairRelay: b, RootCAs: roots,
		TrustedIssuers: []string{"Acme Co"}, Dial: dials.dial})
	want := Check{Level: CheckWarn, Name: "this server", Fix: pairedUnused, Detail: "paired with Digitrade as bfl-read at " +
		relayAddr(a) + ": a pairing code for " + relayAddr(b) + " will not be used, and a reinstall keeps the pairing"}
	if m["this server"] != want {
		t.Errorf("this server: %+v\nwant         %+v", m["this server"], want)
	}
	if m["WebSocket"].Level != CheckOK || PreflightExit(cs) != 3 {
		t.Errorf("WebSocket %+v, exit %d", m["WebSocket"], PreflightExit(cs))
	}
	dials.onlyTo(t, relayAddr(b))
}

// Given the relay it is already paired at, a paired server gets the line it always got.
func TestPreflightSameRelayIsNoWarning(t *testing.T) {
	b, roots := tlsRelay(t, true)
	m, cs := runPreflight(t, PreflightEnv{State: State{Relay: b, Box: "bfl-read"}, PairRelay: b, RootCAs: roots,
		TrustedIssuers: []string{"Acme Co"}})
	if want := (Check{Level: CheckOK, Name: "this server", Detail: pairedKept}); m["this server"] != want || PreflightExit(cs) != 0 {
		t.Fatalf("this server: %+v, exit %d", m["this server"], PreflightExit(cs))
	}
}

// The same line with relays by their real names: which relay counts as the one the server is paired at, and how the
// line names it (its host; no credentials; ASCII, for setup shows it through an AnsiString).
func TestPreflightPairedServerLineNamesTheRelays(t *testing.T) {
	const (
		hub    = "wss://link.digitrade-admin.org/link"
		groopy = "wss://l-groopy.relay.digitrade-admin.org/link"
	)
	unused := func(at string) string {
		return "paired with Digitrade as bfl-read at " + at +
			": a pairing code for l-groopy.relay.digitrade-admin.org will not be used, and a reinstall keeps the pairing"
	}
	for name, tc := range map[string]struct{ inFile, given, level, detail string }{
		"no relay line is the Hub's relay":   {"", hub, CheckOK, pairedKept},
		"the same relay, its port spelt out": {"wss://l-groopy.relay.digitrade-admin.org:443/link", groopy, CheckOK, pairedKept},
		"paired at the Hub's relay":          {"", groopy, CheckWarn, unused("link.digitrade-admin.org")},
		"paired at another client's relay":   {"wss://l-old.relay.digitrade-admin.org/link", groopy, CheckWarn, unused("l-old.relay.digitrade-admin.org")},
		"a relay line with credentials":      {"wss://user:secret@l-old.relay.digitrade-admin.org/link", groopy, CheckWarn, unused("l-old.relay.digitrade-admin.org")},
		"a relay line that is no URL":        {"rel\u00e9", groopy, CheckWarn, unused("rel?")},
		"credentials and no host":            {"wss://user:secret@/link", groopy, CheckWarn, unused("wss:///link")},
	} {
		m, cs := runPreflight(t, noNetwork(t, PreflightEnv{State: State{Relay: tc.inFile, Box: "bfl-read"}, PairRelay: tc.given}))
		want := Check{Level: tc.level, Name: "this server", Detail: tc.detail}
		if tc.level == CheckWarn {
			want.Fix = pairedUnused
		}
		if m["this server"] != want {
			t.Errorf("%s: this server: %+v\nwant         %+v", name, m["this server"], want)
		}
		// the checks went for the relay given: its name is the one that did not resolve
		if c := m["DNS"]; c.Level != CheckStop || !strings.Contains(c.Detail, relayAddr(tc.given)) {
			t.Errorf("%s: DNS: %+v", name, c)
		}
		out := FormatChecks(cs)
		for i := 0; i < len(out); i++ {
			if out[i] >= 0x80 {
				t.Errorf("%s: byte %d of the output is not ASCII:\n%s", name, i, out)
				break
			}
		}
		if strings.Contains(out, "secret") {
			t.Errorf("%s: the output holds the relay line's password:\n%s", name, out)
		}
	}
}

// A server that is not paired gets no such warning: pair puts the token's relay in link.yaml's place.
func TestPreflightUnpairedServerGivenAnotherRelay(t *testing.T) {
	m, _ := runPreflight(t, noNetwork(t, PreflightEnv{State: State{Relay: "wss://l-old.relay.digitrade-admin.org/link"},
		PairRelay: "wss://l-groopy.relay.digitrade-admin.org/link", Daemon: func() (string, error) { return "0.0.0.0:8082", nil }}))
	want := Check{Level: CheckOK, Name: "this server", Detail: "the connector is installed (API on 0.0.0.0:8082): an upgrade keeps its config.yaml"}
	if m["this server"] != want {
		t.Fatalf("this server: %+v", m["this server"])
	}
}

// The relay given is reached the way link.yaml says: its proxy line stays in force.
func TestPreflightGivenRelayGoesThroughLinkYAMLsProxy(t *testing.T) {
	var mu sync.Mutex
	var asked []string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked = append(asked, r.Host)
		mu.Unlock()
		w.WriteHeader(http.StatusProxyAuthRequired)
	}))
	defer proxy.Close()
	m, _ := runPreflight(t, PreflightEnv{
		State:     State{Relay: "ws://in-the-file.example.invalid/link", Proxy: proxy.URL},
		PairRelay: "ws://given.example.invalid/link",
		Resolve: func(context.Context, string) ([]string, error) {
			return nil, &net.DNSError{Err: "no such host", IsNotFound: true}
		},
	})
	if m["proxy"].Level != CheckOK || !strings.Contains(m["proxy"].Detail, "link.yaml") || m["proxy reachable"].Level != CheckOK {
		t.Fatalf("proxy %+v, proxy reachable %+v", m["proxy"], m["proxy reachable"])
	}
	if c := m["HTTPS"]; c.Level != CheckStop || !strings.Contains(c.Detail, "407") {
		t.Fatalf("HTTPS: %+v", c)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(asked) != 1 || asked[0] != "given.example.invalid" {
		t.Fatalf("the proxy was asked for %q, not for the relay given", asked)
	}
}

// A relay to check that is no URL (the command never passes one: RelayArg made it) stops there, and the advice is not
// about link.yaml, whose relay line is fine.
func TestPreflightGivenRelayThatIsNoURL(t *testing.T) {
	m, cs := runPreflight(t, noNetwork(t, PreflightEnv{State: State{Relay: "wss://l-old.relay.digitrade-admin.org/link"}, PairRelay: "://nope"}))
	c := m["relay"]
	if c.Level != CheckStop || strings.Contains(c.Detail+c.Fix, "link.yaml") || PreflightExit(cs) != 1 {
		t.Fatalf("relay: %+v, exit %d", c, PreflightExit(cs))
	}
	if _, ran := m["DNS"]; ran {
		t.Fatal("the checks went on")
	}
}

// With no relay given (preflight without --relay) the output is what it was before the flag existed, byte for byte: a
// paired server, an installed one, a fresh one, and a link.yaml whose relay is no URL.
func TestPreflightWithoutARelayGivenIsUnchanged(t *testing.T) {
	at := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	relay, roots := fixedClockRelay(t, at)
	addr := relayAddr(relay)
	const host = "OK    administrator    running as an administrator\n" +
		"OK    Windows          Windows 10.0.17763\n"
	network := "OK    proxy            direct (loopback)\n" +
		"OK    DNS              127.0.0.1 resolves to 127.0.0.1\n" +
		"OK    outbound 443     connected to " + addr + "\n" +
		"OK    HTTPS            127.0.0.1 answered\n" +
		"OK    TLS              the relay's own certificate (issued by Acme Co)\n" +
		"OK    clock            0s from the relay's\n" +
		"OK    WebSocket        the relay answered on /link\n" +
		"\nReady: this server can reach Digitrade.\n"
	installed := func() (string, error) { return "0.0.0.0:8082", nil }
	notInstalled := func() (string, error) { return "", context.Canceled }
	for name, tc := range map[string]struct {
		state  State
		daemon func() (string, error)
		want   string
	}{
		"paired": {State{Relay: relay, Box: "bfl-read"}, installed,
			host + "OK    this server      paired with Digitrade as bfl-read: a reinstall keeps the pairing\n" + network},
		"installed": {State{Relay: relay}, installed,
			host + "OK    this server      the connector is installed (API on 0.0.0.0:8082): an upgrade keeps its config.yaml\n" + network},
		"fresh": {State{Relay: relay}, notInstalled,
			host + "OK    this server      a fresh install\n" + network},
		"relay is no URL": {State{Relay: "://nope", Box: "bfl-read"}, installed,
			host + "OK    this server      paired with Digitrade as bfl-read: a reinstall keeps the pairing\n" +
				"STOP  relay            link.yaml relay \"://nope\" is not a URL\n" +
				"                       fix: remove relay: from link.yaml\n" +
				"\nThe link cannot connect until the STOP lines are fixed. The connector itself installs and works without it.\n"},
	} {
		_, cs := runPreflight(t, PreflightEnv{State: tc.state, RootCAs: roots, TrustedIssuers: []string{"Acme Co"},
			Elevated: func() (bool, error) { return true, nil }, OS: func() (string, bool) { return "Windows 10.0.17763", true },
			Daemon: tc.daemon, Now: func() time.Time { return at }})
		if got := FormatChecks(cs); got != tc.want {
			t.Errorf("%s: preflight printed\n%s\nwant\n%s", name, got, tc.want)
		}
	}
}
