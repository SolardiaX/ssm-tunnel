// Package cli 实现 ssmt 的命令集（设计文档 5.5）。
//
// 退出码（5.5，暂定）：0 用户主动结束，1 配置或参数错误，2 凭证问题，
// 3 实例不可达，4 会话异常结束。
package cli

import (
	"fmt"
	"os"
	"time"

	"ssm-tunnel/internal/auth"
	"ssm-tunnel/internal/paths"
	"ssm-tunnel/internal/state"
)

// 退出码常量，见设计文档 5.5。
const (
	ExitOK          = 0 // 用户主动结束
	ExitUsage       = 1 // 配置或参数错误
	ExitCredentials = 2 // 凭证问题
	ExitUnreachable = 3 // 实例不可达
	ExitSession     = 4 // 会话异常结束
)

// 命令集见设计文档 5.5。每个命令的实现放在本包的独立文件里（login.go、up.go……）。
var commands = map[string]func(args []string) (int, error){
	"login":   cmdLogin,   // 4.2
	"logout":  cmdLogout,  // 4.2
	"ls":      cmdLs,      // 5.5
	"scan":    cmdScan,    // 4.3，--apply 才写入配置
	"up":      cmdUp,      // 4.5，前台建立隧道
	"info":    cmdInfo,    // 4.10.1，不含 RDP 密码
	"key":     cmdKey,     // 4.6，show / rotate（用户自己的密钥）
	"hostkey": cmdHostkey, // 4.6，forget <name> | --all | --stale（known_hosts 记录）
	"rdp":     cmdRDP,     // 4.11，forget：删实例上的 ssmt-* 账号
	"config":  cmdConfig,  // 5.5，path / reload / check
	"doctor":  cmdDoctor,  // 4.9 启动自检
	"serve":   cmdServe,   // 5.4，--stdio，给界面用，不面向用户
}

// Run 解析参数并分发到对应命令，返回进程退出码。
func Run(args []string) (int, error) {
	if len(args) == 0 {
		usage()
		return ExitUsage, nil
	}
	cmd, ok := commands[args[0]]
	if !ok {
		usage()
		return ExitUsage, fmt.Errorf("未知命令 %q", args[0])
	}
	if args[0] != "serve" {
		noteAWSFiles()
	}
	return cmd(args[1:])
}

// noteAWSFiles 记下命令行实际用的 AWS 配置文件（只在设了 AWS_CONFIG_FILE / AWS_SHARED_CREDENTIALS_FILE 时），
// 供界面版自检比对。内容没变就不写状态文件。
func noteAWSFiles() {
	stateDir, err := paths.StateDir()
	if err != nil {
		return
	}
	st, _ := state.Load(stateDir)
	var want *state.AWSFiles
	if os.Getenv("AWS_CONFIG_FILE") != "" || os.Getenv("AWS_SHARED_CREDENTIALS_FILE") != "" {
		if f, err := auth.DefaultFiles(); err == nil {
			want = &state.AWSFiles{Config: f.Config, Credentials: f.Credentials}
		}
	}
	cur := st.CLIAWSFiles
	switch {
	case want == nil && cur == nil:
		return
	case want != nil && cur != nil && want.Config == cur.Config && want.Credentials == cur.Credentials:
		return
	}
	if want != nil {
		want.SeenAt = time.Now().UTC()
	}
	st.CLIAWSFiles = want
	st.Save(stateDir)
}

func notImplemented(name string) func([]string) (int, error) {
	return func([]string) (int, error) {
		return ExitUsage, fmt.Errorf("`ssmt %s` 尚未实现", name)
	}
}

func usage() {
	fmt.Println(`用法：ssmt <命令> [参数]

命令（见设计文档 5.5）：
  login [<profile>] / logout <profile>   登录、注销；不带参数列出所有 profile
  ls [--json]                            列出所有隧道及状态
  scan <profile> [--all-regions] [--apply]  扫描实例；--apply 才写入配置
  up <name> [--no-idle-timeout] [--force] 前台建立隧道并转发，Ctrl-C 退出
  info <name> [--json]                   输出连接信息（不含 RDP 密码）
  key show|rotate                        app 管理的 SSH 密钥
  hostkey forget <name>|--all|--stale    清除 known_hosts 里的主机密钥记录
  rdp forget <name> [--yes]              删除实例上 app 创建的 ssmt-* 账号
  config path|reload|check               配置文件操作
  doctor                                 启动自检
  serve --stdio                          界面用的 JSON-RPC 服务`)
}
