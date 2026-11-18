//go:build unix

package proc

import (
	"syscall"
	"time"
)

// Terminate 结束 pid 所在的进程组（plugin 是用 Setpgid 启动的组长）：SIGTERM，grace 内没退出就 SIGKILL。
// 调用前必须先用 Is 确认进程身份。
func Terminate(pid int, grace time.Duration) {
	target := -pid
	if syscall.Kill(target, syscall.SIGTERM) != nil {
		target = pid // 不是进程组组长，只结束它自己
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
