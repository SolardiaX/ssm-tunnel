package proc

import (
	"errors"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// Alive 判断进程是否存活。僵尸进程（状态 Z）不算：否则主人已经退出、但没被回收的 ssmt
// 会被当成还活着，它的进程记录永远不会被清理。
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

// stat 返回 /proc/<pid>/stat 里 (comm) 之后的字段：第 0 个是状态，第 1 个是父进程。
func stat(pid int) ([]string, error) {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return nil, err
	}
	// 第 2 个字段是 (comm)，可能含空格和括号；从最后一个 ')' 之后开始数。
	s := string(data)
	i := strings.LastIndexByte(s, ')')
	if i < 0 {
		return nil, errors.New("无法解析 /proc/pid/stat")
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
		return 0, errors.New("无法解析 /proc/pid/stat")
	}
	return strconv.Atoi(f[1])
}
