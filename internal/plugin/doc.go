// Package plugin 启动和管理 session-manager-plugin 子进程（设计文档 4.5）。
//
// argv：响应 JSON · region · "StartSession" · profile · 请求 JSON · endpoint（已在 1.2.835.0 实测）。
// 不经过 shell、不经过 aws CLI。macOS/Linux 用 Setpgid，Windows 用 Job Object + KILL_ON_JOB_CLOSE。
// cmd.Wait() 只由一个 reaper goroutine 调用，结果通过 close(reaped) 广播。
// stdout/stderr 的 tee writer 必须加锁并按行缓冲扫描：端口行和
// "Starting session with SessionId:" banner（session ID 会变，必须持续更新）。
// 杀进程：SIGTERM → 3 秒 → SIGKILL；杀前验证进程身份。启动清理按端口查 PID，不 grep 命令行。
package plugin
