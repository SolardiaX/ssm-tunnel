package proc

import (
	"golang.org/x/sys/windows"
)

const stillActive = 259

func Alive(pid int) bool {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return false
	}
	return code == stillActive
}

func ExeName(pid int) (string, error) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, windows.MAX_PATH)
	n := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &n); err != nil {
		return "", err
	}
	return baseName(windows.UTF16ToString(buf[:n])), nil
}

// Parent 在 Windows 上不实现：plugin 在 KILL_ON_JOB_CLOSE 的 Job Object 里，主人退出时一定被一起结束，
// 不会成为孤儿。
func Parent(int) (int, error) { return 0, ErrUnsupported }
