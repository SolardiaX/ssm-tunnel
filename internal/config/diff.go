package config

import (
	"fmt"
	"reflect"
)

// Change 是一条隧道在新旧配置之间的变化（按唯一标识匹配）。
type Change struct {
	Old, New *Tunnel
	// Reconnect 为 true 表示改了连接参数（local_port、ssh），已连接的隧道要先断开，
	// 不自动用新配置重连。
	Reconnect bool
	// Renamed 为 true 时要提醒用户：SSH 别名会跟着变，工具和脚本里保存的目标会失效。
	Renamed bool
	// RDPChanged 表示 rdp 块变了。已连接的隧道不重新下发，下次连接才生效；
	// os_user 或 group 变了要重新确认（由 state.RDPNeedsConfirm 判断）。
	RDPChanged bool
}

// Diff 是两份配置之间的差异（4.8）。
type Diff struct {
	Added   []*Tunnel
	Removed []*Tunnel
	Changed []Change
	// SSHConfigAffected 为 true 时要重新生成 ssh_config（4.10.2）。
	SSHConfigAffected bool
}

// Empty 判断两份配置在隧道层面是否没有差异。
func (d Diff) Empty() bool {
	return len(d.Added) == 0 && len(d.Removed) == 0 && len(d.Changed) == 0
}

// Summary 是通知里的那句话。
func (d Diff) Summary() string {
	return fmt.Sprintf("新增 %d / 修改 %d / 删除 %d", len(d.Added), len(d.Changed), len(d.Removed))
}

// Compare 按隧道唯一标识比较新旧配置。defaults 的变化体现在每条隧道的生效值上。
func Compare(old, new *Config) Diff {
	var d Diff
	oldByID := map[TunnelID]*Tunnel{}
	for _, t := range old.Tunnels() {
		oldByID[t.ID()] = t
	}
	seen := map[TunnelID]bool{}
	for _, n := range new.Tunnels() {
		id := n.ID()
		seen[id] = true
		o, ok := oldByID[id]
		if !ok {
			d.Added = append(d.Added, n)
			if n.SSH != nil {
				d.SSHConfigAffected = true
			}
			continue
		}
		c := Change{Old: o, New: n}
		c.Reconnect = o.LocalPort != n.LocalPort || !reflect.DeepEqual(o.SSH, n.SSH)
		c.Renamed = o.Name != n.Name
		c.RDPChanged = !reflect.DeepEqual(o.RDP, n.RDP)
		if c.Reconnect || c.Renamed || c.RDPChanged || o.IdleTimeout != n.IdleTimeout {
			d.Changed = append(d.Changed, c)
			if (o.SSH != nil || n.SSH != nil) && (c.Reconnect || c.Renamed) {
				d.SSHConfigAffected = true
			}
		}
	}
	for _, o := range old.Tunnels() {
		if !seen[o.ID()] {
			d.Removed = append(d.Removed, o)
			if o.SSH != nil {
				d.SSHConfigAffected = true
			}
		}
	}
	return d
}
