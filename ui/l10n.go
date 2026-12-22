package main

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/vivaui/viva/app"
)

// UI localization, from the string tables in ui/Resources/<lang>.lproj/Localizable.strings:
// semantic keys ("menu.quit") with named placeholders ("{count}"). Messages from the core use the same tables
// ("msg.<key>"). Lookup order: the chosen language, then English, then the key itself.

var supportedLanguages = []string{"en", "zh-Hans"}

var l10n struct {
	sync.Mutex
	lang    string
	table   map[string]string
	english map[string]string
}

// resourcesDir finds the .lproj tables and the app icon: SSMT_UI_RESOURCES, the app bundle's Resources, or
// ui/Resources in a checkout (for `go run` and tests).
func resourcesDir() string {
	candidates := []string{os.Getenv("SSMT_UI_RESOURCES")}
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), "..", "Resources"))
	}
	if wd, err := os.Getwd(); err == nil {
		candidates = append(candidates, filepath.Join(wd, "Resources"), filepath.Join(wd, "ui", "Resources"))
	}
	for _, c := range candidates {
		if c != "" {
			if _, err := os.Stat(filepath.Join(c, "en.lproj", "Localizable.strings")); err == nil {
				return c
			}
		}
	}
	return ""
}

// loadTables is the Localizable.strings of lang.
func loadTables(lang string) map[string]string {
	if t := loadStrings(filepath.Join(resourcesDir(), lang+".lproj", "Localizable.strings")); t != nil {
		return t
	}
	return map[string]string{}
}

// systemLanguage picks the first supported language in the system's preference order.
func systemLanguage() string {
	for _, l := range app.PreferredLanguages() {
		if strings.HasPrefix(l, "zh-Hans") || strings.HasPrefix(l, "zh-CN") || l == "zh" {
			return "zh-Hans"
		}
		if strings.HasPrefix(l, "en") {
			return "en"
		}
	}
	return "en"
}

// setLanguage loads the tables for pref: "system", "en" or "zh-Hans". SSMT_UI_LANG overrides it, for tests.
func setLanguage(pref string) {
	if env := os.Getenv("SSMT_UI_LANG"); env != "" {
		pref = env
	}
	lang := systemLanguage()
	for _, s := range supportedLanguages {
		if s == pref {
			lang = pref
		}
	}
	english := loadTables("en")
	table := english
	if lang != "en" {
		table = loadTables(lang)
	}
	l10n.Lock()
	l10n.lang, l10n.table, l10n.english = lang, table, english
	l10n.Unlock()
}

func language() string {
	l10n.Lock()
	defer l10n.Unlock()
	return l10n.lang
}

// lookup returns the translation of key, or fallback when no table has it.
func lookup(key, fallback string) string {
	l10n.Lock()
	defer l10n.Unlock()
	if l10n.table == nil {
		l10n.Unlock()
		setLanguage("system")
		l10n.Lock()
	}
	if v, ok := l10n.table[key]; ok {
		return v
	}
	if v, ok := l10n.english[key]; ok {
		return v
	}
	return fallback
}

// L is the localized string for key with {name} placeholders filled from alternating names and values.
func L(key string, kv ...any) string {
	args := map[string]string{}
	for i := 0; i+1 < len(kv); i += 2 {
		args[toString(kv[i])] = toString(kv[i+1])
	}
	return format(lookup(key, key), args)
}

func toString(v any) string {
	switch v := v.(type) {
	case string:
		return v
	case []string:
		return strings.Join(v, L("list.separator"))
	case int:
		return itoa(v)
	}
	return ""
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	if neg {
		b = append([]byte{'-'}, b...)
	}
	return string(b)
}

// format fills {name} placeholders; longer names first, so {count} never eats part of {countMax}.
func format(template string, args map[string]string) string {
	if len(args) == 0 || !strings.Contains(template, "{") {
		return template
	}
	keys := make([]string, 0, len(args))
	for k := range args {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return len(keys[i]) > len(keys[j]) })
	pairs := make([]string, 0, 2*len(keys))
	for _, k := range keys {
		pairs = append(pairs, "{"+k+"}", args[k])
	}
	return strings.NewReplacer(pairs...).Replace(template)
}

// loadStrings parses a Localizable.strings file: `"key" = "value";` pairs with C-style comments and backslash
// escapes. A missing or broken file gives an empty table, so the UI still shows keys.
func loadStrings(path string) map[string]string {
	data, err := os.ReadFile(path)
	if err != nil {
		return map[string]string{}
	}
	out := map[string]string{}
	s := string(data)
	var strs []string
	for i := 0; i < len(s); {
		switch {
		case strings.HasPrefix(s[i:], "/*"):
			end := strings.Index(s[i+2:], "*/")
			if end < 0 {
				return out
			}
			i += end + 4
		case strings.HasPrefix(s[i:], "//"):
			end := strings.IndexByte(s[i:], '\n')
			if end < 0 {
				return out
			}
			i += end
		case s[i] == '"':
			var b strings.Builder
			j := i + 1
			for ; j < len(s) && s[j] != '"'; j++ {
				if s[j] == '\\' && j+1 < len(s) {
					j++
					switch s[j] {
					case 'n':
						b.WriteByte('\n')
					case 't':
						b.WriteByte('\t')
					default:
						b.WriteByte(s[j])
					}
					continue
				}
				b.WriteByte(s[j])
			}
			strs = append(strs, b.String())
			i = j + 1
		case s[i] == ';':
			if len(strs) == 2 {
				out[strs[0]] = strs[1]
			}
			strs = strs[:0]
			i++
		default:
			i++
		}
	}
	return out
}

// lookupEnglish is lookup in the English table only (diagnostics are always English).
func lookupEnglish(key, fallback string) string {
	l10n.Lock()
	defer l10n.Unlock()
	if v, ok := l10n.english[key]; ok {
		return v
	}
	return fallback
}

// English is the message in English with its detail, for diagnostics.
func (m Msg) English() string {
	template := lookupEnglish("msg."+m.Key, m.Key)
	text := format(template, m.argStrings())
	if e := argString(m.Args["error"]); e != "" && !strings.Contains(template, "{error}") {
		return text + ": " + e
	}
	return text
}

// duration is "1 hour, 30 minutes": at most two units, as Foundation's DateComponentsFormatter.
func duration(seconds int) string {
	units := []struct {
		key string
		n   int
	}{{"days", 86400}, {"hours", 3600}, {"minutes", 60}, {"seconds", 1}}
	var parts []string
	for _, u := range units {
		if len(parts) == 2 {
			break
		}
		if n := seconds / u.n; n > 0 || (u.n == 1 && len(parts) == 0) {
			key := "duration." + u.key
			if n == 1 {
				key += ".one"
			}
			parts = append(parts, L(key, "n", n))
			seconds -= n * u.n
		} else if len(parts) > 0 {
			break // "1 hour", not "1 hour, 0 minutes"
		}
	}
	return strings.Join(parts, L("duration.separator"))
}

// ago is "5 min. ago" for an RFC 3339 time, or "" when there is none.
func ago(at string) string {
	t, ok := parseTime(at)
	if !ok {
		return ""
	}
	s := int(time.Since(t).Seconds())
	switch {
	case s < 5:
		return L("ago.now")
	case s < 60:
		return L("ago.seconds", "n", s)
	case s < 3600:
		return L("ago.minutes", "n", s/60)
	case s < 86400:
		return L("ago.hours", "n", s/3600)
	}
	return L("ago.days", "n", s/86400)
}

// absolute is the date and time in the local time zone.
func absolute(at string) string {
	t, ok := parseTime(at)
	if !ok {
		return ""
	}
	return t.Local().Format("2006-01-02 15:04")
}

func parseTime(at string) (time.Time, bool) {
	if at == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, at)
	if err != nil || t.Unix() <= 0 {
		return time.Time{}, false
	}
	return t, true
}

// knownRegions are the region codes the app has names for (the "region.*" strings), sorted.
func knownRegions() []string {
	lookup("", "") // loads the tables
	l10n.Lock()
	defer l10n.Unlock()
	var out []string
	for k := range l10n.english {
		if code, ok := strings.CutPrefix(k, "region."); ok {
			out = append(out, code)
		}
	}
	sort.Strings(out)
	return out
}
