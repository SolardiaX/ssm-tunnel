// SSM Tunnel 的 Wails v3 原型：原生托盘菜单放高频操作，复杂界面放一个普通窗口。
// core 仍是独立进程 `ssmt serve --stdio`，界面只是 JSON-RPC 客户端（和 Swift 版相同的边界）。
package main

import (
	"crypto/rand"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/icons"
)

var trayIcon = icons.SystrayMacTemplate

var windowClosing = events.Common.WindowClosing

//go:embed frontend
var frontend embed.FS

type App struct {
	log    *slog.Logger
	app    *application.App
	core   *Core
	tray   *application.SystemTray
	window *application.WebviewWindow

	mu       sync.Mutex
	snap     *snapshot
	stateRaw json.RawMessage
	pending  bool // 有一次状态刷新已经排上了，合并掉中间的通知

	selfTest bool
}

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	a := &App{log: log, core: &Core{log: log.With("c", "core")}, selfTest: os.Getenv("SSMT_PROTO_SELFTEST") != ""}
	if a.selfTest {
		allowedMethods["main.UIService.Report"] = true
	}

	assets, _ := fs.Sub(frontend, "frontend")
	a.app = application.New(application.Options{
		Name:        "SSM Tunnel",
		Description: "SSM 端口转发",
		Services:    []application.Service{application.NewService(&UIService{a: a})},
		Assets: application.AssetOptions{
			Handler:    application.BundledAssetFileServer(assets),
			Middleware: guard(log.With("c", "guard")),
		},
		Mac: application.MacOptions{
			ActivationPolicy: application.ActivationPolicyAccessory,
		},
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID:      "io.github.solardiax.ssm-tunnel.wails",
			EncryptionKey: singleInstanceKey(),
		},
		OnShutdown: func() { a.core.Stop(45 * time.Second) },
	})

	a.tray = a.app.SystemTray.New()
	a.tray.SetTemplateIcon(trayIcon)
	a.tray.SetTooltip("SSM Tunnel")
	a.tray.SetMenu(a.buildMenu())

	url := "/"
	if a.selfTest {
		url = "/?selftest=1"
		if n := os.Getenv("SSMT_PROTO_CONNECT"); n != "" {
			url += "&connect=" + n
		}
	}
	a.window = a.app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:   "main",
		Title:  "SSM Tunnel",
		Width:  760,
		Height: 520,
		Hidden: !a.selfTest && os.Getenv("SSMT_PROTO_SHOW") == "",
		URL:    url,
	})
	// 关窗口只是隐藏；退出走菜单里的"退出"。
	a.window.RegisterHook(windowClosing, func(e *application.WindowEvent) {
		a.window.Hide()
		e.Cancel()
	})

	a.core.OnNotify = a.coreNotify
	a.core.OnRequest = a.coreRequest
	a.core.OnExit = func(err error) { a.log.Warn("core 退出", "err", err) }
	home, _ := os.UserHomeDir()
	if err := a.core.Start(filepath.Join(home, "Library", "Logs", "ssm-tunnel")); err != nil {
		a.log.Error("启动 core 失败", "err", err)
	} else {
		go a.hello()
	}

	if err := a.app.Run(); err != nil {
		a.log.Error("退出", "err", err)
		os.Exit(1)
	}
}

func (a *App) hello() {
	res, err := a.core.Call("hello", map[string]any{"protocol": ProtocolVersion, "client": "SSM Tunnel (Wails)"}, 10*time.Second)
	if err != nil {
		a.log.Error("hello 失败", "err", err)
		return
	}
	a.log.Info("hello", "result", string(res))
	a.refresh()
	// 菜单关着的时候也定时刷新（剩余时间等）；Wails 在菜单打开期间会把更新推迟到关闭后（#4719）。
	every := 30 * time.Second
	if a.selfTest {
		every = 2 * time.Second // 自检要验证前端能收到 Go 推送的事件
	}
	for range time.Tick(every) {
		a.refresh()
	}
}

// refresh 拉取快照，重建托盘菜单并推给窗口。并发到达的多次通知合并成一次。
func (a *App) refresh() {
	a.mu.Lock()
	if a.pending {
		a.mu.Unlock()
		return
	}
	a.pending = true
	a.mu.Unlock()
	time.Sleep(100 * time.Millisecond) // 合并同一批状态变化
	a.mu.Lock()
	a.pending = false
	a.mu.Unlock()

	raw, err := a.core.Call("state.get", nil, 10*time.Second)
	if err != nil {
		a.log.Error("state.get 失败", "err", err)
		return
	}
	var sr stateResult
	if err := json.Unmarshal(raw, &sr); err != nil {
		a.log.Error("解析快照失败", "err", err)
		return
	}
	a.mu.Lock()
	a.snap, a.stateRaw = &sr.State, raw
	a.mu.Unlock()
	a.tray.SetMenu(a.buildMenu())
	a.app.Event.Emit("state", raw)
}

func (a *App) coreNotify(method string, params json.RawMessage) {
	switch method {
	case "state.changed", "notify":
		go a.refresh()
	}
	if method == "notify" {
		var n struct{ Level, Tunnel, Text string }
		json.Unmarshal(params, &n)
		a.log.Info("core 通知", "level", n.Level, "tunnel", n.Tunnel, "text", n.Text)
	}
}

// coreRequest 处理 core 发来的 confirm.request：在 Go 侧弹原生对话框，不经过网页（第 7 节第 12 条）。
func (a *App) coreRequest(method string, params json.RawMessage) (any, error) {
	if method != "confirm.request" {
		return nil, fmt.Errorf("不支持 %s", method)
	}
	var c struct{ Title, Body string }
	json.Unmarshal(params, &c)
	return map[string]bool{"ok": a.confirm(c.Title, c.Body, "确认")}, nil
}

func (a *App) confirm(title, body, ok string) bool {
	ch := make(chan bool, 1)
	d := a.app.Dialog.Question().SetTitle(title).SetMessage(body)
	d.AddButton(ok).OnClick(func() { ch <- true })
	d.AddButton("取消").SetAsDefault().SetAsCancel().OnClick(func() { ch <- false })
	d.Show()
	return <-ch
}

func (a *App) inform(title, body string) {
	a.app.Dialog.Info().SetTitle(title).SetMessage(body).Show()
}

func (a *App) showWindow() {
	a.window.Show()
	a.window.Focus()
}

// singleInstanceKey：macOS 上单实例的数据经 NSDistributedNotificationCenter 传递，本机任何进程都能发，
// 所以要设加密密钥。原型里每台机器随机生成一次、存在用户目录下。
func singleInstanceKey() [32]byte {
	var k [32]byte
	home, _ := os.UserHomeDir()
	p := filepath.Join(home, "Library", "Application Support", "ssm-tunnel", "wails-instance.key")
	if b, err := os.ReadFile(p); err == nil && len(b) == 32 {
		copy(k[:], b)
		return k
	}
	rand.Read(k[:])
	os.MkdirAll(filepath.Dir(p), 0o700)
	os.WriteFile(p, k[:], 0o600)
	return k
}
