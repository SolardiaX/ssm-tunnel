package tunnel

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
)

// PortInUseError 表示本地端口已被其他进程占用。
// 对 [::1] 也必须按这个错误处理、绝不降级：很多客户端解析 localhost 时优先连 ::1，
// 降级会让流量静默流向占用者（设计文档 4.5）。
type PortInUseError struct {
	Addr string
	Err  error
}

func (e *PortInUseError) Error() string {
	return fmt.Sprintf("本机已有进程占用 %s，拒绝启动以避免流量被截获", e.Addr)
}

func (e *PortInUseError) Unwrap() error { return e.Err }

type listenFunc func(network, address string) (net.Listener, error)

func defaultListen(network, address string) (net.Listener, error) {
	lc := net.ListenConfig{Control: listenControl}
	return lc.Listen(context.Background(), network, address)
}

// loopbackListeners 是一条隧道在本地回环上的监听。V6 为 nil 表示系统没有 IPv6，已降级为仅 IPv4。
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

// listenLoopback 在 127.0.0.1:port 和 [::1]:port 上分别监听。
//
// 必须显式分族（tcp4 / tcp6），不能用 "tcp"：v4-mapped 地址会让 [::1] 的 EADDRINUSE
// 和"v4 监听已经覆盖了它"混在一起，而下面恰好要靠 errno 区分这两件事。
//
// [::1] 失败时：系统没有 IPv6 → 降级为仅 IPv4；端口被占 → 报错并关闭已建立的 IPv4 监听；
// 其他未知错误一律按失败处理（fail closed）。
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
		return nil, fmt.Errorf("监听 %s：%w", v4Addr, err)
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
		return nil, fmt.Errorf("监听 [::1]:%s：%w", p, err)
	}
}

func isAddrInUse(err error) bool {
	return errors.Is(err, errnoAddrInUse)
}

// isNoIPv6 判断错误是否表示"系统没有可用的 IPv6 回环"。
func isNoIPv6(err error) bool {
	return errors.Is(err, errnoAFNoSupport) || errors.Is(err, errnoAddrNotAvail)
}

// PortFree 判断本地端口在 127.0.0.1 和 [::1] 上是否都空闲（4.1 要求两个栈都查）。
// 只用于尽早给出提示和分配端口；真正的判定是连接时直接 bind，避免 TOCTOU（4.5）。
func PortFree(port int) bool {
	ls, err := listenLoopback(port, nil)
	if err != nil {
		return false
	}
	ls.Close()
	return true
}
