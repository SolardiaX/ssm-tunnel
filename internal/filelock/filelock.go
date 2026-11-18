package filelock

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// FileName 是旁置锁文件的名字，放在状态目录下（paths.StateDir）。
const FileName = "state.lock"

// pollInterval 是锁被占用时重试的间隔。
var pollInterval = 50 * time.Millisecond

// Lock 是一把已持有的锁。
type Lock struct {
	f *os.File
}

// TryAcquire 尝试立即获取 path 上的排他锁。锁被别人持有时返回 (nil, false, nil)。
func TryAcquire(path string) (*Lock, bool, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, false, err
	}
	for range 10 {
		f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
		if err != nil {
			return nil, false, err
		}
		ok, err := tryLock(f)
		if err != nil || !ok {
			f.Close()
			return nil, false, err
		}
		// 拿到锁之后，确认锁住的 inode 仍然是 path 当前指向的那个。
		// 否则（锁文件在我们 open 和 lock 之间被删除或替换）锁在一个孤儿 inode 上，
		// 另一个进程会在新文件上同样拿到锁，互斥静默失效。
		if same, err := samePath(f, path); err != nil {
			f.Close()
			return nil, false, err
		} else if same {
			return &Lock{f: f}, true, nil
		}
		f.Close()
	}
	return nil, false, fmt.Errorf("锁文件 %s 被反复替换，无法加锁", path)
}

// Acquire 阻塞直到获取锁，或 ctx 结束。
func Acquire(ctx context.Context, path string) (*Lock, error) {
	for {
		l, ok, err := TryAcquire(path)
		if err != nil {
			return nil, err
		}
		if ok {
			return l, nil
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("等待共享状态锁 %s：%w", path, ctx.Err())
		case <-time.After(pollInterval):
		}
	}
}

// Release 释放锁。锁文件本身不删除：删除会让并发的加锁方锁在不同的 inode 上。
func (l *Lock) Release() error {
	if l == nil || l.f == nil {
		return errors.New("锁未持有")
	}
	err := l.f.Close() // 关闭文件即释放 flock / LockFileEx
	l.f = nil
	return err
}

func samePath(f *os.File, path string) (bool, error) {
	fi, err := f.Stat()
	if err != nil {
		return false, err
	}
	pi, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return os.SameFile(fi, pi), nil
}
