package cli

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestVersion(t *testing.T) {
	old := Version
	Version = "v1.2.3"
	defer func() { Version = old }()
	v := currentVersion()
	if v.Version != "v1.2.3" || v.Protocol == 0 || v.Go == "" || !strings.Contains(v.Platform, "/") {
		t.Fatalf("%+v", v)
	}
	if s := v.String(); !strings.HasPrefix(s, "ssmt v1.2.3") || !strings.Contains(s, "protocol ") {
		t.Fatal(s)
	}
	b, _ := json.Marshal(v)
	if !strings.Contains(string(b), `"version":"v1.2.3"`) {
		t.Fatal(string(b))
	}
	if code, err := cmdVersion([]string{"--bogus"}); code != ExitUsage || err == nil {
		t.Fatal("unknown arguments must be rejected")
	}
}
