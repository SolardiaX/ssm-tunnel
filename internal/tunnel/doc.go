// Package tunnel 管理单条隧道的生命周期（设计文档 4.5、4.7）。
//
// 连接流程：检查凭证 → 检查 PingStatus → 双栈显式分族 bind（tcp4 127.0.0.1 + tcp6 [::1]）
// → StartSession（带自定义 Reason）→ 直接启动 plugin → 读出 plugin 端口 → 接受连接并中继。
// 任一步失败都要完整回滚，不能留下监听着但转发不了的端口。
//
// [::1] bind 失败按 errno 分类：EAFNOSUPPORT / EADDRNOTAVAIL 降级为仅 IPv4；
// EADDRINUSE 必须报错并回滚 IPv4 监听，绝不降级。
//
// 终止原因是枚举（reasonIdle、reasonUserStop、reasonServerIdle……），只有算错误的类别写 lastError。
// 所有终止路径走同一个函数：锁内取出并清空 session ID → 杀进程组 → 等回收 → 后台 TerminateSession。
// 空闲判定的检查和状态切换必须在同一临界区内完成。时间判断一律用墙钟差值。
package tunnel
