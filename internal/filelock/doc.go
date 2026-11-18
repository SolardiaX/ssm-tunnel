// Package filelock 提供跨进程的共享状态锁（设计文档 4.9）。
//
// 锁必须打在旁置的 sidecar 文件（state.lock）上，绝不能打在被保护的文件本身：
// 被保护的文件都用 rename 原子替换，flock 绑的是 inode，替换后互斥会静默失效
// （见 TestLockOnProtectedFileIsBroken）。
//
// 加锁后会核对锁住的 inode 仍是路径当前指向的文件，覆盖"锁文件在 open 和 lock 之间被删除重建"的竞态。
// 局限：Unix 上锁**持有期间**锁文件被外部删除，后来者会在新文件上拿到锁。app 自己从不删除锁文件；
// Windows 上被打开的文件不能删除，没有这个问题。
package filelock
