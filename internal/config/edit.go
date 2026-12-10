package config

import (
	"bytes"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Editing single settings (4.1, "Editing from the app"): the settings window and the tunnel editor change one value
// at a time through the core. Like AppendTunnels, an edit splices text: only the lines of the changed key change,
// everything else stays byte-for-byte identical, comments included. Every edit is verified by comparing all values
// in the file before and after: exactly the requested keys changed, otherwise nothing is written.

// Edit scopes.
const (
	ScopeDefaults = "defaults"
	ScopeProfile  = "profile"
	ScopeTunnel   = "tunnel"
)

// Kind is the type of an editable setting.
type Kind string

// Setting kinds.
const (
	KindInt      Kind = "int"
	KindBool     Kind = "bool"
	KindDuration Kind = "duration" // a string such as 30s, 5m, 30d or 0
	KindString   Kind = "string"
	KindList     Kind = "list"  // a list of strings
	KindBlock    Kind = "block" // presence only: the key with an empty mapping, e.g. "ssh: {}" (push a key, no user)
)

// editable lists the settings the app may change, per scope. Identity keys (profile, region, target, remote_port)
// are not editable: changing them makes it another tunnel (4.1).
var editable = map[string]map[string]Kind{
	ScopeDefaults: {
		"port_base": KindInt, "idle_timeout": KindDuration, "startup_grace": KindDuration,
		"idle_session_window": KindDuration, "generate_ssh_config": KindBool, "notify_on_idle": KindBool,
		"ssh.public_key": KindString, "ssh.key_rotation": KindDuration,
		"rdp.os_user": KindString, "rdp.group": KindList, "rdp.scramble_on_disconnect": KindBool,
	},
	ScopeProfile: {"regions": KindList},
	ScopeTunnel: {
		"name": KindString, "local_port": KindInt, "idle_timeout": KindDuration,
		"ssh": KindBlock, "ssh.os_user": KindString, "ssh.public_key": KindString,
		"rdp.provision_account": KindBool, "rdp.os_user": KindString, "rdp.group": KindList,
		"rdp.scramble_on_disconnect": KindBool,
	},
}

// SettingKind returns the kind of an editable setting.
func SettingKind(scope, key string) (Kind, bool) {
	k, ok := editable[scope][key]
	return k, ok
}

// Block is the value of a KindBlock setting: the key with an empty mapping.
type Block struct{}

// SettingChange sets or removes one setting. Value nil removes the key, so the default applies again.
type SettingChange struct {
	Scope string
	ID    string // the profile name (ScopeProfile) or TunnelID.String() (ScopeTunnel); empty for ScopeDefaults
	Key   string // dotted, e.g. "ssh.os_user"
	Value any    // int, bool, string (also durations), []string, Block, or nil
}

func (c SettingChange) String() string {
	where := c.Scope
	if c.ID != "" {
		where += " " + c.ID
	}
	return where + ": " + c.Key
}

// Edit applies the changes to data and returns the new content. The existing content must be a valid config; the
// result is checked for YAML syntax and for touching nothing but the changed keys, while the caller validates it
// as a config (Parse with its options) before writing.
func Edit(data []byte, changes []SettingChange) ([]byte, error) {
	if _, err := Parse(data, Options{}); err != nil {
		return nil, fmt.Errorf("existing config has errors; fix them before editing: %w", err)
	}
	for _, c := range changes {
		kind, ok := SettingKind(c.Scope, c.Key)
		if !ok {
			return nil, fmt.Errorf("%s is not an editable setting", c)
		}
		if err := checkKind(kind, c.Value); err != nil {
			return nil, fmt.Errorf("%s: %w", c, err)
		}
	}
	before, err := flatten(data)
	if err != nil {
		return nil, err
	}
	out := data
	for _, c := range changes {
		if out, err = editOne(out, c); err != nil {
			return nil, fmt.Errorf("%s: %w", c, err)
		}
	}
	after, err := flatten(out)
	if err != nil {
		return nil, fmt.Errorf("edit produced invalid YAML; nothing was written: %w", err)
	}
	if err := verifyEdit(before, after, changes); err != nil {
		return nil, fmt.Errorf("edit result does not match expectations; nothing was written: %w", err)
	}
	return out, nil
}

func checkKind(kind Kind, v any) error {
	if v == nil {
		return nil
	}
	ok := false
	switch kind {
	case KindInt:
		_, ok = v.(int)
	case KindBool:
		_, ok = v.(bool)
	case KindDuration, KindString:
		_, ok = v.(string)
	case KindList:
		_, ok = v.([]string)
	case KindBlock:
		_, ok = v.(Block)
	}
	if !ok {
		return fmt.Errorf("value %v is not a %s", v, kind)
	}
	return nil
}

// editOne applies one change on freshly parsed content, so node positions always match the text.
func editOne(data []byte, c SettingChange) ([]byte, error) {
	d, m, parts, err := locate(data, c, strings.Split(c.Key, "."))
	if err != nil {
		return nil, err
	}
	if c.Value == nil {
		out, err := d.remove(m, parts)
		switch {
		case err != nil:
			return nil, err
		case out == nil:
			return data, nil // not set: nothing to remove
		}
		return tidyParents(out, c, parts)
	}
	text, err := renderValue(c.Value)
	if err != nil {
		return nil, err
	}
	if err := d.set(m, parts, text, c.Scope == ScopeDefaults); err != nil {
		return nil, err
	}
	return d.bytes(), nil
}

// locate parses data and returns the mapping a change's key path starts from, with the path below it. Defaults
// start from the top level, so their path begins with "defaults".
func locate(data []byte, c SettingChange, parts []string) (*doc, *yaml.Node, []string, error) {
	d, top, err := parseForEdit(data)
	if err != nil {
		return nil, nil, nil, err
	}
	switch c.Scope {
	case ScopeDefaults:
		if len(parts) == 0 || parts[0] != "defaults" {
			parts = append([]string{"defaults"}, parts...)
		}
		return d, top, parts, nil
	case ScopeProfile:
		if m := findProfile(top, c.ID); m != nil {
			return d, m, parts, nil
		}
		return nil, nil, nil, fmt.Errorf("config has no profile %q", c.ID)
	case ScopeTunnel:
		if m := findTunnel(top, c.ID); m != nil {
			return d, m, parts, nil
		}
		return nil, nil, nil, fmt.Errorf("config has no tunnel %s", c.ID)
	}
	return nil, nil, nil, fmt.Errorf("unknown scope %q", c.Scope)
}

// tidyParents handles blocks left empty by a removal: the tunnel's ssh block stays as "ssh: {}" (it still means
// "push a key"); any other empty block goes too, up to the defaults block itself.
func tidyParents(data []byte, c SettingChange, parts []string) ([]byte, error) {
	for len(parts) > 1 {
		parts = parts[:len(parts)-1]
		d, m, _, err := locate(data, c, nil)
		if err != nil {
			return nil, err
		}
		v := lookup(m, parts)
		if v == nil || !(isNull(v) || (v.Kind == yaml.MappingNode && len(v.Content) == 0)) {
			return data, nil
		}
		if c.Scope == ScopeTunnel && strings.Join(parts, ".") == "ssh" {
			if v.Kind == yaml.MappingNode {
				return data, nil // already "ssh: {}"
			}
			return editOne(data, SettingChange{Scope: c.Scope, ID: c.ID, Key: "ssh", Value: Block{}})
		}
		out, err := d.remove(m, parts)
		if err != nil || out == nil {
			return data, err
		}
		data = out
	}
	return data, nil
}

func parseForEdit(data []byte) (*doc, *yaml.Node, error) {
	d := newDoc(data)
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, nil, err
	}
	d.index(&root)
	var top *yaml.Node
	if len(root.Content) > 0 {
		top = root.Content[0]
	}
	if top == nil || isNull(top) {
		// An empty file: start a top-level mapping.
		top = &yaml.Node{Kind: yaml.MappingNode}
	}
	if top.Kind != yaml.MappingNode || top.Style&yaml.FlowStyle != 0 {
		return nil, nil, ErrUnsupportedLayout
	}
	return d, top, nil
}

func findProfile(top *yaml.Node, name string) *yaml.Node {
	_, pv := mappingValue(top, "profiles")
	if pv == nil || pv.Kind != yaml.SequenceNode {
		return nil
	}
	for _, item := range pv.Content {
		if _, v := mappingValue(item, "profile"); v != nil && v.Value == name {
			return item
		}
	}
	return nil
}

func findTunnel(top *yaml.Node, id string) *yaml.Node {
	_, pv := mappingValue(top, "profiles")
	if pv == nil || pv.Kind != yaml.SequenceNode {
		return nil
	}
	for _, prof := range pv.Content {
		_, name := mappingValue(prof, "profile")
		_, tv := mappingValue(prof, "tunnels")
		if name == nil || tv == nil || tv.Kind != yaml.SequenceNode {
			continue
		}
		for _, item := range tv.Content {
			if tunnelItemID(name.Value, item) == id {
				return item
			}
		}
	}
	return nil
}

func tunnelItemID(profile string, item *yaml.Node) string {
	get := func(k string) string {
		if _, v := mappingValue(item, k); v != nil {
			return v.Value
		}
		return ""
	}
	port, _ := strconv.Atoi(get("remote_port"))
	return TunnelID{Profile: profile, Region: get("region"), Target: get("target"), RemotePort: port}.String()
}

func lookup(m *yaml.Node, parts []string) *yaml.Node {
	for _, p := range parts {
		_, v := mappingValue(m, p)
		if v == nil {
			return nil
		}
		m = v
	}
	return m
}

// renderValue renders a value as YAML text for one line (lists in flow style).
func renderValue(v any) (string, error) {
	switch x := v.(type) {
	case int:
		return strconv.Itoa(x), nil
	case bool:
		return strconv.FormatBool(x), nil
	case string:
		return scalarText(&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: x})
	case []string:
		items := make([]string, len(x))
		for i, s := range x {
			t, err := scalarText(&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s})
			if err != nil {
				return "", err
			}
			if strings.ContainsAny(t, ",[]{}") && !strings.HasPrefix(t, `"`) && !strings.HasPrefix(t, "'") {
				t = strconv.Quote(s)
			}
			items[i] = t
		}
		return "[" + strings.Join(items, ", ") + "]", nil
	case Block:
		return "{}", nil
	}
	return "", fmt.Errorf("unsupported value %T", v)
}

// scalarText encodes one scalar on a single line, quoting only when YAML needs it.
func scalarText(n *yaml.Node) (string, error) {
	if strings.ContainsAny(n.Value, "\n\r") {
		return "", errors.New("values must be on one line")
	}
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	if err := enc.Encode(&yaml.Node{Kind: yaml.ScalarNode, Tag: n.Tag, Style: n.Style, Value: n.Value}); err != nil {
		return "", err
	}
	enc.Close()
	return strings.TrimSuffix(b.String(), "\n"), nil
}

// flowText renders a node (and its children) in flow style on one line.
func flowText(n *yaml.Node) (string, error) {
	switch n.Kind {
	case yaml.ScalarNode:
		if n.Style == 0 && n.Tag != "!!null" {
			return n.Value, nil // plain scalars stay exactly as written
		}
		return scalarText(n)
	case yaml.SequenceNode:
		var items []string
		for _, c := range n.Content {
			t, err := flowText(c)
			if err != nil {
				return "", err
			}
			items = append(items, t)
		}
		return "[" + strings.Join(items, ", ") + "]", nil
	case yaml.MappingNode:
		var items []string
		for i := 0; i+1 < len(n.Content); i += 2 {
			v, err := flowText(n.Content[i+1])
			if err != nil {
				return "", err
			}
			items = append(items, n.Content[i].Value+": "+v)
		}
		return "{" + strings.Join(items, ", ") + "}", nil
	}
	return "", ErrUnsupportedLayout
}

// set sets parts (a key path below mapping m) to the value text. atTop inserts new top-level keys before the first
// existing one (defaults goes above profiles).
func (d *doc) set(m *yaml.Node, parts []string, text string, atTop bool) error {
	if m.Style&yaml.FlowStyle != 0 {
		return d.rewriteFlow(m, func() error { return setNode(m, parts, text) })
	}
	k, v := mappingValue(m, parts[0])
	if k == nil {
		// A new key at the end of this block mapping (or at the top of the file).
		lines := blockLines(parts, text)
		if len(m.Content) == 0 {
			d.lines = append(d.lines, lines...)
			return nil
		}
		col := m.Content[0].Column - 1
		at := d.insertPoint(m, col)
		if atTop {
			at = m.Content[0].Line - 1
		}
		d.insert(at, indentAll(lines, col))
		return nil
	}
	if k.Style != 0 {
		return ErrUnsupportedLayout // quoted keys
	}
	if len(parts) > 1 {
		switch {
		case v.Kind == yaml.MappingNode && v.Style&yaml.FlowStyle != 0:
			return d.rewriteFlow(v, func() error { return setNode(v, parts[1:], text) })
		case v.Kind == yaml.MappingNode:
			return d.set(v, parts[1:], text, false)
		case isNull(v):
			// "ssh:" with nothing: the nested key goes on the following lines.
			d.clearInlineValue(k, v)
			d.insert(k.Line, indentAll(blockLines(parts[1:], text), k.Column-1+2))
			return nil
		}
		return ErrUnsupportedLayout
	}
	return d.replaceValue(k, v, text)
}

// replaceValue puts text in place of v, keeping the key and anything after the value on its line (a comment).
func (d *doc) replaceValue(k, v *yaml.Node, text string) error {
	line := d.lines[k.Line-1]
	keyEnd := k.Column - 1 + len(k.Value) + 1 // just after "key:"
	if keyEnd > len(line) || line[keyEnd-1] != ':' {
		return ErrUnsupportedLayout
	}
	if v.Line == k.Line {
		start, end := keyEnd, keyEnd // "key:" with nothing after it
		if !isNull(v) || v.Value != "" {
			var ok bool
			start = v.Column - 1
			if end, ok = valueEnd(line, v); !ok {
				return ErrUnsupportedLayout
			}
		}
		head := strings.TrimRight(line[:start], " ")
		d.lines[k.Line-1] = head + " " + text + line[end:]
		return nil
	}
	// The value is a block (or starts on the next line): it becomes one line.
	end := d.insertPoint(v, k.Column-1)
	if v.Kind == yaml.ScalarNode && !isNull(v) {
		return ErrUnsupportedLayout // a multi-line scalar
	}
	rest := strings.TrimSpace(line[keyEnd:]) // a comment after "key:"
	newLine := line[:keyEnd] + " " + text
	if rest != "" {
		newLine += "  " + rest
	}
	d.lines = append(d.lines[:k.Line-1], append([]string{newLine}, d.lines[end:]...)...)
	return nil
}

// valueEnd returns where a value starting on its key's line ends on that line.
func valueEnd(line string, v *yaml.Node) (int, bool) {
	start := v.Column - 1
	if start > len(line) {
		return 0, false
	}
	switch {
	case v.Kind == yaml.ScalarNode && v.Style&yaml.DoubleQuotedStyle != 0:
		for i := start + 1; i < len(line); i++ {
			switch line[i] {
			case '\\':
				i++
			case '"':
				return i + 1, true
			}
		}
		return 0, false
	case v.Kind == yaml.ScalarNode && v.Style&yaml.SingleQuotedStyle != 0:
		for i := start + 1; i < len(line); i++ {
			if line[i] == '\'' {
				if i+1 < len(line) && line[i+1] == '\'' {
					i++
					continue
				}
				return i + 1, true
			}
		}
		return 0, false
	case v.Kind == yaml.ScalarNode:
		if v.Style != 0 && v.Style != yaml.TaggedStyle {
			return 0, false // literal or folded
		}
		end := start + len(v.Value)
		if isNull(v) && v.Value == "" {
			end = start
		}
		if end > len(line) || line[start:end] != v.Value {
			return 0, false
		}
		return end, true
	case v.Style&yaml.FlowStyle != 0:
		return flowEnd(line, start)
	}
	return 0, false
}

// flowEnd finds the bracket closing the flow collection that opens at start, on the same line.
func flowEnd(line string, start int) (int, bool) {
	depth := 0
	for i := start; i < len(line); i++ {
		switch line[i] {
		case '[', '{':
			depth++
		case ']', '}':
			depth--
			if depth == 0 {
				return i + 1, true
			}
		case '"':
			for i++; i < len(line) && line[i] != '"'; i++ {
				if line[i] == '\\' {
					i++
				}
			}
		case '\'':
			for i++; i < len(line) && line[i] != '\''; i++ {
			}
		}
	}
	return 0, false
}

// rewriteFlow changes a flow mapping on one line: mutate changes the node tree, then the mapping is rendered again.
func (d *doc) rewriteFlow(m *yaml.Node, mutate func() error) error {
	line := d.lines[m.Line-1]
	start := m.Column - 1
	end, ok := flowEnd(line, start)
	if !ok {
		return ErrUnsupportedLayout // spans several lines
	}
	if err := mutate(); err != nil {
		return err
	}
	text, err := flowText(m)
	if err != nil {
		return err
	}
	d.lines[m.Line-1] = line[:start] + text + line[end:]
	return nil
}

// setNode sets a key path in a node tree (used inside flow mappings). text is parsed back into a node.
func setNode(m *yaml.Node, parts []string, text string) error {
	var val yaml.Node
	if err := yaml.Unmarshal([]byte(text), &val); err != nil || len(val.Content) == 0 {
		return fmt.Errorf("cannot encode value %q", text)
	}
	v := val.Content[0]
	for i, p := range parts {
		_, cur := mappingValue(m, p)
		if i == len(parts)-1 {
			if cur != nil {
				*cur = *v
			} else {
				m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: p}, v)
			}
			return nil
		}
		if cur == nil || isNull(cur) {
			next := &yaml.Node{Kind: yaml.MappingNode, Style: yaml.FlowStyle}
			if cur != nil {
				*cur = *next
				next = cur
			} else {
				m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: p}, next)
			}
			m = next
			continue
		}
		if cur.Kind != yaml.MappingNode {
			return ErrUnsupportedLayout
		}
		m = cur
	}
	return nil
}

// remove deletes a key path below mapping m. It returns nil content (and no error) when the key isn't set.
func (d *doc) remove(m *yaml.Node, parts []string) ([]byte, error) {
	if m.Style&yaml.FlowStyle != 0 {
		if lookup(m, parts) == nil {
			return nil, nil
		}
		err := d.rewriteFlow(m, func() error {
			parent := m
			if len(parts) > 1 {
				parent = lookup(m, parts[:len(parts)-1])
			}
			removeKey(parent, parts[len(parts)-1])
			return nil
		})
		if err != nil {
			return nil, err
		}
		return d.bytes(), nil
	}
	k, v := mappingValue(m, parts[0])
	if k == nil {
		return nil, nil
	}
	if len(parts) > 1 {
		if v.Kind != yaml.MappingNode {
			return nil, nil
		}
		return d.remove(v, parts[1:])
	}
	line := d.lines[k.Line-1]
	if strings.TrimSpace(line[:k.Column-1]) != "" {
		return nil, ErrUnsupportedLayout // the first key of a list item ("- key: ...")
	}
	// From the key's line to where the next key starts, leaving trailing comments that belong to what follows.
	end := d.insertPoint(v, k.Column-1)
	if end < k.Line {
		end = k.Line
	}
	d.lines = append(d.lines[:k.Line-1], d.lines[end:]...)
	return d.bytes(), nil
}

func removeKey(m *yaml.Node, key string) {
	if m == nil {
		return
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content = append(m.Content[:i], m.Content[i+2:]...)
			return
		}
	}
}

// blockLines renders a key path as nested block lines, unindented: ["ssh:", "  os_user: x"].
func blockLines(parts []string, text string) []string {
	var out []string
	for i, p := range parts {
		pad := strings.Repeat("  ", i)
		if i == len(parts)-1 {
			out = append(out, pad+p+": "+text)
		} else {
			out = append(out, pad+p+":")
		}
	}
	return out
}

func indentAll(lines []string, n int) []string {
	pad := strings.Repeat(" ", n)
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = pad + l
	}
	return out
}

// flatten lists every value in the file as "scope\x00id\x00dotted.key" -> canonical value. Mappings are listed too
// (as "{}"), so adding or removing a block shows up.
func flatten(data []byte) (map[string]string, error) {
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, err
	}
	out := map[string]string{}
	if len(root.Content) == 0 {
		return out, nil
	}
	top := deref(root.Content[0])
	if top == nil || top.Kind != yaml.MappingNode {
		return out, nil
	}
	for i := 0; i+1 < len(top.Content); i += 2 {
		k, v := top.Content[i].Value, deref(top.Content[i+1])
		switch k {
		case "profiles":
			if v.Kind != yaml.SequenceNode {
				out[flatKey("", "", k)] = canonical(v)
				continue
			}
			for _, prof := range v.Content {
				prof = deref(prof)
				_, name := mappingValue(prof, "profile")
				pname := ""
				if name != nil {
					pname = name.Value
				}
				walkFlat(out, ScopeProfile, pname, "", prof, func(key string, n *yaml.Node) bool {
					if key != "tunnels" || n.Kind != yaml.SequenceNode {
						return false
					}
					for _, t := range n.Content {
						t = deref(t)
						walkFlat(out, ScopeTunnel, tunnelItemID(pname, t), "", t, nil)
					}
					return true
				})
			}
		case "defaults":
			out[flatKey(ScopeDefaults, "", "")] = canonical(v)
			walkFlat(out, ScopeDefaults, "", "", v, nil)
		default:
			out[flatKey("", "", k)] = canonical(v)
		}
	}
	return out, nil
}

func flatKey(scope, id, key string) string { return scope + "\x00" + id + "\x00" + key }

// walkFlat records the values below mapping m; special handles a key itself when it returns true.
func walkFlat(out map[string]string, scope, id, prefix string, m *yaml.Node, special func(string, *yaml.Node) bool) {
	if m == nil || m.Kind != yaml.MappingNode {
		return
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		key := m.Content[i].Value
		if prefix != "" {
			key = prefix + "." + key
		}
		v := deref(m.Content[i+1])
		if special != nil && special(key, v) {
			continue
		}
		out[flatKey(scope, id, key)] = canonical(v)
		if v.Kind == yaml.MappingNode {
			walkFlat(out, scope, id, key, v, nil)
		}
	}
}

func canonical(n *yaml.Node) string {
	switch {
	case n == nil:
		return ""
	case n.Kind == yaml.MappingNode:
		return "{}"
	case n.Kind == yaml.SequenceNode:
		var items []string
		for _, c := range n.Content {
			items = append(items, canonical(deref(c)))
		}
		return "[" + strings.Join(items, "\x1f") + "]"
	case isNull(n):
		return "~"
	}
	return n.Value
}

func canonicalValue(v any) string {
	switch x := v.(type) {
	case int:
		return strconv.Itoa(x)
	case bool:
		return strconv.FormatBool(x)
	case string:
		return x
	case []string:
		return "[" + strings.Join(x, "\x1f") + "]"
	case Block:
		return "{}"
	}
	return fmt.Sprint(v)
}

// verifyEdit checks that exactly the changed keys differ. Blocks above a changed key may appear or disappear
// (a nested key creates its block; removing the last key removes its block, or leaves "ssh: {}").
func verifyEdit(before, after map[string]string, changes []SettingChange) error {
	want := map[string]string{}
	for k, v := range before {
		want[k] = v
	}
	parents := map[string]bool{}
	for _, c := range changes {
		key := c.Key
		if c.Scope == ScopeDefaults {
			parents[flatKey(ScopeDefaults, "", "")] = true
		}
		parts := strings.Split(key, ".")
		for i := 1; i < len(parts); i++ {
			parents[flatKey(c.Scope, c.ID, strings.Join(parts[:i], "."))] = true
		}
		fk := flatKey(c.Scope, c.ID, key)
		for k := range want {
			if k == fk || strings.HasPrefix(k, fk+".") {
				delete(want, k)
			}
		}
		if c.Value != nil {
			want[fk] = canonicalValue(c.Value)
		} else {
			parents[fk] = true // a removed ssh key may stay as "ssh: {}"
		}
	}
	var diffs []string
	for k, v := range want {
		if got, ok := after[k]; (!ok || got != v) && !parents[k] {
			diffs = append(diffs, describeFlat(k))
		}
	}
	for k := range after {
		if _, ok := want[k]; !ok && !parents[k] {
			diffs = append(diffs, describeFlat(k))
		}
	}
	if len(diffs) > 0 {
		sort.Strings(diffs)
		return fmt.Errorf("unexpected changes to %s", strings.Join(diffs, ", "))
	}
	return nil
}

func describeFlat(k string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(k, "\x00", " ")), " ")
}
