//go:build windows

package plugin

import (
	"fmt"
	"os/exec"
	"syscall"
	"unsafe"
)

const isWindows = true

var (
	kernel32                     = syscall.NewLazyDLL("kernel32.dll")
	procCreateJobObjectW         = kernel32.NewProc("CreateJobObjectW")
	procSetInformationJobObject  = kernel32.NewProc("SetInformationJobObject")
	procAssignProcessToJobObject = kernel32.NewProc("AssignProcessToJobObject")
	procTerminateJobObject       = kernel32.NewProc("TerminateJobObject")
)

const (
	jobObjectExtendedLimitInformation = 9
	jobObjectLimitKillOnJobClose      = 0x2000
	processSetQuota                   = 0x0100
	processTerminate                  = 0x0001
)

type ioCounters struct {
	ReadOperationCount, WriteOperationCount, OtherOperationCount uint64
	ReadTransferCount, WriteTransferCount, OtherTransferCount    uint64
}

type jobObjectBasicLimitInformation struct {
	PerProcessUserTimeLimit int64
	PerJobUserTimeLimit     int64
	LimitFlags              uint32
	MinimumWorkingSetSize   uintptr
	MaximumWorkingSetSize   uintptr
	ActiveProcessLimit      uint32
	Affinity                uintptr
	PriorityClass           uint32
	SchedulingClass         uint32
}

type jobObjectExtendedLimitInformationT struct {
	BasicLimitInformation jobObjectBasicLimitInformation
	IoInfo                ioCounters
	ProcessMemoryLimit    uintptr
	JobMemoryLimit        uintptr
	PeakProcessMemoryUsed uintptr
	PeakJobMemoryUsed     uintptr
}

func configureCmd(cmd *exec.Cmd) {
	// CREATE_NEW_PROCESS_GROUP：控制台的 Ctrl-C 不会先传给 plugin。
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP}
}

// processGroup 在 Windows 上是一个设置了 KILL_ON_JOB_CLOSE 的 Job Object：
// 持有它的 ssmt 进程退出（包括崩溃）时，系统关闭句柄，job 里的 plugin 随之结束。
type processGroup struct{ job syscall.Handle }

func newProcessGroup(cmd *exec.Cmd) (processGroup, error) {
	h, _, err := procCreateJobObjectW.Call(0, 0)
	if h == 0 {
		return processGroup{}, fmt.Errorf("CreateJobObject：%w", err)
	}
	job := syscall.Handle(h)
	var info jobObjectExtendedLimitInformationT
	info.BasicLimitInformation.LimitFlags = jobObjectLimitKillOnJobClose
	if r, _, err := procSetInformationJobObject.Call(uintptr(job), jobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info)); r == 0 {
		syscall.CloseHandle(job)
		return processGroup{}, fmt.Errorf("SetInformationJobObject：%w", err)
	}
	ph, err := syscall.OpenProcess(processSetQuota|processTerminate, false, uint32(cmd.Process.Pid))
	if err != nil {
		syscall.CloseHandle(job)
		return processGroup{}, fmt.Errorf("OpenProcess：%w", err)
	}
	defer syscall.CloseHandle(ph)
	if r, _, err := procAssignProcessToJobObject.Call(uintptr(job), uintptr(ph)); r == 0 {
		syscall.CloseHandle(job)
		return processGroup{}, fmt.Errorf("AssignProcessToJobObject：%w", err)
	}
	return processGroup{job: job}, nil
}

// Windows 没有可靠的"温和退出"信号可以发给一个无窗口的控制台子进程，两步都直接结束 job。
func (g processGroup) terminate() { procTerminateJobObject.Call(uintptr(g.job), 1) }
func (g processGroup) kill()      { procTerminateJobObject.Call(uintptr(g.job), 1) }
func (g processGroup) close()     { syscall.CloseHandle(g.job) }
