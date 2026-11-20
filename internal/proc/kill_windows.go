package proc

import (
	"time"

	"golang.org/x/sys/windows"
)

// Terminate ends the process. Callers must confirm its identity with Is first.
func Terminate(pid int, _ time.Duration) {
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		return
	}
	defer windows.CloseHandle(h)
	windows.TerminateProcess(h, 1)
}
