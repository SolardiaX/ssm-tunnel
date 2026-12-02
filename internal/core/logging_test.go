package core

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/aws/smithy-go"

	"ssm-tunnel/internal/msg"
)

// The UI gets the short AWS error; the log keeps the full one (request ID and so on) for support cases.
func TestLogKeepsFullError(t *testing.T) {
	var buf bytes.Buffer
	h := WithLog(Hooks{}, slog.New(slog.NewTextHandler(&buf, nil)))
	full := errors.Join(errors.New("RequestID: 11111111-2222-3333-4444-555555555555"),
		&smithy.GenericAPIError{Code: "InsufficientInstanceCapacity", Message: "Insufficient capacity."})
	m := msg.From(msg.Wrap(full, "instance.start_no_capacity"))
	h.emit(Event{Tunnel: "web", Level: Error, Notify: true, Msg: m})
	h.emit(Event{Status: &TunnelStatus{Name: "web", State: "error", LastError: &m}})
	h.emit(Event{Status: &TunnelStatus{Name: "web", State: "disconnected"}}) // nil LastError must not panic
	out := buf.String()
	if strings.Count(out, "RequestID: 1111") != 2 || !strings.Contains(out, "InsufficientInstanceCapacity") {
		t.Fatalf("log:\n%s", out)
	}
}
