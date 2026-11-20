package filelock

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// FileName is the name of the sidecar lock file in the state directory (paths.StateDir).
const FileName = "state.lock"

// pollInterval is the retry interval while the lock is held by someone else.
var pollInterval = 50 * time.Millisecond

// Lock is a held lock.
type Lock struct {
	f *os.File
}

// TryAcquire tries to take the exclusive lock on path immediately. It returns (nil, false, nil) if
// someone else holds it.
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
		// After locking, confirm the locked inode is still the one path points to.
		// Otherwise (the lock file was deleted or replaced between our open and lock) we hold a lock on an
		// orphaned inode, another process can lock the new file too, and mutual exclusion silently breaks.
		if same, err := samePath(f, path); err != nil {
			f.Close()
			return nil, false, err
		} else if same {
			return &Lock{f: f}, true, nil
		}
		f.Close()
	}
	return nil, false, fmt.Errorf("lock file %s keeps being replaced, cannot lock", path)
}

// Acquire blocks until the lock is acquired or ctx is done.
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
			return nil, fmt.Errorf("waiting for shared state lock %s: %w", path, ctx.Err())
		case <-time.After(pollInterval):
		}
	}
}

// Release releases the lock. The lock file itself is not deleted: deleting it would let concurrent
// lockers lock different inodes.
func (l *Lock) Release() error {
	if l == nil || l.f == nil {
		return errors.New("lock not held")
	}
	err := l.f.Close() // closing the file releases flock / LockFileEx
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
