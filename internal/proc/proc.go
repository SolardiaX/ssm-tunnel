// Package proc queries local process info: liveness, executable name and parent process.
// Startup cleanup and ssmt ls use it to decide whether records in pids/ still have an owner (4.5).
package proc

import (
	"errors"
	"path/filepath"
	"strings"
)

// ErrUnsupported means the information is not available on this platform.
var ErrUnsupported = errors.New("not supported on this platform")

// Is reports whether the process pid is alive and its executable name is name (ignoring a .exe suffix).
// It guards against pid reuse: identity must be confirmed before killing, or an unrelated program that
// happens to reuse the pid would be killed (4.5).
func Is(pid int, name string) bool {
	if pid <= 0 || !Alive(pid) {
		return false
	}
	got, err := ExeName(pid)
	return err == nil && got == strings.TrimSuffix(name, ".exe")
}

func baseName(path string) string {
	return strings.TrimSuffix(filepath.Base(path), ".exe")
}
