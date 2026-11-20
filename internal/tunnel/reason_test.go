package tunnel

import (
	"testing"

	"ssm-tunnel/internal/msg"
)

func TestReasonMessages(t *testing.T) {
	for r := range reasonCode {
		if r == ReasonNone {
			if !r.Msg().IsZero() || r.Code() != "" {
				t.Errorf("ReasonNone must have no message")
			}
			continue
		}
		if _, ok := msg.English[r.Msg().Key]; !ok || r.Code() == "" {
			t.Errorf("reason %d (%q) has no catalog entry %q", r, r.Code(), r.Msg().Key)
		}
	}
}
