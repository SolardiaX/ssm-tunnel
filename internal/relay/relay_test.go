package relay

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"runtime"
	"sync"
	"syscall"
	"testing"
	"time"
)

// tcpPair returns a pair of real loopback TCP connections.
func tcpPair(t *testing.T) (client, server net.Conn) {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	ch := make(chan net.Conn, 1)
	go func() {
		c, _ := l.Accept()
		ch <- c
	}()
	client, err = net.Dial("tcp4", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	return client, <-ch
}

// Simulates `ssh host 'cat > f' < bigfile`: the client half-closes its write side after sending,
// and the server only starts writing output after reading EOF. An implementation that waits for
// just one direction would truncate that output.
func TestPipe_HalfClosePreserved(t *testing.T) {
	client, relayIn := tcpPair(t)
	relayOut, server := tcpPair(t)

	payload := bytes.Repeat([]byte("x"), 1<<20)
	reply := bytes.Repeat([]byte("y"), 1<<20)

	go func() {
		got, _ := io.ReadAll(server)
		if !bytes.Equal(got, payload) {
			t.Errorf("server received %d bytes, want %d", len(got), len(payload))
		}
		time.Sleep(50 * time.Millisecond) // let one direction of the relay finish first
		server.Write(reply)
		server.Close()
	}()

	pipeDone := make(chan struct{})
	var up, down int64
	go func() {
		up, down = Pipe(relayIn, relayOut, 5*time.Second)
		close(pipeDone)
	}()

	if _, err := client.Write(payload); err != nil {
		t.Fatal(err)
	}
	client.(*net.TCPConn).CloseWrite()
	got, err := io.ReadAll(client)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, reply) {
		t.Fatalf("output after half-close was truncated: got %d bytes, want %d", len(got), len(reply))
	}
	<-pipeDone
	if up != int64(len(payload)) || down != int64(len(reply)) {
		t.Fatalf("wrong byte counts: up=%d down=%d", up, down)
	}
}

// When one side never sends EOF, Pipe must return after linger instead of hanging forever.
func TestPipe_LingerBound(t *testing.T) {
	client, relayIn := tcpPair(t)
	relayOut, server := tcpPair(t)
	defer server.Close()

	done := make(chan struct{})
	go func() {
		Pipe(relayIn, relayOut, 100*time.Millisecond)
		close(done)
	}()
	client.Close() // client->server direction ends; server never closes
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Pipe should return once linger expires")
	}
}

// Connections without CloseWrite (net.Pipe) must also finish cleanly.
func TestPipe_NoCloseWrite(t *testing.T) {
	a1, a2 := net.Pipe()
	b1, b2 := net.Pipe()
	done := make(chan struct{})
	go func() {
		Pipe(a2, b1, time.Second)
		close(done)
	}()
	go io.Copy(io.Discard, b2)
	a1.Write([]byte("hello"))
	a1.Close()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Pipe did not finish")
	}
}

func TestPipe_NoGoroutineLeak(t *testing.T) {
	before := runtime.NumGoroutine()
	for i := range 50 {
		client, relayIn := tcpPair(t)
		relayOut, server := tcpPair(t)
		done := make(chan struct{})
		go func() {
			Pipe(relayIn, relayOut, 50*time.Millisecond)
			close(done)
		}()
		client.Close()
		if i%2 == 0 {
			server.Close() // both directions finish naturally
		}
		<-done // odd rounds take the linger-expiry path
		server.Close()
	}
	deadline := time.Now().Add(2 * time.Second)
	for runtime.NumGoroutine() > before+2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := runtime.NumGoroutine(); n > before+2 {
		t.Fatalf("goroutine leak: before %d, after %d", before, n)
	}
}

// fakeListener returns scripted Accept results.
type fakeListener struct {
	mu     sync.Mutex
	script []error // nil means return a connection
	closed chan struct{}
	once   sync.Once
}

func newFakeListener(script ...error) *fakeListener {
	return &fakeListener{script: script, closed: make(chan struct{})}
}

func (f *fakeListener) Accept() (net.Conn, error) {
	f.mu.Lock()
	if len(f.script) == 0 {
		f.mu.Unlock()
		<-f.closed
		return nil, net.ErrClosed
	}
	err := f.script[0]
	f.script = f.script[1:]
	f.mu.Unlock()
	if err != nil {
		return nil, err
	}
	c, _ := net.Pipe()
	return c, nil
}

func (f *fakeListener) Close() error   { f.once.Do(func() { close(f.closed) }); return nil }
func (f *fakeListener) Addr() net.Addr { return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1} }

// Transient errors (EMFILE etc.) must not make the accept loop exit.
func TestServe_SurvivesTransientErrors(t *testing.T) {
	emfile := &net.OpError{Op: "accept", Err: syscall.EMFILE}
	l := newFakeListener(emfile, emfile, nil, emfile, nil)
	var mu sync.Mutex
	handled := 0
	got2 := make(chan struct{})
	ret := make(chan error, 1)
	go func() {
		ret <- Serve(context.Background(), l, func(c net.Conn) {
			c.Close()
			mu.Lock()
			handled++
			if handled == 2 {
				close(got2)
			}
			mu.Unlock()
		}, nil)
	}()
	select {
	case <-got2:
	case err := <-ret:
		t.Fatalf("Serve exited on a transient error: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out")
	}
	l.Close()
	if err := <-ret; err != nil {
		t.Fatalf("should return nil when the listener is closed: %v", err)
	}
}

func TestServe_ContextCancel(t *testing.T) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	ret := make(chan error, 1)
	go func() { ret <- Serve(ctx, l, func(c net.Conn) { c.Close() }, nil) }()
	cancel()
	select {
	case err := <-ret:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("should return context.Canceled: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Serve should return after ctx is canceled")
	}
	if _, err := net.Dial("tcp4", l.Addr().String()); err == nil {
		t.Fatal("listener should be closed after ctx is canceled")
	}
}
