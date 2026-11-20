package auth

import (
	"os"
	"path/filepath"
	"testing"
)

// An app started from Finder has a PATH without the AWS CLI; the standard install locations are tried after PATH.
func TestFindAWSCLIOutsidePATH(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", t.TempDir()) // an empty directory: nothing on PATH
	saved := awsCLICandidates
	defer func() { awsCLICandidates = saved }()
	awsCLICandidates = []string{"/nonexistent/aws", "~/.local/bin/aws"}

	if _, err := FindAWSCLI(); err == nil {
		t.Fatal("no aws anywhere must be an error")
	}
	bin := filepath.Join(home, ".local", "bin")
	os.MkdirAll(bin, 0o755)
	os.WriteFile(filepath.Join(bin, "aws"), []byte("#!/bin/sh\n"), 0o644)
	if _, err := FindAWSCLI(); err == nil {
		t.Fatal("a non-executable file must not count")
	}
	os.Chmod(filepath.Join(bin, "aws"), 0o755)
	if p, err := FindAWSCLI(); err != nil || p != filepath.Join(bin, "aws") {
		t.Fatalf("FindAWSCLI() = %q, %v", p, err)
	}
}
