//go:build windows

package tunnel

import "syscall"

// Windows 上 net 包返回的是 Winsock 错误码，syscall.EADDRINUSE 等常量匹配不到。
const (
	errnoAFNoSupport  syscall.Errno = 10047 // WSAEAFNOSUPPORT
	errnoAddrInUse    syscall.Errno = 10048 // WSAEADDRINUSE
	errnoAddrNotAvail syscall.Errno = 10049 // WSAEADDRNOTAVAIL
)
