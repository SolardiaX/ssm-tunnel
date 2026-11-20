// Package filelock provides the cross-process shared state lock (design doc 4.9).
//
// The lock must be taken on a sidecar file (state.lock), never on a protected file itself:
// protected files are atomically replaced via rename, flock is bound to the inode, and mutual
// exclusion would silently break after a replacement (see TestLockOnProtectedFileIsBroken).
//
// After locking it verifies the locked inode is still the file the path points to, covering the race
// where the lock file is deleted and re-created between open and lock.
// Limitation: on Unix, if the lock file is deleted externally **while the lock is held**, a later
// locker acquires the lock on the new file. The app itself never deletes the lock file;
// on Windows an open file cannot be deleted, so the problem does not arise.
package filelock
