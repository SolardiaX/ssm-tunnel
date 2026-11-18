// Package config 负责配置文件的加载、校验、写入与热加载（设计文档 4.1、4.3、4.8）。
//
// 要点：
//   - 配置文件是唯一的配置来源；app 只在用户确认扫描结果时写入（追加新实例，不改已有隧道）。
//   - 写入用 yaml.v3 的 Node API 保留注释和字段顺序；先写临时文件再 rename。
//   - 配置写错时继续使用上一份正确的配置，并给出出错行号。
//   - 热加载用 fsnotify 监听配置文件所在目录，去抖 500ms（4.8）。
//
// Load / Parse 返回的是**已解析默认值**的配置：每条隧道上的值都是最终生效值，
// 调用方不需要再回头查 defaults。
package config

import (
	"fmt"
	"time"
)

// 默认值（4.1）。
const (
	DefaultPortBase          = 23000
	DefaultIdleTimeout       = 30 * time.Second
	DefaultStartupGrace      = 120 * time.Second
	DefaultIdleSessionWindow = 60 * time.Second
	DefaultRDPGroup          = "Remote Desktop Users"
)

// Config 是整份配置。
type Config struct {
	Defaults Defaults
	Profiles []Profile
}

// Defaults 对应配置里的 defaults 块。
type Defaults struct {
	PortBase          int
	IdleTimeout       time.Duration // 0 表示 app 不自动断开（挡不住服务端空闲超时，见 4.7）
	StartupGrace      time.Duration
	IdleSessionWindow time.Duration
	GenerateSSHConfig bool
	NotifyOnIdle      bool
	SSHPublicKey      string        // 空表示用 app 管理的密钥
	SSHKeyRotation    time.Duration // 0 表示不自动轮换
}

// Profile 对应 profiles 里的一项。
type Profile struct {
	Name    string   // ~/.aws/config 里的 profile 名
	Regions []string // 空表示用 profile 的默认 region
	Tunnels []Tunnel
}

// Tunnel 是一条隧道的最终生效配置。
type Tunnel struct {
	Profile     string
	Name        string // 也是 SSH 配置片段里的 Host 别名
	Region      string
	Target      string // 实例 ID
	RemotePort  int
	LocalPort   int
	IdleTimeout time.Duration
	SSH         *TunnelSSH // nil 表示不推送公钥
	RDP         *TunnelRDP // nil 表示完全不碰实例
	Line        int        // 这条隧道在配置文件里的起始行，用于提示
}

// TunnelSSH 是 SSH 隧道的生效配置。
type TunnelSSH struct {
	OSUser    string // 空表示扫描时推断不出来，连接时要提示用户填写（4.3）
	PublicKey string // 空表示用 app 管理的密钥
}

// TunnelRDP 是 RDP 凭据下发的生效配置（4.11）。
type TunnelRDP struct {
	ProvisionAccount     bool
	OSUser               string // 空表示按 AWS 调用者身份派生
	Groups               []string
	ScrambleOnDisconnect bool
}

// TunnelID 是隧道的唯一标识。热加载用它判断一条隧道是新增、修改还是删除（4.1）。
type TunnelID struct {
	Profile    string
	Region     string
	Target     string
	RemotePort int
}

func (id TunnelID) String() string {
	return fmt.Sprintf("%s/%s/%s:%d", id.Profile, id.Region, id.Target, id.RemotePort)
}

// ID 返回隧道的唯一标识。
func (t *Tunnel) ID() TunnelID {
	return TunnelID{Profile: t.Profile, Region: t.Region, Target: t.Target, RemotePort: t.RemotePort}
}

// Tunnels 按配置文件中的顺序返回所有隧道。
func (c *Config) Tunnels() []*Tunnel {
	var out []*Tunnel
	for i := range c.Profiles {
		for j := range c.Profiles[i].Tunnels {
			out = append(out, &c.Profiles[i].Tunnels[j])
		}
	}
	return out
}

// TunnelByName 按名字查找隧道。
func (c *Config) TunnelByName(name string) (*Tunnel, bool) {
	for _, t := range c.Tunnels() {
		if t.Name == name {
			return t, true
		}
	}
	return nil, false
}
