package main

import (
	"fmt"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// ---------------------------------------------------------------------------- string tables

// ws matches what Python's \s matches in a str pattern (str.isspace), so the parser accepts
// exactly what the former Python generator accepted.
const ws = `[\t-\r\x{1c}-\x{1f}\x{85}\p{Z}]`

var (
	stringRE      = regexp.MustCompile(`"((?:[^"\\]|\\.)*)"` + ws + `*=` + ws + `*"((?:[^"\\]|\\.)*)"` + ws + `*;`)
	commentRE     = regexp.MustCompile(`(?s:/\*.*?\*/)|(?m:^` + ws + `*//[^\n]*)`)
	placeholderRE = regexp.MustCompile(`\{[a-z_]+\}`)
)

// unescape resolves the backslash escapes of a .strings literal: \n, \t, \", \\; any other
// escaped character stands for itself.
func unescape(s string) string {
	var b strings.Builder
	r := []rune(s)
	for i := 0; i < len(r); i++ {
		c := r[i]
		if c == '\\' && i+1 < len(r) {
			i++
			switch n := r[i]; n {
			case 'n':
				b.WriteRune('\n')
			case 't':
				b.WriteRune('\t')
			default:
				b.WriteRune(n)
			}
			continue
		}
		b.WriteRune(c)
	}
	return b.String()
}

// parseStrings parses the text of a Localizable.strings file; comments are dropped first.
func parseStrings(text string) map[string]string {
	text = commentRE.ReplaceAllString(text, "")
	out := map[string]string{}
	for _, m := range stringRE.FindAllStringSubmatch(text, -1) {
		out[unescape(m[1])] = unescape(m[2])
	}
	return out
}

func loadStrings(res, table string) (map[string]string, error) {
	path := res + "/" + table + "/Localizable.strings"
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	out := parseStrings(string(data))
	if len(out) == 0 {
		return nil, fmt.Errorf("no strings parsed from %s", path)
	}
	return out, nil
}

// diffKeys returns the keys present in only one of the two tables, sorted.
func diffKeys(a, b map[string]string) []string {
	var out []string
	for k := range a {
		if _, ok := b[k]; !ok {
			out = append(out, k)
		}
	}
	for k := range b {
		if _, ok := a[k]; !ok {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// ---------------------------------------------------------------------------- failures

// failure aborts page generation (Python: raise Fail); generate() recovers it into an error.
type failure struct{ msg string }

func fail(format string, a ...any) {
	panic(failure{fmt.Sprintf(format, a...)})
}

// pyRepr quotes s the way Python's repr() does, so error messages read the same.
func pyRepr(s string) string {
	q := "'"
	if strings.Contains(s, "'") && !strings.Contains(s, `"`) {
		q = `"`
	}
	r := strings.NewReplacer(`\`, `\\`, "\n", `\n`, "\t", `\t`, "\r", `\r`, q, `\`+q)
	return q + r.Replace(s) + q
}

func pyReprList(xs []string) string {
	parts := make([]string, len(xs))
	for i, x := range xs {
		parts[i] = pyRepr(x)
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

// ---------------------------------------------------------------------------- arguments and messages

// kv is one named argument; argument order is kept as written (Python dicts keep insertion order).
type kv struct {
	k string
	v any // string, int or []string (joined with list.separator)
}

// pairs turns alternating name, value arguments into kvs.
func pairs(a []any) []kv {
	if len(a)%2 != 0 {
		panic("odd number of name/value arguments")
	}
	out := make([]kv, 0, len(a)/2)
	for i := 0; i < len(a); i += 2 {
		out = append(out, kv{a[i].(string), a[i+1]})
	}
	return out
}

// msg is a core message: a key under "msg." plus its arguments.
type msg struct {
	key  string
	args []kv
}

func newMsg(key string, a ...any) *msg { return &msg{key, pairs(a)} }

func (m *msg) arg(name string) string {
	for _, a := range m.args {
		if a.k == name {
			if s, ok := a.v.(string); ok {
				return s
			}
			return fmt.Sprint(a.v)
		}
	}
	return ""
}

// ---------------------------------------------------------------------------- L()

// L looks up a UI string and fills its {placeholders} from alternating name, value arguments.
// It fails when the key is missing from either table or a placeholder stays unfilled.
func (p *page) L(key string, a ...any) string { return p.lookup(key, pairs(a)) }

func (p *page) lookup(key string, args []kv) string {
	t, ok := p.s[key]
	if !ok {
		fail("string key %s missing from the %s table", pyRepr(key), p.lang)
	}
	if _, ok := p.other[key]; !ok {
		fail("string key %s missing from the other table", pyRepr(key))
	}
	return p.fill(t, args, key)
}

func (p *page) fill(template string, args []kv, key string) string {
	out := template
	for _, a := range args {
		out = strings.ReplaceAll(out, "{"+a.k+"}", p.str(a.v))
	}
	if left := placeholderRE.FindAllString(out, -1); len(left) > 0 {
		fail("unfilled placeholder %s in %s", pyReprList(left), pyRepr(key))
	}
	return out
}

// str formats an argument like Python's str(); lists are joined with the table's list separator.
func (p *page) str(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case int:
		return strconv.Itoa(x)
	case []string:
		sep, ok := p.s["list.separator"]
		if !ok {
			fail("string key 'list.separator' missing from the %s table", p.lang)
		}
		return strings.Join(x, sep)
	}
	return fmt.Sprint(v)
}

// msgText translates a core message, passing only the arguments its template uses.
func (p *page) msgText(m *msg) string {
	tmpl := p.s["msg."+m.key]
	var args []kv
	for _, a := range m.args {
		if strings.Contains(tmpl, "{"+a.k+"}") {
			args = append(args, a)
		}
	}
	return p.lookup("msg."+m.key, args)
}

// msgDetail is the untranslated "error" argument, unless the template already shows it.
func (p *page) msgDetail(m *msg) string {
	e := m.arg("error")
	if e == "" {
		return ""
	}
	tmpl, ok := p.s["msg."+m.key]
	if !ok {
		fail("string key %s missing from the %s table", pyRepr("msg."+m.key), p.lang)
	}
	if strings.Contains(tmpl, "{error}") {
		return ""
	}
	return e
}

func (p *page) msgFull(m *msg) string {
	d := p.msgDetail(m)
	s := p.msgText(m)
	if d != "" {
		s += p.L("detail.separator") + d
	}
	return s
}

func (p *page) regionLabel(r string) string {
	return p.L("region."+r) + " · " + r
}
