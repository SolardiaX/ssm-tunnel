// Package paths defines per-platform file locations in one place (design doc 4.1).
package paths

import (
	"os"
	"path/filepath"
	"runtime"
)

const appDir = "ssm-tunnel"

// Paths for display (connection info, SSH config snippets). OpenSSH (including on Windows) understands ~.
const (
	ManagedKeyDisplay = "~/.ssh/ssm-tunnel/id_ed25519"
	SSHConfigDisplay  = "~/.ssh/ssm-tunnel/ssh_config"
)

// EnvConfig overrides the config file path.
const EnvConfig = "SSM_TUNNEL_CONFIG"

// ConfigFile returns the config file path.
// On macOS os.UserConfigDir() returns ~/Library/Application Support, so ~/.config is used explicitly.
func ConfigFile() (string, error) {
	if p := os.Getenv(EnvConfig); p != "" {
		return p, nil
	}
	switch runtime.GOOS {
	case "windows":
		return filepath.Join(os.Getenv("APPDATA"), appDir, "config.yaml"), nil
	case "linux":
		if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
			return filepath.Join(x, appDir, "config.yaml"), nil
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", appDir, "config.yaml"), nil
}

// StateDir returns the directory holding the state file, pids/ and the lock file.
func StateDir() (string, error) {
	switch runtime.GOOS {
	case "windows":
		return filepath.Join(os.Getenv("LOCALAPPDATA"), appDir), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if runtime.GOOS == "darwin" {
		return filepath.Join(home, "Library", "Application Support", appDir), nil
	}
	return filepath.Join(home, ".local", "state", appDir), nil
}

// LogDir returns the log directory.
func LogDir() (string, error) {
	switch runtime.GOOS {
	case "windows":
		return filepath.Join(os.Getenv("LOCALAPPDATA"), appDir, "logs"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if runtime.GOOS == "darwin" {
		return filepath.Join(home, "Library", "Logs", appDir), nil
	}
	return filepath.Join(home, ".local", "state", appDir, "logs"), nil
}

// SSHDir returns ~/.ssh/ssm-tunnel (0700), which holds the app-managed key and the ssh_config snippet.
func SSHDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".ssh", appDir), nil
}

// KnownHosts returns the system default ~/.ssh/known_hosts (host keys are recorded by instance ID,
// see 4.6).
func KnownHosts() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".ssh", "known_hosts"), nil
}
