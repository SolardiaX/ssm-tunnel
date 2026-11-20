package tunnel

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"sync"
	"time"

	"ssm-tunnel/internal/relay"
)

// Time budgets.
const (
	ReadyTimeout   = 30 * time.Second // wait for the plugin to be ready
	DialTimeout    = 5 * time.Second  // dial the plugin's port: keep it short, close the client right away on failure (4.5)
	TerminateAfter = 15 * time.Second // budget for the background TerminateSession
	maxDialFails   = 3                // consecutive dial failures before the tunnel is marked failed (4.6)
)

// State is the tunnel state.
type State int

const (
	StateStopped State = iota
	StateConnecting
	StateConnected
	StateDraining
)

// Session is the result of StartSession.
type Session struct {
	ID       string
	Response []byte // response JSON handed to the plugin; contains the token, never log it
	Request  []byte
	Endpoint string
}

// Proc is a running plugin (implemented by plugin.Process; tests use a fake).
type Proc interface {
	WaitReady(ctx context.Context, timeout time.Duration) (int, error)
	SessionID() string
	OnSessionChange(func(string))
	Reaped() <-chan struct{}
	Stopped() bool
	Stop()
	Tail() []string
}

// Deps are the external capabilities a tunnel uses; all of them can be injected.
type Deps struct {
	StartSession     func(ctx context.Context) (*Session, error)
	StartPlugin      func(s *Session) (Proc, error)
	TerminateSession func(ctx context.Context, sessionID string) error
	// PushKey pushes the public key for SSH tunnels each time a connection arrives; nil means no push
	// (RDP etc.).
	PushKey func(ctx context.Context) (fingerprint string, err error)
	// OnEvent receives state changes and events that need a notification; it must not block.
	OnEvent func(Event)
	// OnSessionID is called when the session ID changes (to write the pids/ record); an empty string
	// means the session has ended.
	OnSessionID func(id string)
	Log         *slog.Logger
	Now         func() time.Time
	Listen      listenFunc
}

// Options are the tunnel's timing parameters (effective values from the config).
type Options struct {
	LocalPort         int
	IdleTimeout       time.Duration // 0 means the app never disconnects automatically
	StartupGrace      time.Duration
	IdleSessionWindow time.Duration
}

// EventKind is the event type.
type EventKind int

const (
	EventConnected EventKind = iota
	EventStopped
	EventConnOpened
	EventConnClosed
	EventKeyPushed
	EventKeyPushFailed
	EventDialFailed
	EventSessionChanged
)

// Event is an event emitted by a tunnel.
type Event struct {
	Kind        EventKind
	Reason      Reason
	Err         error
	Active      int
	Fingerprint string
	SessionID   string
	PluginPort  int
}

// Tunnel is a running tunnel. A Tunnel is used only once: create a new one after Stop.
type Tunnel struct {
	opts Options
	deps Deps

	mu         sync.Mutex
	state      State
	active     int
	lastActive time.Time
	idleTimer  *time.Timer
	reason     Reason
	lastErr    error
	sessionID  string
	pluginPort int
	dialFails  int

	listeners *loopbackListeners
	proc      Proc
	cancel    context.CancelFunc
	done      chan struct{}
	bg        sync.WaitGroup
}

// New creates a tunnel without connecting it.
func New(opts Options, deps Deps) *Tunnel {
	if deps.Now == nil {
		deps.Now = time.Now
	}
	if deps.Log == nil {
		deps.Log = slog.New(slog.DiscardHandler)
	}
	if deps.OnEvent == nil {
		deps.OnEvent = func(Event) {}
	}
	return &Tunnel{opts: opts, deps: deps, done: make(chan struct{})}
}

// Done is closed once the tunnel has ended (for any reason).
func (t *Tunnel) Done() <-chan struct{} { return t.done }

// Result returns the termination reason and error (only error reasons carry an error).
func (t *Tunnel) Result() (Reason, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.reason, t.lastErr
}

// PluginPort returns the port the plugin is listening on (0 until connected).
func (t *Tunnel) PluginPort() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.pluginPort
}

// Status returns the current state and the number of active connections.
func (t *Tunnel) Status() (State, int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.state, t.active
}

// Connect establishes the tunnel (steps 3-5 and 7 of 4.5). A failure at any step rolls back
// completely: never leave a port that listens but cannot forward, or clients would connect and hang.
func (t *Tunnel) Connect(ctx context.Context) error {
	t.mu.Lock()
	if t.state != StateStopped || t.reason != ReasonNone {
		t.mu.Unlock()
		return errors.New("tunnel was already connected; create a new one after it stops")
	}
	t.state = StateConnecting
	t.mu.Unlock()

	// fail rolls back and records the termination reason. When r is ReasonNone it is classified from
	// the SDK error type.
	fail := func(err error, r Reason, cleanup func()) error {
		if cleanup != nil {
			cleanup()
		}
		if r == ReasonNone {
			r = Classify(err)
		}
		t.mu.Lock()
		t.state, t.reason = StateStopped, r
		if r.IsError() {
			t.lastErr = err // only error reasons are written to lastError (4.5)
		}
		t.mu.Unlock()
		close(t.done)
		t.deps.OnEvent(Event{Kind: EventStopped, Reason: r, Err: t.lastErr})
		return err
	}

	// Step 3: bind both stacks directly; do not check for a free port first and then bind (TOCTOU).
	ls, err := listenLoopback(t.opts.LocalPort, t.deps.Listen)
	if err != nil {
		return fail(err, ReasonNone, nil)
	}
	// Step 4: StartSession.
	sess, err := t.deps.StartSession(ctx)
	if err != nil {
		return fail(err, ReasonNone, func() { ls.Close() })
	}
	terminate := func(id string) {
		if id == "" || t.deps.TerminateSession == nil {
			return
		}
		tctx, cancel := context.WithTimeout(context.Background(), TerminateAfter)
		defer cancel()
		if err := t.deps.TerminateSession(tctx, id); err != nil {
			t.deps.Log.Warn("TerminateSession failed; leaving it for cleanup at next startup", "session", id, "err", err)
		}
	}
	t.setSessionID(sess.ID)

	// Step 5: start the plugin and wait until it actually accepts connections.
	proc, err := t.deps.StartPlugin(sess)
	if err != nil {
		return fail(err, ReasonNone, func() { ls.Close(); terminate(sess.ID); t.setSessionID("") })
	}
	proc.OnSessionChange(func(id string) {
		if id == t.currentSessionID() {
			return // the plugin's first banner is the ID StartSession returned; not a change
		}
		t.setSessionID(id)
		t.deps.OnEvent(Event{Kind: EventSessionChanged, SessionID: id})
	})
	port, err := proc.WaitReady(ctx, ReadyTimeout)
	if err != nil {
		r := classifyPluginOutput(proc.Tail())
		if r != ReasonPluginDied {
			err = fmt.Errorf("%s: %w", r, err)
		}
		if ctx.Err() != nil {
			r = ReasonUserStop // the user pressed Ctrl-C while waiting for readiness
		}
		return fail(err, r, func() {
			ls.Close()
			proc.Stop()
			terminate(t.takeSessionID())
		})
	}

	sctx, cancel := context.WithCancel(context.Background())
	t.mu.Lock()
	t.listeners, t.proc, t.pluginPort, t.cancel = ls, proc, port, cancel
	t.state = StateConnected
	t.lastActive = t.deps.Now()
	// Startup grace: if no connection arrives within startup_grace after connecting, disconnect
	// automatically.
	if t.opts.StartupGrace > 0 {
		t.idleTimer = time.AfterFunc(t.opts.StartupGrace, t.idleFire)
	}
	t.mu.Unlock()

	for _, l := range []net.Listener{ls.V4, ls.V6} {
		if l == nil {
			continue
		}
		t.bg.Add(1)
		go func() {
			defer t.bg.Done()
			relay.Serve(sctx, l, t.handle, t.deps.Log)
		}()
	}
	go t.watchPlugin(proc)
	t.deps.OnEvent(Event{Kind: EventConnected, PluginPort: port, SessionID: t.currentSessionID()})
	return nil
}

func (t *Tunnel) setSessionID(id string) {
	t.mu.Lock()
	t.sessionID = id
	t.mu.Unlock()
	if t.deps.OnSessionID != nil {
		t.deps.OnSessionID(id)
	}
}

func (t *Tunnel) currentSessionID() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.sessionID
}

// takeSessionID takes and clears the recorded session ID under the lock; otherwise background cleanup
// would see a "live" ID pointing at a dead session (4.5).
func (t *Tunnel) takeSessionID() string {
	t.mu.Lock()
	id := t.sessionID
	t.sessionID = ""
	t.mu.Unlock()
	if t.deps.OnSessionID != nil {
		t.deps.OnSessionID("")
	}
	return id
}

// watchPlugin ends the tunnel when the plugin exits on its own, telling a server-side idle timeout
// apart from a real failure.
func (t *Tunnel) watchPlugin(p Proc) {
	<-p.Reaped()
	if p.Stopped() {
		return // we ended it ourselves; Stop handles it
	}
	t.mu.Lock()
	idleFor := t.deps.Now().Sub(t.lastActive) // wall-clock difference, not counting timer ticks (4.12)
	noConns := t.active == 0
	t.mu.Unlock()
	r := classifyPluginOutput(p.Tail())
	if r == ReasonPluginDied && noConns && t.opts.IdleSessionWindow > 0 && idleFor >= t.opts.IdleSessionWindow {
		r = ReasonServerIdle
	}
	t.stop(r, false)
}

// Stop disconnects the tunnel. It may be called repeatedly: the idle timer, plugin exit, user action,
// or the UI disconnecting can all trigger it. The first call decides the reason; later calls return
// immediately.
func (t *Tunnel) Stop(r Reason) { t.stop(r, false) }

// idleFire is the idle timer callback. The check and the state transition happen in one critical
// section; otherwise "see 0 connections -> unlock -> a new connection is accepted -> keep tearing
// down" would cut off a connection the user just opened (4.7).
func (t *Tunnel) idleFire() { t.stop(ReasonIdle, true) }

func (t *Tunnel) stop(r Reason, onlyIfIdle bool) {
	t.mu.Lock()
	if t.state != StateConnected {
		t.mu.Unlock()
		return
	}
	if onlyIfIdle && t.active > 0 {
		t.mu.Unlock()
		return
	}
	t.state = StateDraining // the accept path rejects new connections in this state
	t.reason = r
	if r.IsError() {
		t.lastErr = errors.New(r.String())
	}
	if t.idleTimer != nil {
		t.idleTimer.Stop()
	}
	ls, proc, cancel := t.listeners, t.proc, t.cancel
	t.mu.Unlock()

	// Fixed termination order (4.5): take and clear the session ID -> kill the process group -> wait
	// for it to be reaped -> TerminateSession in the background.
	id := t.takeSessionID()
	cancel()
	ls.Close() // close the local listeners now: new client connections get Connection refused instead of hanging
	proc.Stop()
	t.bg.Add(1)
	go func() {
		defer t.bg.Done()
		if id == "" || t.deps.TerminateSession == nil {
			return
		}
		tctx, c := context.WithTimeout(context.Background(), TerminateAfter)
		defer c()
		if err := t.deps.TerminateSession(tctx, id); err != nil {
			t.deps.Log.Warn("TerminateSession failed; leaving it for cleanup at next startup", "session", id, "err", err)
		}
	}()

	t.mu.Lock()
	t.state = StateStopped
	err := t.lastErr
	t.mu.Unlock()
	close(t.done)
	t.deps.OnEvent(Event{Kind: EventStopped, Reason: r, Err: err})
}

// Wait waits for all background work (accept loops, TerminateSession) to finish. Called with a
// timeout during graceful shutdown.
func (t *Tunnel) Wait(timeout time.Duration) bool {
	ch := make(chan struct{})
	go func() { t.bg.Wait(); close(ch) }()
	select {
	case <-ch:
		return true
	case <-time.After(timeout):
		return false
	}
}

// connOpened returns false if the tunnel is already disconnecting; the caller must close the client
// connection right away (4.7).
func (t *Tunnel) connOpened() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.state != StateConnected {
		return false
	}
	t.active++
	if t.idleTimer != nil {
		t.idleTimer.Stop() // fine even if the timer already fired: the callback takes the same lock and checks active
	}
	return true
}

func (t *Tunnel) connClosed() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.active--
	t.lastActive = t.deps.Now()
	if t.state != StateConnected {
		return // tunnel is already disconnecting; do not re-arm the timer
	}
	if t.active == 0 && t.opts.IdleTimeout > 0 {
		if t.idleTimer == nil {
			t.idleTimer = time.AfterFunc(t.opts.IdleTimeout, t.idleFire)
		} else {
			t.idleTimer.Reset(t.opts.IdleTimeout)
		}
	}
}

func (t *Tunnel) handle(client net.Conn) {
	defer client.Close()
	if !t.connOpened() {
		return
	}
	t.mu.Lock()
	active := t.active
	port := t.pluginPort
	t.mu.Unlock()
	t.deps.OnEvent(Event{Kind: EventConnOpened, Active: active})
	defer func() {
		t.connClosed()
		_, n := t.Status()
		t.deps.OnEvent(Event{Kind: EventConnClosed, Active: n})
	}()

	// Read no bytes from the client: the push is triggered by the connection arriving, not by its
	// content (4.6).
	if t.deps.PushKey != nil {
		fp, err := t.deps.PushKey(context.Background())
		if err != nil {
			// SSH gives us no way to send error text to the client: close fast and log the reason clearly (4.6).
			t.deps.OnEvent(Event{Kind: EventKeyPushFailed, Err: err})
			return
		}
		t.deps.OnEvent(Event{Kind: EventKeyPushed, Fingerprint: fp})
	}

	upstream, err := net.DialTimeout("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), DialTimeout)
	if err != nil {
		t.dialFailed(err)
		return
	}
	t.mu.Lock()
	t.dialFails = 0
	t.mu.Unlock()
	relay.Pipe(client, upstream, 0)
}

// dialFailed: when the plugin hangs or becomes a zombie, the process and its listener are still
// there, which is exactly "listening but cannot forward". After maxDialFails consecutive failures,
// mark the tunnel failed and disconnect instead of silently closing client connections one by one (4.6).
func (t *Tunnel) dialFailed(err error) {
	t.mu.Lock()
	t.dialFails++
	n := t.dialFails
	t.mu.Unlock()
	t.deps.OnEvent(Event{Kind: EventDialFailed, Err: err})
	if n >= maxDialFails {
		go t.stop(ReasonPluginDied, false)
	}
}
