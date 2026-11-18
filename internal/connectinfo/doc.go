// Package connectinfo 生成连接信息（设计文档 4.10.1），供 `ssmt info` 和 tunnel.info 使用。
//
// 复制的命令必须带 -o HashKnownHosts=no。对外展示的地址统一用 127.0.0.1。
// 返回值里永远不含 RDP 密码。
package connectinfo
