package config

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Error 是一条带行号的配置错误。
type Error struct {
	Line int
	Msg  string
}

func (e Error) Error() string {
	if e.Line > 0 {
		return fmt.Sprintf("第 %d 行：%s", e.Line, e.Msg)
	}
	return e.Msg
}

// Errors 是一次加载中发现的全部配置错误，按行号排序。
type Errors []Error

func (es Errors) Error() string {
	msgs := make([]string, len(es))
	for i, e := range es {
		msgs[i] = e.Error()
	}
	return strings.Join(msgs, "\n")
}

// Options 提供配置文件本身看不到的外部信息。字段为 nil 时跳过对应的检查。
type Options struct {
	// ProfileExists 判断 profile 是否存在于 ~/.aws/config 且类型允许使用（4.2）。
	ProfileExists func(name string) bool
	// IsWindows 判断隧道指向的是不是 Windows 实例（实例发现拿到的 PlatformName）。
	// 为 nil 时只有 remote_port 为 3389 的隧道才算 Windows。
	IsWindows func(id TunnelID) bool
}

var (
	reProfile = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	reTarget  = regexp.MustCompile(`^i-[0-9a-f]{8,17}$`)
	reRegion  = regexp.MustCompile(`^[a-z]{2}(-[a-z]+)+-\d$`)
	reName    = regexp.MustCompile(`^[A-Za-z0-9._-]{1,32}$`)
	reSSHUser = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)
	reRDPUser = regexp.MustCompile(`^ssmt-[a-z0-9._-]{1,15}$`)
	reGroup   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9 _-]{0,63}$`)
)

// Load 读取并校验配置文件。
func Load(path string, opts Options) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse(data, opts)
}

// Parse 解析并校验配置内容。有任何错误都返回 Errors，调用方应继续使用上一份正确的配置。
func Parse(data []byte, opts Options) (*Config, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, syntaxError(err)
	}
	p := &parser{opts: opts}
	cfg := p.root(&doc)
	p.crossCheck(cfg)
	if len(p.errs) > 0 {
		sort.SliceStable(p.errs, func(i, j int) bool { return p.errs[i].Line < p.errs[j].Line })
		return nil, p.errs
	}
	return cfg, nil
}

type parser struct {
	opts Options
	errs Errors
}

func (p *parser) errorf(n *yaml.Node, format string, args ...any) {
	line := 0
	if n != nil {
		line = n.Line
	}
	p.errs = append(p.errs, Error{Line: line, Msg: fmt.Sprintf(format, args...)})
}

func deref(n *yaml.Node) *yaml.Node {
	for n != nil && n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	return n
}

func isNull(n *yaml.Node) bool {
	return n.Kind == yaml.ScalarNode && n.Tag == "!!null"
}

// fields 是一个 mapping 节点里的键值，记住键所在的行。
type fields struct {
	vals map[string]*yaml.Node
	keys map[string]*yaml.Node
}

func (f fields) get(k string) *yaml.Node { return f.vals[k] }

// mapping 检查 n 是 mapping，报告未知键和重复键。null 视为空 mapping。
// rejected 里的键会得到专门的错误提示，而不是笼统的"未知键"。
func (p *parser) mapping(n *yaml.Node, where string, allowed []string, rejected map[string]string) fields {
	f := fields{vals: map[string]*yaml.Node{}, keys: map[string]*yaml.Node{}}
	n = deref(n)
	if n == nil || isNull(n) {
		return f
	}
	if n.Kind != yaml.MappingNode {
		p.errorf(n, "%s 应该是一个映射（key: value）", where)
		return f
	}
	ok := map[string]bool{}
	for _, k := range allowed {
		ok[k] = true
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		key := k.Value
		if msg, bad := rejected[key]; bad {
			p.errorf(k, "%s 里不能写 %s：%s", where, key, msg)
			continue
		}
		if !ok[key] {
			p.errorf(k, "%s 里有未知的键 %q", where, key)
			continue
		}
		if prev, dup := f.keys[key]; dup {
			p.errorf(k, "%s 里的 %s 重复出现（第一次在第 %d 行）", where, key, prev.Line)
			continue
		}
		f.keys[key] = k
		f.vals[key] = deref(v)
	}
	return f
}

func (p *parser) scalar(n *yaml.Node, key string) (string, bool) {
	if n.Kind != yaml.ScalarNode || isNull(n) {
		p.errorf(n, "%s 应该是一个值", key)
		return "", false
	}
	return n.Value, true
}

func (p *parser) str(n *yaml.Node, key string) (string, bool) {
	return p.scalar(n, key)
}

func (p *parser) int(n *yaml.Node, key string) (int, bool) {
	s, ok := p.scalar(n, key)
	if !ok {
		return 0, false
	}
	v, err := strconv.Atoi(s)
	if err != nil || n.Tag != "!!int" {
		p.errorf(n, "%s 应该是整数，实际是 %q", key, s)
		return 0, false
	}
	return v, true
}

func (p *parser) bool(n *yaml.Node, key string) (bool, bool) {
	s, ok := p.scalar(n, key)
	if !ok {
		return false, false
	}
	if n.Tag != "!!bool" {
		p.errorf(n, "%s 应该是 true 或 false，实际是 %q", key, s)
		return false, false
	}
	v, _ := strconv.ParseBool(strings.ToLower(s))
	return v, true
}

func (p *parser) strList(n *yaml.Node, key string) ([]string, bool) {
	switch n.Kind {
	case yaml.ScalarNode:
		s, ok := p.str(n, key)
		if !ok {
			return nil, false
		}
		return []string{s}, true
	case yaml.SequenceNode:
		out := make([]string, 0, len(n.Content))
		good := true
		for _, item := range n.Content {
			s, ok := p.str(deref(item), key)
			good = good && ok
			out = append(out, s)
		}
		return out, good
	}
	p.errorf(n, "%s 应该是一个值或一个列表", key)
	return nil, false
}

func (p *parser) duration(n *yaml.Node, key string) (time.Duration, bool) {
	s, ok := p.scalar(n, key)
	if !ok {
		return 0, false
	}
	d, err := parseDuration(s)
	if err != nil {
		p.errorf(n, "%s：%v", key, err)
		return 0, false
	}
	return d, true
}

// rawRDP 是 defaults.rdp 或隧道 rdp 块里出现过的字段；nil 指针表示没写。
type rawRDP struct {
	provision *bool
	osUser    *string
	groups    []string
	scramble  *bool
}

func (p *parser) rdpBlock(n *yaml.Node, where string, isDefaults bool) rawRDP {
	allowed := []string{"os_user", "group", "scramble_on_disconnect"}
	var rejected map[string]string
	if isDefaults {
		rejected = map[string]string{"provision_account": "这个功能必须逐条隧道显式开启，只能写在隧道的 rdp 块里"}
	} else {
		allowed = append(allowed, "provision_account")
	}
	f := p.mapping(n, where, allowed, rejected)
	var r rawRDP
	if v := f.get("provision_account"); v != nil {
		if b, ok := p.bool(v, "provision_account"); ok {
			r.provision = &b
		}
	}
	if v := f.get("os_user"); v != nil {
		if s, ok := p.str(v, "rdp.os_user"); ok {
			if !reRDPUser.MatchString(s) || strings.HasSuffix(s, ".") {
				p.errorf(v, "rdp.os_user %q 不合法：必须以 ssmt- 开头，后面 1–15 个 [a-z0-9._-] 字符，不能以 . 结尾", s)
			} else {
				r.osUser = &s
			}
		}
	}
	if v := f.get("group"); v != nil {
		if gs, ok := p.strList(v, "rdp.group"); ok {
			if len(gs) == 0 {
				p.errorf(v, "rdp.group 不能是空列表")
			}
			for _, g := range gs {
				if !reGroup.MatchString(g) {
					p.errorf(v, "rdp.group 里的 %q 不合法：只允许字母开头的 [A-Za-z0-9 _-]，最长 64 个字符", g)
				}
			}
			r.groups = gs
		}
	}
	if v := f.get("scramble_on_disconnect"); v != nil {
		if b, ok := p.bool(v, "scramble_on_disconnect"); ok {
			r.scramble = &b
		}
	}
	return r
}

type defaultsRaw struct {
	Defaults
	rdp rawRDP
}

func (p *parser) defaults(n *yaml.Node) defaultsRaw {
	d := defaultsRaw{Defaults: Defaults{
		PortBase:          DefaultPortBase,
		IdleTimeout:       DefaultIdleTimeout,
		StartupGrace:      DefaultStartupGrace,
		IdleSessionWindow: DefaultIdleSessionWindow,
		GenerateSSHConfig: true,
	}}
	if n == nil {
		return d
	}
	f := p.mapping(n, "defaults", []string{
		"port_base", "idle_timeout", "startup_grace", "idle_session_window",
		"generate_ssh_config", "notify_on_idle", "ssh", "rdp",
	}, nil)
	if v := f.get("port_base"); v != nil {
		if i, ok := p.int(v, "port_base"); ok {
			if i < 1024 || i > 65535 {
				p.errorf(v, "port_base 必须在 1024–65535 之间，实际是 %d", i)
			} else {
				d.PortBase = i
			}
		}
	}
	for key, dst := range map[string]*time.Duration{
		"idle_timeout":        &d.IdleTimeout,
		"startup_grace":       &d.StartupGrace,
		"idle_session_window": &d.IdleSessionWindow,
	} {
		if v := f.get(key); v != nil {
			if x, ok := p.duration(v, key); ok {
				*dst = x
			}
		}
	}
	if v := f.get("generate_ssh_config"); v != nil {
		if b, ok := p.bool(v, "generate_ssh_config"); ok {
			d.GenerateSSHConfig = b
		}
	}
	if v := f.get("notify_on_idle"); v != nil {
		if b, ok := p.bool(v, "notify_on_idle"); ok {
			d.NotifyOnIdle = b
		}
	}
	if v := f.get("ssh"); v != nil {
		sf := p.mapping(v, "defaults.ssh", []string{"public_key", "key_rotation"}, nil)
		if pk := sf.get("public_key"); pk != nil {
			if s, ok := p.str(pk, "public_key"); ok {
				d.SSHPublicKey = s
			}
		}
		if kr := sf.get("key_rotation"); kr != nil {
			if x, ok := p.duration(kr, "key_rotation"); ok {
				d.SSHKeyRotation = x
			}
		}
	}
	if v := f.get("rdp"); v != nil {
		d.rdp = p.rdpBlock(v, "defaults.rdp", true)
	}
	return d
}

func (p *parser) root(doc *yaml.Node) *Config {
	cfg := &Config{}
	var top *yaml.Node
	if len(doc.Content) > 0 {
		top = doc.Content[0]
	}
	f := p.mapping(top, "配置文件顶层", []string{"defaults", "profiles"}, nil)
	d := p.defaults(f.get("defaults"))
	cfg.Defaults = d.Defaults

	pn := f.get("profiles")
	if pn == nil || isNull(pn) {
		return cfg
	}
	if pn.Kind != yaml.SequenceNode {
		p.errorf(pn, "profiles 应该是一个列表")
		return cfg
	}
	for _, item := range pn.Content {
		cfg.Profiles = append(cfg.Profiles, p.profile(deref(item), d))
	}
	return cfg
}

func (p *parser) profile(n *yaml.Node, d defaultsRaw) Profile {
	f := p.mapping(n, "profile", []string{"profile", "regions", "tunnels"}, nil)
	var pr Profile
	if v := f.get("profile"); v == nil {
		p.errorf(n, "缺少 profile 名")
	} else if s, ok := p.str(v, "profile"); ok {
		switch {
		case !reProfile.MatchString(s):
			p.errorf(v, "profile 名 %q 不合法：只允许 [A-Za-z0-9._-]", s)
		case p.opts.ProfileExists != nil && !p.opts.ProfileExists(s):
			p.errorf(v, "profile %q 在 ~/.aws/config 里不存在，或者类型不允许使用", s)
		}
		pr.Name = s
	}
	if v := f.get("regions"); v != nil && !isNull(v) {
		if rs, ok := p.strList(v, "regions"); ok {
			for _, r := range rs {
				if !reRegion.MatchString(r) {
					p.errorf(v, "region %q 不合法", r)
				}
			}
			pr.Regions = rs
		}
	}
	if v := f.get("tunnels"); v != nil && !isNull(v) {
		if v.Kind != yaml.SequenceNode {
			p.errorf(v, "tunnels 应该是一个列表")
		} else {
			for _, item := range v.Content {
				pr.Tunnels = append(pr.Tunnels, p.tunnel(deref(item), pr.Name, d))
			}
		}
	}
	return pr
}

func (p *parser) tunnel(n *yaml.Node, profile string, d defaultsRaw) Tunnel {
	t := Tunnel{Profile: profile, IdleTimeout: d.IdleTimeout, Line: n.Line}
	f := p.mapping(n, "tunnel", []string{
		"name", "region", "target", "remote_port", "local_port", "idle_timeout", "ssh", "rdp",
	}, nil)
	for _, req := range []string{"name", "region", "target", "remote_port", "local_port"} {
		if f.get(req) == nil {
			p.errorf(n, "隧道缺少 %s", req)
		}
	}
	if v := f.get("name"); v != nil {
		if s, ok := p.str(v, "name"); ok {
			switch {
			case !reName.MatchString(s):
				p.errorf(v, "name %q 不合法：只允许 [A-Za-z0-9._-]，不能有空格，最长 32 个字符", s)
			case strings.HasPrefix(s, "i-"):
				p.errorf(v, "name %q 不能以 i- 开头，避免和实例 ID 混淆", s)
			}
			t.Name = s
		}
	}
	if v := f.get("region"); v != nil {
		if s, ok := p.str(v, "region"); ok {
			if !reRegion.MatchString(s) {
				p.errorf(v, "region %q 不合法", s)
			}
			t.Region = s
		}
	}
	if v := f.get("target"); v != nil {
		if s, ok := p.str(v, "target"); ok {
			if !reTarget.MatchString(s) {
				p.errorf(v, "target %q 不合法：只能写实例 ID（i- 加 8–17 位小写十六进制）", s)
			}
			t.Target = s
		}
	}
	if v := f.get("remote_port"); v != nil {
		if i, ok := p.int(v, "remote_port"); ok {
			if i < 1 || i > 65535 {
				p.errorf(v, "remote_port 必须在 1–65535 之间，实际是 %d", i)
			}
			t.RemotePort = i
		}
	}
	if v := f.get("local_port"); v != nil {
		if i, ok := p.int(v, "local_port"); ok {
			switch {
			case i == 3389:
				p.errorf(v, "local_port 不能是 3389：mstsc 会拒绝连接本机 3389")
			case i < 1024 || i > 65535:
				p.errorf(v, "local_port 必须在 1024–65535 之间，实际是 %d", i)
			}
			t.LocalPort = i
		}
	}
	if v := f.get("idle_timeout"); v != nil {
		if x, ok := p.duration(v, "idle_timeout"); ok {
			t.IdleTimeout = x
		}
	}
	if v := f.get("ssh"); v != nil {
		sf := p.mapping(v, "tunnel.ssh", []string{"os_user", "public_key"},
			map[string]string{"key_rotation": "只在 defaults.ssh 里有意义"})
		s := &TunnelSSH{PublicKey: d.SSHPublicKey}
		if u := sf.get("os_user"); u != nil {
			if name, ok := p.str(u, "ssh.os_user"); ok {
				if !reSSHUser.MatchString(name) {
					p.errorf(u, "ssh.os_user %q 不合法", name)
				}
				s.OSUser = name
			}
		}
		if pk := sf.get("public_key"); pk != nil {
			if path, ok := p.str(pk, "ssh.public_key"); ok {
				s.PublicKey = path
			}
		}
		t.SSH = s
	}
	if v := f.get("rdp"); v != nil {
		r := p.rdpBlock(v, "tunnel.rdp", false)
		isWin := t.RemotePort == 3389
		if p.opts.IsWindows != nil {
			isWin = isWin || p.opts.IsWindows(t.ID())
		}
		if !isWin {
			p.errorf(v, "rdp 块只能用于 Windows 隧道（remote_port 3389，或实例平台是 Windows）")
		}
		if r.provision != nil && *r.provision {
			t.RDP = mergeRDP(d.rdp, r)
		}
	}
	return t
}

func mergeRDP(def, t rawRDP) *TunnelRDP {
	out := &TunnelRDP{ProvisionAccount: true, Groups: []string{DefaultRDPGroup}, ScrambleOnDisconnect: true}
	for _, r := range []rawRDP{def, t} {
		if r.osUser != nil {
			out.OSUser = *r.osUser
		}
		if r.groups != nil {
			out.Groups = r.groups
		}
		if r.scramble != nil {
			out.ScrambleOnDisconnect = *r.scramble
		}
	}
	return out
}

// crossCheck 检查跨隧道的约束：name、local_port、唯一标识都不能重复。
func (p *parser) crossCheck(cfg *Config) {
	names := map[string]*Tunnel{}
	ports := map[int]*Tunnel{}
	ids := map[TunnelID]*Tunnel{}
	for _, t := range cfg.Tunnels() {
		if t.Name != "" {
			if prev, dup := names[t.Name]; dup {
				p.errs = append(p.errs, Error{Line: t.Line, Msg: fmt.Sprintf("name %q 和第 %d 行的隧道重复；name 会成为 SSH 别名，必须唯一", t.Name, prev.Line)})
			} else {
				names[t.Name] = t
			}
		}
		if t.LocalPort != 0 {
			if prev, dup := ports[t.LocalPort]; dup {
				p.errs = append(p.errs, Error{Line: t.Line, Msg: fmt.Sprintf("local_port %d 已被 %s 使用", t.LocalPort, prev.Name)})
			} else {
				ports[t.LocalPort] = t
			}
		}
		if t.Target != "" && t.Region != "" && t.RemotePort != 0 {
			if prev, dup := ids[t.ID()]; dup {
				p.errs = append(p.errs, Error{Line: t.Line, Msg: fmt.Sprintf("和 %s 指向同一个实例和端口（%s）", prev.Name, t.ID())})
			} else {
				ids[t.ID()] = t
			}
		}
	}
}

var reYAMLLine = regexp.MustCompile(`^yaml: line (\d+): (.*)$`)

// syntaxError 把 yaml.v3 的语法错误转成带行号的 Errors。
func syntaxError(err error) Errors {
	msg := err.Error()
	if m := reYAMLLine.FindStringSubmatch(msg); m != nil {
		line, _ := strconv.Atoi(m[1])
		return Errors{{Line: line, Msg: "YAML 语法错误：" + m[2]}}
	}
	return Errors{{Msg: "YAML 语法错误：" + strings.TrimPrefix(msg, "yaml: ")}}
}

// IsConfigError 判断 err 是否是配置内容的错误（而不是读文件失败）。
func IsConfigError(err error) bool {
	var es Errors
	return errors.As(err, &es)
}
