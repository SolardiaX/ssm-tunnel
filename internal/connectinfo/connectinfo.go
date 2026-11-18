package connectinfo

import (
	"fmt"
	"strconv"
	"strings"

	"ssm-tunnel/internal/config"
	"ssm-tunnel/internal/sshconfig"
)

// Host 是对外展示的地址。统一用 127.0.0.1，不用 localhost，避免解析顺序带来的不确定性（4.5）。
const Host = "127.0.0.1"

// Item 是连接信息里的一项，界面上每一项点击即可复制。
type Item struct {
	Key   string `json:"key"`   // 稳定的机器可读键，供 --json 和界面使用
	Label string `json:"label"` // 显示用的标签
	Value string `json:"value"`
	Note  string `json:"note,omitempty"` // 附加说明，不参与复制
}

// Info 是一条隧道的连接信息（4.10.1）。**永远不含 RDP 密码。**
type Info struct {
	Tunnel   string   `json:"tunnel"`
	Profile  string   `json:"profile"`
	Region   string   `json:"region"`
	Target   string   `json:"target"`
	Kind     string   `json:"kind"` // "ssh"、"rdp" 或 "tcp"
	Items    []Item   `json:"items"`
	Remark   string   `json:"remark,omitempty"`
	Warnings []string `json:"warnings,omitempty"`
}

const userPlaceholder = "<用户名>"

// Build 生成一条隧道的连接信息。rdpUser 是凭据下发时实际使用的账号名（按身份派生的要由调用方先算好），
// 没开凭据下发时传空串。
func Build(t *config.Tunnel, rdpUser string) *Info {
	info := &Info{Tunnel: t.Name, Profile: t.Profile, Region: t.Region, Target: t.Target}
	port := strconv.Itoa(t.LocalPort)
	switch {
	case t.SSH != nil:
		info.Kind = "ssh"
		buildSSH(info, t, port)
	case t.RemotePort == 3389 || t.RDP != nil:
		info.Kind = "rdp"
		info.Items = []Item{
			{Key: "host", Label: "主机", Value: Host},
			{Key: "port", Label: "端口", Value: port},
			{Key: "address", Label: "地址", Value: Host + ":" + port},
		}
		if t.RDP != nil && rdpUser != "" {
			info.Items = append(info.Items, Item{Key: "rdp_user", Label: "RDP 用户名", Value: rdpUser,
				Note: "密码每次连接都会变，不要让工具记住；复制密码请用菜单里的“复制 RDP 密码”"})
		} else {
			info.Remark = "用户名和密码由实例自己的账号体系提供，app 不参与"
		}
	default:
		info.Kind = "tcp"
		info.Items = []Item{
			{Key: "host", Label: "主机", Value: Host},
			{Key: "port", Label: "端口", Value: port},
			{Key: "address", Label: "地址", Value: Host + ":" + port},
		}
	}
	return info
}

func buildSSH(info *Info, t *config.Tunnel, port string) {
	user := t.SSH.OSUser
	if user == "" {
		user = userPlaceholder
		info.Warnings = append(info.Warnings, "没有配置 ssh.os_user，请在 config.yaml 里为这条隧道填写")
	}
	key, keyOK, why := sshconfig.IdentityFile(t)

	opts := []string{}
	if keyOK {
		opts = append(opts, "-i", key)
	} else {
		info.Warnings = append(info.Warnings, why)
	}
	// 必须带 HashKnownHosts=no：known_hosts 清理依赖"经由 app 写入的条目一定是明文"（4.6）。
	opts = append(opts, "-o", "HostKeyAlias="+t.Target, "-o", "HashKnownHosts=no")
	o := strings.Join(opts, " ")
	dest := user + "@" + Host

	info.Items = []Item{
		{Key: "host", Label: "主机", Value: Host},
		{Key: "port", Label: "端口", Value: port},
		{Key: "user", Label: "用户名", Value: user},
	}
	if keyOK {
		info.Items = append(info.Items, Item{Key: "identity_file", Label: "私钥", Value: key,
			Note: "Termius 等导入私钥的工具，轮换密钥后需要重新导入"})
	}
	info.Items = append(info.Items,
		Item{Key: "ssh_alias", Label: "SSH 别名", Value: t.Name, Note: "需要 " + sshconfig.IncludeLine},
		Item{Key: "host_key_alias", Label: "HostKeyAlias", Value: t.Target},
		Item{Key: "ssh_command", Label: "SSH 命令", Value: fmt.Sprintf("ssh -p %s %s %s", port, o, dest)},
		Item{Key: "scp_command", Label: "scp 命令", Value: fmt.Sprintf("scp -P %s %s <本地文件> %s:<远程路径>", port, o, dest)},
	)
}

// Text 是"复制全部"的内容。
func (info *Info) Text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s（%s · %s · %s）\n", info.Tunnel, info.Profile, info.Region, info.Target)
	width := 0
	for _, it := range info.Items {
		width = max(width, displayWidth(it.Label))
	}
	for _, it := range info.Items {
		fmt.Fprintf(&b, "%s%s  %s\n", it.Label, strings.Repeat(" ", width-displayWidth(it.Label)), it.Value)
	}
	if info.Remark != "" {
		b.WriteString(info.Remark + "\n")
	}
	return b.String()
}

// displayWidth 按终端显示宽度计算：CJK 字符占两列。
func displayWidth(s string) int {
	w := 0
	for _, r := range s {
		if r >= 0x1100 && (r <= 0x115f || (r >= 0x2e80 && r <= 0xa4cf) || (r >= 0xac00 && r <= 0xd7a3) ||
			(r >= 0xf900 && r <= 0xfaff) || (r >= 0xfe30 && r <= 0xfe4f) || (r >= 0xff00 && r <= 0xff60) ||
			(r >= 0xffe0 && r <= 0xffe6)) {
			w += 2
		} else {
			w++
		}
	}
	return w
}
