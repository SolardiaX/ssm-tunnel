//go:build unix

package tunnel

import "syscall"

// Unix 上同一具体地址不能被第二个 socket 绑定（Go 不设 SO_REUSEPORT），无需额外处理。
func listenControl(network, address string, c syscall.RawConn) error { return nil }
