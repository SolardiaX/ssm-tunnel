package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"ssm-tunnel/internal/auth"
	"ssm-tunnel/internal/core"
	"ssm-tunnel/internal/paths"
	"ssm-tunnel/internal/plugin"
	"ssm-tunnel/internal/sshconfig"
	"ssm-tunnel/internal/state"
	"ssm-tunnel/internal/tunnel"
)

type checker struct{ failed, warned int }

func (c *checker) ok(format string, a ...any) { fmt.Printf("  ✓ "+format+"\n", a...) }
func (c *checker) warn(format string, a ...any) {
	c.warned++
	fmt.Printf("  ! "+format+"\n", a...)
}
func (c *checker) fail(format string, a ...any) {
	c.failed++
	fmt.Printf("  ✗ "+format+"\n", a...)
}

// cmdDoctor 是启动自检（4.9）：只读检查，不改任何文件。
func cmdDoctor(args []string) (int, error) {
	if len(args) != 0 {
		return ExitUsage, errors.New("用法：ssmt doctor")
	}
	c := &checker{}
	ctx := context.Background()

	fmt.Println("本地依赖")
	if p, err := plugin.Find(); err != nil {
		c.fail("%v", err)
	} else if v, err := plugin.Version(ctx, p); err != nil {
		c.fail("%s：%v", p, err)
	} else if v != plugin.TestedVersion {
		c.warn("%s 版本 %s，直接启动的参数格式只在 %s 上验证过", p, v, plugin.TestedVersion)
	} else {
		c.ok("%s %s", p, v)
	}
	if os.Getenv("AWS_ACCESS_KEY_ID") != "" {
		c.fail("环境变量里设置了 AWS_ACCESS_KEY_ID，ssmt 会拒绝运行；请 unset")
	}
	for _, env := range []string{"AWS_CONFIG_FILE", "AWS_SHARED_CREDENTIALS_FILE"} {
		if v := os.Getenv(env); v != "" {
			c.warn("设置了 %s=%s：从 Finder 或登录项启动的界面版不继承这个变量，读的是默认路径，两边看到的 profile 可能不一样", env, v)
		}
	}

	fmt.Println("AWS profile")
	files, _ := auth.DefaultFiles()
	profiles, err := auth.LoadProfiles(files)
	hasSSO := false
	if err != nil {
		c.fail("读取 %s：%v", files.Config, err)
	}
	for _, p := range profiles {
		if p.Kind == auth.KindSSO && p.Allowed {
			hasSSO = true
		}
	}
	usable := 0
	for _, p := range profiles {
		if p.Allowed {
			usable++
		}
	}
	if usable == 0 {
		c.fail("%s 里没有可用的 profile（SSO、credential_process，或以它们为源的 AssumeRole）", files.Config)
	} else {
		c.ok("%d 个可用的 profile（ssmt login 查看详情）", usable)
	}
	if hasSSO {
		out, err := exec.CommandContext(ctx, "aws", "--version").CombinedOutput()
		switch {
		case err != nil:
			c.fail("找不到 aws CLI：SSO 登录需要 AWS CLI v2")
		case !strings.Contains(string(out), "aws-cli/2."):
			c.fail("aws CLI 不是 v2：%s", strings.TrimSpace(string(out)))
		default:
			c.ok("%s", strings.Fields(string(out))[0])
		}
	}

	fmt.Println("配置")
	cfgPath, _ := paths.ConfigFile()
	cfg, err := loadConfig()
	switch {
	case errors.Is(err, fs.ErrNotExist):
		c.warn("配置文件 %s 不存在；可以用 ssmt scan <profile> --apply 生成", cfgPath)
	case err != nil:
		c.fail("%v", err)
	default:
		c.ok("%s：%d 条隧道", cfgPath, len(cfg.Tunnels()))
	}

	stateDir, _ := paths.StateDir()
	if cfg != nil {
		for _, r := range tunnelRows(cfg, stateDir) {
			t, _ := cfg.TunnelByName(r.Name)
			if r.Status == "connected" {
				continue // 端口被自己的 ssmt up 占着
			}
			if !tunnel.PortFree(t.LocalPort) {
				c.fail("%s 的本地端口 %d 被别的进程占用（127.0.0.1 或 ::1）；同一台机器上多个用户都用默认 port_base 时会这样", t.Name, t.LocalPort)
			}
			if t.SSH != nil && t.SSH.OSUser == "" {
				c.warn("%s 没有配置 ssh.os_user", t.Name)
			}
		}
	}

	fmt.Println("SSH")
	if store, err := core.KeyStore(); err == nil {
		if k, err := store.Load(); err == nil {
			c.ok("app 管理的密钥 %s（%s）", paths.ManagedKeyDisplay, k.Fingerprint)
		} else if errors.Is(err, fs.ErrNotExist) {
			c.ok("还没有 app 管理的密钥（第一次 ssmt up SSH 隧道时自动生成）")
		} else {
			c.fail("%v", err)
		}
	}
	checkInclude(c)

	if st, err := state.Load(stateDir); err != nil {
		c.warn("状态文件损坏，按空状态处理：%v", err)
	} else if len(st.AccessDenied) > 0 {
		fmt.Println("记住的 AccessDenied")
		keys := make([]string, 0, len(st.AccessDenied))
		for k := range st.AccessDenied {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			c.warn("%s（%s）", k, st.AccessDenied[k].Local().Format(time.DateTime))
		}
	}

	fmt.Printf("\n%d 个错误，%d 个提醒\n", c.failed, c.warned)
	if c.failed > 0 {
		return ExitUsage, nil
	}
	return ExitOK, nil
}

// checkInclude 检查 ~/.ssh/config 是否 Include 了生成的片段，并且放在第一个 Host 块之前（4.10.2）。
func checkInclude(c *checker) {
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	f, err := os.Open(filepath.Join(home, ".ssh", "config"))
	if err != nil {
		c.warn("没有 ~/.ssh/config；要用 ssh <别名> 连接，在里面加一行：%s", sshconfig.IncludeLine)
		return
	}
	defer f.Close()
	sawHost := false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) == 0 || strings.HasPrefix(fields[0], "#") {
			continue
		}
		switch strings.ToLower(fields[0]) {
		case "host", "match":
			sawHost = true
		case "include":
			for _, arg := range fields[1:] {
				if strings.Contains(arg, "ssm-tunnel/ssh_config") {
					if sawHost {
						c.warn("~/.ssh/config 里的 Include 在某个 Host 块之后，会被那个块吞掉；请移到文件开头")
					} else {
						c.ok("~/.ssh/config 已 Include 生成的 ssh_config")
					}
					return
				}
			}
		}
	}
	c.warn("~/.ssh/config 没有 Include 生成的片段；要用 ssh <别名> 连接，在文件开头加一行：%s", sshconfig.IncludeLine)
}
