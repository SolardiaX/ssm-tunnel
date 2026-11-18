//go:build unix

package probe

import "syscall"

const errConnRefused = syscall.ECONNREFUSED
