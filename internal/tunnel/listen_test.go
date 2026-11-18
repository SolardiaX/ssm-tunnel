package tunnel

import (
	"errors"
	"net"
	"os"
	"strconv"
	"syscall"
	"testing"
)

// freePort 找一个 127.0.0.1 和 [::1] 当前都空闲的端口。
func freePort(t *testing.T) int {
	t.Helper()
	for range 20 {
		l, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		port := l.Addr().(*net.TCPAddr).Port
		l.Close()
		if l6, err := net.Listen("tcp6", net.JoinHostPort("::1", itoa(port))); err == nil {
			l6.Close()
			return port
		} else if !hasIPv6() {
			return port
		}
	}
	t.Fatal("找不到空闲端口")
	return 0
}

func itoa(n int) string { return strconv.Itoa(n) }

func hasIPv6() bool {
	l, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		return false
	}
	l.Close()
	return true
}

func requireIPv6(t *testing.T) {
	t.Helper()
	if !hasIPv6() {
		t.Skip("本机没有 IPv6 回环")
	}
}

// assertFree 确认端口在 127.0.0.1 上可以重新 bind，用来验证回滚确实关掉了 IPv4 监听。
func assertV4Free(t *testing.T, port int) {
	t.Helper()
	l, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", itoa(port)))
	if err != nil {
		t.Fatalf("IPv4 监听没有被回滚：%v", err)
	}
	l.Close()
}

// 真实网络栈：两个栈都正常时同时监听。
func TestListenLoopback_BothStacks(t *testing.T) {
	requireIPv6(t)
	port := freePort(t)
	ls, err := listenLoopback(port, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ls.Close()
	if ls.V4 == nil || ls.V6 == nil {
		t.Fatalf("应同时监听两个栈：v4=%v v6=%v", ls.V4, ls.V6)
	}
	for _, addr := range []string{"127.0.0.1", "::1"} {
		c, err := net.Dial("tcp", net.JoinHostPort(addr, itoa(port)))
		if err != nil {
			t.Fatalf("连接 %s 失败：%v", addr, err)
		}
		c.Close()
	}
}

// 真实网络栈：[::1]:port 被别的进程占着时，必须报 PortInUseError 并回滚 IPv4，绝不降级。
func TestListenLoopback_V6InUse_NoDowngrade(t *testing.T) {
	requireIPv6(t)
	port := freePort(t)
	squatter, err := net.Listen("tcp6", net.JoinHostPort("::1", itoa(port)))
	if err != nil {
		t.Fatal(err)
	}
	defer squatter.Close()

	ls, err := listenLoopback(port, nil)
	if err == nil {
		ls.Close()
		t.Fatal("[::1] 被占时不应成功（降级会让流量流向占用者）")
	}
	var pe *PortInUseError
	if !errors.As(err, &pe) || pe.Addr != "[::1]:"+itoa(port) {
		t.Fatalf("应为 [::1] 的 PortInUseError，实际：%v", err)
	}
	if !errors.Is(err, errnoAddrInUse) {
		t.Fatalf("错误链里应保留原始 errno：%v", err)
	}
	assertV4Free(t, port)
}

// 真实网络栈：127.0.0.1:port 被占。
func TestListenLoopback_V4InUse(t *testing.T) {
	port := freePort(t)
	squatter, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", itoa(port)))
	if err != nil {
		t.Fatal(err)
	}
	defer squatter.Close()

	_, err = listenLoopback(port, nil)
	var pe *PortInUseError
	if !errors.As(err, &pe) || pe.Addr != "127.0.0.1:"+itoa(port) {
		t.Fatalf("应为 127.0.0.1 的 PortInUseError，实际：%v", err)
	}
}

// 注入 tcp6 的错误，覆盖真机上不好复现的情形（系统禁用 IPv6 等）。
func TestListenLoopback_InjectedV6Errors(t *testing.T) {
	cases := []struct {
		name      string
		errno     syscall.Errno
		wantErr   bool
		wantInUse bool
	}{
		{"EAFNOSUPPORT 降级", errnoAFNoSupport, false, false},
		{"EADDRNOTAVAIL 降级", errnoAddrNotAvail, false, false},
		{"EADDRINUSE 报错", errnoAddrInUse, true, true},
		{"未知错误按失败处理", syscall.EACCES, true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			port := freePort(t)
			listen := func(network, addr string) (net.Listener, error) {
				if network == "tcp6" {
					return nil, &net.OpError{Op: "listen", Net: network,
						Err: os.NewSyscallError("bind", tc.errno)}
				}
				return net.Listen(network, addr)
			}
			ls, err := listenLoopback(port, listen)
			if !tc.wantErr {
				if err != nil {
					t.Fatalf("应降级为仅 IPv4，实际报错：%v", err)
				}
				defer ls.Close()
				if ls.V4 == nil || ls.V6 != nil {
					t.Fatalf("应只有 IPv4 监听：v4=%v v6=%v", ls.V4, ls.V6)
				}
				return
			}
			if err == nil {
				ls.Close()
				t.Fatal("应报错")
			}
			var pe *PortInUseError
			if got := errors.As(err, &pe); got != tc.wantInUse {
				t.Fatalf("PortInUseError=%v，期望 %v：%v", got, tc.wantInUse, err)
			}
			assertV4Free(t, port)
		})
	}
}
