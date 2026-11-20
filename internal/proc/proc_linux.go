package proc

import (
	"errors"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// Alive reports whether the process is alive. Zombies (state Z) do not count: otherwise an ssmt owner
// that has exited but not been reaped would look alive and its process records would never be cleaned up.
func Alive(pid int) bool {
	err := syscall.Kill(pid, 0)
	if err != nil && !errors.Is(err, syscall.EPERM) {
		return false
	}
	if st, err := stat(pid); err == nil && len(st) > 0 && st[0] == "Z" {
		return false
	}
	return true
}

// stat returns the fields after (comm) in /proc/<pid>/stat: field 0 is the state, field 1 the parent.
func stat(pid int) ([]string, error) {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return nil, err
	}
	// Field 2 is (comm), which may contain spaces and parentheses; start counting after the last ')'.
	s := string(data)
	i := strings.LastIndexByte(s, ')')
	if i < 0 {
		return nil, errors.New("cannot parse /proc/pid/stat")
	}
	return strings.Fields(s[i+1:]), nil
}

func ExeName(pid int) (string, error) {
	path, err := os.Readlink("/proc/" + strconv.Itoa(pid) + "/exe")
	if err != nil {
		return "", err
	}
	return baseName(strings.TrimSuffix(path, " (deleted)")), nil
}

func Parent(pid int) (int, error) {
	f, err := stat(pid)
	if err != nil {
		return 0, err
	}
	if len(f) < 2 {
		return 0, errors.New("cannot parse /proc/pid/stat")
	}
	return strconv.Atoi(f[1])
}
