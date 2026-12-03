package auth

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"ssm-tunnel/internal/msg"
)

// awsCLICandidates are where the AWS CLI v2 installers put `aws`. An app started from Finder or as a login item
// gets launchd's minimal PATH (/usr/bin:/bin:/usr/sbin:/sbin), which has none of them, and the app must not run a
// shell to learn the user's PATH (design doc section 7, rule 8). So after PATH, look in these fixed places.
var awsCLICandidates = []string{
	"/usr/local/bin/aws",                           // official macOS .pkg installer (symlink into /usr/local/aws-cli)
	"/opt/homebrew/bin/aws",                        // Homebrew on Apple silicon
	"/usr/local/aws-cli/aws",                       // official installer, if the /usr/local/bin link is missing
	"~/.local/bin/aws",                             // per-user install (installer --bin-dir)
	"~/aws-cli/aws",                                // per-user install (installer --install-dir default suggestion)
	"/usr/bin/aws",                                 // Linux distribution packages
	"C:\\Program Files\\Amazon\\AWSCLIV2\\aws.exe", // official Windows MSI
}

// FindAWSCLI returns the path of the aws CLI: from PATH, or from the standard install locations.
func FindAWSCLI() (string, error) {
	if p, err := exec.LookPath("aws"); err == nil {
		return p, nil
	}
	home, _ := os.UserHomeDir()
	for _, c := range awsCLICandidates {
		if len(c) > 1 && c[:2] == "~/" {
			if home == "" {
				continue
			}
			c = filepath.Join(home, c[2:])
		}
		if fi, err := os.Stat(c); err == nil && executable(c, fi) {
			return c, nil
		}
	}
	return "", msg.Errorf("auth.aws_cli_missing")
}

// executable reports whether a regular file can be run. Windows has no execute bits (Go reports none), so there
// the extension decides, as it does for exec.LookPath.
func executable(path string, fi os.FileInfo) bool {
	if !fi.Mode().IsRegular() {
		return false
	}
	if runtime.GOOS == "windows" {
		return strings.EqualFold(filepath.Ext(path), ".exe")
	}
	return fi.Mode().Perm()&0o111 != 0
}
