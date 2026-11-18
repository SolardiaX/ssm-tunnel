//go:build windows

package tunnel

import "syscall"

// SO_EXCLUSIVEADDRUSE = ~SO_REUSEADDR。不设的话，同一用户的其他进程可以用 SO_REUSEADDR
// 绑定完全相同的地址和端口，抢走发往隧道的连接。
const soExclusiveAddrUse = ^syscall.SO_REUSEADDR

func listenControl(network, address string, c syscall.RawConn) error {
	var serr error
	err := c.Control(func(fd uintptr) {
		serr = syscall.SetsockoptInt(syscall.Handle(fd), syscall.SOL_SOCKET, soExclusiveAddrUse, 1)
	})
	if err != nil {
		return err
	}
	return serr
}
