// Package knownhosts 清理 ~/.ssh/known_hosts 中 app 相关的条目（设计文档 4.6）。
//
// 只认首字段完整匹配 ^i-[0-9a-f]{8,17}$ 且在自己配置里的条目；其余内容原样保留。
// 删除前备份到 known_hosts.ssm-tunnel-bak；临时文件 + rename，保持权限和属主。
// 不调用 ssh-keygen -R；遇到哈希条目不去猜，提示用户手工处理。
package knownhosts
