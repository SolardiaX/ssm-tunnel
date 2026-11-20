package proc

import (
	"bytes"
	"encoding/binary"
	"errors"
	"syscall"

	"golang.org/x/sys/unix"
)

// sZomb is SZOMB from sys/proc.h (not exported by x/sys).
const sZomb = 5

// Alive reports whether the process is alive. Zombies (exited but not yet reaped by the parent) do not
// count: otherwise an ssmt owner that has exited but not been reaped would look alive and its process
// records would never be cleaned up.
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

// ExeName gets the full executable path from kern.procargs2 (p_comm holds only 16 characters, so
// session-manager-plugin would be truncated).
func ExeName(pid int) (string, error) {
	buf, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil {
		return "", err
	}
	if len(buf) < 5 {
		return "", errors.New("procargs2 too short")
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
