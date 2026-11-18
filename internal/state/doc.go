// Package state 读写 state.json 和 pids/（设计文档 4.1、4.9）。
//
// 只保存运行状态，不保存任何 token、密码或私钥，权限 0600。
// 不纳入共享状态锁，按 last-write-wins；每次写都用临时文件 + rename。丢失只会退化，不影响功能。
package state
