package discovery

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"ssm-tunnel/internal/config"
)

// Candidate 是扫描结果里的一台实例，以及为它生成的隧道配置。
type Candidate struct {
	Instance Instance
	Tunnel   config.NewTunnel
	// Existing 不为 nil 表示实例 ID 已在配置里（不分 profile），不再追加（4.3）。
	Existing *config.Tunnel
	// Writable 为 false 时不写入，比如未注册到 SSM（拿不到平台信息，没法决定端口和用户名）。
	Writable bool
	Note     string
}

// Plan 是一次扫描的写入计划。
type Plan struct {
	Profile    string
	Regions    []string
	Candidates []Candidate
	// Gone 是配置里属于这个 profile、所在 region 被扫描过、但实例已经不存在的隧道。
	// 不从配置里删除，只标注；hostkey forget --stale 用它（4.3、4.6）。
	Gone []*config.Tunnel
	// NameSeq 是写入后的顺序号水位，写入成功后存回状态文件。
	NameSeq int
}

// New 返回要写入的隧道。
func (p *Plan) New() []config.NewTunnel {
	var out []config.NewTunnel
	for _, c := range p.Candidates {
		if c.Writable && c.Existing == nil {
			out = append(out, c.Tunnel)
		}
	}
	return out
}

// PortFree 判断一个本地端口当前是否空闲（要同时检查 127.0.0.1 和 ::1）。
type PortFree func(port int) bool

// Build 根据扫描结果生成写入计划。nameSeq 是状态文件里的顺序号水位。
func Build(cfg *config.Config, profile string, regions []string, found []Instance, nameSeq int, free PortFree) (*Plan, error) {
	p := &Plan{Profile: profile, Regions: regions}

	byTarget := map[string]*config.Tunnel{}
	names := map[string]bool{}
	ports := map[int]bool{}
	for _, t := range cfg.Tunnels() {
		byTarget[t.Target] = t
		names[t.Name] = true
		ports[t.LocalPort] = true
		if n, ok := seqOf(t.Name); ok && n > nameSeq {
			nameSeq = n // 状态文件丢了也能从配置里推断水位（4.1）
		}
	}

	next := cfg.Defaults.PortBase
	allocPort := func() (int, error) {
		for ; next <= 65535; next++ {
			if next == 3389 || ports[next] || (free != nil && !free(next)) {
				continue
			}
			ports[next] = true
			return next, nil
		}
		return 0, fmt.Errorf("从 port_base %d 起没有空闲端口了", cfg.Defaults.PortBase)
	}

	foundIDs := map[string]bool{}
	for _, inst := range found {
		foundIDs[inst.ID] = true
		c := Candidate{Instance: inst}
		if t, ok := byTarget[inst.ID]; ok {
			c.Existing = t
			c.Note = fmt.Sprintf("已在 %s / %s 中", t.Profile, t.Name)
			p.Candidates = append(p.Candidates, c)
			continue
		}
		if !inst.Registered {
			c.Note = "未注册到 SSM"
			p.Candidates = append(p.Candidates, c)
			continue
		}

		var name string
		name, nameSeq = pickName(inst.Name, names, nameSeq)
		names[name] = true
		port, err := allocPort()
		if err != nil {
			return nil, err
		}
		c.Tunnel = config.NewTunnel{Name: name, Region: inst.Region, Target: inst.ID, LocalPort: port}
		c.Writable = true
		if inst.Windows() {
			// Windows 两个块都不写：不需要推送公钥，rdp 凭据下发必须由用户手工开启（4.3、4.11）。
			c.Tunnel.RemotePort = 3389
			c.Note = "Windows：RDP 登录凭据由实例自己的账号体系提供，或手工开启 rdp.provision_account"
		} else {
			c.Tunnel.RemotePort = 22
			c.Tunnel.SSH = true
			c.Tunnel.OSUser = defaultUser(inst.PlatformName)
			if c.Tunnel.OSUser == "" {
				c.Note = "推断不出登录用户名，连接前请在配置里填写 ssh.os_user"
			}
		}
		if inst.OldAgent() {
			c.Note = strings.TrimPrefix(c.Note+"；SSM Agent 低于 "+MinMultiplexAgent+"，只支持单条连接", "；")
		}
		p.Candidates = append(p.Candidates, c)
	}

	scanned := map[string]bool{}
	for _, r := range regions {
		scanned[r] = true
	}
	for _, t := range cfg.Tunnels() {
		if t.Profile == profile && scanned[t.Region] && !foundIDs[t.Target] {
			p.Gone = append(p.Gone, t)
		}
	}
	p.NameSeq = nameSeq
	return p, nil
}

var reSeqName = regexp.MustCompile(`^ssm-([0-9]+)$`)

func seqOf(name string) (int, bool) {
	m := reSeqName.FindStringSubmatch(name)
	if m == nil {
		return 0, false
	}
	n, err := strconv.Atoi(m[1])
	return n, err == nil
}

var (
	reNameDrop = regexp.MustCompile(`[^A-Za-z0-9._-]`)
	reNameDash = regexp.MustCompile(`-{2,}`)
	maxNameLen = 32
)

// sanitizeName 按 4.3 的取名规则处理 Name 标签。
func sanitizeName(tag string) string {
	s := strings.ReplaceAll(tag, " ", "-")
	s = reNameDrop.ReplaceAllString(s, "")
	s = reNameDash.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if len(s) > maxNameLen {
		s = strings.TrimRight(s[:maxNameLen], "-")
	}
	return s
}

// pickName 返回隧道名和更新后的顺序号水位。
func pickName(tag string, taken map[string]bool, seq int) (string, int) {
	base := sanitizeName(tag)
	if base == "" || strings.HasPrefix(base, "i-") {
		// 自动顺序号：在整个配置范围内递增，不复用已经删掉的号码。
		for {
			seq++
			name := fmt.Sprintf("ssm-%d", seq)
			if !taken[name] {
				return name, seq
			}
		}
	}
	if !taken[base] {
		return base, seq
	}
	for k := 2; ; k++ {
		suffix := "-" + strconv.Itoa(k)
		b := base
		if len(b)+len(suffix) > maxNameLen {
			b = strings.TrimRight(b[:maxNameLen-len(suffix)], "-")
		}
		if name := b + suffix; !taken[name] {
			return name, seq
		}
	}
}

// defaultUser 按 PlatformName 推断默认登录用户名（4.3）。推断不出来返回空串。
func defaultUser(platformName string) string {
	p := strings.ToLower(platformName)
	switch {
	case strings.Contains(p, "ubuntu"):
		return "ubuntu"
	case strings.Contains(p, "debian"):
		return "admin"
	case strings.Contains(p, "amazon linux"),
		strings.Contains(p, "red hat"), strings.Contains(p, "rhel"),
		strings.Contains(p, "suse"):
		return "ec2-user"
	}
	return ""
}
