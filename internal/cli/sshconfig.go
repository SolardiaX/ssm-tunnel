package cli

import (
	"fmt"
	"os"
	"path/filepath"

	"ssm-tunnel/internal/config"
	"ssm-tunnel/internal/paths"
	"ssm-tunnel/internal/sshconfig"
)

// regenSSHConfig 按配置重新生成 ~/.ssh/ssm-tunnel/ssh_config（内容有差异才写，4.10.2）。
func regenSSHConfig(cfg *config.Config) {
	if !cfg.Defaults.GenerateSSHConfig {
		return
	}
	dir, err := paths.SSHDir()
	if err != nil {
		fmt.Fprintln(os.Stderr, "注意：", err)
		return
	}
	out, warns, err := sshconfig.Generate(cfg)
	if err == nil {
		var changed bool
		changed, err = sshconfig.Write(filepath.Join(dir, "ssh_config"), out)
		if changed {
			fmt.Println("ssh_config 已更新")
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "注意：生成 ssh_config 失败：", err)
	}
	for _, w := range warns {
		fmt.Fprintf(os.Stderr, "注意：%s：%s\n", w.Tunnel, w.Msg)
	}
}
