// Package sshkey 管理 app 专用的 ed25519 密钥与 EC2 Instance Connect 推送（设计文档 4.6）。
//
// 密钥放在 ~/.ssh/ssm-tunnel/（目录 0700、私钥 0600）。生成后不再读取私钥，推送只用公钥。
// 每个客户端连接到达时推送，45 秒内复用；推送有独立超时（5–10 秒），失败立刻关连接。
// 轮换：临时文件 + rename，期间持有推送锁（跨进程还要取共享状态锁）。
package sshkey
