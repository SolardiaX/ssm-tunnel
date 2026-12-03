package config

import (
	"errors"
	"fmt"
	"os"
	"reflect"
	"sort"

	"gopkg.in/yaml.v3"

	"ssm-tunnel/internal/atomicfile"
)

// RemoveTunnels removes the tunnels with the given IDs from data and returns the new content. It is the explicit
// "Remove from Config" of 4.3, typically for tunnels whose instance no longer exists; nothing removes tunnels on its
// own.
//
// Like AppendTunnels it edits the text in place: only the lines of the removed list items go, everything else stays
// byte-for-byte identical, including comments next to them (a comment above an item may describe a group). A list
// left empty becomes "tunnels: []". The result is re-parsed and verified: exactly these tunnels are gone and nothing
// else changed, otherwise nothing is written.
func RemoveTunnels(data []byte, ids []TunnelID) ([]byte, error) {
	if len(ids) == 0 {
		return data, nil
	}
	before, err := Parse(data, Options{})
	if err != nil {
		return nil, fmt.Errorf("existing config has errors; fix them before removing tunnels: %w", err)
	}
	want := map[TunnelID]bool{}
	lines := map[int]bool{} // config line of each tunnel to remove
	for _, id := range ids {
		want[id] = true
	}
	for _, t := range before.Tunnels() {
		if want[t.ID()] {
			lines[t.Line] = true
		}
	}
	if len(lines) != len(want) {
		return nil, errors.New("some tunnels to remove are not in the config")
	}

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

	type cut struct{ from, to int } // 0-based [from, to) line range
	var cuts []cut
	var emptied []*yaml.Node // "tunnels" keys whose list becomes empty
	for _, prof := range pv.Content {
		tk, tv := mappingValue(prof, "tunnels")
		if tv == nil || tv.Kind != yaml.SequenceNode {
			continue
		}
		var hit []*yaml.Node
		for _, item := range tv.Content {
			if lines[item.Line] {
				hit = append(hit, item)
			}
		}
		if len(hit) == 0 {
			continue
		}
		if tv.Style&yaml.FlowStyle != 0 {
			return nil, ErrUnsupportedLayout
		}
		dash, ok := d.dashColumn(tv)
		if !ok {
			return nil, ErrUnsupportedLayout
		}
		for _, item := range hit {
			// From the item's "-" line to where the next item (or what follows the list) starts, leaving trailing
			// blank lines and comments that belong to what comes next (see insertPoint).
			cuts = append(cuts, cut{item.Line - 1, d.insertPoint(item, dash)})
		}
		if len(hit) == len(tv.Content) {
			emptied = append(emptied, tk)
		}
	}
	// Mark emptied lists first: it changes no line count, so the parsed line numbers still hold.
	for _, k := range emptied {
		at := k.Column - 1 + len(k.Value) + 1 // just after "tunnels:"
		line := d.lines[k.Line-1]
		d.lines[k.Line-1] = line[:at] + " []" + line[at:]
	}
	sort.Slice(cuts, func(i, j int) bool { return cuts[i].from > cuts[j].from })
	for _, c := range cuts { // bottom up, so earlier line numbers stay valid
		d.lines = append(d.lines[:c.from], d.lines[c.to:]...)
	}
	out := d.bytes()

	after, err := Parse(out, Options{})
	if err != nil {
		return nil, fmt.Errorf("validation failed after removal; nothing was written: %w", err)
	}
	if err := verifyRemove(before, after, want); err != nil {
		return nil, fmt.Errorf("removal result does not match expectations; nothing was written: %w", err)
	}
	return out, nil
}

// RemoveFromFile removes the tunnels from the config file atomically, keeping its permissions, and returns the
// written content. The caller must hold the shared state lock (4.9) and tell the hot reloader about its own write (4.8).
func RemoveFromFile(path string, ids []TunnelID) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	out, err := RemoveTunnels(data, ids)
	if err != nil {
		return nil, err
	}
	if err := atomicfile.WritePreserving(path, out, 0o600); err != nil {
		return nil, err
	}
	return out, nil
}

// verifyRemove checks that the removal did exactly one thing: the tunnels in gone disappeared and nothing else changed.
func verifyRemove(before, after *Config, gone map[TunnelID]bool) error {
	if !reflect.DeepEqual(before.Defaults, after.Defaults) {
		return errors.New("defaults changed")
	}
	rest := map[TunnelID]Tunnel{}
	for _, t := range before.Tunnels() {
		if !gone[t.ID()] {
			tt := *t
			tt.Line = 0
			rest[t.ID()] = tt
		}
	}
	if len(after.Tunnels()) != len(rest) {
		return fmt.Errorf("wrong tunnel count: had %d, removed %d, got %d", len(before.Tunnels()), len(gone), len(after.Tunnels()))
	}
	for _, t := range after.Tunnels() {
		tt := *t
		tt.Line = 0
		if o, ok := rest[t.ID()]; !ok || !reflect.DeepEqual(o, tt) {
			return fmt.Errorf("tunnel %s changed", t.Name)
		}
	}
	return nil
}
