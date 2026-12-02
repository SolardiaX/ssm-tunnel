package msg

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/aws/smithy-go"
)

func TestString(t *testing.T) {
	for _, tc := range []struct {
		m    M
		want string
	}{
		{New("reason.idle"), "Disconnected after being idle"},
		{New("tunnel.renamed", "old", "a", "new", "b"), "a was renamed to b: its SSH alias changes too, so targets saved in VS Code, scripts or tools stop working"},
		// detail is appended when the template doesn't place {error}
		{New("reason.plugin_died", "error", "exit status 1"), "session-manager-plugin exited unexpectedly: exit status 1"},
		{New(KeyError, "error", "boom"), "boom"},
		// lists and nested messages
		{New("scan.region_fallback", "regions", []string{"a", "b"}), "No ec2:DescribeRegions permission, so only a, b was scanned; grant that action or list the instance's region under regions in the config"},
		{New("profile.unavailable", "profile", "p", "reason", New("profile.reason.static_keys")), "Profile p is unavailable: Static keys are not supported"},
		{New("no.such.key"), "no.such.key"},
		{M{}, ""},
	} {
		if got := tc.m.String(); got != tc.want {
			t.Errorf("%v: got %q, want %q", tc.m.Key, got, tc.want)
		}
	}
}

func TestJSON(t *testing.T) {
	b, _ := json.Marshal(New("tunnel.idle_closed", "min", 30))
	if string(b) != `{"key":"tunnel.idle_closed","args":{"min":30}}` {
		t.Fatal(string(b))
	}
	b, _ = json.Marshal(New("scan.expired"))
	if string(b) != `{"key":"scan.expired"}` {
		t.Fatal(string(b))
	}
	// A nested message serializes as an object the UI renders in place.
	b, _ = json.Marshal(New("profile.unavailable", "reason", New("profile.reason.static_keys")))
	if !strings.Contains(string(b), `"reason":{"key":"profile.reason.static_keys"}`) {
		t.Fatal(string(b))
	}
}

type wrapped struct{ M M }

func (w *wrapped) Error() string { return "wrapped" }
func (w *wrapped) Message() M    { return w.M }

func TestFrom(t *testing.T) {
	if m := From(nil); !m.IsZero() {
		t.Fatal(m)
	}
	if m := From(errors.New("plain")); m.Key != KeyError || m.Args["error"] != "plain" {
		t.Fatal(m)
	}
	e := Errorf("scan.expired")
	if m := From(fmt.Errorf("context: %w", e)); m.Key != "scan.expired" {
		t.Fatal(m)
	}
	if m := From(&wrapped{New("rdp.no_password")}); m.Key != "rdp.no_password" {
		t.Fatal(m)
	}
	w := Wrap(errors.New("denied"), "instance.query_failed")
	if !errors.Is(w, errors.Unwrap(w)) || From(w).Args["error"] != "denied" || w.Error() != "Failed to query the instance status: denied" {
		t.Fatal(w)
	}
	if Wrap(nil, "x") != nil {
		t.Fatal("Wrap(nil) must be nil")
	}
}

var placeholder = regexp.MustCompile(`\{(\w+)\}`)

func placeholders(s string) []string {
	var out []string
	for _, m := range placeholder.FindAllStringSubmatch(s, -1) {
		out = append(out, m[1])
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func repoRoot(t *testing.T) string {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	return root
}

// loadStrings reads a Localizable.strings file ("key" = "value"; lines).
func loadStrings(t *testing.T, path string) map[string]string {
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	line := regexp.MustCompile(`(?m)^"((?:[^"\\]|\\.)*)"\s*=\s*"((?:[^"\\]|\\.)*)";\s*$`)
	unq := strings.NewReplacer(`\"`, `"`, `\n`, "\n", `\\`, `\`)
	out := map[string]string{}
	for _, m := range line.FindAllStringSubmatch(string(b), -1) {
		if _, dup := out[m[1]]; dup {
			t.Errorf("%s: duplicate key %q", path, m[1])
		}
		out[m[1]] = unq.Replace(m[2])
	}
	return out
}

// TestUICatalogs keeps the UI catalogs in step with the core: every core key is present in both languages as
// "msg.<key>", the English UI text equals the core's template (it is the UI's fallback), and both languages have
// the same keys and placeholders.
func TestUICatalogs(t *testing.T) {
	res := filepath.Join(repoRoot(t), "ui", "macos", "Resources")
	en := loadStrings(t, filepath.Join(res, "en.lproj", "Localizable.strings"))
	zh := loadStrings(t, filepath.Join(res, "zh-Hans.lproj", "Localizable.strings"))
	for k, tmpl := range English {
		if got, ok := en["msg."+k]; !ok || got != tmpl {
			t.Errorf("en.lproj msg.%s = %q, want the core template %q", k, got, tmpl)
		}
	}
	for k := range en {
		if strings.HasPrefix(k, "msg.") {
			if _, ok := English[strings.TrimPrefix(k, "msg.")]; !ok {
				t.Errorf("en.lproj has %s but the core has no such key", k)
			}
		}
	}
	for _, k := range slices.Sorted(maps.Keys(en)) {
		z, ok := zh[k]
		if !ok {
			t.Errorf("zh-Hans.lproj is missing %s", k)
			continue
		}
		if a, b := placeholders(en[k]), placeholders(z); !slices.Equal(a, b) {
			t.Errorf("%s: placeholders differ: en %v, zh-Hans %v", k, a, b)
		}
	}
	for k := range zh {
		if _, ok := en[k]; !ok {
			t.Errorf("zh-Hans.lproj has %s, en.lproj doesn't", k)
		}
	}
}

// TestKeysExist checks that every literal key the Go code passes to New, Errorf or Wrap is in the catalog.
func TestKeysExist(t *testing.T) {
	call := regexp.MustCompile(`msg\.(?:New|Errorf)\("([a-z0-9_.]+)"|msg\.Wrap\([^,]+, "([a-z0-9_.]+)"`)
	root := repoRoot(t)
	seen := 0
	filepath.WalkDir(filepath.Join(root, "internal"), func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return err
		}
		b, _ := os.ReadFile(p)
		for _, m := range call.FindAllStringSubmatch(string(b), -1) {
			k := m[1] + m[2]
			if strings.HasSuffix(k, ".") {
				continue // a prefix completed at runtime, e.g. "reason." + code (tested where the codes live)
			}
			seen++
			if _, ok := English[k]; !ok {
				t.Errorf("%s: key %q is not in the catalog", filepath.Base(p), k)
			}
		}
		return nil
	})
	if seen < 30 {
		t.Fatalf("found only %d keys; is the pattern still right?", seen)
	}
}

// TestEnglishSources: Go code, comments and strings are English (CLAUDE.md). Tests may use CJK as data.
func TestEnglishSources(t *testing.T) {
	root := repoRoot(t)
	for _, dir := range []string{"cmd", "internal"} {
		filepath.WalkDir(filepath.Join(root, dir), func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return err
			}
			b, _ := os.ReadFile(p)
			for i, line := range strings.Split(string(b), "\n") {
				if strings.ContainsFunc(line, func(r rune) bool { return unicode.Is(unicode.Han, r) }) {
					t.Errorf("%s:%d: non-English text", strings.TrimPrefix(p, root+"/"), i+1)
				}
			}
			return nil
		})
	}
}

func TestShortAWSErrorDetail(t *testing.T) {
	api := &smithy.GenericAPIError{Code: "InsufficientInstanceCapacity", Message: "Insufficient capacity."}
	full := fmt.Errorf("operation error EC2: StartInstances, exceeded maximum number of attempts, 2, https response error StatusCode: 500, RequestID: 00000000-0000-0000-0000-000000000000, %w", api)
	m := From(Wrap(full, "instance.start_failed"))
	if m.Args["error"] != "InsufficientInstanceCapacity: Insufficient capacity." {
		t.Errorf("UI detail = %q", m.Args["error"])
	}
	if !strings.Contains(m.Full, "RequestID") {
		t.Errorf("the full error must stay for the log: %q", m.Full)
	}
	if b, _ := json.Marshal(m); strings.Contains(string(b), "RequestID") {
		t.Errorf("the full error must not reach the UI: %s", b)
	}
	plain := errors.New("dial tcp: i/o timeout")
	if m := Raw(plain); m.Args["error"] != plain.Error() || m.Full != "" {
		t.Errorf("non-AWS errors keep their text: %+v", m)
	}
}
