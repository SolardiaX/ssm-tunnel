package config

import (
	"errors"
	"fmt"
	"reflect"
	"strings"

	"gopkg.in/yaml.v3"
)

// MergeRegions 把 add 里还没有的 region 并进 profile 的 regions（已有的顺序不变，新的接在后面），返回新内容。
// 实例发现写入时用它记下有实例的 region，以后刷新只扫这些（4.3）。和 AppendTunnels 一样只拼接文本：
// 其余内容逐字节不变，拼接后重新解析，确认只有这个 profile 的 regions 变了。
func MergeRegions(data []byte, profile string, add []string) ([]byte, bool, error) {
	before, err := Parse(data, Options{})
	if err != nil {
		return nil, false, fmt.Errorf("现有配置有错误，先修正再写入：%w", err)
	}
	var cur []string
	found := false
	for _, p := range before.Profiles {
		if p.Name == profile {
			cur, found = p.Regions, true
		}
	}
	if !found {
		return nil, false, fmt.Errorf("配置里没有 profile %q", profile)
	}
	merged := append([]string(nil), cur...)
	have := map[string]bool{}
	for _, r := range cur {
		have[r] = true
	}
	for _, r := range add {
		if !have[r] && reRegion.MatchString(r) {
			have[r] = true
			merged = append(merged, r)
		}
	}
	if len(merged) == len(cur) {
		return data, false, nil
	}
	out, err := spliceRegions(data, profile, cur, merged)
	if err != nil {
		return nil, false, err
	}
	after, err := Parse(out, Options{})
	if err != nil {
		return nil, false, fmt.Errorf("写入 regions 后配置校验失败，已放弃：%w", err)
	}
	if !reflect.DeepEqual(before.Defaults, after.Defaults) || len(before.Profiles) != len(after.Profiles) {
		return nil, false, errors.New("写入 regions 改动了别的内容，已放弃")
	}
	for i := range before.Profiles {
		b, a := before.Profiles[i], after.Profiles[i]
		want := b.Regions
		if b.Name == profile {
			want = merged
		}
		if b.Name != a.Name || !reflect.DeepEqual(want, a.Regions) || len(b.Tunnels) != len(a.Tunnels) {
			return nil, false, errors.New("写入 regions 的结果和预期不符，已放弃")
		}
		for j := range b.Tunnels {
			bt, at := b.Tunnels[j], a.Tunnels[j]
			bt.Line, at.Line = 0, 0
			if !reflect.DeepEqual(bt, at) {
				return nil, false, errors.New("写入 regions 改动了隧道，已放弃")
			}
		}
	}
	return out, true, nil
}

func flowList(rs []string) string { return "[" + strings.Join(rs, ", ") + "]" }

func spliceRegions(data []byte, profile string, cur, merged []string) ([]byte, error) {
	d := newDoc(data)
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, err
	}
	d.index(&root)
	if len(root.Content) == 0 {
		return nil, ErrUnsupportedLayout
	}
	_, pv := mappingValue(root.Content[0], "profiles")
	if pv == nil || pv.Kind != yaml.SequenceNode {
		return nil, ErrUnsupportedLayout
	}
	var target *yaml.Node
	for _, item := range pv.Content {
		if _, v := mappingValue(item, "profile"); v != nil && v.Value == profile {
			target = item
		}
	}
	if target == nil || target.Style&yaml.FlowStyle != 0 {
		return nil, ErrUnsupportedLayout
	}
	rk, rv := mappingValue(target, "regions")
	switch {
	case rk == nil:
		// 没有 regions 键：紧跟在 profile 键那一行后面插入一行。
		pk, _ := mappingValue(target, "profile")
		d.insert(pk.Line, []string{strings.Repeat(" ", pk.Column-1) + "regions: " + flowList(merged)})
	case rv.Kind == yaml.SequenceNode && rv.Style&yaml.FlowStyle == 0 && len(rv.Content) > 0:
		// 块列表：新的 region 接在最后一项后面，和已有的项对齐。
		dash, ok := d.dashColumn(rv)
		if !ok {
			return nil, ErrUnsupportedLayout
		}
		var lines []string
		for _, r := range merged[len(cur):] {
			lines = append(lines, strings.Repeat(" ", dash)+"- "+r)
		}
		d.insert(d.insertPoint(rv, dash), lines)
	case rv.Line == rk.Line && (rv.Kind == yaml.ScalarNode || rv.Style&yaml.FlowStyle != 0):
		// 写在同一行的值（[a, b]、单个字符串、空值）：只替换值本身，保留行尾注释。
		line := d.lines[rk.Line-1]
		start := rv.Column - 1
		end := start
		switch {
		case rv.Kind == yaml.SequenceNode:
			end = strings.IndexByte(line[start:], ']')
			if end < 0 {
				return nil, ErrUnsupportedLayout // flow 列表跨行
			}
			end += start + 1
		case rv.Tag == "!!null" && rv.Value == "":
			end = start // `regions:` 后面什么都没写
		default:
			end = start + len(rv.Value)
			if rv.Style&(yaml.DoubleQuotedStyle|yaml.SingleQuotedStyle) != 0 {
				end += 2
			}
		}
		if start > len(line) || end > len(line) {
			return nil, ErrUnsupportedLayout
		}
		head := line[:start]
		if rv.Tag == "!!null" && rv.Value == "" && !strings.HasSuffix(head, " ") {
			head += " "
		}
		d.lines[rk.Line-1] = head + flowList(merged) + line[end:]
	default:
		return nil, ErrUnsupportedLayout
	}
	return d.bytes(), nil
}
