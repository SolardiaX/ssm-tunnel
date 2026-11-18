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

// tcpPair 返回一对真实的回环 TCP 连接。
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

// 模拟 `ssh host 'cat > f' < bigfile`：客户端发完数据就半关闭写端，
// 服务端读到 EOF 之后才开始回写输出。只等一个方向的实现会截断这段输出。
func TestPipe_HalfClosePreserved(t *testing.T) {
	client, relayIn := tcpPair(t)
	relayOut, server := tcpPair(t)

	payload := bytes.Repeat([]byte("x"), 1<<20)
	reply := bytes.Repeat([]byte("y"), 1<<20)

	go func() {
		got, _ := io.ReadAll(server)
		if !bytes.Equal(got, payload) {
			t.Errorf("服务端收到 %d 字节，期望 %d", len(got), len(payload))
		}
		time.Sleep(50 * time.Millisecond) // 让 relay 的一个方向先结束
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
		t.Fatalf("半关闭之后的输出被截断：收到 %d 字节，期望 %d", len(got), len(reply))
	}
	<-pipeDone
	if up != int64(len(payload)) || down != int64(len(reply)) {
		t.Fatalf("字节计数不对：up=%d down=%d", up, down)
	}
}

// 一方永不 EOF 时，Pipe 要在 linger 之后返回，而不是永远挂住。
func TestPipe_LingerBound(t *testing.T) {
	client, relayIn := tcpPair(t)
	relayOut, server := tcpPair(t)
	defer server.Close()

	done := make(chan struct{})
	go func() {
		Pipe(relayIn, relayOut, 100*time.Millisecond)
		close(done)
	}()
	client.Close() // client→server 方向结束；server 从不关闭
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("linger 到期后 Pipe 应返回")
	}
}

// 不支持 CloseWrite 的连接（net.Pipe）也要能正常结束。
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
		t.Fatal("Pipe 没有结束")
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
			server.Close() // 两个方向都自然结束
		}
		<-done // 奇数轮走 linger 到期的路径
		server.Close()
	}
	deadline := time.Now().Add(2 * time.Second)
	for runtime.NumGoroutine() > before+2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := runtime.NumGoroutine(); n > before+2 {
		t.Fatalf("goroutine 泄漏：之前 %d，之后 %d", before, n)
	}
}

// fakeListener 按剧本返回 Accept 的结果。
type fakeListener struct {
	mu     sync.Mutex
	script []error // nil 表示返回一个连接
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

// 瞬时错误（EMFILE 等）不能让 accept 循环退出。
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
		t.Fatalf("Serve 在瞬时错误上退出了：%v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("超时")
	}
	l.Close()
	if err := <-ret; err != nil {
		t.Fatalf("监听关闭时应返回 nil：%v", err)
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
			t.Fatalf("应返回 context.Canceled：%v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("ctx 取消后 Serve 应返回")
	}
	if _, err := net.Dial("tcp4", l.Addr().String()); err == nil {
		t.Fatal("ctx 取消后监听应已关闭")
	}
}
