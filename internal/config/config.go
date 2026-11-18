// Package config 负责配置文件的加载、校验、写入与热加载（设计文档 4.1、4.3、4.8）。
//
// 要点：
//   - 配置文件是唯一的配置来源；app 只在用户确认扫描结果时写入（追加新实例，不改已有隧道）。
//   - 写入用 yaml.v3 的 Node API 保留注释和字段顺序；先写临时文件再 rename。
//   - 校验规则（name、target、local_port、ssh/rdp 的 os_user 等）见 4.1。
//   - 配置写错时继续使用上一份正确的配置，并给出出错行号。
//   - 热加载用 fsnotify 监听配置文件所在目录，去抖 500ms（4.8）。
package config

import (
	"errors"
	"time"
)

// ErrNotImplemented 在骨架阶段由尚未实现的函数返回。
var ErrNotImplemented = errors.New("尚未实现")

// Defaults 对应配置里的 defaults 块（4.1）。
type Defaults struct {
	PortBase          int           // 自动分配本地端口的起点，默认 23000
	IdleTimeout       time.Duration // 0 表示 app 不自动断开（挡不住服务端空闲超时，见 4.7）
	StartupGrace      time.Duration // 隧道建立后等待第一个连接的宽限期
	IdleSessionWindow time.Duration // 判断服务端空闲超时的窗口（4.5）
	GenerateSSHConfig bool          // 生成 ~/.ssh/ssm-tunnel/ssh_config（4.10.2）
	NotifyOnIdle      bool
	SSH               SSHDefaults
	RDP               RDPDefaults
}

// SSHDefaults 对应 defaults.ssh（4.1）。
type SSHDefaults struct {
	PublicKey   string        // 空表示用 app 管理的密钥
	KeyRotation time.Duration // 0 表示不自动轮换
}

// RDPDefaults 对应 defaults.rdp（4.1、4.11）。provision_account 只能写在隧道上。
type RDPDefaults struct {
	OSUser               string   // 空表示按 AWS 调用者身份派生
	Groups               []string // 默认 ["Remote Desktop Users"]
	ScrambleOnDisconnect bool
}

// Profile 对应 profiles 里的一项（4.1）。
type Profile struct {
	Name    string // ~/.aws/config 里的 profile 名，只允许 [A-Za-z0-9._-]
	Regions []string
	Tunnels []Tunnel
}

// Tunnel 是一条隧道的配置（4.1）。
// 唯一标识是 profile + region + target + remote_port，热加载用它判断增删改。
type Tunnel struct {
	Name        string // 会成为 SSH Host 别名：唯一、≤32 字符、不以 i- 开头
	Region      string
	Target      string // 只写实例 ID，^i-[0-9a-f]{8,17}$
	RemotePort  int
	LocalPort   int // ≥1024，全局唯一，不能是 3389
	IdleTimeout *time.Duration
	SSH         *TunnelSSH // 配置了才推送公钥
	RDP         *TunnelRDP // 不写就完全不碰实例
}

// TunnelSSH 对应隧道的 ssh 块（4.1、4.6）。
type TunnelSSH struct {
	OSUser    string // ^[a-z_][a-z0-9_-]{0,31}$
	PublicKey string // 覆盖 defaults.ssh.public_key
}

// TunnelRDP 对应隧道的 rdp 块（4.1、4.11）。只允许出现在 Windows 隧道上。
type TunnelRDP struct {
	ProvisionAccount     bool     // 唯一的开关，只能写在隧道上
	OSUser               string   // ^ssmt-[a-z0-9._-]{1,15}$，ssmt- 前缀强制
	Groups               []string // 组必须已存在，app 不创建组
	ScrambleOnDisconnect *bool
}

// Config 是整份配置。
type Config struct {
	Defaults Defaults
	Profiles []Profile
}

// Load 读取并校验配置文件。路径解析见 paths 包；SSM_TUNNEL_CONFIG 可覆盖。
func Load(path string) (*Config, error) {
	return nil, ErrNotImplemented
}
