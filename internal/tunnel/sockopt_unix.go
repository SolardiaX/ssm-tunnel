//go:build unix

package tunnel

import "syscall"

// On Unix a second socket cannot bind the same specific address (Go does not set SO_REUSEPORT),
// so nothing extra is needed.
func listenControl(network, address string, c syscall.RawConn) error { return nil }
