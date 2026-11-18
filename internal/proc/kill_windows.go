package proc

import (
	"time"

	"golang.org/x/sys/windows"
)

// Terminate 结束进程。调用前必须先用 Is 确认进程身份。
func Terminate(pid int, _ time.Duration) {
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		return
	}
	defer windows.CloseHandle(h)
	windows.TerminateProcess(h, 1)
}
