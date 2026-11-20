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

// NewTunnel is a tunnel to append after instance discovery is confirmed (4.3).
type NewTunnel struct {
	Name       string
	Region     string
	Target     string
	RemotePort int
	LocalPort  int
	SSH        bool   // whether to write an ssh block (Linux instances); Windows instances get neither block
	OSUser     string // empty when it cannot be inferred; written as ssh: {}
}

// ErrUnsupportedLayout means the config layout (e.g. a non-empty flow-style list) cannot be appended to safely.
var ErrUnsupportedLayout = errors.New("config file layout does not support automatic append; add the tunnels manually")

// AppendTunnels appends new tunnels under profile in data and returns the new content.
//
// It does not re-encode the whole document: re-encoding with yaml.v3 would change the user's
// alignment, blank lines and comment placement. The Node API is used only to locate the insertion
// point; the new text is spliced into the original file and everything else stays byte-for-byte
// identical. The result is re-parsed and verified: existing tunnels must be unchanged and all new
// tunnels must be present, otherwise the append is rejected.
func AppendTunnels(data []byte, profile string, add []NewTunnel) ([]byte, error) {
	if len(add) == 0 {
		return data, nil
	}
	before, err := Parse(data, Options{})
	if err != nil {
		return nil, fmt.Errorf("existing config has errors; fix them before appending: %w", err)
	}
	out, err := splice(data, profile, add)
	if err != nil {
		return nil, err
	}
	after, err := Parse(out, Options{})
	if err != nil {
		return nil, fmt.Errorf("validation failed after append; nothing was written: %w", err)
	}
	if err := verifyAppend(before, after, profile, add); err != nil {
		return nil, fmt.Errorf("append result does not match expectations; nothing was written: %w", err)
	}
	return out, nil
}

// AppendToFile reads path, appends the new tunnels and writes it back atomically (keeping the
// existing permissions, 0600 for a new file), and returns the written content.
// The caller must hold the shared state lock (4.9) and pass the hash of the returned content to the
// hot reloader so that it does not notify about its own write (4.8).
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
	lines []string // lines without line terminators
	eol   string
	order map[*yaml.Node][2]int // [start, end) index of each node in document order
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

// endLine returns the line (1-based) where the next node after n's subtree starts, or the line count + 1 if none follows.
func (d *doc) endLine(n *yaml.Node) int {
	end := d.order[n][1]
	for _, m := range d.flat[end:] {
		if m.Line > n.Line {
			return m.Line
		}
	}
	return len(d.lines) + 1
}

// insertPoint returns where to insert new lines after n's subtree (0-based line index), skipping
// blank lines and comments indented no deeper than col that belong to the following content
// (a comment at or left of the list item's "-" describes what comes after it).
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

// dashColumn returns the column (0-based) of the "-" of the first item in a block sequence.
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

// isEmptyValue reports whether the key's value is an empty value (null or []) on the same line.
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

// clearInlineValue turns "key: []  # comment" into "key:  # comment", keeping the trailing comment.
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
		// No profiles: append the whole block at the end of the file.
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
		// New profile: append to the end of the profiles list, aligned with the existing items.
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
		// The profile has no tunnels key yet: add it at the end of this profile.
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

// verifyAppend checks that the append did exactly one thing: the tunnels in add appeared under profile and nothing else changed.
func verifyAppend(before, after *Config, profile string, add []NewTunnel) error {
	if !reflect.DeepEqual(before.Defaults, after.Defaults) {
		return errors.New("defaults changed")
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
				return fmt.Errorf("existing tunnel %s changed", t.Name)
			}
			continue
		}
		if !added[t.Name] || t.Profile != profile {
			return fmt.Errorf("unexpected tunnel %s", t.Name)
		}
		seen++
	}
	if len(after.Tunnels()) != len(before.Tunnels())+len(add) || seen != len(add) {
		return fmt.Errorf("wrong tunnel count: had %d, appended %d, got %d", len(before.Tunnels()), len(add), len(after.Tunnels()))
	}
	return nil
}
