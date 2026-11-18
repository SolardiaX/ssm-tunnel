// Package rpc 是界面与 core 之间的 JSON-RPC 2.0（stdin/stdout，每行一条）（设计文档 5.4）。
//
// 不监听任何 socket。启动先 hello 握手交换协议版本。所有参数由 core 重新校验。
// 消息里不含任何 token、凭证、私钥或 RDP 密码（复制密码用 tunnel.copySecret）。
// 管道关闭即断开所有隧道并退出（core 生命周期跟随界面）。
package rpc
