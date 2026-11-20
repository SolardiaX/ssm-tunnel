//go:build windows

package tunnel

import "syscall"

// On Windows the net package returns Winsock error codes, which constants such as
// syscall.EADDRINUSE do not match.
const (
	errnoAFNoSupport  syscall.Errno = 10047 // WSAEAFNOSUPPORT
	errnoAddrInUse    syscall.Errno = 10048 // WSAEADDRINUSE
	errnoAddrNotAvail syscall.Errno = 10049 // WSAEADDRNOTAVAIL
)
