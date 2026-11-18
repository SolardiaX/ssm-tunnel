//go:build unix

package tunnel

import "syscall"

const (
	errnoAddrInUse    = syscall.EADDRINUSE
	errnoAFNoSupport  = syscall.EAFNOSUPPORT
	errnoAddrNotAvail = syscall.EADDRNOTAVAIL
)
