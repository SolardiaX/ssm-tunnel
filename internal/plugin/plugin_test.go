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

// TestMain 让测试二进制在 FAKE_PLUGIN 环境变量存在时扮演 session-manager-plugin。
// 必须在 m.Run 之前处理：plugin 的位置参数会被测试框架当成别的东西。
func TestMain(m *testing.M) {
	if mode := os.Getenv("FAKE_PLUGIN"); mode != "" {
		fakePlugin(mode)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func fakePlugin(mode string) {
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
		// 起一个孙子进程，写出它的 pid；结束进程组时它也必须被杀掉。
		c := exec.Command("sleep", "60")
		c.Start()
		fmt.Printf("child %d\n", c.Process.Pid)
	}
	l, _ := net.Listen("tcp4", "127.0.0.1:0")
	port := l.Addr().(*net.TCPAddr).Port
	// 故意把 banner 拆成几次写入，验证按行缓冲。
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

func start(t *testing.T, mode string) *Process {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("假 plugin 依赖 Unix 信号")
	}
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
		t.Fatalf("端口 %d / %d", port, p.Port())
	}
	if p.SessionID() != "alice-0aaa" {
		t.Fatalf("会话 ID %q", p.SessionID())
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
		t.Fatal("就绪之后应能转发数据")
	}
}

// plugin 重建会话时打印新 banner（这里走 stderr），记录的 ID 必须跟着变。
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
		t.Fatalf("会话 ID 应更新为新值：%q", p.SessionID())
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) == 0 || seen[len(seen)-1] != "alice-0bbb" {
		t.Fatalf("回调应收到新 ID：%v", seen)
	}
}

// 进程比端口先死：立刻失败并带上最后的输出，而不是等满超时。
func TestExitBeforeReady(t *testing.T) {
	p := start(t, "die")
	begin := time.Now()
	_, err := p.WaitReady(context.Background(), 30*time.Second)
	var ee *ExitedError
	if !errors.As(err, &ee) || !strings.Contains(ee.Error(), "ExpiredTokenException") {
		t.Fatalf("应返回带输出的 ExitedError：%v", err)
	}
	if time.Since(begin) > 5*time.Second {
		t.Fatal("不应等满超时")
	}
	if p.Stopped() {
		t.Fatal("它自己死的，不算我们主动结束")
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
		t.Fatalf("忽略 SIGTERM 时应在 %v 后 SIGKILL，实际 %v", StopGrace, d)
	}
	if !p.Stopped() {
		t.Fatal("应标记为主动结束")
	}
	p.Stop() // 可以重复调用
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
		t.Fatalf("没拿到孙子进程 pid：%v", p.Tail())
	}
	p.Stop()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if !proc.Alive(child) {
			return // 已经不存在（僵尸也算：容器里的 1 号进程可能不回收）
		}
		time.Sleep(50 * time.Millisecond)
	}
	syscall.Kill(child, syscall.SIGKILL)
	t.Fatal("结束进程组时孙子进程也应被杀掉")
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
		t.Fatalf("退出时残余的半行也要处理：%v", tail)
	}
}

func TestRunOnce(t *testing.T) {
	spec := Spec{Path: os.Args[0], Response: []byte("{}"), Region: "r", Profile: "p", Request: []byte("{}"), Endpoint: "e"}
	t.Setenv("FAKE_PLUGIN", "once")
	out, err := RunOnce(context.Background(), spec)
	if err != nil || !strings.Contains(out, "hello from instance") {
		t.Fatalf("%q %v", out, err)
	}
	t.Setenv("FAKE_PLUGIN", "once-fail")
	if _, err := RunOnce(context.Background(), spec); err == nil || !strings.Contains(err.Error(), "AccessDenied") {
		t.Fatalf("失败要带上 stderr 的最后一行：%v", err)
	}
	t.Setenv("FAKE_PLUGIN", "ok") // 一直不退出
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if _, err := RunOnce(ctx, spec); err == nil {
		t.Fatal("超时应返回错误")
	}
}
