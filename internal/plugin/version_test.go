package plugin

import (
	"os"
	"regexp"
	"testing"
)

// go.mod pins the plugin source to the commit of a release tag, and SourceVersion names that release (5.1). The
// plugin-update workflow changes both together; this catches a hand edit that changes only one shape.
func TestSourcePin(t *testing.T) {
	data, err := os.ReadFile("../../go.mod")
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`(?m)^\s+github\.com/aws/session-manager-plugin v0\.0\.0-\d{14}-[0-9a-f]{12}$`).Match(data) {
		t.Fatal("go.mod must pin github.com/aws/session-manager-plugin to a release commit (a pseudo-version)")
	}
	if !regexp.MustCompile(`^\d+\.\d+\.\d+\.\d+$`).MatchString(SourceVersion) {
		t.Fatalf("SourceVersion %q is not a plugin release number like 1.2.896.0", SourceVersion)
	}
}
