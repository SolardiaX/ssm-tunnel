package tunnel

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
)

// PortInUseError means the local port is already held by another process.
// [::1] must be treated the same way and never fall back: many clients resolve localhost to ::1
// first, so falling back would silently send traffic to the other process (design doc 4.5).
type PortInUseError struct {
	Addr string
	Err  error
}

func (e *PortInUseError) Error() string {
	return fmt.Sprintf("%s is already in use by another process on this host; refusing to start so traffic cannot be intercepted", e.Addr)
}

func (e *PortInUseError) Unwrap() error { return e.Err }

type listenFunc func(network, address string) (net.Listener, error)

func defaultListen(network, address string) (net.Listener, error) {
	lc := net.ListenConfig{Control: listenControl}
	return lc.Listen(context.Background(), network, address)
}

// loopbackListeners are a tunnel's listeners on the local loopback. A nil V6 means the system has
// no IPv6 and we fell back to IPv4 only.
type loopbackListeners struct {
	V4 net.Listener
	V6 net.Listener
}

func (l *loopbackListeners) Close() error {
	var errs []error
	if l.V4 != nil {
		errs = append(errs, l.V4.Close())
	}
	if l.V6 != nil {
		errs = append(errs, l.V6.Close())
	}
	return errors.Join(errs...)
}

// listenLoopback listens on 127.0.0.1:port and [::1]:port separately.
//
// The address family must be explicit (tcp4 / tcp6), not "tcp": v4-mapped addresses would mix up
// EADDRINUSE on [::1] with "the v4 listener already covers it", and the code below relies on errno
// to tell those apart.
//
// When [::1] fails: no IPv6 on the system -> fall back to IPv4 only; port taken -> fail and close
// the IPv4 listener already opened; any other error is treated as a failure (fail closed).
func listenLoopback(port int, listen listenFunc) (*loopbackListeners, error) {
	if listen == nil {
		listen = defaultListen
	}
	p := strconv.Itoa(port)

	v4Addr := net.JoinHostPort("127.0.0.1", p)
	v4, err := listen("tcp4", v4Addr)
	if err != nil {
		if isAddrInUse(err) {
			return nil, &PortInUseError{Addr: v4Addr, Err: err}
		}
		return nil, fmt.Errorf("listen on %s: %w", v4Addr, err)
	}

	v6Addr := net.JoinHostPort("::1", p)
	v6, err := listen("tcp6", v6Addr)
	switch {
	case err == nil:
		return &loopbackListeners{V4: v4, V6: v6}, nil
	case isNoIPv6(err):
		return &loopbackListeners{V4: v4}, nil
	case isAddrInUse(err):
		v4.Close()
		return nil, &PortInUseError{Addr: "[::1]:" + p, Err: err}
	default:
		v4.Close()
		return nil, fmt.Errorf("listen on [::1]:%s: %w", p, err)
	}
}

func isAddrInUse(err error) bool {
	return errors.Is(err, errnoAddrInUse)
}

// isNoIPv6 reports whether err means "the system has no usable IPv6 loopback".
func isNoIPv6(err error) bool {
	return errors.Is(err, errnoAFNoSupport) || errors.Is(err, errnoAddrNotAvail)
}

// PortFree reports whether the local port is free on both 127.0.0.1 and [::1] (4.1 requires checking
// both stacks). It is only used for early hints and port allocation; the real check is binding
// directly at connect time, avoiding TOCTOU (4.5).
func PortFree(port int) bool {
	ls, err := listenLoopback(port, nil)
	if err != nil {
		return false
	}
	ls.Close()
	return true
}
