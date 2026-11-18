package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/ssm"

	"ssm-tunnel/internal/auth"
	"ssm-tunnel/internal/config"
	"ssm-tunnel/internal/paths"
	"ssm-tunnel/internal/plugin"
	"ssm-tunnel/internal/rdp"
	"ssm-tunnel/internal/state"
	"ssm-tunnel/internal/tunnel"
)

const scrambleTimeout = 30 * time.Second

// rdpPlan 是一条隧道这次连接要做的凭据下发。nil 表示不做。
type rdpPlan struct {
	user      string
	groups    []string
	run       rdp.Runner
	scramble  bool
	deniedKey string
}

func rdpDeniedKey(profile string) string { return "rdp/" + profile }

// prepareRDP 决定这次连接是否下发凭据，并在需要时向用户确认（4.11）。
func prepareRDP(t *config.Tunnel, id *auth.Identity, st *state.State, stateDir string, run rdp.Runner, force bool) *rdpPlan {
	if t.RDP == nil {
		return nil
	}
	if _, denied := st.AccessDenied[rdpDeniedKey(t.Profile)]; denied && !force {
		fmt.Fprintf(os.Stderr, "注意：此账号未授权 RDP 凭据下发（之前返回过 AccessDenied），这次跳过；权限已授予的话加 --force 重试\n")
		return nil
	}
	user := t.RDP.OSUser
	if user == "" {
		u, err := rdp.DeriveUser(id.SessionName)
		if err != nil {
			fmt.Fprintln(os.Stderr, "注意：", err, "——这次不下发凭据")
			return nil
		}
		user = u
	}
	tid := t.ID().String()
	if st.RDPNeedsConfirm(tid, user, t.RDP.Groups) {
		fmt.Printf(`
即将修改实例上的账号（RDP 凭据下发，见设计文档 4.11）：
  profile   %s（%s）
  实例      %s（%s）
  账号      %s（不存在就创建，存在就重置密码）
  加入的组  %s
注意：已加入域的实例不要开这项，授予的本地权限可能覆盖域里更严格的设置；域控制器上直接不要用。
`, t.Profile, id.Account, t.Target, t.Region, user, strings.Join(t.RDP.Groups, "、"))
		ok, err := confirm("确认？[y/N] ")
		if err != nil || !ok {
			if err != nil {
				fmt.Fprintln(os.Stderr, "注意：", err)
			}
			fmt.Println("这次不下发凭据，隧道照常建立")
			return nil
		}
		st.ConfirmRDP(tid, user, t.RDP.Groups)
		st.Save(stateDir)
	}
	return &rdpPlan{user: user, groups: t.RDP.Groups, run: run, scramble: t.RDP.ScrambleOnDisconnect,
		deniedKey: rdpDeniedKey(t.Profile)}
}

func (p *rdpPlan) provision(ctx context.Context, stateDir string) {
	pw, err := rdp.Provision(ctx, p.run, p.user, p.groups)
	if err != nil {
		p.noteDenied(err, stateDir)
		// 降级而不是阻断：隧道照常可用（4.11）。
		fmt.Fprintf(os.Stderr, "%s  RDP 凭据下发失败，隧道仍可用：%v\n", time.Now().Format("15:04:05"), err)
		return
	}
	// 日志里只记"在 T 时刻为账号 X 设置了密码"，不记密码本身；CLI 阶段密码只在前台输出里出现一次。
	fmt.Printf("%s  已为 %s 设置新密码\n", time.Now().Format("15:04:05"), p.user)
	fmt.Printf("  RDP 用户名  %s\n  RDP 密码    %s\n", p.user, pw)
	if p.scramble {
		fmt.Println("  断开时密码会自动失效；不要让 RDP 客户端记住它")
	}
}

func (p *rdpPlan) noteDenied(err error, stateDir string) {
	if tunnel.Classify(err) != tunnel.ReasonAccessDenied {
		return
	}
	st, _ := state.Load(stateDir)
	if st.AccessDenied == nil {
		st.AccessDenied = map[string]time.Time{}
	}
	st.AccessDenied[p.deniedKey] = time.Now().UTC()
	st.Save(stateDir)
}

// finish 在断开时让刚显示过的密码失效。崩溃、强杀、凭证过期时会跳过，下次连接会轮换掉（4.11）。
func (p *rdpPlan) finish() {
	if !p.scramble {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), scrambleTimeout)
	defer cancel()
	fmt.Println("正在让 RDP 密码失效…")
	if err := rdp.Scramble(ctx, p.run, p.user, p.groups); err != nil {
		fmt.Fprintln(os.Stderr, "注意：没能让 RDP 密码失效（下次连接时会轮换掉）：", err)
	}
}

func cmdRDP(args []string) (int, error) {
	if len(args) < 2 || args[0] != "forget" {
		return ExitUsage, errors.New("用法：ssmt rdp forget <name> [--yes]")
	}
	name, yes := "", false
	for _, a := range args[1:] {
		switch {
		case a == "--yes" || a == "-y":
			yes = true
		case name == "" && !strings.HasPrefix(a, "-"):
			name = a
		default:
			return ExitUsage, fmt.Errorf("无法识别的参数 %q", a)
		}
	}
	cfg, err := loadConfig()
	if err != nil {
		return ExitUsage, err
	}
	t, ok := cfg.TunnelByName(name)
	if !ok {
		return ExitUsage, fmt.Errorf("配置里没有名为 %q 的隧道", name)
	}
	if t.RemotePort != 3389 && t.RDP == nil {
		return ExitUsage, fmt.Errorf("%s 不是 Windows 隧道", name)
	}
	pluginPath, err := plugin.Find()
	if err != nil {
		return ExitUsage, err
	}
	ctx := context.Background()
	awsCfg, err := auth.LoadConfig(ctx, t.Profile, t.Region)
	if err != nil {
		return ExitCredentials, err
	}
	run := rdp.SessionRunner(ssm.NewFromConfig(awsCfg), pluginPath, t.Profile, t.Region, t.Target, t.Name)
	users, err := rdp.List(ctx, run)
	if err != nil {
		return exitFor(tunnel.Classify(err)), fmt.Errorf("列出实例上的 ssmt- 账号失败：%w", err)
	}
	if len(users) == 0 {
		fmt.Printf("%s 上没有 ssmt- 账号\n", t.Target)
		return ExitOK, nil
	}
	fmt.Printf("将删除 %s 上的以下账号（只删 ssmt- 前缀的账号）：\n", t.Target)
	for _, u := range users {
		fmt.Println("  " + u)
	}
	// 删除账号是破坏性操作，每次都要确认（4.11）。
	if !yes {
		ok, err := confirm("确认删除？[y/N] ")
		if err != nil {
			return ExitUsage, err
		}
		if !ok {
			fmt.Println("已取消")
			return ExitOK, nil
		}
	}
	deleted, err := rdp.Delete(ctx, run, users)
	if err != nil {
		return ExitSession, err
	}
	fmt.Printf("已删除 %d 个账号\n", len(deleted))
	stateDir, _ := paths.StateDir()
	st, _ := state.Load(stateDir)
	delete(st.RDPConfirmed, t.ID().String())
	st.Save(stateDir)
	return ExitOK, nil
}
