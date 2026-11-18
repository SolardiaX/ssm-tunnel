package probe

import "syscall"

// Windows 上 net 包返回的是 Winsock 错误码 WSAECONNREFUSED。
const errConnRefused = syscall.Errno(10061)
