package tunnel

import (
	"context"
	"errors"
	"io"
	"net"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/aws/smithy-go"
)

type fakeProc struct {
	mu       sync.Mutex
	l        net.Listener
	sid      string
	onChange func(string)
	tail     []string
	readyErr error
	block    bool // WaitReady blocks until ctx is canceled
	reaped   chan struct{}
	stopped  bool
	once     sync.Once
}

func newFakeProc(t *testing.T) *fakeProc {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() { io.Copy(c, c); c.Close() }()
		}
	}()
	return &fakeProc{l: l, sid: "alice-0aaa", reaped: make(chan struct{})}
}

func (p *fakeProc) WaitReady(ctx context.Context, _ time.Duration) (int, error) {
	if p.block {
		<-ctx.Done()
		return 0, ctx.Err()
	}
	if p.readyErr != nil {
		p.die(nil)
		return 0, p.readyErr
	}
	return p.l.Addr().(*net.TCPAddr).Port, nil
}
func (p *fakeProc) SessionID() string              { p.mu.Lock(); defer p.mu.Unlock(); return p.sid }
func (p *fakeProc) OnSessionChange(f func(string)) { p.mu.Lock(); p.onChange = f; p.mu.Unlock() }
func (p *fakeProc) Reaped() <-chan struct{}        { return p.reaped }
func (p *fakeProc) Tail() []string                 { p.mu.Lock(); defer p.mu.Unlock(); return p.tail }
func (p *fakeProc) Stopped() bool                  { p.mu.Lock(); defer p.mu.Unlock(); return p.stopped }
func (p *fakeProc) Stop()                          { p.mu.Lock(); p.stopped = true; p.mu.Unlock(); p.die(nil) }
func (p *fakeProc) die(tail []string) {
	p.once.Do(func() {
		p.mu.Lock()
		p.tail = append(p.tail, tail...)
		p.mu.Unlock()
		p.l.Close()
		close(p.reaped)
	})
}
func (p *fakeProc) rotate(id string) {
	p.mu.Lock()
	p.sid = id
	f := p.onChange
	p.mu.Unlock()
	f(id)
}

type harness struct {
	t          *testing.T
	tn         *Tunnel
	proc       *fakeProc
	port       int
	mu         sync.Mutex
	terminated []string
	events     []Event
	sessionIDs []string
	started    int
}

func freeTestPort(t *testing.T) int {
	for range 50 {
		l, _ := net.Listen("tcp4", "127.0.0.1:0")
		p := l.Addr().(*net.TCPAddr).Port
		l.Close()
		if PortFree(p) {
			return p
		}
	}
	t.Fatal("no free port found")
	return 0
}

func newHarness(t *testing.T, opts Options, mod func(*Deps, *harness)) *harness {
	h := &harness{t: t, proc: newFakeProc(t)}
	if opts.LocalPort == 0 {
		opts.LocalPort = freeTestPort(t)
	}
	h.port = opts.LocalPort
	deps := Deps{
		StartSession: func(context.Context) (*Session, error) {
			h.mu.Lock()
			h.started++
			h.mu.Unlock()
			return &Session{ID: "alice-0aaa"}, nil
		},
		StartPlugin: func(*Session) (Proc, error) { return h.proc, nil },
		TerminateSession: func(_ context.Context, id string) error {
			h.mu.Lock()
			h.terminated = append(h.terminated, id)
			h.mu.Unlock()
			return nil
		},
		OnEvent:     func(e Event) { h.mu.Lock(); h.events = append(h.events, e); h.mu.Unlock() },
		OnSessionID: func(id string) { h.mu.Lock(); h.sessionIDs = append(h.sessionIDs, id); h.mu.Unlock() },
	}
	if mod != nil {
		mod(&deps, h)
	}
	h.tn = New(opts, deps)
	t.Cleanup(func() { h.tn.Stop(ReasonShutdown); h.tn.Wait(5 * time.Second) })
	return h
}

func (h *harness) waitDone(within time.Duration) Reason {
	h.t.Helper()
	select {
	case <-h.tn.Done():
	case <-time.After(within):
		h.t.Fatal("tunnel did not end")
	}
	h.tn.Wait(5 * time.Second)
	r, _ := h.tn.Result()
	return r
}

func (h *harness) dial(addr string) net.Conn {
	h.t.Helper()
	c, err := net.Dial("tcp", net.JoinHostPort(addr, strconv.Itoa(h.port)))
	if err != nil {
		h.t.Fatalf("dial %s failed: %v", addr, err)
	}
	return c
}

func echo(t *testing.T, c net.Conn) {
	t.Helper()
	c.SetDeadline(time.Now().Add(3 * time.Second))
	c.Write([]byte("ping"))
	buf := make([]byte, 4)
	if _, err := io.ReadFull(c, buf); err != nil || string(buf) != "ping" {
		t.Fatalf("forwarding failed: %q %v", buf, err)
	}
}

func (h *harness) assertPortFree() {
	h.t.Helper()
	if !PortFree(h.port) {
		h.t.Fatal("local port should have been released")
	}
}

func (h *harness) terminatedIDs() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.terminated...)
}

func TestConnectRelayAndUserStop(t *testing.T) {
	h := newHarness(t, Options{}, nil)
	if err := h.tn.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, addr := range []string{"127.0.0.1", "::1"} {
		if addr == "::1" && !hasIPv6() {
			continue
		}
		c := h.dial(addr)
		echo(t, c)
		c.Close()
	}
	h.tn.Stop(ReasonUserStop)
	if r := h.waitDone(time.Second); r != ReasonUserStop {
		t.Fatalf("reason %v", r)
	}
	if _, err := h.tn.Result(); err != nil {
		t.Fatalf("a user stop is not an error: %v", err)
	}
	if ids := h.terminatedIDs(); len(ids) != 1 || ids[0] != "alice-0aaa" {
		t.Fatalf("killing the process does not end the session; TerminateSession is required: %v", ids)
	}
	if !h.proc.Stopped() {
		t.Fatal("plugin should have been stopped")
	}
	h.assertPortFree()
}

func TestStartupGrace(t *testing.T) {
	h := newHarness(t, Options{StartupGrace: 100 * time.Millisecond, IdleTimeout: time.Hour}, nil)
	h.tn.Connect(context.Background())
	if r := h.waitDone(2 * time.Second); r != ReasonIdle {
		t.Fatalf("no connection during the grace period should disconnect as idle: %v", r)
	}
	h.assertPortFree()
}

func TestIdleAfterLastConnection(t *testing.T) {
	h := newHarness(t, Options{StartupGrace: 100 * time.Millisecond, IdleTimeout: 150 * time.Millisecond}, nil)
	h.tn.Connect(context.Background())
	c := h.dial("127.0.0.1")
	echo(t, c)
	time.Sleep(400 * time.Millisecond) // the connection stays open: neither the grace period nor the idle timeout fires
	if s, n := h.tn.Status(); s != StateConnected || n != 1 {
		t.Fatalf("should not disconnect while a connection is active: state=%v active=%d", s, n)
	}
	c.Close()
	if r := h.waitDone(2 * time.Second); r != ReasonIdle {
		t.Fatalf("%v", r)
	}
}

func TestIdleTimeoutZeroKeepsTunnel(t *testing.T) {
	h := newHarness(t, Options{IdleTimeout: 0}, nil)
	h.tn.Connect(context.Background())
	c := h.dial("127.0.0.1")
	c.Close()
	time.Sleep(300 * time.Millisecond)
	if s, _ := h.tn.Status(); s != StateConnected {
		t.Fatal("with idle_timeout 0 the app must not disconnect automatically")
	}
}

// If a new connection exists when the idle timer fires, do not disconnect (the check and the
// transition share one critical section).
func TestIdleFireWithActiveConnection(t *testing.T) {
	h := newHarness(t, Options{}, nil)
	h.tn.Connect(context.Background())
	c := h.dial("127.0.0.1")
	echo(t, c)
	h.tn.idleFire()
	if s, _ := h.tn.Status(); s != StateConnected {
		t.Fatal("the idle timer callback must give up while a connection is active")
	}
	c.Close()
}

func apiErr(code string) error { return &smithy.GenericAPIError{Code: code, Message: code} }

func TestRollbackOnStartSessionFailure(t *testing.T) {
	h := newHarness(t, Options{}, func(d *Deps, h *harness) {
		d.StartSession = func(context.Context) (*Session, error) { return nil, apiErr("AccessDeniedException") }
	})
	if err := h.tn.Connect(context.Background()); err == nil {
		t.Fatal("expected failure")
	}
	if r, err := h.tn.Result(); r != ReasonAccessDenied || err == nil {
		t.Fatalf("should be classified as access denied: %v %v", r, err)
	}
	h.assertPortFree()
}

func TestRollbackOnPluginNotReady(t *testing.T) {
	h := newHarness(t, Options{}, nil)
	h.proc.readyErr = errors.New("plugin exited early")
	h.proc.tail = []string{"An error occurred (ExpiredTokenException)"}
	if err := h.tn.Connect(context.Background()); err == nil {
		t.Fatal("expected failure")
	}
	if r, _ := h.tn.Result(); r != ReasonCredentials {
		t.Fatalf("should be classified from plugin output as a credentials problem: %v", r)
	}
	if ids := h.terminatedIDs(); len(ids) != 1 {
		t.Fatalf("rollback must call TerminateSession: %v", ids)
	}
	h.assertPortFree()
}

func TestPortInUseOnV6NoSessionStarted(t *testing.T) {
	if !hasIPv6() {
		t.Skip("no IPv6")
	}
	port := freeTestPort(t)
	squat, _ := net.Listen("tcp6", net.JoinHostPort("::1", strconv.Itoa(port)))
	defer squat.Close()
	h := newHarness(t, Options{LocalPort: port}, nil)
	if err := h.tn.Connect(context.Background()); err == nil {
		t.Fatal("expected failure")
	}
	if r, _ := h.tn.Result(); r != ReasonPortInUse {
		t.Fatalf("%v", r)
	}
	if h.started != 0 {
		t.Fatal("StartSession must not be called when the port is taken")
	}
}

func TestPluginDiesClassification(t *testing.T) {
	cases := []struct {
		name     string
		tail     []string
		hold     bool
		idleFor  time.Duration
		want     Reason
		errorful bool
	}{
		{"credentials expired", []string{"ExpiredTokenException"}, false, 0, ReasonCredentials, true},
		{"no connection and past the idle window: server-side idle timeout", nil, false, 2 * time.Minute, ReasonServerIdle, false},
		{"active connection: unexpected exit", nil, true, 2 * time.Minute, ReasonPluginDied, true},
		{"recent connection: unexpected exit", nil, false, 10 * time.Second, ReasonPluginDied, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			now := time.Now()
			h := newHarness(t, Options{IdleSessionWindow: time.Minute}, func(d *Deps, _ *harness) {
				d.Now = func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
			})
			h.tn.Connect(context.Background())
			if tc.hold {
				c := h.dial("127.0.0.1")
				echo(t, c)
				defer c.Close()
			}
			mu.Lock()
			now = now.Add(tc.idleFor)
			mu.Unlock()
			h.proc.die(tc.tail)
			r := h.waitDone(2 * time.Second)
			_, err := h.tn.Result()
			if r != tc.want || (err != nil) != tc.errorful {
				t.Fatalf("reason %v err=%v, want %v", r, err, tc.want)
			}
		})
	}
}

func TestSessionIDTrackedAndTerminated(t *testing.T) {
	h := newHarness(t, Options{}, nil)
	h.tn.Connect(context.Background())
	h.proc.rotate("alice-0bbb")
	h.tn.Stop(ReasonUserStop)
	h.waitDone(time.Second)
	if ids := h.terminatedIDs(); len(ids) != 1 || ids[0] != "alice-0bbb" {
		t.Fatalf("should terminate the current session ID, not the initial one: %v", ids)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if last := h.sessionIDs[len(h.sessionIDs)-1]; last != "" {
		t.Fatalf("record should be cleared after the end: %v", h.sessionIDs)
	}
}

func TestKeyPush(t *testing.T) {
	var mu sync.Mutex
	fail := false
	pushes := 0
	h := newHarness(t, Options{}, func(d *Deps, _ *harness) {
		d.PushKey = func(context.Context) (string, error) {
			mu.Lock()
			defer mu.Unlock()
			pushes++
			if fail {
				return "", errors.New("ec2-instance-connect is not installed on the instance")
			}
			return "SHA256:abc", nil
		}
	})
	h.tn.Connect(context.Background())
	c := h.dial("127.0.0.1")
	echo(t, c)
	c.Close()

	mu.Lock()
	fail = true
	mu.Unlock()
	c = h.dial("127.0.0.1")
	c.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := c.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("client connection should close immediately when the push fails: %v", err)
	}
	c.Close()
	mu.Lock()
	defer mu.Unlock()
	if pushes != 2 {
		t.Fatalf("should push on every arriving connection: %d", pushes)
	}
}

// The plugin process is alive but its port does not answer (hung or zombie): mark the tunnel
// failed after consecutive failures.
func TestDialFailuresStopTunnel(t *testing.T) {
	h := newHarness(t, Options{}, nil)
	h.tn.Connect(context.Background())
	h.proc.l.Close() // port unreachable while the process is "still alive"
	for range maxDialFails {
		c := h.dial("127.0.0.1")
		c.SetReadDeadline(time.Now().Add(2 * time.Second))
		c.Read(make([]byte, 1))
		c.Close()
	}
	if r := h.waitDone(3 * time.Second); r != ReasonPluginDied {
		t.Fatalf("%v", r)
	}
	h.assertPortFree()
}

func TestStopIdempotent(t *testing.T) {
	h := newHarness(t, Options{}, nil)
	h.tn.Connect(context.Background())
	h.tn.Stop(ReasonUserStop)
	h.tn.Stop(ReasonIdle)
	h.waitDone(time.Second)
	if r, _ := h.tn.Result(); r != ReasonUserStop {
		t.Fatalf("the first call decides the reason: %v", r)
	}
	if len(h.terminatedIDs()) != 1 {
		t.Fatal("should terminate only once")
	}
	if err := h.tn.Connect(context.Background()); err == nil {
		t.Fatal("Connect must fail after the tunnel ended")
	}
}

// Ctrl-C while waiting for the plugin to be ready: full rollback, counts as a user stop, not an error.
func TestCancelWhileWaitingReady(t *testing.T) {
	h := newHarness(t, Options{}, nil)
	h.proc.block = true
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(100 * time.Millisecond); cancel() }()
	if err := h.tn.Connect(ctx); err == nil {
		t.Fatal("expected an error")
	}
	if r, err := h.tn.Result(); r != ReasonUserStop || err != nil {
		t.Fatalf("should be a user stop and not an error: %v %v", r, err)
	}
	if !h.proc.Stopped() || len(h.terminatedIDs()) != 1 {
		t.Fatal("rollback must stop the plugin and call TerminateSession")
	}
	h.assertPortFree()
}
