package proc

import (
	"os"
	"os/exec"
	"runtime"
	"testing"
	"time"
)

func TestSelf(t *testing.T) {
	pid := os.Getpid()
	if !Alive(pid) {
		t.Fatal("自己应存活")
	}
	exe, _ := os.Executable()
	name, err := ExeName(pid)
	if err != nil || name != baseName(exe) {
		t.Fatalf("ExeName = %q, %v；期望 %q", name, err, baseName(exe))
	}
	if !Is(pid, baseName(exe)) || Is(pid, "session-manager-plugin") {
		t.Fatal("Is 判断不对")
	}
	if runtime.GOOS != "windows" {
		if pp, err := Parent(pid); err != nil || pp != os.Getppid() {
			t.Fatalf("Parent = %d, %v；期望 %d", pp, err, os.Getppid())
		}
	}
}

func TestDeadProcess(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	if Alive(cmd.Process.Pid) || Is(cmd.Process.Pid, baseName(os.Args[0])) {
		t.Fatal("已退出的进程不应判为存活")
	}
	if Is(0, "x") || Is(-1, "x") {
		t.Fatal("非法 pid")
	}
}

// 名字超过 16 个字符的可执行文件也要拿到完整名字（macOS 的 p_comm 会截断）。
func TestLongName(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip()
	}
	long := t.TempDir() + "/session-manager-plugin"
	data, _ := os.ReadFile(os.Args[0])
	os.WriteFile(long, data, 0o755)
	cmd := exec.Command(long, "-test.run=^TestSleepHelper$")
	cmd.Env = append(os.Environ(), "PROC_SLEEP_HELPER=1")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if Is(cmd.Process.Pid, "session-manager-plugin") {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	n, err := ExeName(cmd.Process.Pid)
	t.Fatalf("应识别为 session-manager-plugin：%q %v", n, err)
}

func TestSleepHelper(t *testing.T) {
	if os.Getenv("PROC_SLEEP_HELPER") == "" {
		t.Skip("只在子进程里运行")
	}
	time.Sleep(10 * time.Second)
}

// 已经退出、但还没被回收的子进程（僵尸）不算存活。
func TestZombieIsNotAlive(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip()
	}
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Wait() // 测试结束时才回收
	deadline := time.Now().Add(5 * time.Second)
	for Alive(cmd.Process.Pid) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if Alive(cmd.Process.Pid) {
		t.Fatal("子进程已退出（僵尸），不应判为存活")
	}
}
