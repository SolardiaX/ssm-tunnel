// Package paths 集中定义各平台的文件位置（设计文档 4.1）。
package paths

import (
	"os"
	"path/filepath"
	"runtime"
)

const appDir = "ssm-tunnel"

// 对外展示（连接信息、SSH 配置片段）用的路径。OpenSSH（包括 Windows 版）都认 ~。
const (
	ManagedKeyDisplay = "~/.ssh/ssm-tunnel/id_ed25519"
	SSHConfigDisplay  = "~/.ssh/ssm-tunnel/ssh_config"
)

// EnvConfig 可覆盖配置文件路径。
const EnvConfig = "SSM_TUNNEL_CONFIG"

// ConfigFile 返回配置文件路径。
// macOS 上 os.UserConfigDir() 返回 ~/Library/Application Support，所以这里明确用 ~/.config。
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

// StateDir 返回状态文件、pids/、锁文件所在目录。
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

// LogDir 返回日志目录。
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

// SSHDir 返回 ~/.ssh/ssm-tunnel（0700），存放 app 管理的密钥和 ssh_config 片段。
func SSHDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".ssh", appDir), nil
}

// KnownHosts 返回系统默认的 ~/.ssh/known_hosts（主机密钥按实例 ID 记录，见 4.6）。
func KnownHosts() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".ssh", "known_hosts"), nil
}
