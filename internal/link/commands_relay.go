package link

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"github.com/digitrade-e/digi-erp-connector/pkg/linkproto"
)

// relay-move (plan 103 D7, v1.0.54): a signed command that moves the box to another relay make-before-break. The serve
// loop dials the target, waits until that relay says the new connection is the one it routes to (live?, current:true),
// saves link.yaml, waits moveSettle more, and only then sends the old session GOAWAY: no call fails on the way. A target
// that refuses the box, never says current:true, or a link.yaml that cannot be written leaves the box exactly where it
// was — and a failed relay-move is never tried again on its own (the link's own moves are: rotation, goaway,
// not_current).

// CommandRelayMove is answered by the link itself: 0 args, stdin {"relay":"wss://<host>/link"}; exit 0 moved (or
// already_there), 1 not.
const CommandRelayMove = "relay-move"

// relay-move's codes, besides the Welcome refusals it passes on (box_unknown, box_disabled, pending_confirmation,
// box_key_changed), upgrade_running and state_unreadable.
const (
	CodeMoveTargetRefused = "move_target_refused" // not wss://<a relay's own name>/link
	CodeMoveSpecInvalid   = "spec_invalid"        // stdin is not {"relay":"..."}
	CodeAlreadyThere      = "already_there"       // the box is connected to that relay and link.yaml names it (exit 0)
	CodeMoveRunning       = "move_running"        // another relay-move is in progress: refused at once
	CodePreflightFailed   = "preflight_failed"    // the preflight against the target has a STOP (checks)
	CodeNotConnected      = "not_connected"       // no connection to move from
	CodeDialFailed        = "dial_failed"
	CodeNotCurrent        = "not_current"        // the new relay never said current:true within moveLiveWait
	CodeStateWriteFailed  = "state_write_failed" // link.yaml could not be written: the new connection is closed
	CodeMoveTimeout       = "move_timeout"       // the command stopped waiting (Config.MoveWait); nothing is saved after it
	codeBoxDisabled       = "box_disabled"
)

const (
	// moveLiveWait is the most the new relay may take to say current:true; moveLivePoll the pause between asks.
	moveLiveWait = 10 * time.Second
	moveLivePoll = 250 * time.Millisecond
	// moveSettle is how long after the save the old session gets GOAWAY: the relay writes Welcome before it adopts a
	// connection (connector-link auth/link.go), so a GOAWAY at once could reset a call the old relay had already
	// forwarded; after current:true and these seconds the new relay serves the box's calls itself.
	moveSettle = 3 * time.Second
	// defaultMoveWait is how long the command waits for the serve loop (Config.MoveWait).
	defaultMoveWait = 90 * time.Second
)

// moveTarget is a relay's own name: the Hub's, link.digitrade-admin.org, or one label under relay.digitrade-admin.org —
// a client's VM relay, l-<label>.relay.digitrade-admin.org, in a zone of its own (plan 103 D4; the Launchpad owner,
// 2026-12-02) — never a host of anyone else's.
var moveTarget = regexp.MustCompile(`^(link\.digitrade-admin\.org|[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.relay\.digitrade-admin\.org)$`)

// validMoveTarget is raw as wss://<host>/link when it is exactly that — wss, no user, port 443 or none, path /link,
// no query or fragment, host matching moveTarget — and refuses anything else.
func validMoveTarget(raw string) (string, error) {
	refused := &linkproto.Refusal{Code: CodeMoveTargetRefused}
	u, err := url.Parse(raw)
	if err != nil || strings.Contains(raw, "#") || u.Scheme != "wss" || u.Opaque != "" || u.User != nil || u.Path != "/link" || u.RawPath != "" ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawFragment != "" {
		return "", refused
	}
	if p := u.Port(); p != "" && p != "443" {
		return "", refused
	}
	host := u.Hostname()
	if !moveTarget.MatchString(host) {
		return "", refused
	}
	return "wss://" + host + "/link", nil
}

// moveReq asks the serve loop to move to a new connection. url "" = link.yaml's relay (rotation, goaway, not_current:
// unchanged); otherwise relay-move's target, answered once on done.
type moveReq struct {
	ctx    context.Context // relay-move's: cancelled when the command stops waiting
	url    string
	reason string // for the log
	done   chan moveResult
	// claimed is set by whichever comes first: the serve loop about to save link.yaml, or the command giving up. So a
	// late success never saves after move_timeout was answered, and a save under way is never answered move_timeout.
	claimed atomic.Bool
}

func (r *moveReq) claim() bool { return r.claimed.CompareAndSwap(false, true) }

// moveResult is relay-move's answer.
type moveResult struct {
	Moved  bool    `json:"moved"`
	Code   string  `json:"code,omitempty"`
	From   string  `json:"from,omitempty"`
	To     string  `json:"to,omitempty"`
	Epoch  int64   `json:"epoch,omitempty"`  // the new connection's
	Checks []Check `json:"checks,omitempty"` // the preflight's, when it stopped the move
}

func init() {
	selfCommands[CommandRelayMove] = (*Link).relayMove
}

func (l *Link) relayMove(_ linkproto.Envelope, stdin []byte) ([]byte, int) {
	res := l.relayMoveCheck(stdin)
	switch {
	case res.Moved:
		return answer(res, 0) // the serve loop logged the move
	case res.Code == CodeAlreadyThere:
		l.cfg.Log.Info("link: relay-move: already connected to " + res.To)
		return answer(res, 0)
	}
	if res.To == "" { // the target was refused: its text is not repeated here
		l.cfg.Log.Warn("link: relay-move refused: " + res.Code)
	} else {
		l.cfg.Log.Warn(fmt.Sprintf("link: relay-move to %s refused: %s", res.To, res.Code))
	}
	return answer(res, 1)
}

// relayMoveCheck runs relay-move's checks, in order, then hands the move to the serve loop.
func (l *Link) relayMoveCheck(stdin []byte) moveResult {
	var in struct {
		Relay string `json:"relay"`
	}
	if err := decodeStrictJSON(stdin, &in); err != nil {
		return moveResult{Code: CodeMoveSpecInvalid}
	}
	target, err := validMoveTarget(in.Relay)
	if err != nil {
		return moveResult{Code: CodeMoveTargetRefused}
	}
	// A mutex of its own (the serve loop holds moveMu for its throttle), never waited for: a second move waiting here
	// would hold the other of the two command slots, and link-status — what a move is watched with — would be refused.
	if !l.relayMoveMu.TryLock() {
		return moveResult{Code: CodeMoveRunning, To: target}
	}
	defer l.relayMoveMu.Unlock()
	res := moveResult{To: target}
	if busy, _ := runningTicket(l.upgradeDataDir(), l.cfg.Now()); busy {
		res.Code = CodeUpgradeRunning // the setup is about to stop this service: no move under it
		return res
	}
	st, err := l.cfg.Store.LoadState()
	if err != nil || st.UnknownKeys() {
		res.Code = codeStateUnreadable // a rewrite would drop the key the link does not know
		return res
	}
	cur := l.current()
	if cur == nil {
		res.Code = CodeNotConnected
		return res
	}
	res.From = withoutCredentials(cur.url)
	// already there: connected to the target, and link.yaml names it — else the next reconnect would go elsewhere,
	// and the move runs (to the same relay, make-before-break) to put it right
	if sameRelay(cur.url, target) && sameRelay(st.RelayURL(), target) {
		res.Code = CodeAlreadyThere
		return res
	}
	if checks := l.preflightMove(st, target); PreflightExit(checks) == 1 {
		res.Code, res.Checks = CodePreflightFailed, checks
		return res
	}
	return l.handOverMove(res)
}

// sameRelay says whether url is target (canonical, validMoveTarget's) once made canonical too.
func sameRelay(url, target string) bool {
	c, err := validMoveTarget(url)
	return err == nil && c == target
}

// preflightMove is setup's preflight against target, without its administrator and Windows checks (PlatformPreflight):
// the proxy this link uses, DNS, the way out, HTTPS, TLS, the clock, the WebSocket. It writes nothing.
func (l *Link) preflightMove(st State, target string) []Check {
	env := PreflightEnv{State: State{Relay: target, Proxy: st.Proxy}, Proxy: l.cfg.Proxy, Now: l.cfg.Now}
	if l.cfg.MovePreflight != nil {
		l.cfg.MovePreflight(&env)
	}
	return Preflight(context.Background(), env)
}

// handOverMove gives the move to the serve loop and waits for its answer, at most Config.MoveWait; then it cancels the
// move and answers move_timeout — unless the serve loop is already saving link.yaml, whose answer comes within
// moveSettle. The request goes to the link, not to a connection: whichever serve loop runs takes it, so a move the link
// is making on its own meanwhile (rotation, a relay's GOAWAY) never strands it. The answer leaves over this command's
// stream, on the connection it came on: drain waits for it.
func (l *Link) handOverMove(res moveResult) moveResult {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req := &moveReq{ctx: ctx, url: res.To, reason: CommandRelayMove, done: make(chan moveResult, 1)}
	timer := time.NewTimer(l.cfg.MoveWait)
	defer timer.Stop()
	select {
	case l.moveReqs <- req:
	case <-timer.C:
		res.Code = CodeMoveTimeout // never handed over: nothing to call off
		return res
	}
	select {
	case r := <-req.done:
		return r
	case <-timer.C:
	}
	cancel()
	select {
	case r := <-req.done: // answered meanwhile
		return r
	default:
	}
	if req.claim() {
		res.Code = CodeMoveTimeout
		return res
	}
	return <-req.done
}

// moveTo is relay-move's half in the serve loop: it answers req exactly once, and returns the new connection once the
// box has moved — nil when it stays on old, as it was (status and session marker included).
func (l *Link) moveTo(ctx context.Context, old *conn, req *moveReq) *conn {
	res := moveResult{From: withoutCredentials(old.url), To: req.url}
	defer func() { req.done <- res }()
	if req.ctx.Err() != nil { // the command stopped waiting before this loop took it: nothing is dialled
		res.Code = CodeMoveTimeout
		return nil
	}
	st, err := l.cfg.Store.LoadState()
	if err != nil || st.UnknownKeys() || st.Box == "" {
		res.Code = codeStateUnreadable
		return nil
	}
	st.Relay = req.url
	// the dial and the wait for current:true end with the service, or when the command stops waiting
	dctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(req.ctx, cancel)
	defer stop()
	before := l.status.snapshot()
	next, _, err := l.connect(dctx, st, false) // current only once the move is saved
	if err != nil {
		l.status.failed(err, l.cfg.Now())
		res.Code = moveDialCode(err)
		l.cfg.Log.Warn(fmt.Sprintf("link: relay-move to %s failed: %v; staying on epoch %d", req.url, err, old.epoch))
		return nil
	}
	stay := func(code, why string) *conn {
		_ = next.sess.Close()
		l.status.restore(before) // connect said the new epoch: say the old one again
		l.writeSession()
		res.Code = code
		l.cfg.Log.Warn(fmt.Sprintf("link: relay-move to %s: %s; epoch %d closed, staying on epoch %d", req.url, why, next.epoch, old.epoch))
		return nil
	}
	if !l.waitCurrent(dctx, next) {
		if dctx.Err() != nil {
			return stay(CodeMoveTimeout, "the command stopped waiting")
		}
		return stay(CodeNotCurrent, fmt.Sprintf("the relay did not say the connection is current within %s", moveLiveWait))
	}
	if req.ctx.Err() != nil || !req.claim() {
		return stay(CodeMoveTimeout, "the command stopped waiting")
	}
	if err := l.saveRelay(req.url); err != nil {
		return stay(CodeStateWriteFailed, "link.yaml: "+err.Error())
	}
	sleep(ctx, moveSettle)
	l.cfg.Log.Info(fmt.Sprintf("link: moved (%s) from %s epoch %d to %s epoch %d", req.reason, res.From, old.epoch, req.url, next.epoch))
	_ = old.sess.GoAway()
	go drain(old)
	l.setCurrent(next)
	res.Moved, res.Epoch = true, next.epoch
	return next
}

// waitCurrent asks c's relay, until it says c is the connection it routes to, for at most moveLiveWait. The time
// running out or ctx ending closes c.
func (l *Link) waitCurrent(ctx context.Context, c *conn) bool {
	ctx, cancel := context.WithTimeout(ctx, moveLiveWait)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { _ = c.sess.Close() })
	defer stop()
	pause := time.NewTimer(moveLivePoll)
	defer pause.Stop()
	for {
		if current, err := l.liveCheck(c); err == nil && current {
			return stop() // false: the time ran out meanwhile, and c is closed
		}
		pause.Reset(moveLivePoll)
		select {
		case <-ctx.Done():
			return false
		case <-c.sess.CloseChan():
			return false
		case <-pause.C:
		}
	}
}

// saveRelay names target in link.yaml and changes nothing else. The file is read again here, so an edit the client's
// IT made meanwhile (admin: false, say) is kept, and one that no longer reads, or names a key this build does not know,
// is not rewritten (the rewrite would drop that key).
func (l *Link) saveRelay(target string) error {
	st, err := l.cfg.Store.LoadState()
	if err != nil {
		return err
	}
	if st.UnknownKeys() {
		return errors.New("it names a key this build does not know")
	}
	st.Relay = target
	return l.cfg.Store.SaveState(st)
}

// moveDialCode is a failed dial's answer: the target relay's refusal as it said it, else dial_failed.
func moveDialCode(err error) string {
	if errors.Is(err, errPending) {
		return linkproto.CodePending
	}
	var w *welcomeRefusal
	if errors.As(err, &w) {
		switch w.code {
		case linkproto.CodeBoxUnknown, linkproto.CodeBoxKeyChanged, codeBoxDisabled:
			return w.code
		}
	}
	return CodeDialFailed
}
