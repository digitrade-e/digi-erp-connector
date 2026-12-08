package link

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/hashicorp/yamux"

	"github.com/digitrade-e/digi-erp-connector/pkg/linkproto"
)

// Logger is what the link writes to (the service's log; every command also
// goes to the Windows Event Log there).
type Logger interface {
	Info(msg string)
	Warn(msg string)
	Error(msg string, err error)
}

// Config wires one link.
type Config struct {
	Store *Store
	Keys  linkproto.BoxKeys
	Team  linkproto.Keyring
	// Shell is the shell keyring (plan 094), apart from Team: only it signs the shell, and it signs nothing else.
	Shell linkproto.Keyring
	// ShellExec runs a shell script; nil on a platform without one (the shell is refused not_supported).
	ShellExec  ShellExecFunc
	Build      string
	Host       string
	Domain     string
	DomainRole int

	// APIAddr is the daemon's local address (127.0.0.1:<apiListen port>);
	// APITLS when the daemon serves TLS there.
	APIAddr string
	APITLS  bool
	APICert []byte // the daemon's certificate (PEM, its certFile) when APITLS: the only one the link trusts

	// Daemon, when set, is asked for the daemon's address on every data stream (plan 086 C5); nil = APIAddr, APITLS
	// and APICert as given.
	Daemon *DaemonWatch
	// Proxy is the finder behind HTTPClient, for link-status (nil: link-status names none).
	Proxy *ProxyFinder
	// Upgrade is what the upgrade command needs (plan 086 C8).
	Upgrade UpgradeConfig

	HTTPClient *http.Client // the proxy and the TLS roots for the relay
	Runner     Runner       // provision.exe
	InstallDir string       // for "hashes"
	Log        Logger
	Now        func() time.Time

	RotateEvery  time.Duration // default 20 h ± 2 h, under the relay LB's 24 h WebSocket cap (§8 A4)
	LiveEvery    time.Duration // default 60 s (§11 finding 6)
	LiveTimeout  time.Duration // default 15 s
	PendingRetry time.Duration // default 30 s while a pairing waits for confirmation
	// PairPoll is how often a link that is not paired yet reads link.yaml again while it waits to retry; default 15 s.
	PairPoll time.Duration

	// AutoEvery is the auto-update check's period (plan 088), default 10 min ± 1 min; negative: no scheduler (tests
	// call autoCheck themselves). AutoFirst is the first check's delay after start, default 1–3 min.
	AutoEvery time.Duration
	AutoFirst time.Duration
	// ReportBudget is the most report streams one connection opens in a minute, default 5: the relay ends a
	// connection whose box opens more than six.
	ReportBudget int
	// DeliveryEvery is the least time between two policy deliveries the link takes on one connection, default 10 s
	// (review m2); negative: no gate (tests).
	DeliveryEvery time.Duration

	// MoveWait is how long relay-move waits for the serve loop to move the box (plan 103 D7), default 90 s; after it
	// the move is called off and answered move_timeout.
	MoveWait time.Duration
	// MovePreflight, when set, tunes the preflight relay-move runs against its target (tests point its DNS, dialer and
	// roots at stand-ins); nil = this machine's, as `preflight` sees it.
	MovePreflight func(*PreflightEnv)
}

// Link keeps one box connected to the relay.
type Link struct {
	cfg       Config
	cmdSlots  chan struct{}
	dataSlots chan struct{}

	unverMu    sync.Mutex
	unverAt    time.Time
	unverCount int

	moveMu  sync.Mutex
	movedAt time.Time

	relayMoveMu sync.Mutex    // relay-move: one at a time (commands_relay.go)
	moveReqs    chan *moveReq // relay-move's request, taken by whichever serve loop runs

	logMu    sync.Mutex
	loggedAt map[string]time.Time // logEvery

	status liveStatus // for link-status (plan 086 C5)

	// plan 088: the session marker, the connection reports go to, policy deliveries and the scheduler
	sessionMu   sync.Mutex
	curMu       sync.Mutex
	cur         *conn
	policySlots chan struct{}
	refusedMu   sync.Mutex
	refused     []linkproto.ReportRefusal // the last policy delivery's refusals
	statedMu    sync.Mutex
	stated      statedPlace // the tenant and ring the relay last stated: information only
	autoMu      sync.Mutex
	autoKick    chan struct{}
	autoChecks  atomic.Int64 // checks run (tests read it)
}

// liveStatus is the link's own view of its connection, for link-status.
type liveStatus struct {
	mu          sync.Mutex
	started     time.Time
	connected   bool
	epoch       int64
	relay       string // the relay instance that answered (Welcome.Relay)
	connectedAt time.Time
	liveAt      time.Time // the relay last said the current connection is the one it routes to (plan 088)
	lastErr     string
	lastErrAt   time.Time
}

func (s *liveStatus) up(epoch int64, relay string, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.connected, s.epoch, s.relay, s.connectedAt, s.liveAt = true, epoch, relay, at, at
}

// down marks the connection of epoch closed; false when another one is current (a move made it so).
func (s *liveStatus) down(epoch int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.epoch == epoch {
		s.connected = false
		return true
	}
	return false
}

// live records that the relay answered that epoch's connection is current; false when it is not the live one.
func (s *liveStatus) live(epoch int64, at time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.connected || s.epoch != epoch {
		return false
	}
	s.liveAt = at
	return true
}

// liveSnapshot is what up changes, kept by a move that may have to say the old connection again (restore).
type liveSnapshot struct {
	connected           bool
	epoch               int64
	relay               string
	connectedAt, liveAt time.Time
}

func (s *liveStatus) snapshot() liveSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return liveSnapshot{s.connected, s.epoch, s.relay, s.connectedAt, s.liveAt}
}

func (s *liveStatus) restore(v liveSnapshot) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.connected, s.epoch, s.relay, s.connectedAt, s.liveAt = v.connected, v.epoch, v.relay, v.connectedAt, v.liveAt
}

func (s *liveStatus) failed(err error, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastErr, s.lastErrAt = err.Error(), at
}

func New(cfg Config) *Link {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.RotateEvery == 0 {
		cfg.RotateEvery = 20 * time.Hour
	}
	if cfg.LiveEvery == 0 {
		cfg.LiveEvery = time.Minute
	}
	if cfg.LiveTimeout == 0 {
		cfg.LiveTimeout = 15 * time.Second
	}
	if cfg.PendingRetry == 0 {
		cfg.PendingRetry = 30 * time.Second
	}
	if cfg.PairPoll <= 0 {
		cfg.PairPoll = 15 * time.Second
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = http.DefaultClient
	}
	if cfg.AutoEvery == 0 {
		cfg.AutoEvery = 10 * time.Minute
	}
	if cfg.ReportBudget <= 0 {
		cfg.ReportBudget = 5
	}
	if cfg.DeliveryEvery == 0 {
		cfg.DeliveryEvery = 10 * time.Second
	}
	if cfg.MoveWait <= 0 {
		cfg.MoveWait = defaultMoveWait
	}
	l := &Link{cfg: cfg, cmdSlots: make(chan struct{}, 2), dataSlots: make(chan struct{}, 64),
		policySlots: make(chan struct{}, 1), autoKick: make(chan struct{}, 1), moveReqs: make(chan *moveReq, 1)}
	l.status.started = cfg.Now()
	return l
}

// daemonTargets are where a data stream may go, the current address first (DaemonWatch.Targets).
func (l *Link) daemonTargets() []DaemonTarget {
	if l.cfg.Daemon != nil {
		return l.cfg.Daemon.Targets()
	}
	return []DaemonTarget{{Addr: l.cfg.APIAddr, TLS: l.cfg.APITLS, Cert: l.cfg.APICert}}
}

// conn is one live connection to the relay.
type conn struct {
	sess    *yamux.Session
	epoch   int64
	relay   string // the relay instance that answered (Welcome.Relay)
	url     string // the relay URL it dialled: link.yaml's, or the default
	ctlMu   sync.Mutex
	ctl     net.Conn
	move    chan *moveReq // a move to a new connection the link makes itself: goaway, not_current
	liveAns chan bool
	// policies: the relay opened a policy stream on this connection (plan 088), so it takes report streams; the box
	// opens one on no other connection (an older relay closes a connection whose box opens a second stream).
	policies   atomic.Bool
	reports    reportGate
	deliveries deliveryGate // review m2: at most one delivery taken per DeliveryEvery
}

var (
	errPending   = errors.New("pairing redeemed; waiting for a human to confirm the fingerprint")
	errNotPaired = errors.New("not paired: no box id and no pairing code in link.yaml")
)

// welcomeRefusal is a relay's refusal in its Welcome; thisBox: one about this box's identity or pairing.
type welcomeRefusal struct {
	code    string
	thisBox bool
}

func (e *welcomeRefusal) Error() string {
	if e.thisBox {
		return fmt.Sprintf("the relay refused this box: %q", e.code)
	}
	return fmt.Sprintf("the relay refused: %q", e.code)
}

// Run keeps the box connected until ctx ends.
func (l *Link) Run(ctx context.Context) error {
	l.resumeUpgrades() // review m7: a ticket a restart cut short in its health window
	go l.runAuto(ctx)  // plan 088: the auto-update scheduler
	backoff := time.Second
	quietUnpaired := false // "not paired" is logged once, not every 15 s
	for ctx.Err() == nil {
		st, err := l.cfg.Store.LoadState()
		if err != nil {
			l.cfg.Log.Error("link.yaml", err)
			sleep(ctx, 30*time.Second)
			continue
		}
		c, wait, err := l.connect(ctx, st, true) // current() names c from before it takes a stream
		if err != nil {
			l.status.failed(err, l.cfg.Now())
			if wait == 0 {
				wait = backoff + time.Duration(rand.Int64N(int64(backoff)/2+1))
				backoff = min(backoff*2, time.Minute)
			}
			switch {
			case errors.Is(err, errPending):
			case errors.Is(err, errNotPaired):
				if !quietUnpaired {
					l.cfg.Log.Warn("link: " + err.Error() + "; waiting for `digi-erp-connector-link.exe pair <code>`")
					quietUnpaired = true
				}
			default:
				l.cfg.Log.Warn(fmt.Sprintf("link: %v; next try in %s", err, wait.Round(time.Second)))
			}
			if errors.Is(err, errPending) {
				sleep(ctx, wait) // a code redeemed: connect wrote the box id itself, link.yaml differs from st by no pair
			} else {
				l.waitToRetry(ctx, st, wait)
			}
			continue
		}
		backoff = time.Second
		l.serve(ctx, c)
	}
	return ctx.Err()
}

// waitToRetry sleeps wait before the next dial. A box not paired yet stops waiting once link.yaml's pairing code or
// relay differ from st's: a person ran pair again (plan 103 B3.6). It stops for a box id put into link.yaml too. The
// relay is compared as the link dials it: no relay line and a line that names the default are one relay. st is what
// the link tried last, so the file as it was wakes nothing, however often it is written again: the relay gets one
// Hello per refused code per wait. A file that cannot be read, or that holds no code to try (one caught half-written),
// is looked at again in PairPoll.
func (l *Link) waitToRetry(ctx context.Context, st State, wait time.Duration) {
	// A paired box's refusal is not pair's to change; a wait this short ends before the first look; and a Link that
	// New did not build has no PairPoll, which a ticker would panic on.
	if st.Box != "" || l.cfg.PairPoll <= 0 || wait <= l.cfg.PairPoll {
		sleep(ctx, wait)
		return
	}
	end := time.NewTimer(wait)
	defer end.Stop()
	poll := time.NewTicker(l.cfg.PairPoll)
	defer poll.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-end.C:
			return
		case <-poll.C:
			now, err := l.cfg.Store.LoadState()
			if err != nil {
				continue
			}
			if now.Box != "" || (now.PairCode != "" && (now.PairCode != st.PairCode || now.RelayURL() != st.RelayURL())) {
				l.cfg.Log.Info("link: link.yaml changed while the link waited; trying again now")
				return
			}
		}
	}
}

// setCurrent names the connection unsolicited reports go to (plan 088): the one the link serves.
func (l *Link) setCurrent(c *conn) {
	l.curMu.Lock()
	defer l.curMu.Unlock()
	l.cur = c
}

// current is the connection the link serves now, nil between connections.
func (l *Link) current() *conn {
	l.curMu.Lock()
	defer l.curMu.Unlock()
	return l.cur
}

// serve runs c until it dies, moving to a new connection first when the relay
// says so or the rotation is due (make-before-break).
func (l *Link) serve(ctx context.Context, c *conn) {
	rotate := time.NewTimer(l.rotateAfter())
	defer rotate.Stop()
	live := time.NewTicker(l.cfg.LiveEvery)
	defer live.Stop()
	for {
		var req *moveReq
		select {
		case <-ctx.Done():
			_ = c.sess.Close()
			if l.status.down(c.epoch) {
				l.writeSession() // the service stops: the marker no longer says connected
			}
			return
		case <-c.sess.CloseChan():
			l.cfg.Log.Warn(fmt.Sprintf("link: connection to %s (epoch %d) closed", c.relay, c.epoch))
			if l.status.down(c.epoch) {
				l.writeSession()
			}
			l.setCurrent(nil)
			return
		case <-live.C:
			go l.checkLive(c)
			continue
		case req = <-c.move:
			// A relay that asks to move on every round trip would have the box open TLS and WebSocket connections
			// without end, each old one held while a stream stays open: one move per 30 s at most (review 2026-11-15).
			l.moveMu.Lock()
			wait := 30*time.Second - l.cfg.Now().Sub(l.movedAt)
			l.moveMu.Unlock()
			if wait > 0 {
				sleep(ctx, wait)
			}
		case req = <-l.moveReqs:
			// relay-move (plan 103): signed, one at a time and never queued again, so not held back
		case <-rotate.C:
			req = &moveReq{reason: "rotation"}
		}
		l.moveMu.Lock()
		l.movedAt = l.cfg.Now()
		l.moveMu.Unlock()
		if req.url != "" { // relay-move (plan 103): its own path, answered once, never tried again on its own
			if next := l.moveTo(ctx, c, req); next != nil {
				c = next
				rotate.Reset(l.rotateAfter())
			}
			continue
		}
		reason := req.reason
		st, err := l.cfg.Store.LoadState()
		var next *conn
		if err == nil {
			next, _, err = l.connect(ctx, st, false) // current until the move is done: c
		}
		if err != nil {
			l.status.failed(err, l.cfg.Now())
			l.cfg.Log.Warn(fmt.Sprintf("link: moving (%s) failed: %v; staying on epoch %d for now", reason, err, c.epoch))
			go func(c *conn, reason string) { // try again shortly
				sleep(ctx, 5*time.Second)
				select {
				case c.move <- &moveReq{reason: reason}:
				default:
				}
			}(c, reason)
			continue
		}
		l.cfg.Log.Info(fmt.Sprintf("link: moved (%s) from epoch %d to %d", reason, c.epoch, next.epoch))
		_ = c.sess.GoAway()
		go drain(c)
		c = next
		l.setCurrent(c)
		rotate.Reset(l.rotateAfter())
	}
}

func (l *Link) rotateAfter() time.Duration {
	spread := l.cfg.RotateEvery / 10
	if spread <= 0 {
		return l.cfg.RotateEvery
	}
	return l.cfg.RotateEvery - spread + time.Duration(rand.Int64N(int64(2*spread)))
}

// drain closes an old connection once its streams are done (at most 12 min:
// a /c/ call's deadline at the relay is 11).
func drain(c *conn) {
	deadline := time.Now().Add(12 * time.Minute)
	for c.sess.NumStreams() > 1 && time.Now().Before(deadline) { // the control stream stays open
		time.Sleep(500 * time.Millisecond)
	}
	_ = c.sess.Close()
}

// connect dials the relay link.yaml names. serving says the connection is the one the link serves from now on (Run's;
// not a move's next, which becomes current only once the move is done): current() names it before the box accepts a
// stream on it and before link-status or the session marker say connected — else a command the relay sends the moment
// it has the connection finds no current one, and relay-move answers not_connected (Windows CI, 2026-12-02).
func (l *Link) connect(ctx context.Context, st State, serving bool) (*conn, time.Duration, error) {
	if st.Box == "" && st.PairCode == "" {
		// A code stored by `pair` (setup, or the person later) is picked up within 15 s.
		return nil, 15 * time.Second, errNotPaired
	}
	dctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(dctx, st.RelayURL(), &websocket.DialOptions{HTTPClient: l.cfg.HTTPClient})
	if err != nil {
		return nil, 0, fmt.Errorf("dial %s: %w", st.RelayURL(), err)
	}
	var ch linkproto.Challenge
	if err := wsjson.Read(dctx, ws, &ch); err != nil {
		_ = ws.CloseNow()
		return nil, 0, fmt.Errorf("challenge: %w", err)
	}
	hello := linkproto.Hello{Box: st.Box, Build: l.cfg.Build, Host: l.cfg.Host, Domain: l.cfg.Domain, DomainRole: l.cfg.DomainRole}
	if st.Box == "" {
		hello.PairCode = st.PairCode
	}
	linkproto.SignHello(l.cfg.Keys, &hello, ch)
	if err := wsjson.Write(dctx, ws, hello); err != nil {
		_ = ws.CloseNow()
		return nil, 0, fmt.Errorf("hello: %w", err)
	}
	var w linkproto.Welcome
	if err := wsjson.Read(dctx, ws, &w); err != nil {
		_ = ws.CloseNow()
		return nil, 0, fmt.Errorf("welcome: %w", err)
	}
	if !w.OK {
		_ = ws.CloseNow()
		switch w.Code {
		case linkproto.CodePending:
			if hello.PairCode != "" && linkproto.ValidBoxID(w.Box) {
				st.Box, st.PairCode = w.Box, ""
				if err := l.cfg.Store.SaveState(st); err != nil {
					return nil, 0, fmt.Errorf("saving the box id %s: %w", w.Box, err)
				}
				l.cfg.Log.Info(fmt.Sprintf("link: pairing code redeemed: box %s, fingerprint %s; waiting for confirmation",
					w.Box, l.cfg.Keys.Public().Fingerprint()))
			}
			return nil, l.cfg.PendingRetry, errPending
		case linkproto.CodeBoxKeyChanged, linkproto.CodeBoxUnknown, linkproto.CodePairExpired, linkproto.CodeBadPairCode, codeBoxDisabled:
			return nil, 10 * time.Minute, &welcomeRefusal{code: w.Code, thisBox: true}
		}
		return nil, 0, &welcomeRefusal{code: w.Code}
	}
	ws.SetReadLimit(8 << 20) // yamux frames exceed the library's 32 KiB default (plan 083 §10 finding 2)
	nc := websocket.NetConn(context.Background(), ws, websocket.MessageBinary)
	sess, err := yamux.Server(nc, YamuxConfig())
	if err != nil {
		_ = nc.Close()
		return nil, 0, err
	}
	ctl, err := sess.OpenStream()
	if err == nil {
		_, err = ctl.Write([]byte{linkproto.StreamControl})
	}
	if err != nil {
		_ = sess.Close()
		return nil, 0, fmt.Errorf("control stream: %w", err)
	}
	c := &conn{sess: sess, epoch: w.Epoch, relay: w.Relay, url: st.RelayURL(), ctl: ctl, move: make(chan *moveReq, 4), liveAns: make(chan bool, 1)}
	if serving {
		l.setCurrent(c)
	}
	go l.readControl(c)
	go l.accept(c)
	l.cfg.Log.Info(fmt.Sprintf("link: connected to %q as %q (epoch %d)", w.Relay, w.Box, w.Epoch))
	l.status.up(w.Epoch, w.Relay, l.cfg.Now())
	l.writeSession()
	return c, 0, nil
}

func (l *Link) readControl(c *conn) {
	for {
		var m linkproto.Control
		if err := linkproto.ReadJSONFrame(c.ctl, linkproto.MaxControlFrame, &m); err != nil {
			return
		}
		switch m.T {
		case linkproto.CtlGoAway:
			l.cfg.Log.Info(fmt.Sprintf("link: the relay asks to move (%q)", m.Reason))
			select {
			case c.move <- &moveReq{reason: "goaway"}:
			default:
			}
		case linkproto.CtlLive:
			select {
			case c.liveAns <- m.Current != nil && *m.Current:
			default:
			}
		}
	}
}

// checkLive asks the relay whether c is still the connection it routes to, and acts on the answer.
func (l *Link) checkLive(c *conn) {
	current, err := l.liveCheck(c)
	switch {
	case errors.Is(err, errLiveClosed):
	case errors.Is(err, errLiveTimeout):
		l.cfg.Log.Warn(fmt.Sprintf("link: no liveness answer in %s; reconnecting", l.cfg.LiveTimeout))
		_ = c.sess.Close()
	case err != nil:
		_ = c.sess.Close()
	case !current:
		select {
		case c.move <- &moveReq{reason: "not_current"}:
		default:
		}
	case l.status.live(c.epoch, l.cfg.Now()):
		l.writeSession() // plan 088: the runner's health check reads when the relay last confirmed this connection
	}
}

var (
	errLiveTimeout = errors.New("no liveness answer")
	errLiveClosed  = errors.New("the connection closed")
)

// liveCheck asks the relay whether c is the connection it routes to and waits for the answer (LiveTimeout): the
// question only, nothing acted on (relay-move waits for current:true with it).
func (l *Link) liveCheck(c *conn) (current bool, err error) {
	c.ctlMu.Lock()
	_ = c.ctl.SetWriteDeadline(time.Now().Add(5 * time.Second))
	err = linkproto.WriteJSONFrame(c.ctl, linkproto.Control{T: linkproto.CtlLiveQuery, Epoch: c.epoch})
	c.ctlMu.Unlock()
	if err != nil {
		return false, fmt.Errorf("liveness query: %w", err)
	}
	t := time.NewTimer(l.cfg.LiveTimeout)
	defer t.Stop()
	select {
	case current = <-c.liveAns:
		return current, nil
	case <-t.C:
		return false, errLiveTimeout
	case <-c.sess.CloseChan():
		return false, errLiveClosed
	}
}

func (l *Link) accept(c *conn) {
	for {
		st, err := c.sess.AcceptStream()
		if err != nil {
			return
		}
		go l.handleStream(c, st)
	}
}

// YamuxConfig is both ends' session configuration.
func YamuxConfig() *yamux.Config {
	cfg := yamux.DefaultConfig()
	cfg.EnableKeepAlive = true
	cfg.KeepAliveInterval = 20 * time.Second
	cfg.ConnectionWriteTimeout = 30 * time.Second
	cfg.MaxStreamWindowSize = 256 << 10
	cfg.LogOutput = io.Discard
	return cfg
}

func sleep(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}
