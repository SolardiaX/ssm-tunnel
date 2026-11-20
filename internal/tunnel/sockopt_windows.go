//go:build windows

package tunnel

import "syscall"

// SO_EXCLUSIVEADDRUSE = ~SO_REUSEADDR. Without it, another process of the same user could bind the
// exact same address and port with SO_REUSEADDR and steal connections meant for the tunnel.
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
