//go:build unix

package plugin

import (
	"os/exec"
	"syscall"
)

const isWindows = false

func configureCmd(cmd *exec.Cmd) {
	// 独立进程组：终端的 SIGINT 不会广播到 plugin；结束时可以连同它的子进程一起杀。
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

type processGroup struct{ pgid int }

func newProcessGroup(cmd *exec.Cmd) (processGroup, error) {
	// Setpgid 且 Pgid 为 0 时，进程组 ID 就是子进程自己的 pid。
	return processGroup{pgid: cmd.Process.Pid}, nil
}

func (g processGroup) terminate() { syscall.Kill(-g.pgid, syscall.SIGTERM) }
func (g processGroup) kill()      { syscall.Kill(-g.pgid, syscall.SIGKILL) }
func (g processGroup) close()     {}
