// Package discovery 扫描 profile 下各 region 的实例并生成隧道配置（设计文档 4.3）。
//
// 数据来源：ssm:DescribeInstanceInformation + ec2:DescribeInstances（只保留 running / stopped）。
// 取名规则、端口分配（跳过已用端口和 3389）、agent < 3.0.222 标记都在这里。
// 每个 SDK 调用都显式带 region，不依赖默认 region（见第 6 节实测）。
// Name 标签只用于显示，绝不参与命令拼接或实例匹配。
//
// 写入规则：只追加新实例；"新"按实例 ID 在整个配置里判断，不分 profile——
// 同一账号的多个 profile 各扫一遍时，同一台实例只写一次，确认框里标"已在 <profile>/<name> 中"。
// 这一步同时给出"配置里有、但实例已不存在"的列表，供 hostkey forget --stale 使用（4.6）。
package discovery
