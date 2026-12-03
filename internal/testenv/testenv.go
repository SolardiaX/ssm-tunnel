// Package testenv isolates tests from the real user profile. It is imported only by tests.
package testenv

import (
	"os"
	"path/filepath"
	"testing"
)

// Home points every per-user location at dir for the rest of the test: HOME (Unix, and os.UserHomeDir on macOS and
// Linux), USERPROFILE (os.UserHomeDir on Windows), APPDATA and LOCALAPPDATA (config and state on Windows), and
// XDG_CONFIG_HOME. Setting only HOME leaves a Windows test reading and writing the real profile (~/.ssh, ~/.aws).
func Home(t testing.TB, dir string) {
	t.Helper()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	t.Setenv("APPDATA", filepath.Join(dir, "AppData", "Roaming"))
	t.Setenv("LOCALAPPDATA", filepath.Join(dir, "AppData", "Local"))
	t.Setenv("XDG_CONFIG_HOME", "")
	os.Unsetenv("XDG_CONFIG_HOME")
}
