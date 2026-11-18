// Package knownhosts 清理 ~/.ssh/known_hosts 中 app 相关的条目（设计文档 4.6）。
//
// 只认首字段完整匹配 ^i-[0-9a-f]{8,17}$ 且在自己配置里的条目；其余内容原样保留。
// 删除前备份到 known_hosts.ssm-tunnel-bak；临时文件 + rename，保持权限和属主。
// 不调用 ssh-keygen -R；遇到哈希条目不去猜，提示用户手工处理。
//
// 本包不决定删哪些实例，由调用方传入实例 ID 列表，而且只能来自 app 自己的配置：
//   - forget <name>：这条隧道的实例（实例原地重装系统后用）；
//   - forget --stale：配置里有、但实例发现判定在 AWS 上已不存在的实例；
//   - forget --all：配置里所有隧道的实例。
//
// 不提供"清掉所有 i-* 条目"：那会删到 app 之外写入的记录，并让所有实例回到首次信任提示。
package knownhosts
