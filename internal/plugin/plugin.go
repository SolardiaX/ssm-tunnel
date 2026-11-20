package plugin

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Binary is the name of the plugin executable.
const Binary = "session-manager-plugin"

// TestedVersion is the version whose direct-launch argument format has been verified (4.5).
const TestedVersion = "1.2.835.0"

// StopGrace is how long to wait for exit after SIGTERM before sending SIGKILL (4.5).
const StopGrace = 3 * time.Second

// Find looks for the plugin in order: the copy bundled with the app (next to ssmt, or in Helpers
// inside the macOS app bundle), then PATH.
func Find() (string, error) {
	name := Binary
	if isWindows {
		name += ".exe"
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		for _, p := range []string{filepath.Join(dir, name), filepath.Join(dir, "..", "Helpers", name)} {
			if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
				return p, nil
			}
		}
	}
	if p, err := exec.LookPath(name); err == nil {
		return p, nil
	}
	return "", fmt.Errorf("%s not found: no bundled copy and not on PATH", Binary)
}

// Version runs `session-manager-plugin --version` to get the version.
func Version(ctx context.Context, path string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "--version").Output()
	if err != nil {
		return "", fmt.Errorf("get %s version: %w", path, err)
	}
	return strings.TrimSpace(string(out)), nil
}

// Spec holds the arguments for launching the plugin directly (the 6 positional args in 4.5).
type Spec struct {
	Path string
	// Response is the StartSession response JSON: {"SessionId","TokenValue","StreamUrl"}.
	// It contains the token: never log it (section 7, item 10).
	Response []byte
	Region   string
	Profile  string
	// Request is the JSON of the original request parameters. Every Parameters value is an array.
	Request  []byte
	Endpoint string
}

func (s Spec) args() []string {
	return []string{string(s.Response), s.Region, "StartSession", s.Profile, string(s.Request), s.Endpoint}
}

// Process is a running plugin.
type Process struct {
	cmd    *exec.Cmd
	out    *outputScanner
	reaped chan struct{}
	err    error // read only after reaped is closed

	stopOnce sync.Once
	stopping chan struct{}
	group    processGroup
}

// Start starts the plugin. Arguments are passed as an array, with no shell and no aws CLI.
// The child goes into its own process group (Unix) or Job Object (Windows): if the app crashes the
// plugin ends with it, and a terminal Ctrl-C SIGINT cannot kill the plugin first and break the
// "take the session ID, then TerminateSession" order.
func Start(spec Spec) (*Process, error) {
	cmd := exec.Command(spec.Path, spec.args()...)
	cmd.Env = os.Environ()
	out := newOutputScanner()
	// stdout and stderr share one locked writer: two copy goroutines write concurrently, so we must
	// lock ourselves.
	cmd.Stdout, cmd.Stderr = out, out
	configureCmd(cmd)

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start %s: %w", Binary, err)
	}
	p := &Process{cmd: cmd, out: out, reaped: make(chan struct{}), stopping: make(chan struct{})}
	group, err := newProcessGroup(cmd)
	if err != nil {
		cmd.Process.Kill()
		cmd.Wait()
		return nil, err
	}
	p.group = group
	// cmd.Wait can have only one owner: the single reaper goroutine calls it, and every other waiter
	// reads reaped.
	go func() {
		p.err = cmd.Wait()
		out.flush()
		close(p.reaped)
		p.group.close()
	}()
	return p, nil
}

// PID returns the plugin process's pid.
func (p *Process) PID() int { return p.cmd.Process.Pid }

// Reaped is closed after the process has been reaped.
func (p *Process) Reaped() <-chan struct{} { return p.reaped }

// ExitErr returns the process's exit result; call it only after Reaped is closed.
func (p *Process) ExitErr() error {
	<-p.reaped
	return p.err
}

// SessionID returns the **current** session ID. The plugin re-creates the session during its
// lifetime and prints a new banner, so every "is this session mine" check must use the current value,
// not the initial one returned by StartSession (4.5).
func (p *Process) SessionID() string { return p.out.sessionID() }

// OnSessionChange registers a callback for session ID changes (used to update the record under
// pids/). It is called on the output-scanning goroutine.
func (p *Process) OnSessionChange(f func(id string)) { p.out.setOnSession(f) }

// Port returns the local port the plugin actually listens on, or 0 if not parsed yet.
func (p *Process) Port() int { return p.out.port() }

// Tail returns the most recent output lines, used to classify failures (such as ExpiredToken).
func (p *Process) Tail() []string { return p.out.tail() }

// WaitReady waits until the plugin has printed its port and the port actually accepts connections.
// If the process dies before that, it fails immediately rather than waiting out the timeout.
func (p *Process) WaitReady(ctx context.Context, timeout time.Duration) (int, error) {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-deadline.C:
			return 0, fmt.Errorf("%s not ready within %v", Binary, timeout)
		case <-p.reaped:
			return 0, &ExitedError{Err: p.err, Tail: p.out.tail()}
		case <-tick.C:
			port := p.out.port()
			if port == 0 {
				continue
			}
			c, err := net.DialTimeout("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), time.Second)
			if err == nil {
				c.Close()
				return port, nil
			}
		}
	}
}

// ExitedError means the plugin exited before becoming ready. Tail is the last output, used to
// classify the failure.
type ExitedError struct {
	Err  error
	Tail []string
}

func (e *ExitedError) Error() string {
	msg := fmt.Sprintf("%s exited early", Binary)
	if e.Err != nil {
		msg += ": " + e.Err.Error()
	}
	if n := len(e.Tail); n > 0 {
		msg += " (" + e.Tail[n-1] + ")"
	}
	return msg
}

func (e *ExitedError) Unwrap() error { return e.Err }

// Stop ends the plugin's whole process group: ask politely first, kill after StopGrace, then wait
// until the process is actually reaped. It may be called repeatedly. Note: killing the process does
// **not** end the session on the AWS side; the caller must still call TerminateSession (4.5).
func (p *Process) Stop() {
	p.stopOnce.Do(func() {
		close(p.stopping)
		select {
		case <-p.reaped:
			return
		default:
		}
		p.group.terminate()
		select {
		case <-p.reaped:
		case <-time.After(StopGrace):
			p.group.kill()
			<-p.reaped
		}
	})
	<-p.reaped
}

// Stopped reports whether we stopped it ourselves (telling "we killed it" apart from "it died", the
// termination reasons in 4.5).
func (p *Process) Stopped() bool {
	select {
	case <-p.stopping:
		return true
	default:
		return false
	}
}

var (
	rePortLine    = regexp.MustCompile(`Port (\d+) opened for sessionId (\S+?)\.?$`)
	reSessionLine = regexp.MustCompile(`Starting session with SessionId: (\S+)`)
)

const tailLines = 20

// outputScanner scans the plugin's output line by line. It must buffer by line: the pipe may split
// the banner across two Writes, and a regexp over raw chunks would miss it (4.5).
type outputScanner struct {
	mu        sync.Mutex
	buf       bytes.Buffer
	lines     []string
	sid       string
	p         int
	onSession func(string)
}

func newOutputScanner() *outputScanner { return &outputScanner{} }

func (o *outputScanner) Write(b []byte) (int, error) {
	o.mu.Lock()
	o.buf.Write(b)
	var changed []string
	for {
		line, err := o.buf.ReadString('\n')
		if err != nil {
			// Put back the remainder without a newline until the next Write.
			o.buf.Reset()
			o.buf.WriteString(line)
			break
		}
		if id := o.handle(strings.TrimRight(line, "\r\n")); id != "" {
			changed = append(changed, id)
		}
	}
	cb := o.onSession
	o.mu.Unlock()
	if cb != nil {
		for _, id := range changed {
			cb(id)
		}
	}
	return len(b), nil
}

// handle processes one line and returns the new session ID (empty if unchanged). The caller holds
// the lock.
func (o *outputScanner) handle(line string) string {
	if strings.TrimSpace(line) == "" {
		return ""
	}
	o.lines = append(o.lines, line)
	if len(o.lines) > tailLines {
		o.lines = o.lines[len(o.lines)-tailLines:]
	}
	var id string
	if m := reSessionLine.FindStringSubmatch(line); m != nil {
		id = m[1]
	}
	if m := rePortLine.FindStringSubmatch(line); m != nil {
		if n, err := strconv.Atoi(m[1]); err == nil {
			o.p = n
		}
		if id == "" {
			id = m[2]
		}
	}
	if id != "" && id != o.sid {
		o.sid = id
		return id
	}
	return ""
}

func (o *outputScanner) flush() {
	o.mu.Lock()
	var id string
	if rest := o.buf.String(); rest != "" {
		o.buf.Reset()
		id = o.handle(rest)
	}
	cb := o.onSession
	o.mu.Unlock()
	if id != "" && cb != nil {
		cb(id)
	}
}

func (o *outputScanner) sessionID() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.sid
}

func (o *outputScanner) port() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.p
}

func (o *outputScanner) tail() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]string(nil), o.lines...)
}

func (o *outputScanner) setOnSession(f func(string)) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.onSession = f
}
