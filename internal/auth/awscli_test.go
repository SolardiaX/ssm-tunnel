package auth

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"ssm-tunnel/internal/testenv"
)

// An app started from Finder has a PATH without the AWS CLI; the standard install locations are tried after PATH.
func TestFindAWSCLIOutsidePATH(t *testing.T) {
	home := t.TempDir()
	testenv.Home(t, home)
	t.Setenv("PATH", t.TempDir()) // an empty directory: nothing on PATH
	saved := awsCLICandidates
	defer func() { awsCLICandidates = saved }()
	name := "aws"
	if runtime.GOOS == "windows" {
		name = "aws.exe" // no execute bits on Windows: the extension makes it runnable
	}
	awsCLICandidates = []string{"/nonexistent/aws", "~/.local/bin/" + name}

	if _, err := FindAWSCLI(); err == nil {
		t.Fatal("no aws anywhere must be an error")
	}
	bin := filepath.Join(home, ".local", "bin")
	os.MkdirAll(bin, 0o755)
	if runtime.GOOS != "windows" {
		os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"), 0o644)
		if _, err := FindAWSCLI(); err == nil {
			t.Fatal("a non-executable file must not count")
		}
	}
	os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"), 0o755)
	os.Chmod(filepath.Join(bin, name), 0o755)
	if p, err := FindAWSCLI(); err != nil || p != filepath.Join(bin, name) {
		t.Fatalf("FindAWSCLI() = %q, %v", p, err)
	}
}
