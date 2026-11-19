package main

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// buildMenu 生成原生托盘菜单（设计文档 4.4）：按账号分组，只放高频操作；
// 实例发现、详情、设置这些复杂界面放在窗口里。
func (a *App) buildMenu() *application.Menu {
	a.mu.Lock()
	snap := a.snap
	a.mu.Unlock()
	m := a.app.NewMenu()
	if snap == nil {
		m.Add("正在启动…").SetEnabled(false)
		m.AddSeparator()
		m.Add("退出").OnClick(func(*application.Context) { a.app.Quit() })
		return m
	}
	if snap.Config.Error != "" {
		m.Add("⚠ 配置有错误，仍使用上一份配置").SetEnabled(false)
		m.AddSeparator()
	}
	byID := map[string]tunnel{}
	for _, t := range snap.Tunnels {
		byID[t.ID] = t
	}
	first := true
	for _, acct := range snap.Accounts {
		if !acct.InConfig {
			continue
		}
		if !first {
			m.AddSeparator()
		}
		first = false
		status := "未登录"
		if acct.LoggedIn {
			status = acct.ExpiresIn
			if status == "" {
				status = "已登录"
			}
		}
		profile := acct.Profile
		sub := m.AddSubmenu(acct.Profile + "    " + acct.AccountID + "    " + status)
		if acct.LoggedIn {
			sub.Add("重新登录").OnClick(func(*application.Context) { go a.login(profile, true) })
		} else {
			sub.Add("登录…").OnClick(func(*application.Context) { go a.login(profile, false) })
		}
		for _, g := range snap.Groups {
			if g.Profile != acct.Profile {
				continue
			}
			for _, id := range g.Tunnels {
				t, ok := byID[id]
				if !ok {
					continue
				}
				label := "    " + t.Name
				if t.LocalPort > 0 {
					label += "    :" + itoa(t.LocalPort)
				}
				if s := stateText(t); s != "" {
					label += "    " + s
				}
				item := m.Add(label)
				id := t.ID
				switch {
				case t.running():
					item.SetChecked(t.State == "connected")
					item.OnClick(func(*application.Context) { go a.callQuiet("tunnel.disconnect", map[string]any{"id": id}) })
				case t.Instance != nil && t.Instance.Gone:
					item.SetLabel(label + "    实例已不存在").SetEnabled(false)
				default:
					item.OnClick(func(*application.Context) { go a.callQuiet("tunnel.connect", map[string]any{"id": id, "force": false}) })
				}
			}
		}
	}
	if os.Getenv("SSMT_PROTO_DUMP") != "" {
		dumpMenu(m)
	}
	m.AddSeparator()
	m.Add("打开 SSM Tunnel…").OnClick(func(*application.Context) { a.showWindow() })
	m.Add("全部断开").OnClick(func(*application.Context) { go a.callQuiet("tunnel.disconnectAll", nil) })
	m.AddSeparator()
	m.Add("退出").SetAccelerator("CmdOrCtrl+Q").OnClick(func(*application.Context) { a.app.Quit() })
	return m
}

func (a *App) callQuiet(method string, params any) {
	if _, err := a.core.Call(method, params, 2*time.Minute); err != nil {
		a.inform("操作失败", err.Error())
	}
}

func (a *App) login(profile string, force bool) {
	if _, err := a.core.Call("profile.login", map[string]any{"profile": profile, "force": force}, 0); err != nil {
		a.inform(profile+" 登录失败", err.Error())
	}
	a.refresh()
}

// dumpMenu 把菜单结构打到 stderr，给原型自检用（托盘图标可能被刘海挡住，没法截图）。
func dumpMenu(m *application.Menu) {
	var b strings.Builder
	for i := 0; m.ItemAt(i) != nil; i++ {
		it := m.ItemAt(i)
		mark := ""
		if it.Checked() {
			mark = "  ☑"
		}
		if !it.Enabled() {
			mark += "  (灰)"
		}
		fmt.Fprintf(&b, "  %s%s\n", it.Label(), mark)
	}
	fmt.Fprint(os.Stderr, "== 托盘菜单\n"+b.String())
}
