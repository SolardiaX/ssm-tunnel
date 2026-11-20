package config

import (
	"errors"
	"fmt"
	"reflect"
	"strings"

	"gopkg.in/yaml.v3"
)

// MergeRegions merges the regions in add that are not yet present into the profile's regions
// (existing order kept, new ones appended) and returns the new content.
// Instance discovery uses it to record the regions that have instances so later refreshes scan only
// those (4.3). Like AppendTunnels it only splices text: everything else stays byte-for-byte identical,
// and the result is re-parsed to confirm that only this profile's regions changed.
func MergeRegions(data []byte, profile string, add []string) ([]byte, bool, error) {
	before, err := Parse(data, Options{})
	if err != nil {
		return nil, false, fmt.Errorf("existing config has errors; fix them before writing: %w", err)
	}
	var cur []string
	found := false
	for _, p := range before.Profiles {
		if p.Name == profile {
			cur, found = p.Regions, true
		}
	}
	if !found {
		return nil, false, fmt.Errorf("config has no profile %q", profile)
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
		return nil, false, fmt.Errorf("validation failed after writing regions; aborted: %w", err)
	}
	if !reflect.DeepEqual(before.Defaults, after.Defaults) || len(before.Profiles) != len(after.Profiles) {
		return nil, false, errors.New("writing regions changed other content; aborted")
	}
	for i := range before.Profiles {
		b, a := before.Profiles[i], after.Profiles[i]
		want := b.Regions
		if b.Name == profile {
			want = merged
		}
		if b.Name != a.Name || !reflect.DeepEqual(want, a.Regions) || len(b.Tunnels) != len(a.Tunnels) {
			return nil, false, errors.New("writing regions produced an unexpected result; aborted")
		}
		for j := range b.Tunnels {
			bt, at := b.Tunnels[j], a.Tunnels[j]
			bt.Line, at.Line = 0, 0
			if !reflect.DeepEqual(bt, at) {
				return nil, false, errors.New("writing regions changed tunnels; aborted")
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
		// No regions key: insert a line right after the profile key's line.
		pk, _ := mappingValue(target, "profile")
		d.insert(pk.Line, []string{strings.Repeat(" ", pk.Column-1) + "regions: " + flowList(merged)})
	case rv.Kind == yaml.SequenceNode && rv.Style&yaml.FlowStyle == 0 && len(rv.Content) > 0:
		// Block list: append the new regions after the last item, aligned with the existing items.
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
		// Value on the same line ([a, b], a single string, or empty): replace only the value, keeping any trailing comment.
		line := d.lines[rk.Line-1]
		start := rv.Column - 1
		end := start
		switch {
		case rv.Kind == yaml.SequenceNode:
			end = strings.IndexByte(line[start:], ']')
			if end < 0 {
				return nil, ErrUnsupportedLayout // flow list spans lines
			}
			end += start + 1
		case rv.Tag == "!!null" && rv.Value == "":
			end = start // nothing after `regions:`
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
