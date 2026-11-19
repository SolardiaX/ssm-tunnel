package proc

import (
	"bytes"
	"encoding/binary"
	"errors"
	"syscall"

	"golang.org/x/sys/unix"
)

// sZomb 是 sys/proc.h 里的 SZOMB（x/sys 没有导出）。
const sZomb = 5

// Alive 判断进程是否存活。僵尸进程（已经退出、只是还没被父进程回收）不算：
// 否则主人已经退出、但没被回收的 ssmt 会被当成还活着，它的进程记录永远不会被清理。
func Alive(pid int) bool {
	err := syscall.Kill(pid, 0)
	if err != nil && !errors.Is(err, syscall.EPERM) {
		return false
	}
	if kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid); err == nil && kp.Proc.P_stat == sZomb {
		return false
	}
	return true
}

// ExeName 从 kern.procargs2 取完整的可执行文件路径（p_comm 只有 16 个字符，
// session-manager-plugin 会被截断）。
func ExeName(pid int) (string, error) {
	buf, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil {
		return "", err
	}
	if len(buf) < 5 {
		return "", errors.New("procargs2 太短")
	}
	_ = binary.LittleEndian.Uint32(buf[:4]) // argc
	path := buf[4:]
	if i := bytes.IndexByte(path, 0); i >= 0 {
		path = path[:i]
	}
	return baseName(string(path)), nil
}

func Parent(pid int) (int, error) {
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return 0, err
	}
	return int(kp.Eproc.Ppid), nil
}
