package tunnel

import (
	"errors"
	"net"
	"os"
	"strconv"
	"syscall"
	"testing"
)

// freePort finds a port that is currently free on both 127.0.0.1 and [::1].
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
	t.Fatal("no free port found")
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
		t.Skip("no IPv6 loopback on this host")
	}
}

// assertFree checks that the port can be bound again on 127.0.0.1, proving the rollback really
// closed the IPv4 listener.
func assertV4Free(t *testing.T, port int) {
	t.Helper()
	l, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", itoa(port)))
	if err != nil {
		t.Fatalf("IPv4 listener was not rolled back: %v", err)
	}
	l.Close()
}

// Real network stack: listen on both stacks when both work.
func TestListenLoopback_BothStacks(t *testing.T) {
	requireIPv6(t)
	port := freePort(t)
	ls, err := listenLoopback(port, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ls.Close()
	if ls.V4 == nil || ls.V6 == nil {
		t.Fatalf("should listen on both stacks: v4=%v v6=%v", ls.V4, ls.V6)
	}
	for _, addr := range []string{"127.0.0.1", "::1"} {
		c, err := net.Dial("tcp", net.JoinHostPort(addr, itoa(port)))
		if err != nil {
			t.Fatalf("dial %s failed: %v", addr, err)
		}
		c.Close()
	}
}

// Real network stack: when another process holds [::1]:port, fail with PortInUseError and roll
// back IPv4; never fall back.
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
		t.Fatal("must not succeed when [::1] is taken (falling back would send traffic to the other process)")
	}
	var pe *PortInUseError
	if !errors.As(err, &pe) || pe.Addr != "[::1]:"+itoa(port) {
		t.Fatalf("want PortInUseError for [::1], got: %v", err)
	}
	if !errors.Is(err, errnoAddrInUse) {
		t.Fatalf("error chain should keep the original errno: %v", err)
	}
	assertV4Free(t, port)
}

// Real network stack: 127.0.0.1:port is taken.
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
		t.Fatalf("want PortInUseError for 127.0.0.1, got: %v", err)
	}
}

// Inject tcp6 errors to cover cases that are hard to reproduce on a real host (IPv6 disabled, etc.).
func TestListenLoopback_InjectedV6Errors(t *testing.T) {
	cases := []struct {
		name      string
		errno     syscall.Errno
		wantErr   bool
		wantInUse bool
	}{
		{"EAFNOSUPPORT falls back", errnoAFNoSupport, false, false},
		{"EADDRNOTAVAIL falls back", errnoAddrNotAvail, false, false},
		{"EADDRINUSE fails", errnoAddrInUse, true, true},
		{"unknown error fails", syscall.EACCES, true, false},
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
					t.Fatalf("should fall back to IPv4 only, got error: %v", err)
				}
				defer ls.Close()
				if ls.V4 == nil || ls.V6 != nil {
					t.Fatalf("should have only the IPv4 listener: v4=%v v6=%v", ls.V4, ls.V6)
				}
				return
			}
			if err == nil {
				ls.Close()
				t.Fatal("expected an error")
			}
			var pe *PortInUseError
			if got := errors.As(err, &pe); got != tc.wantInUse {
				t.Fatalf("PortInUseError=%v, want %v: %v", got, tc.wantInUse, err)
			}
			assertV4Free(t, port)
		})
	}
}
