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
		t.Fatalf("应能拿到锁：ok=%v err=%v", ok, err)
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
		t.Fatal("锁已被持有，不应再拿到")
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

// 被保护的文件（config.yaml 等）用"临时文件 + rename"替换之后，旁置锁的互斥仍然成立。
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

// 反例：把锁直接打在会被 rename 替换的文件上，替换之后第二个加锁方照样拿到锁。
// 这就是为什么锁必须打在旁置文件上（设计文档 4.9）。
func TestLockOnProtectedFileIsBroken(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 上不能 rename 覆盖一个被打开的文件")
	}
	dir := t.TempDir()
	protected := filepath.Join(dir, "config.yaml")
	os.WriteFile(protected, []byte("v1"), 0o600)

	fa, _ := os.Open(protected)
	defer fa.Close()
	if ok, err := tryLock(fa); !ok || err != nil {
		t.Fatal("第一次加锁应成功")
	}
	tmp := protected + ".tmp"
	os.WriteFile(tmp, []byte("v2"), 0o600)
	os.Rename(tmp, protected)

	fb, _ := os.Open(protected)
	defer fb.Close()
	if ok, _ := tryLock(fb); !ok {
		t.Fatal("预期：替换后的新 inode 上能再次加锁（互斥静默失效）")
	}
}

// 锁文件在 open 和 lock 之间被删除并重建时，锁住的是孤儿 inode，必须识别出来重试。
func TestOrphanInodeDetected(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 上不能删除一个被打开的文件")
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
		t.Fatal("孤儿 inode 上的 flock 本身会成功")
	}
	if same, err := samePath(f, path); err != nil || same {
		t.Fatalf("应识别出锁住的不是 path 当前的文件：same=%v err=%v", same, err)
	}
	// TryAcquire 走的是"加锁后核对 inode"，所以在新文件上正常拿到锁。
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
		t.Fatalf("锁被占用时应等到超时：%v", err)
	}

	go func() {
		time.Sleep(100 * time.Millisecond)
		a.Release()
	}()
	b, err := Acquire(context.Background(), path)
	if err != nil {
		t.Fatalf("释放后应能拿到锁：%v", err)
	}
	b.Release()
}

func TestReleaseTwice(t *testing.T) {
	l := mustAcquire(t, filepath.Join(t.TempDir(), FileName))
	l.Release()
	if err := l.Release(); err == nil {
		t.Fatal("重复释放应报错")
	}
}

// 跨进程：父进程持锁时，子进程拿不到；父进程释放后子进程能拿到。
func TestExclusiveAcrossProcesses(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	child := func() string {
		cmd := exec.Command(os.Args[0], "-test.run=^TestHelperProcess$")
		cmd.Env = append(os.Environ(), "FILELOCK_HELPER="+path)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("子进程失败：%v\n%s", err, out)
		}
		return strings.TrimSpace(string(out))
	}

	a := mustAcquire(t, path)
	if got := child(); !strings.Contains(got, "busy") {
		t.Fatalf("父进程持锁时子进程应拿不到：%s", got)
	}
	a.Release()
	if got := child(); !strings.Contains(got, "acquired") {
		t.Fatalf("释放后子进程应能拿到：%s", got)
	}
}

func TestHelperProcess(t *testing.T) {
	path := os.Getenv("FILELOCK_HELPER")
	if path == "" {
		t.Skip("只在子进程里运行")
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
