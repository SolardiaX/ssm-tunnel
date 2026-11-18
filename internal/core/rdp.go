package core

import (
	"context"
	"fmt"
	"strings"
	"time"

	"ssm-tunnel/internal/auth"
	"ssm-tunnel/internal/config"
	"ssm-tunnel/internal/rdp"
	"ssm-tunnel/internal/state"
	"ssm-tunnel/internal/tunnel"
)

const scrambleTimeout = 30 * time.Second

// RDPDeniedKey 是状态文件里记住"此账号未授权 RDP 凭据下发"的键（第 6 节、9.5）。
func RDPDeniedKey(profile string) string { return "rdp/" + profile }

type rdpPlan struct {
	tunnel   string
	user     string
	groups   []string
	run      rdp.Runner
	scramble bool
	profile  string
}

// prepareRDP 决定这次连接是否下发凭据，并在需要时向用户确认（4.11）。
func prepareRDP(ctx context.Context, t *config.Tunnel, id *auth.Identity, st *state.State, stateDir string, run rdp.Runner, force bool, h Hooks) *rdpPlan {
	if t.RDP == nil {
		return nil
	}
	warn := func(format string, a ...any) {
		h.emit(Event{Tunnel: t.Name, Level: Warn, Text: fmt.Sprintf(format, a...)})
	}
	if _, denied := st.AccessDenied[RDPDeniedKey(t.Profile)]; denied && !force {
		warn("此账号未授权 RDP 凭据下发（之前返回过 AccessDenied），这次跳过")
		return nil
	}
	user := t.RDP.OSUser
	if user == "" {
		u, err := rdp.DeriveUser(id.SessionName)
		if err != nil {
			warn("%v——这次不下发凭据", err)
			return nil
		}
		user = u
	}
	tid := t.ID().String()
	// 第一次为某条隧道启用时确认一次；之后不再弹窗，免得把用户训练成无脑点确定。
	// 改了账号名或组要重新确认（4.11）。
	if st.RDPNeedsConfirm(tid, user, t.RDP.Groups) {
		c := Confirmation{
			Title: "RDP 凭据下发：将修改实例上的账号",
			Body: fmt.Sprintf("profile   %s（%s）\n实例      %s（%s）\n账号      %s（不存在就创建，存在就重置密码）\n加入的组  %s\n\n"+
				"已加入域的实例不要开这项：授予的本地权限可能覆盖域里更严格的设置；域控制器上直接不要用。",
				t.Profile, id.Account, t.Target, t.Region, user, strings.Join(t.RDP.Groups, "、")),
		}
		if h.Confirm == nil || !h.Confirm(ctx, c) {
			warn("没有确认 RDP 凭据下发，这次不下发，隧道照常建立")
			return nil
		}
		st.ConfirmRDP(tid, user, t.RDP.Groups)
		st.Save(stateDir)
	}
	return &rdpPlan{tunnel: t.Name, user: user, groups: t.RDP.Groups, run: run,
		scramble: t.RDP.ScrambleOnDisconnect, profile: t.Profile}
}

func (p *rdpPlan) provision(ctx context.Context, env *Env, tid string, h Hooks, publish func(func(*TunnelStatus))) {
	pw, err := rdp.Provision(ctx, p.run, p.user, p.groups)
	if err != nil {
		if tunnel.Classify(err) == tunnel.ReasonAccessDenied {
			st, _ := state.Load(env.StateDir)
			if st.AccessDenied == nil {
				st.AccessDenied = map[string]time.Time{}
			}
			st.AccessDenied[RDPDeniedKey(p.profile)] = time.Now().UTC()
			st.Save(env.StateDir)
		}
		// 降级而不是阻断：隧道照常可用（4.11）。
		h.emit(Event{Tunnel: p.tunnel, Level: Warn, Notify: true, Text: "RDP 凭据下发失败，隧道仍可用：" + err.Error()})
		return
	}
	// 日志只记"为账号 X 设置了密码"，不记密码本身。
	env.Secrets.put(tid, p.user, pw)
	publish(func(s *TunnelStatus) { s.RDPUser, s.RDPReady = p.user, true })
	h.emit(Event{Tunnel: p.tunnel, Notify: true, Text: "已为 " + p.user + " 设置新密码"})
	if h.ShowSecret != nil {
		h.ShowSecret(p.tunnel, p.user, pw)
	}
}

// finish 在断开时让刚显示过的密码失效。崩溃、强杀、凭证过期时会跳过，下次连接会轮换掉（4.11）。
func (p *rdpPlan) finish(h Hooks) {
	if !p.scramble {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), scrambleTimeout)
	defer cancel()
	h.emit(Event{Tunnel: p.tunnel, Text: "正在让 RDP 密码失效…"})
	if err := rdp.Scramble(ctx, p.run, p.user, p.groups); err != nil {
		// 凭证过期发不出那次会话时只记日志，不弹错误。
		h.emit(Event{Tunnel: p.tunnel, Level: Warn, Text: "没能让 RDP 密码失效（下次连接时会轮换掉）：" + err.Error()})
	}
}
