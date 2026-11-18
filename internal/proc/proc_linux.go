package proc

import (
	"errors"
	"os"
	"strconv"
	"strings"
	"syscall"
)

func Alive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

func ExeName(pid int) (string, error) {
	path, err := os.Readlink("/proc/" + strconv.Itoa(pid) + "/exe")
	if err != nil {
		return "", err
	}
	return baseName(strings.TrimSuffix(path, " (deleted)")), nil
}

func Parent(pid int) (int, error) {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0, err
	}
	// 第 2 个字段是 (comm)，可能含空格和括号；从最后一个 ')' 之后开始数。
	s := string(data)
	i := strings.LastIndexByte(s, ')')
	if i < 0 {
		return 0, errors.New("无法解析 /proc/pid/stat")
	}
	f := strings.Fields(s[i+1:])
	if len(f) < 2 {
		return 0, errors.New("无法解析 /proc/pid/stat")
	}
	return strconv.Atoi(f[1])
}
