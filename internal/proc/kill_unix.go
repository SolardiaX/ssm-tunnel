//go:build unix

package proc

import (
	"syscall"
	"time"
)

// Terminate ends the process group of pid (the plugin is started with Setpgid as group leader):
// SIGTERM, then SIGKILL if it has not exited within grace.
// Callers must confirm its identity with Is first.
func Terminate(pid int, grace time.Duration) {
	target := -pid
	if syscall.Kill(target, syscall.SIGTERM) != nil {
		target = pid // not a group leader, end only the process itself
		syscall.Kill(target, syscall.SIGTERM)
	}
	deadline := time.Now().Add(grace)
	for time.Now().Before(deadline) {
		if !Alive(pid) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	syscall.Kill(target, syscall.SIGKILL)
}
