//go:build unix

package plugin

import (
	"os/exec"
	"syscall"
)

const isWindows = false

func configureCmd(cmd *exec.Cmd) {
	// Own process group: the terminal's SIGINT is not broadcast to the plugin, and stopping it can kill
	// its children too.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

type processGroup struct{ pgid int }

func newProcessGroup(cmd *exec.Cmd) (processGroup, error) {
	// With Setpgid and Pgid 0, the process group ID is the child's own pid.
	return processGroup{pgid: cmd.Process.Pid}, nil
}

func (g processGroup) terminate() { syscall.Kill(-g.pgid, syscall.SIGTERM) }
func (g processGroup) kill()      { syscall.Kill(-g.pgid, syscall.SIGKILL) }
func (g processGroup) close()     {}
