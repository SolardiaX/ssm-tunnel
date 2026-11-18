// Package rdp 实现 Windows RDP 凭据下发（设计文档 4.11，默认关闭，按隧道显式开启）。
//
// 只管理 ssmt- 前缀的 app 专用账号；账号名派生超长时用 ssmt-<前缀>-<4 位哈希>。
// 内存里生成一次性 RSA 密钥，经 AWS-StartNonInteractiveCommand 会话加密往返取回密码；
// 密码不落盘、不进日志、不进 RPC。剪贴板由 core 用原生 API 写入，60 秒后核对后清除。
package rdp
