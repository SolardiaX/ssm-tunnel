package plugin

import (
	"os"
	"strings"
	"testing"
)

// The plugin version bundled with the app must be the one whose direct-launch argument format was
// verified (4.5). When upgrading the plugin, change both places together and re-verify the format.
func TestPinnedVersionMatchesTested(t *testing.T) {
	data, err := os.ReadFile("../../third_party/session-manager-plugin/VERSION")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(data)); got != TestedVersion {
		t.Fatalf("third_party pins %s, but the code was verified against %s", got, TestedVersion)
	}
}
