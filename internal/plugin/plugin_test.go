//go:build unix

package plugin

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"ssm-tunnel/internal/proc"
)

// TestMain makes the test binary act as session-manager-plugin when FAKE_PLUGIN is set.
// It must run before m.Run: the testing framework would misinterpret the plugin's positional args.
func TestMain(m *testing.M) {
	if mode := os.Getenv("FAKE_PLUGIN"); mode != "" {
		fakePlugin(mode)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func fakePlugin(mode string) {
	switch mode {
	case "owner":
		fakeOwner()
		return
	case "worker":
		fakeWorker()
		return
	case "worker-once":
		// A non-interactive session (RDP provisioning, 4.11): output, then the session ends and so does the worker.
		if _, _, err := readWorkerInput(os.Stdin); err != nil || len(os.Args) != 2 {
			fmt.Println("bad worker input", err)
			os.Exit(4)
		}
		fmt.Println("hello from instance")
		return
	}
	if len(os.Args) != 7 || os.Args[3] != "StartSession" {
		fmt.Println("bad argv", len(os.Args))
		os.Exit(3)
	}
	switch mode {
	case "once":
		fmt.Println("Starting session with SessionId: alice-0ccc")
		fmt.Println("hello from instance")
		os.Exit(0)
	case "once-fail":
		fmt.Fprintln(os.Stderr, "AccessDeniedException: not authorized")
		os.Exit(1)
	case "die":
		fmt.Fprintln(os.Stderr, "An error occurred (ExpiredTokenException) when calling the StartSession operation")
		os.Exit(255)
	case "ignore-term":
		signal.Ignore(syscall.SIGTERM)
	case "child":
		// Start a grandchild and print its pid; ending the process group must kill it too.
		c := exec.Command("sleep", "60")
		c.Start()
		fmt.Printf("child %d\n", c.Process.Pid)
	}
	l, _ := net.Listen("tcp4", "127.0.0.1:0")
	port := l.Addr().(*net.TCPAddr).Port
	// Deliberately split the banner across several writes to verify line buffering.
	os.Stdout.WriteString("\nStarting session with Sess")
	time.Sleep(20 * time.Millisecond)
	os.Stdout.WriteString("ionId: alice-0aaa\nPort " + strconv.Itoa(port))
	time.Sleep(20 * time.Millisecond)
	os.Stdout.WriteString(" opened for sessionId alice-0aaa.\nWaiting for connections...\n")
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() { io.Copy(c, c); c.Close() }()
		}
	}()
	if mode == "rotate" {
		time.Sleep(200 * time.Millisecond)
		fmt.Fprintln(os.Stderr, "Starting session with SessionId: alice-0bbb")
	}
	time.Sleep(60 * time.Second)
}

// fakeWorker stands in for `ssmt session-worker`: the same input handling and lifeline as RunWorker, then the plugin's
// output, with the token checked to be on stdin and never in argv.
func fakeWorker() {
	if len(os.Args) != 2 || os.Args[1] != WorkerCommand {
		fmt.Println("bad worker argv", os.Args)
		os.Exit(3)
	}
	in, rest, err := readWorkerInput(os.Stdin)
	if err != nil {
		fmt.Println(err)
		os.Exit(4)
	}
	if !strings.Contains(string(in.Response), `"TokenValue":"secret"`) || in.Region != "ap-northeast-1" || in.Profile != "global" {
		fmt.Println("worker input incomplete")
		os.Exit(5)
	}
	l, _ := net.Listen("tcp4", "127.0.0.1:0")
	fmt.Printf("\nStarting session with SessionId: alice-0aaa\nPort %d opened for sessionId alice-0aaa.\n", l.Addr().(*net.TCPAddr).Port)
	lifeline(rest)
	os.Exit(0)
}

// fakeOwner starts a worker, prints its pid and dies without stopping it, the way a crashed or SIGKILLed ssmt would.
func fakeOwner() {
	os.Unsetenv(EnvPlugin)
	os.Setenv("FAKE_PLUGIN", "worker")
	p, err := Start(workerSpec())
	if err != nil {
		fmt.Println(err)
		os.Exit(6)
	}
	if _, err := p.WaitReady(context.Background(), 5*time.Second); err != nil {
		fmt.Println(err)
		os.Exit(7)
	}
	fmt.Println("worker", p.PID())
	os.Exit(0)
}

func workerSpec() Spec {
	return Spec{Path: os.Args[0], Response: []byte(`{"SessionId":"alice-0aaa","TokenValue":"secret","StreamUrl":"wss://x"}`),
		Region: "ap-northeast-1", Profile: "global",
		Request:  []byte(`{"Target":"i-0a1b2c3d4e5f67890","DocumentName":"AWS-StartPortForwardingSession","Parameters":{"portNumber":["22"],"localPortNumber":["0"]}}`),
		Endpoint: "https://ssm.ap-northeast-1.amazonaws.com"}
}

func start(t *testing.T, mode string) *Process {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake plugin relies on Unix signals")
	}
	t.Setenv(EnvPlugin, "external") // these tests cover the external plugin's 6 positional arguments
	t.Setenv("FAKE_PLUGIN", mode)
	p, err := Start(Spec{Path: os.Args[0], Response: []byte(`{"SessionId":"alice-0aaa","TokenValue":"secret","StreamUrl":"wss://x"}`),
		Region: "ap-northeast-1", Profile: "global",
		Request:  []byte(`{"Target":"i-0a1b2c3d4e5f67890","DocumentName":"AWS-StartPortForwardingSession","Parameters":{"portNumber":["22"],"localPortNumber":["0"]}}`),
		Endpoint: "https://ssm.ap-northeast-1.amazonaws.com"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Stop)
	return p
}

func TestReadyAndSessionID(t *testing.T) {
	p := start(t, "ok")
	port, err := p.WaitReady(context.Background(), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if port == 0 || p.Port() != port {
		t.Fatalf("port %d / %d", port, p.Port())
	}
	if p.SessionID() != "alice-0aaa" {
		t.Fatalf("session ID %q", p.SessionID())
	}
	c, err := net.Dial("tcp4", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		t.Fatal(err)
	}
	c.Write([]byte("ping"))
	buf := make([]byte, 4)
	io.ReadFull(c, buf)
	c.Close()
	if string(buf) != "ping" {
		t.Fatal("should forward data once ready")
	}
}

// When the plugin re-creates the session it prints a new banner (on stderr here); the recorded ID
// must follow.
func TestSessionIDRotates(t *testing.T) {
	p := start(t, "rotate")
	var mu sync.Mutex
	var seen []string
	p.OnSessionChange(func(id string) { mu.Lock(); seen = append(seen, id); mu.Unlock() })
	if _, err := p.WaitReady(context.Background(), 5*time.Second); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for p.SessionID() != "alice-0bbb" && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if p.SessionID() != "alice-0bbb" {
		t.Fatalf("session ID should update to the new value: %q", p.SessionID())
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) == 0 || seen[len(seen)-1] != "alice-0bbb" {
		t.Fatalf("callback should receive the new ID: %v", seen)
	}
}

// The process dies before the port appears: fail immediately with the last output instead of
// waiting out the timeout.
func TestExitBeforeReady(t *testing.T) {
	p := start(t, "die")
	begin := time.Now()
	_, err := p.WaitReady(context.Background(), 30*time.Second)
	var ee *ExitedError
	if !errors.As(err, &ee) || !strings.Contains(ee.Error(), "ExpiredTokenException") {
		t.Fatalf("should return an ExitedError with output: %v", err)
	}
	if time.Since(begin) > 5*time.Second {
		t.Fatal("should not wait for the full timeout")
	}
	if p.Stopped() {
		t.Fatal("it died on its own; that is not a stop by us")
	}
}

func TestStopEscalatesToKill(t *testing.T) {
	p := start(t, "ignore-term")
	if _, err := p.WaitReady(context.Background(), 5*time.Second); err != nil {
		t.Fatal(err)
	}
	begin := time.Now()
	p.Stop()
	if d := time.Since(begin); d < StopGrace-200*time.Millisecond || d > StopGrace+3*time.Second {
		t.Fatalf("should SIGKILL after %v when SIGTERM is ignored, took %v", StopGrace, d)
	}
	if !p.Stopped() {
		t.Fatal("should be marked as stopped by us")
	}
	p.Stop() // may be called repeatedly
}

func TestStopKillsProcessGroup(t *testing.T) {
	p := start(t, "child")
	if _, err := p.WaitReady(context.Background(), 5*time.Second); err != nil {
		t.Fatal(err)
	}
	var child int
	for _, l := range p.Tail() {
		if strings.HasPrefix(l, "child ") {
			child, _ = strconv.Atoi(strings.TrimPrefix(l, "child "))
		}
	}
	if child == 0 {
		t.Fatalf("did not get the grandchild pid: %v", p.Tail())
	}
	p.Stop()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if !proc.Alive(child) {
			return // gone already (a zombie counts too: PID 1 in a container may not reap it)
		}
		time.Sleep(50 * time.Millisecond)
	}
	syscall.Kill(child, syscall.SIGKILL)
	t.Fatal("ending the process group should kill the grandchild too")
}

func TestOutputScannerSplitWrites(t *testing.T) {
	o := newOutputScanner()
	for _, chunk := range []string{"Starting session with Sess", "ionId: s-1\r\nPort 621", "95 opened for sessionId s-1.\n", "tail without newline"} {
		o.Write([]byte(chunk))
	}
	if o.sessionID() != "s-1" || o.port() != 62195 {
		t.Fatalf("sid=%q port=%d", o.sessionID(), o.port())
	}
	o.flush()
	if tail := o.tail(); tail[len(tail)-1] != "tail without newline" {
		t.Fatalf("a trailing partial line at exit must be handled too: %v", tail)
	}
}

func TestRunOnce(t *testing.T) {
	t.Setenv(EnvPlugin, "external")
	spec := Spec{Path: os.Args[0], Response: []byte("{}"), Region: "r", Profile: "p", Request: []byte("{}"), Endpoint: "e"}
	t.Setenv("FAKE_PLUGIN", "once")
	out, err := RunOnce(context.Background(), spec)
	if err != nil || !strings.Contains(out, "hello from instance") {
		t.Fatalf("%q %v", out, err)
	}
	t.Setenv("FAKE_PLUGIN", "once-fail")
	if _, err := RunOnce(context.Background(), spec); err == nil || !strings.Contains(err.Error(), "AccessDenied") {
		t.Fatalf("failure should include the last stderr line: %v", err)
	}
	t.Setenv("FAKE_PLUGIN", "ok") // never exits
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if _, err := RunOnce(ctx, spec); err == nil {
		t.Fatal("timeout should return an error")
	}
}

// The default runner is ssmt itself: `ssmt session-worker`, with the StartSession response on stdin.
func TestWorkerGetsItsInputOnStdin(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake plugin relies on Unix signals")
	}
	t.Setenv("FAKE_PLUGIN", "worker")
	spec := workerSpec()
	if !BuiltIn(spec.Path) {
		t.Fatal("the running binary must count as the built-in runner")
	}
	p, err := Start(spec)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Stop)
	port, err := p.WaitReady(context.Background(), 5*time.Second)
	if err != nil || port == 0 || p.SessionID() != "alice-0aaa" {
		t.Fatalf("port=%d sid=%q err=%v", port, p.SessionID(), err)
	}
	if strings.Contains(strings.Join(p.cmd.Args, " "), "secret") {
		t.Fatalf("the token must not be on the command line: %v", p.cmd.Args)
	}
}

// A worker whose owner dies without stopping it (crash, SIGKILL) exits on its own: its stdin lifeline closes.
func TestWorkerExitsWithItsOwner(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake plugin relies on Unix signals")
	}
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), "FAKE_PLUGIN=owner")
	out, err := cmd.Output()
	var pid int
	if _, perr := fmt.Sscanf(strings.TrimSpace(string(out)), "worker %d", &pid); perr != nil || err != nil {
		t.Fatalf("owner: %q %v", out, err)
	}
	for i := 0; i < 50; i++ {
		if !proc.Alive(pid) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	syscall.Kill(pid, syscall.SIGKILL)
	t.Fatal("the worker should exit once its owner is gone")
}

func TestVersions(t *testing.T) {
	self, _ := os.Executable()
	if v, err := Version(context.Background(), self); err != nil || v != SourceVersion || VerifiedVersion(self) != SourceVersion {
		t.Fatalf("built in: %q %v", v, err)
	}
	t.Setenv(EnvPlugin, "external")
	if BuiltIn(self) || VerifiedVersion(self) != TestedVersion {
		t.Fatal("SSMT_PLUGIN=external must select the external plugin")
	}
}

func TestRunOnceWorker(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake plugin relies on Unix signals")
	}
	t.Setenv("FAKE_PLUGIN", "worker-once")
	out, err := RunOnce(context.Background(), workerSpec())
	if err != nil || !strings.Contains(out, "hello from instance") {
		t.Fatalf("%q %v", out, err)
	}
}
