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
		t.Fatal("self should be alive")
	}
	exe, _ := os.Executable()
	name, err := ExeName(pid)
	if err != nil || name != baseName(exe) {
		t.Fatalf("ExeName = %q, %v; want %q", name, err, baseName(exe))
	}
	if !Is(pid, baseName(exe)) || Is(pid, "session-manager-plugin") {
		t.Fatal("Is returned the wrong result")
	}
	if runtime.GOOS != "windows" {
		if pp, err := Parent(pid); err != nil || pp != os.Getppid() {
			t.Fatalf("Parent = %d, %v; want %d", pp, err, os.Getppid())
		}
	}
}

func TestDeadProcess(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	if Alive(cmd.Process.Pid) || Is(cmd.Process.Pid, baseName(os.Args[0])) {
		t.Fatal("exited process should not be alive")
	}
	if Is(0, "x") || Is(-1, "x") {
		t.Fatal("invalid pid")
	}
}

// Executables with names longer than 16 characters must still yield the full name (macOS p_comm truncates).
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
	t.Fatalf("should be identified as session-manager-plugin: %q %v", n, err)
}

func TestSleepHelper(t *testing.T) {
	if os.Getenv("PROC_SLEEP_HELPER") == "" {
		t.Skip("runs only in the child process")
	}
	time.Sleep(10 * time.Second)
}

// A child that has exited but not been reaped (zombie) is not alive.
func TestZombieIsNotAlive(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip()
	}
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Wait() // reaped only at the end of the test
	deadline := time.Now().Add(5 * time.Second)
	for Alive(cmd.Process.Pid) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if Alive(cmd.Process.Pid) {
		t.Fatal("child has exited (zombie), should not be alive")
	}
}
