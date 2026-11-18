package config

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"gopkg.in/yaml.v3"

	"ssm-tunnel/internal/atomicfile"
)

// NewTunnel 是实例发现确认后要追加的一条隧道（4.3）。
type NewTunnel struct {
	Name       string
	Region     string
	Target     string
	RemotePort int
	LocalPort  int
	SSH        bool   // 是否写 ssh 块（Linux 实例）；Windows 实例两个块都不写
	OSUser     string // 推断不出来时留空，写成 ssh: {}
}

// ErrUnsupportedLayout 表示配置的写法（比如 flow 风格的非空列表）无法安全地自动追加。
var ErrUnsupportedLayout = errors.New("配置文件的写法无法自动追加，请手工添加")

// AppendTunnels 把新隧道追加到 data 里 profile 名下，返回新内容。
//
// 不整体重新编码：yaml.v3 重新编码会改掉用户的对齐、空行和注释位置。这里只用 Node API
// 定位插入点，把新文本拼接进原文件，其余内容逐字节不变。拼接后重新解析校验：
// 原有隧道必须完全不变、新隧道必须全部出现，否则拒绝。
func AppendTunnels(data []byte, profile string, add []NewTunnel) ([]byte, error) {
	if len(add) == 0 {
		return data, nil
	}
	before, err := Parse(data, Options{})
	if err != nil {
		return nil, fmt.Errorf("现有配置有错误，先修正再追加：%w", err)
	}
	out, err := splice(data, profile, add)
	if err != nil {
		return nil, err
	}
	after, err := Parse(out, Options{})
	if err != nil {
		return nil, fmt.Errorf("追加后的配置校验失败，已放弃写入：%w", err)
	}
	if err := verifyAppend(before, after, profile, add); err != nil {
		return nil, fmt.Errorf("追加结果和预期不符，已放弃写入：%w", err)
	}
	return out, nil
}

// AppendToFile 读取 path，追加新隧道后原子写回（保持原有权限，新建时 0600），返回写入的内容。
// 调用方必须持有共享状态锁（4.9），并把返回内容的哈希交给热加载，避免为自己的写入发通知（4.8）。
func AppendToFile(path, profile string, add []NewTunnel) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	out, err := AppendTunnels(data, profile, add)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if err := atomicfile.WritePreserving(path, out, 0o600); err != nil {
		return nil, err
	}
	return out, nil
}

type doc struct {
	lines []string // 每行不含换行符
	eol   string
	order map[*yaml.Node][2]int // 节点在文档顺序中的 [起, 止) 下标
	flat  []*yaml.Node
}

func newDoc(data []byte) *doc {
	s := string(data)
	eol := "\n"
	if strings.Contains(s, "\r\n") {
		eol = "\r\n"
	}
	s = strings.TrimSuffix(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	d := &doc{eol: eol, order: map[*yaml.Node][2]int{}}
	if s != "" {
		d.lines = strings.Split(s, "\n")
	}
	return d
}

func (d *doc) index(n *yaml.Node) {
	start := len(d.flat)
	d.flat = append(d.flat, n)
	for _, c := range n.Content {
		d.index(c)
	}
	d.order[n] = [2]int{start, len(d.flat)}
}

// endLine 返回节点子树之后、下一个节点开始的行号（1 起）；后面没有节点时返回总行数 + 1。
func (d *doc) endLine(n *yaml.Node) int {
	end := d.order[n][1]
	for _, m := range d.flat[end:] {
		if m.Line > n.Line {
			return m.Line
		}
	}
	return len(d.lines) + 1
}

// insertPoint 返回在 n 的子树之后插入新行的位置（0 起的行下标），跳过属于后续内容的空行和
// 缩进不深于 col 的注释（和列表项的 "-" 同列或更浅的注释，描述的是后面的内容）。
func (d *doc) insertPoint(n *yaml.Node, col int) int {
	at := d.endLine(n) - 1
	for at > n.Line {
		line := d.lines[at-1]
		trimmed := strings.TrimLeft(line, " ")
		indent := len(line) - len(trimmed)
		if trimmed == "" || (strings.HasPrefix(trimmed, "#") && indent <= col) {
			at--
			continue
		}
		break
	}
	return at
}

func (d *doc) insert(at int, text []string) {
	d.lines = append(d.lines[:at], append(text, d.lines[at:]...)...)
}

func (d *doc) bytes() []byte {
	return []byte(strings.Join(d.lines, d.eol) + d.eol)
}

func indentLines(text string, n int) []string {
	pad := strings.Repeat(" ", n)
	var out []string
	for _, l := range strings.Split(strings.TrimSuffix(text, "\n"), "\n") {
		out = append(out, pad+l)
	}
	return out
}

// dashColumn 返回块序列第一项的 "-" 所在列（0 起）。
func (d *doc) dashColumn(seq *yaml.Node) (int, bool) {
	if len(seq.Content) == 0 {
		return 0, false
	}
	first := seq.Content[0]
	line := d.lines[first.Line-1]
	i := strings.LastIndex(line[:min(first.Column-1, len(line))], "-")
	if i < 0 || strings.TrimSpace(line[:i]) != "" {
		return 0, false
	}
	return i, true
}

func mappingValue(m *yaml.Node, key string) (k, v *yaml.Node) {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil, nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i], m.Content[i+1]
		}
	}
	return nil, nil
}

// isEmptyValue 判断 key 的值是不是写在同一行的空值（null 或 []）。
func (d *doc) isEmptyValue(k, v *yaml.Node) bool {
	if v.Line != k.Line {
		return false
	}
	switch {
	case v.Kind == yaml.ScalarNode && v.Tag == "!!null":
		return true
	case v.Kind == yaml.SequenceNode && v.Style&yaml.FlowStyle != 0 && len(v.Content) == 0:
		return true
	}
	return false
}

// clearInlineValue 把 "key: []  # 注释" 改成 "key:  # 注释"，保留行尾注释。
func (d *doc) clearInlineValue(k, v *yaml.Node) {
	line := d.lines[k.Line-1]
	if v.Kind == yaml.SequenceNode {
		at := v.Column - 1
		if at+2 <= len(line) && line[at:at+2] == "[]" {
			head := strings.TrimRight(line[:at], " ")
			if rest := strings.TrimSpace(line[at+2:]); rest != "" {
				head += " " + rest
			}
			d.lines[k.Line-1] = head
		}
	} else if v.Value == "null" || v.Value == "~" {
		at := v.Column - 1
		d.lines[k.Line-1] = strings.TrimRight(line[:at]+line[at+len(v.Value):], " ")
	}
}

func encodeItems(items []*yaml.Node) (string, error) {
	seq := &yaml.Node{Kind: yaml.SequenceNode, Content: items}
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(seq); err != nil {
		return "", err
	}
	enc.Close()
	return b.String(), nil
}

func scalar(v string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Value: v} }

func intScalar(i int) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: fmt.Sprint(i)}
}

func tunnelNode(t NewTunnel) *yaml.Node {
	m := &yaml.Node{Kind: yaml.MappingNode}
	add := func(k string, v *yaml.Node) { m.Content = append(m.Content, scalar(k), v) }
	add("name", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: t.Name})
	add("region", scalar(t.Region))
	add("target", scalar(t.Target))
	add("remote_port", intScalar(t.RemotePort))
	add("local_port", intScalar(t.LocalPort))
	if t.SSH {
		s := &yaml.Node{Kind: yaml.MappingNode}
		if t.OSUser != "" {
			s.Content = append(s.Content, scalar("os_user"), scalar(t.OSUser))
		} else {
			s.Style = yaml.FlowStyle
		}
		add("ssh", s)
	}
	return m
}

func splice(data []byte, profile string, add []NewTunnel) ([]byte, error) {
	d := newDoc(data)
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, err
	}
	d.index(&root)

	var items []*yaml.Node
	for _, t := range add {
		items = append(items, tunnelNode(t))
	}
	tunnelsText, err := encodeItems(items)
	if err != nil {
		return nil, err
	}
	profileItem := &yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{
		scalar("profile"), &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: profile},
		scalar("tunnels"), {Kind: yaml.SequenceNode, Content: items},
	}}
	profileText, err := encodeItems([]*yaml.Node{profileItem})
	if err != nil {
		return nil, err
	}

	var top *yaml.Node
	if len(root.Content) > 0 {
		top = root.Content[0]
	}
	if top != nil && top.Kind != yaml.MappingNode {
		return nil, ErrUnsupportedLayout
	}
	if top != nil && top.Style&yaml.FlowStyle != 0 {
		return nil, ErrUnsupportedLayout
	}
	pk, pv := mappingValue(top, "profiles")
	switch {
	case pk == nil:
		// 没有 profiles：在文件末尾追加整个块。
		d.lines = append(d.lines, "profiles:")
		d.lines = append(d.lines, indentLines(profileText, 2)...)
		return d.bytes(), nil
	case d.isEmptyValue(pk, pv):
		d.clearInlineValue(pk, pv)
		d.insert(pk.Line, indentLines(profileText, pk.Column-1+2))
		return d.bytes(), nil
	case pv.Kind != yaml.SequenceNode || pv.Style&yaml.FlowStyle != 0:
		return nil, ErrUnsupportedLayout
	}

	var target *yaml.Node
	for _, item := range pv.Content {
		if _, v := mappingValue(item, "profile"); v != nil && v.Value == profile {
			target = item
			break
		}
	}
	if target == nil {
		// 新 profile：追加到 profiles 列表末尾，和已有的项对齐。
		dash, ok := d.dashColumn(pv)
		if !ok {
			return nil, ErrUnsupportedLayout
		}
		d.insert(d.insertPoint(pv, dash), indentLines(profileText, dash))
		return d.bytes(), nil
	}
	if target.Style&yaml.FlowStyle != 0 {
		return nil, ErrUnsupportedLayout
	}

	tk, tv := mappingValue(target, "tunnels")
	keyCol := target.Content[0].Column - 1
	switch {
	case tk == nil:
		// profile 下还没有 tunnels 键：加在这个 profile 的最后。
		text := append([]string{strings.Repeat(" ", keyCol) + "tunnels:"}, indentLines(tunnelsText, keyCol+2)...)
		d.insert(d.insertPoint(target, keyCol), text)
	case d.isEmptyValue(tk, tv):
		d.clearInlineValue(tk, tv)
		d.insert(tk.Line, indentLines(tunnelsText, tk.Column-1+2))
	case tv.Kind == yaml.SequenceNode && tv.Style&yaml.FlowStyle == 0:
		dash, ok := d.dashColumn(tv)
		if !ok {
			return nil, ErrUnsupportedLayout
		}
		d.insert(d.insertPoint(tv, dash), indentLines(tunnelsText, dash))
	default:
		return nil, ErrUnsupportedLayout
	}
	return d.bytes(), nil
}

// verifyAppend 确认追加只做了一件事：profile 下多了 add 里的隧道，其他一切不变。
func verifyAppend(before, after *Config, profile string, add []NewTunnel) error {
	if !reflect.DeepEqual(before.Defaults, after.Defaults) {
		return errors.New("defaults 变了")
	}
	old := map[TunnelID]Tunnel{}
	for _, t := range before.Tunnels() {
		tt := *t
		tt.Line = 0
		old[t.ID()] = tt
	}
	added := map[string]bool{}
	for _, n := range add {
		added[n.Name] = true
	}
	seen := 0
	for _, t := range after.Tunnels() {
		tt := *t
		tt.Line = 0
		if o, ok := old[t.ID()]; ok {
			if !reflect.DeepEqual(o, tt) {
				return fmt.Errorf("原有隧道 %s 变了", t.Name)
			}
			continue
		}
		if !added[t.Name] || t.Profile != profile {
			return fmt.Errorf("出现了意料之外的隧道 %s", t.Name)
		}
		seen++
	}
	if len(after.Tunnels()) != len(before.Tunnels())+len(add) || seen != len(add) {
		return fmt.Errorf("隧道数量不对：原有 %d，追加 %d，结果 %d", len(before.Tunnels()), len(add), len(after.Tunnels()))
	}
	return nil
}
