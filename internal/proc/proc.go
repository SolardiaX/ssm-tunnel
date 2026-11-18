// Package proc 查询本机进程的信息：是否存活、可执行文件名、父进程。
// 启动清理和 ssmt ls 用它判断 pids/ 里的记录是否还有主人（4.5）。
package proc

import (
	"errors"
	"path/filepath"
	"strings"
)

// ErrUnsupported 表示当前平台拿不到这项信息。
var ErrUnsupported = errors.New("当前平台不支持")

// Is 判断 pid 对应的进程是否存活且可执行文件名是 name（不区分 .exe 后缀）。
// 用来防 pid 复用：杀进程之前必须确认身份，否则会杀掉恰好复用了这个 pid 的无关程序（4.5）。
func Is(pid int, name string) bool {
	if pid <= 0 || !Alive(pid) {
		return false
	}
	got, err := ExeName(pid)
	return err == nil && got == strings.TrimSuffix(name, ".exe")
}

func baseName(path string) string {
	return strings.TrimSuffix(filepath.Base(path), ".exe")
}
