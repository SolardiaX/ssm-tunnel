package config

import (
	"errors"
	"fmt"
	"reflect"
	"slices"

	"gopkg.in/yaml.v3"
)

// AddProfile adds a profile with no tunnels yet ("tunnels: []"), and its regions if given, at the end of the profiles
// list, so it shows in the menu and can be scanned (4.1, "Editing from the app"; 4.3). Like AppendTunnels it only
// splices text, and the result is re-parsed and verified.
func AddProfile(data []byte, name string, regions []string) ([]byte, error) {
	before, err := Parse(data, Options{})
	if err != nil {
		return nil, fmt.Errorf("existing config has errors; fix them before adding a profile: %w", err)
	}
	if !reProfile.MatchString(name) {
		return nil, fmt.Errorf("invalid profile name %q: only [A-Za-z0-9._-] allowed", name)
	}
	for _, p := range before.Profiles {
		if p.Name == name {
			return nil, fmt.Errorf("profile %q is already in the config", name)
		}
	}
	for _, r := range regions {
		if !reRegion.MatchString(r) {
			return nil, fmt.Errorf("invalid region %q", r)
		}
	}
	out, err := splice(data, name, nil) // a new profile with an empty tunnels list
	if err != nil {
		return nil, err
	}
	if len(regions) > 0 {
		if out, _, err = MergeRegions(out, name, regions); err != nil {
			return nil, err
		}
	}
	after, err := Parse(out, Options{})
	if err != nil {
		return nil, fmt.Errorf("validation failed after adding the profile; nothing was written: %w", err)
	}
	want := append(slices.Clone(before.Profiles), Profile{Name: name, Regions: regions})
	if err := sameProfiles(before, after, want); err != nil {
		return nil, fmt.Errorf("adding the profile changed other content; nothing was written: %w", err)
	}
	return out, nil
}

// RemoveProfile removes a profile and all its tunnels from the profiles list. Only the lines of that list item go
// (comments above the next item stay, see insertPoint); a list left empty becomes "profiles: []". The result is
// re-parsed and verified. The caller confirms with the user first: the profile's tunnels go with it.
func RemoveProfile(data []byte, name string) ([]byte, error) {
	before, err := Parse(data, Options{})
	if err != nil {
		return nil, fmt.Errorf("existing config has errors; fix them before removing a profile: %w", err)
	}
	d := newDoc(data)
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, err
	}
	d.index(&root)
	if len(root.Content) == 0 {
		return nil, fmt.Errorf("config has no profile %q", name)
	}
	pk, pv := mappingValue(root.Content[0], "profiles")
	if pv == nil || pv.Kind != yaml.SequenceNode {
		return nil, fmt.Errorf("config has no profile %q", name)
	}
	var item *yaml.Node
	for _, it := range pv.Content {
		if _, v := mappingValue(it, "profile"); v != nil && v.Value == name {
			item = it
		}
	}
	if item == nil {
		return nil, fmt.Errorf("config has no profile %q", name)
	}
	if pv.Style&yaml.FlowStyle != 0 || item.Style&yaml.FlowStyle != 0 {
		return nil, ErrUnsupportedLayout
	}
	dash, ok := d.dashColumn(pv)
	if !ok {
		return nil, ErrUnsupportedLayout
	}
	from, to := item.Line-1, d.insertPoint(item, dash)
	if len(pv.Content) == 1 { // "profiles:" -> "profiles: []", which changes no line count
		at := pk.Column - 1 + len(pk.Value) + 1
		line := d.lines[pk.Line-1]
		d.lines[pk.Line-1] = line[:at] + " []" + line[at:]
	}
	d.lines = append(d.lines[:from], d.lines[to:]...)
	out := d.bytes()

	after, err := Parse(out, Options{})
	if err != nil {
		return nil, fmt.Errorf("validation failed after removing the profile; nothing was written: %w", err)
	}
	want := slices.DeleteFunc(slices.Clone(before.Profiles), func(p Profile) bool { return p.Name == name })
	if err := sameProfiles(before, after, want); err != nil {
		return nil, fmt.Errorf("removing the profile changed other content; nothing was written: %w", err)
	}
	return out, nil
}

// sameProfiles checks that after has before's defaults and exactly the profiles in want (tunnels compared without
// their line numbers).
func sameProfiles(before, after *Config, want []Profile) error {
	if !reflect.DeepEqual(before.Defaults, after.Defaults) {
		return errors.New("defaults changed")
	}
	if len(after.Profiles) != len(want) {
		return fmt.Errorf("wrong profile count: want %d, got %d", len(want), len(after.Profiles))
	}
	for i, w := range want {
		a := after.Profiles[i]
		if a.Name != w.Name || !slices.Equal(a.Regions, w.Regions) || len(a.Tunnels) != len(w.Tunnels) {
			return fmt.Errorf("profile %s changed", w.Name)
		}
		for j := range w.Tunnels {
			wt, at := w.Tunnels[j], a.Tunnels[j]
			wt.Line, at.Line = 0, 0
			if !reflect.DeepEqual(wt, at) {
				return fmt.Errorf("tunnel %s changed", wt.Name)
			}
		}
	}
	return nil
}
