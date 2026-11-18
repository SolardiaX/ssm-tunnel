// Package filelock 提供跨进程的共享状态锁（设计文档 4.9）。
//
// 锁必须打在旁置的 sidecar 文件（state.lock）上，绝不能打在被保护的文件本身：
// 被保护的文件都用 rename 原子替换，flock 绑的是 inode，替换后互斥会静默失效。
// 需要专门测试"锁文件被替换或删除后互斥仍然成立"。
package filelock
