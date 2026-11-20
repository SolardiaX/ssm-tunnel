// Command genmockup generates the macOS menu bar UI mockup of SSM Tunnel.
//
// Usage:
//
//	go run ./tools/genmockup [outdir]      # default outdir: docs/
//
// It writes two self-contained pages:
//
//	<outdir>/ssm-tunnel-mockup.html           English
//	<outdir>/ssm-tunnel-mockup.zh-CN.html     Simplified Chinese
//
// Every UI label comes from the app's own string tables
// (ui/macos/Resources/{en,zh-Hans}.lproj/Localizable.strings); a missing key, an unfilled
// {placeholder} or different key sets in the two tables abort the run.
//
// The Swift UI logic is mirrored here and must be kept in sync with it: the menu, windows and
// notifications are built by small ports of the Swift code that builds them (AppController.swift,
// UI.swift, ScanWindow.swift, AboutWindow.swift, DetailsWindow.swift, Notifier.swift), including
// display precedence, tab-stop widths, UI.short and UI.displayWidth. Only the prose that explains
// the mockup (headings, captions, legends) lives here, in both languages. All sample data is
// fictional.
//
// It was ported from a Python script (tools/gen-mockup.py, since removed) with byte-identical output. Standard library
// only, no network; the output is deterministic.
package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// pageSpec is one generated page: language, string table, file name and html lang.
type pageSpec struct{ lang, table, file, htmlLang string }

var pages = []pageSpec{
	{"en", "en.lproj", "ssm-tunnel-mockup.html", "en"},
	{"zh", "zh-Hans.lproj", "ssm-tunnel-mockup.zh-CN.html", "zh-CN"},
}

// repoRoot finds the repository root: from this source file's location when known (go run),
// otherwise by walking up from the working directory to the directory holding ui/macos/Resources.
func repoRoot() string {
	if _, file, _, ok := runtime.Caller(0); ok {
		root := filepath.Dir(filepath.Dir(filepath.Dir(file)))
		if st, err := os.Stat(filepath.Join(root, "ui", "macos", "Resources")); err == nil && st.IsDir() {
			return root
		}
	}
	dir, err := os.Getwd()
	if err != nil {
		return "."
	}
	for d := dir; ; d = filepath.Dir(d) {
		if st, err := os.Stat(filepath.Join(d, "ui", "macos", "Resources")); err == nil && st.IsDir() {
			return d
		}
		if filepath.Dir(d) == d {
			return dir
		}
	}
}

// joinPath joins like Python's os.path.join(outdir, name), keeping outdir as given.
func joinPath(dir, name string) string {
	if dir == "" || strings.HasSuffix(dir, "/") {
		return dir + name
	}
	return dir + "/" + name
}

// render builds one page; a failure raised while building is returned as an error.
func render(spec pageSpec, tables map[string]map[string]string) (out string, err error) {
	other := tables["en.lproj"]
	if spec.table == "en.lproj" {
		other = tables["zh-Hans.lproj"]
	}
	p := &page{lang: spec.lang, s: tables[spec.table], other: other, sys: systemText[spec.lang], p: proseByLang[spec.lang]}
	defer func() {
		if r := recover(); r != nil {
			f, ok := r.(failure)
			if !ok {
				panic(r)
			}
			err = errors.New(f.msg)
		}
	}()
	return p.build(spec.htmlLang), nil
}

// generate writes both pages into outdir, reading the string tables under root, and returns
// the "wrote ..." lines.
func generate(root, outdir string) ([]string, error) {
	res := filepath.Join(root, "ui", "macos", "Resources")
	tables := map[string]map[string]string{}
	for _, spec := range pages {
		t, err := loadStrings(res, spec.table)
		if err != nil {
			return nil, err
		}
		tables[spec.table] = t
	}
	if diff := diffKeys(tables["en.lproj"], tables["zh-Hans.lproj"]); len(diff) > 0 {
		return nil, fmt.Errorf("the string tables have different keys: %s", pyReprList(diff))
	}
	if err := os.MkdirAll(outdir, 0o755); err != nil {
		return nil, err
	}
	var lines []string
	for _, spec := range pages {
		out, err := render(spec, tables)
		if err != nil {
			return lines, err
		}
		path := joinPath(outdir, spec.file)
		if err := os.WriteFile(path, []byte(out), 0o644); err != nil {
			return lines, err
		}
		lines = append(lines, fmt.Sprintf("wrote %s (%d bytes)", path, len(out)))
	}
	return lines, nil
}

func main() {
	if len(os.Args) > 2 {
		fmt.Fprintln(os.Stderr, "usage: go run ./tools/genmockup [outdir]")
		os.Exit(1)
	}
	root := repoRoot()
	outdir := filepath.Join(root, "docs")
	if len(os.Args) > 1 {
		outdir = os.Args[1]
	}
	lines, err := generate(root, outdir)
	for _, l := range lines {
		fmt.Println(l)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "genmockup: %v\n", err)
		os.Exit(1)
	}
}
