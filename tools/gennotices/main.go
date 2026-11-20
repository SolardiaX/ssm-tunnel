// Command gennotices prints the licenses and NOTICE files of every Go module linked into ssmt.
//
// Binary distributions (the app bundle) must carry them: BSD and MIT require reproducing the notice, Apache-2.0
// requires the license and any NOTICE. Identical license texts are printed once and referenced by the other modules.
//
// Usage: go run ./tools/gennotices [--json] > THIRD-PARTY-NOTICES.txt
//
//	--json  components for the app's license viewer: [{"name", "license", "modules", "text", "notice"}], with the
//	        AWS SDK modules grouped into one component.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
)

// module is the part of `go list -deps -json` output we need.
type module struct {
	Path, Version, Dir string
}

type pkg struct {
	Standard bool
	Module   *module
}

// Component is one entry in the app's license viewer.
type Component struct {
	Name    string   `json:"name"`
	License string   `json:"license"`
	Modules []string `json:"modules"`
	Text    string   `json:"text"`
	Notice  string   `json:"notice"`
}

var (
	reLicense = regexp.MustCompile(`(?i)^(licen[cs]e|copying)`)
	reNotice  = regexp.MustCompile(`(?i)^notice`)
)

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "gennotices:", err)
		os.Exit(1)
	}
}

func run(args []string, w io.Writer) error {
	mods, err := linkedModules("./cmd/ssmt")
	if err != nil {
		return err
	}
	text, comps, err := build(mods)
	if err != nil {
		return err
	}
	if slices.Contains(args, "--json") {
		enc := json.NewEncoder(w)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", " ")
		return enc.Encode(comps)
	}
	_, err = fmt.Fprintln(w, text)
	return err
}

// linkedModules lists the non-main modules linked into the package, sorted by "path@version".
func linkedModules(target string) ([]module, error) {
	cmd := exec.Command("go", "list", "-deps", "-json", target)
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go list: %w", err)
	}
	seen := map[string]module{}
	dec := json.NewDecoder(bytes.NewReader(out))
	for dec.More() {
		var p pkg
		if err := dec.Decode(&p); err != nil {
			return nil, err
		}
		if p.Standard || p.Module == nil || p.Module.Path == "ssm-tunnel" {
			continue
		}
		seen[p.Module.Path+"@"+p.Module.Version] = *p.Module
	}
	keys := make([]string, 0, len(seen))
	for k := range seen {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	mods := make([]module, len(keys))
	for i, k := range keys {
		mods[i] = seen[k]
	}
	return mods, nil
}

func build(mods []module) (string, []Component, error) {
	out := []string{"Third-party software in ssmt (the SSM Tunnel core)", strings.Repeat("=", 51), "",
		"session-manager-plugin, bundled separately, ships its own LICENSE, NOTICE and THIRD-PARTY files.", ""}
	seen := map[[32]byte]string{}
	byName := map[string]*Component{}
	for _, m := range mods {
		entries, err := os.ReadDir(m.Dir)
		if err != nil {
			return "", nil, err
		}
		var files []string
		for _, e := range entries {
			files = append(files, e.Name())
		}
		slices.Sort(files)
		var lic string
		var notices []string
		for _, f := range files {
			if lic == "" && reLicense.MatchString(f) {
				lic = f
			}
			if reNotice.MatchString(f) {
				notices = append(notices, f)
			}
		}
		if lic == "" {
			return "", nil, fmt.Errorf("no license file for %s@%s", m.Path, m.Version)
		}
		text, err := read(m.Dir, lic)
		if err != nil {
			return "", nil, err
		}
		key := sha256.Sum256([]byte(text))
		out = append(out, strings.Repeat("-", 70), m.Path+" "+m.Version)
		if first, ok := seen[key]; ok {
			out = append(out, "License: same text as "+first)
		} else {
			seen[key] = m.Path
			out = append(out, "", text)
		}
		var noticeTexts []string
		for _, n := range notices {
			t, err := read(m.Dir, n)
			if err != nil {
				return "", nil, err
			}
			noticeTexts = append(noticeTexts, t)
			out = append(out, "", "NOTICE:", t)
		}
		out = append(out, "")

		group := m.Path
		if strings.HasPrefix(m.Path, "github.com/aws/aws-sdk-go-v2") {
			group = "AWS SDK for Go v2"
		}
		c := byName[group]
		if c == nil {
			id, err := spdx(text)
			if err != nil {
				return "", nil, fmt.Errorf("%s: %w", m.Path, err)
			}
			c = &Component{Name: group, License: id, Text: text}
			byName[group] = c
		}
		c.Modules = append(c.Modules, m.Path+" "+m.Version)
		for _, n := range noticeTexts {
			if !strings.Contains(c.Notice, n) {
				c.Notice = strings.TrimSpace(c.Notice + "\n\n" + n)
			}
		}
	}
	comps := make([]Component, 0, len(byName))
	for _, c := range byName {
		comps = append(comps, *c)
	}
	slices.SortFunc(comps, func(a, b Component) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return strings.Join(out, "\n"), comps, nil
}

func read(dir, name string) (string, error) {
	b, err := os.ReadFile(dir + string(os.PathSeparator) + name)
	return strings.TrimSpace(string(b)), err
}

// spdx identifies the license (or licenses) in a license file's text.
func spdx(text string) (string, error) {
	t := strings.Join(strings.Fields(text), " ")
	var ids []string
	if strings.Contains(t, "Apache License") && strings.Contains(t, "Version 2.0") {
		ids = append(ids, "Apache-2.0")
	}
	if strings.Contains(t, "Permission is hereby granted, free of charge") {
		ids = append(ids, "MIT")
	}
	if strings.Contains(t, "Redistribution and use in source and binary forms") {
		if strings.Contains(t, "Neither the name") {
			ids = append(ids, "BSD-3-Clause")
		} else {
			ids = append(ids, "BSD-2-Clause")
		}
	}
	if len(ids) == 0 {
		return "", fmt.Errorf("unrecognized license text")
	}
	return strings.Join(ids, " AND "), nil
}
