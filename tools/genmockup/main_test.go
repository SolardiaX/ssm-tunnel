package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseStrings(t *testing.T) {
	text := `/* block comment with "a" = "b"; inside */
// line comment "c" = "d";
"plain" = "Hello";
"quote" = "say \"hi\"";
"newline" = "one\ntwo";
"backslash" = "C:\\path";
"tab"="a\tb" ;
"other" = "\x";
`
	got := parseStrings(text)
	want := map[string]string{
		"plain":     "Hello",
		"quote":     `say "hi"`,
		"newline":   "one\ntwo",
		"backslash": `C:\path`,
		"tab":       "a\tb",
		"other":     "x",
	}
	if len(got) != len(want) {
		t.Errorf("parsed %d strings, want %d: %q", len(got), len(want), got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
}

// catch runs f and returns the failure message it raised, if any.
func catch(f func()) (msg string) {
	defer func() {
		if r := recover(); r != nil {
			msg = r.(failure).msg
		}
	}()
	f()
	return ""
}

func testPage() *page {
	s := map[string]string{
		"list.separator": ", ",
		"greet":          "Hello {name}, {count} new",
		"regions":        "Regions: {regions}",
		"only_here":      "x",
	}
	other := map[string]string{"list.separator": "", "greet": "", "regions": ""}
	return &page{lang: "en", s: s, other: other}
}

func TestPlaceholders(t *testing.T) {
	p := testPage()
	if got := p.L("greet", "name", "web-1", "count", 3); got != "Hello web-1, 3 new" {
		t.Errorf("L(greet) = %q", got)
	}
	if got := p.L("regions", "regions", []string{"a", "b"}); got != "Regions: a, b" {
		t.Errorf("L(regions) = %q", got)
	}
	if msg := catch(func() { p.L("greet", "name", "web-1") }); msg != `unfilled placeholder ['{count}'] in 'greet'` {
		t.Errorf("unfilled placeholder: got %q", msg)
	}
	if msg := catch(func() { p.L("nope") }); msg != `string key 'nope' missing from the en table` {
		t.Errorf("missing key: got %q", msg)
	}
	if msg := catch(func() { p.L("only_here") }); msg != `string key 'only_here' missing from the other table` {
		t.Errorf("key missing from the other table: got %q", msg)
	}
}

func TestEscapeMatchesPython(t *testing.T) {
	if got, want := esc(`<a href="x">'&`), "&lt;a href=&quot;x&quot;&gt;&#x27;&amp;"; got != want {
		t.Errorf("esc = %q, want %q", got, want)
	}
}

func TestShortAndDisplayWidth(t *testing.T) {
	if got := short("fits", 28); got != "fits" {
		t.Errorf("short = %q", got)
	}
	if got := short("Something long: with a clause break after it", 28); got != "Something long…" {
		t.Errorf("short at clause = %q", got)
	}
	if got := short("abcdefghijklmnopqrstuvwxyz0123456789", 28); got != "abcdefghijklmnopqrstuvwxyz01…" {
		t.Errorf("short cut = %q", got)
	}
	if got := displayWidth("ab端口"); got != 6 {
		t.Errorf("displayWidth = %d", got)
	}
}

func TestGenerate(t *testing.T) {
	dir := t.TempDir()
	lines, err := generate(repoRoot(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 2 {
		t.Fatalf("got %d wrote lines: %q", len(lines), lines)
	}
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	en, zh := read("ssm-tunnel-mockup.html"), read("ssm-tunnel-mockup.zh-CN.html")
	if !strings.Contains(en, `<a href="ssm-tunnel-mockup.zh-CN.html">`) {
		t.Error("English page lacks the link to the Chinese page")
	}
	if !strings.Contains(zh, `<a href="ssm-tunnel-mockup.html">`) {
		t.Error("Chinese page lacks the link to the English page")
	}
	if !strings.HasPrefix(en, "<!doctype html>\n<html lang=\"en\">") || !strings.HasPrefix(zh, "<!doctype html>\n<html lang=\"zh-CN\">") {
		t.Error("unexpected page start")
	}
}

func TestGenerateRejectsDifferentKeySets(t *testing.T) {
	root := t.TempDir()
	write := func(table, text string) {
		d := filepath.Join(root, "ui", "macos", "Resources", table)
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "Localizable.strings"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("en.lproj", `"a" = "A"; "b" = "B";`)
	write("zh-Hans.lproj", `"a" = "A";`)
	_, err := generate(root, filepath.Join(root, "out"))
	if err == nil || err.Error() != "the string tables have different keys: ['b']" {
		t.Errorf("got %v", err)
	}
}
