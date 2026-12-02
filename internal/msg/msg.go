// Package msg defines the messages the core shows to people.
//
// The core never sends prose to the UI. A message is a stable key plus named arguments, for example
// {"key":"tunnel.idle_closed","args":{"min":30}}; the UI looks the key up in its own catalog (English and
// Simplified Chinese) and falls back to English. The English templates here are the reference and are what
// the CLI prints. Keys are part of the RPC protocol (docs/rpc-protocol.md): never rename or repurpose one.
//
// Templates use {name} placeholders. An "error" argument carries untranslated detail (an AWS SDK error and so
// on); when the template doesn't mention {error}, renderers append it after the message. An argument may itself
// be a message, which is rendered in place.
package msg

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"

	"github.com/aws/smithy-go"
)

// Args are a message's named arguments. Values are strings, numbers, booleans, string lists or messages.
type Args map[string]any

// M is a message: a catalog key and its arguments. The zero M means "no message".
type M struct {
	Key  string `json:"key"`
	Args Args   `json:"args,omitempty"`
	// Full is the complete text of the error behind the "error" argument when that argument was shortened (see
	// Detail). It goes to the log only, never to the UI.
	Full string `json:"-"`
}

// New returns a message. kv are alternating argument names and values.
func New(key string, kv ...any) M {
	m := M{Key: key}
	if len(kv) > 0 {
		m.Args = make(Args, len(kv)/2)
		for i := 0; i+1 < len(kv); i += 2 {
			m.Args[fmt.Sprint(kv[i])] = kv[i+1]
		}
	}
	return m
}

// Raw wraps free-form text (usually an error from a dependency) that has no key of its own.
func Raw(err error) M { return New(KeyError).WithErr(err) }

// Detail is the short form of err for the "error" argument. For an AWS API error it is just "Code: message": the
// SDK's full text adds the operation, the retry count, the HTTP status and the request ID, which only bury the
// cause in a menu or notification. Other errors keep their text. The full text stays in M.Full for the log.
func Detail(err error) string {
	var api smithy.APIError
	if errors.As(err, &api) {
		if m := api.ErrorMessage(); m != "" {
			return api.ErrorCode() + ": " + m
		}
		return api.ErrorCode()
	}
	return err.Error()
}

// WithErr sets the "error" argument to the short form of err and keeps the full text for the log.
func (m M) WithErr(err error) M {
	if err == nil {
		return m
	}
	args := make(Args, len(m.Args)+1)
	maps.Copy(args, m.Args)
	args["error"] = Detail(err)
	m.Args = args
	if full := err.Error(); full != args["error"] {
		m.Full = full
	}
	return m
}

// LogValue logs the English text plus, when the detail was shortened, the full error (request IDs and so on).
func (m M) LogValue() slog.Value {
	if m.Full == "" {
		return slog.StringValue(m.String())
	}
	return slog.GroupValue(slog.String("msg", m.String()), slog.String("full", m.Full))
}

// KeyError is the generic message: just the untranslated detail.
const KeyError = "error"

// Part returns the message "<key>.<suffix>" with the same arguments (confirmation body and button).
func (m M) Part(suffix string) M { return M{Key: m.Key + "." + suffix, Args: m.Args} }

// IsZero reports whether m is the zero message.
func (m M) IsZero() bool { return m.Key == "" }

// Ptr returns &m, or nil for the zero message (for omitempty JSON fields).
func (m M) Ptr() *M {
	if m.IsZero() {
		return nil
	}
	return &m
}

// String renders the message in English.
func (m M) String() string {
	if m.IsZero() {
		return ""
	}
	t, ok := English[m.Key]
	if !ok {
		t = m.Key
	}
	out := fill(t, m.Args)
	if e, ok := m.Args["error"]; ok && !strings.Contains(t, "{error}") {
		if s := render(e); s != "" {
			out += ": " + s
		}
	}
	return out
}

func fill(t string, args Args) string {
	if len(args) == 0 || !strings.Contains(t, "{") {
		return t
	}
	pairs := make([]string, 0, 2*len(args))
	for _, k := range slices.Sorted(maps.Keys(args)) {
		pairs = append(pairs, "{"+k+"}", render(args[k]))
	}
	return strings.NewReplacer(pairs...).Replace(t)
}

func render(v any) string {
	switch v := v.(type) {
	case M:
		return v.String()
	case *M:
		if v == nil {
			return ""
		}
		return v.String()
	case []string:
		return strings.Join(v, ", ")
	default:
		return fmt.Sprint(v)
	}
}

// MarshalJSON keeps args out of the JSON when empty.
func (m M) MarshalJSON() ([]byte, error) {
	type plain M
	return json.Marshal(plain(m))
}

// Error is an error that carries a message for the user.
type Error struct {
	M   M
	Err error // the cause, if any
}

func (e *Error) Error() string { return e.M.String() }
func (e *Error) Unwrap() error { return e.Err }

// Message implements Messager.
func (e *Error) Message() M { return e.M }

// Messager is implemented by errors that carry a message for the user.
type Messager interface{ Message() M }

// Errorf returns an error with message key and arguments kv.
func Errorf(key string, kv ...any) error { return &Error{M: New(key, kv...)} }

// Wrap returns an error with message key whose "error" argument is err's text. Wrap(nil, ...) is nil.
func Wrap(err error, key string, kv ...any) error {
	if err == nil {
		return nil
	}
	return &Error{M: New(key, kv...).WithErr(err), Err: err}
}

// From returns the message carried by err (the outermost Messager in its chain), or the generic message
// with err's text.
func From(err error) M {
	if err == nil {
		return M{}
	}
	var m Messager
	if errors.As(err, &m) {
		return m.Message()
	}
	return Raw(err)
}

// FromPtr is From for an optional JSON field: nil for a nil error.
func FromPtr(err error) *M {
	if err == nil {
		return nil
	}
	m := From(err)
	return &m
}
