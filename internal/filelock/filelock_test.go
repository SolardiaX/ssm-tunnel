package filelock

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func mustAcquire(t *testing.T, path string) *Lock {
	t.Helper()
	l, ok, err := TryAcquire(path)
	if err != nil || !ok {
		t.Fatalf("should acquire the lock: ok=%v err=%v", ok, err)
	}
	return l
}

func assertBusy(t *testing.T, path string) {
	t.Helper()
	l, ok, err := TryAcquire(path)
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		l.Release()
		t.Fatal("lock is already held, should not be acquired again")
	}
}

func TestExclusiveWithinProcess(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	a := mustAcquire(t, path)
	assertBusy(t, path)
	if err := a.Release(); err != nil {
		t.Fatal(err)
	}
	mustAcquire(t, path).Release()
}

// After a protected file (config.yaml etc.) is replaced via temp file + rename, the sidecar lock
// still provides mutual exclusion.
func TestExclusiveAfterProtectedFileReplaced(t *testing.T) {
	dir := t.TempDir()
	lockPath := filepath.Join(dir, FileName)
	protected := filepath.Join(dir, "config.yaml")
	os.WriteFile(protected, []byte("v1"), 0o600)

	a := mustAcquire(t, lockPath)
	defer a.Release()
	tmp := protected + ".tmp"
	os.WriteFile(tmp, []byte("v2"), 0o600)
	if err := os.Rename(tmp, protected); err != nil {
		t.Fatal(err)
	}
	assertBusy(t, lockPath)
}

// Counterexample: locking the file that gets replaced by rename lets a second locker acquire the lock
// after the replacement.
// This is why the lock must be on a sidecar file (design doc 4.9).
func TestLockOnProtectedFileIsBroken(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows cannot rename over an open file")
	}
	dir := t.TempDir()
	protected := filepath.Join(dir, "config.yaml")
	os.WriteFile(protected, []byte("v1"), 0o600)

	fa, _ := os.Open(protected)
	defer fa.Close()
	if ok, err := tryLock(fa); !ok || err != nil {
		t.Fatal("first lock should succeed")
	}
	tmp := protected + ".tmp"
	os.WriteFile(tmp, []byte("v2"), 0o600)
	os.Rename(tmp, protected)

	fb, _ := os.Open(protected)
	defer fb.Close()
	if ok, _ := tryLock(fb); !ok {
		t.Fatal("expected: the new inode can be locked again after replacement (mutual exclusion silently lost)")
	}
}

// If the lock file is deleted and re-created between open and lock, the lock is on an orphaned inode;
// this must be detected and retried.
func TestOrphanInodeDetected(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows cannot delete an open file")
	}
	path := filepath.Join(t.TempDir(), FileName)
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	os.Remove(path)
	os.WriteFile(path, nil, 0o600)
	if ok, _ := tryLock(f); !ok {
		t.Fatal("flock on the orphaned inode itself succeeds")
	}
	if same, err := samePath(f, path); err != nil || same {
		t.Fatalf("should detect the locked file is not the current file at path: same=%v err=%v", same, err)
	}
	// TryAcquire verifies the inode after locking, so it acquires the lock on the new file normally.
	l := mustAcquire(t, path)
	defer l.Release()
	assertBusy(t, path)
}

func TestAcquireWaitsAndTimesOut(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	a := mustAcquire(t, path)

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	if _, err := Acquire(ctx, path); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("should wait until timeout while the lock is held: %v", err)
	}

	go func() {
		time.Sleep(100 * time.Millisecond)
		a.Release()
	}()
	b, err := Acquire(context.Background(), path)
	if err != nil {
		t.Fatalf("should acquire the lock after release: %v", err)
	}
	b.Release()
}

func TestReleaseTwice(t *testing.T) {
	l := mustAcquire(t, filepath.Join(t.TempDir(), FileName))
	l.Release()
	if err := l.Release(); err == nil {
		t.Fatal("double release should fail")
	}
}

// Cross-process: the child cannot acquire while the parent holds the lock, and can after the parent
// releases it.
func TestExclusiveAcrossProcesses(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	child := func() string {
		cmd := exec.Command(os.Args[0], "-test.run=^TestHelperProcess$")
		cmd.Env = append(os.Environ(), "FILELOCK_HELPER="+path)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("child process failed: %v\n%s", err, out)
		}
		return strings.TrimSpace(string(out))
	}

	a := mustAcquire(t, path)
	if got := child(); !strings.Contains(got, "busy") {
		t.Fatalf("child should not acquire while parent holds the lock: %s", got)
	}
	a.Release()
	if got := child(); !strings.Contains(got, "acquired") {
		t.Fatalf("child should acquire after release: %s", got)
	}
}

func TestHelperProcess(t *testing.T) {
	path := os.Getenv("FILELOCK_HELPER")
	if path == "" {
		t.Skip("runs only in the child process")
	}
	l, ok, err := TryAcquire(path)
	switch {
	case err != nil:
		fmt.Println("error", err)
	case ok:
		fmt.Println("acquired")
		l.Release()
	default:
		fmt.Println("busy")
	}
}
