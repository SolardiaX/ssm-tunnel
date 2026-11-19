// Package core 是隧道连接流程的唯一实现（设计文档 4.5、5.2）。ssmt up 和 ssmt serve 都用它：
// 前者把事件打印到终端，后者把事件转成 JSON-RPC 通知。core **从不写 stdout**——
// serve 模式下 stdout 就是 RPC 通道。
package core

import (
	"context"
	"sync"

	"ssm-tunnel/internal/auth"
)

// Level 是事件的级别。
type Level int

const (
	Info Level = iota
	Warn
	Error
)

// Event 是 core 发出的事件。
type Event struct {
	Tunnel string // 隧道名；全局事件为空
	Level  Level
	Text   string
	// Status 不为 nil 时表示隧道状态有变化。
	Status *TunnelStatus
	// Notify 为 true 表示值得发一条系统通知（出错、凭证过期、推送失败等，4.4）。
	Notify bool
	// Action 是通知里建议的操作按钮，比如 "force-connect"（仍然尝试连接）、"login"、"edit-config"。
	Action string
	// AccountsChanged 表示账号的登录状态变了，界面应重新拉取快照。
	AccountsChanged bool
}

// TunnelStatus 是一条隧道对外可见的状态。**不含任何凭证或密码**（5.4）。
type TunnelStatus struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	State      string `json:"state"` // disconnected / connecting / connected / retrying / idle / server_idle / error / no_access
	Active     int    `json:"active"`
	LocalPort  int    `json:"localPort"`
	PluginPort int    `json:"pluginPort,omitempty"`
	Reason     string `json:"reason,omitempty"`
	LastError  string `json:"lastError,omitempty"`
	RDPUser    string `json:"rdpUser,omitempty"`
	RDPReady   bool   `json:"rdpReady,omitempty"`
	// LastKeyPush 是最近一次推送公钥的时间（RFC 3339），菜单"详情"里显示（4.4）。
	LastKeyPush string `json:"lastKeyPush,omitempty"`
	// Instance 是实例的状态（离线、未注册、已不存在、旧版 agent），没查过时为 nil。
	Instance *InstanceInfo `json:"instance,omitempty"`
}

// Confirmation 是需要用户确认的操作（4.4 第 12 条：会修改实例的操作要确认）。
type Confirmation struct {
	Title string `json:"title"`
	Body  string `json:"body"`
}

// Hooks 是 core 和界面之间的回调。
type Hooks struct {
	Emit func(Event)
	// Confirm 向用户确认；nil 视为拒绝。
	Confirm func(ctx context.Context, c Confirmation) bool
	// ShowSecret 只给 CLI 用：把 RDP 密码直接显示在终端（4.11）。为 nil 时密码只留在 core 的内存里，
	// 由 core 自己写剪贴板（tunnel.copySecret），绝不经过 RPC。
	ShowSecret func(tunnel, user, password string)
	// OnIdentity 在凭证验证成功时调用，让 Manager 更新账号的登录状态（菜单里显示账号 ID 和剩余时间）。
	OnIdentity func(profile string, id *auth.Identity)
}

func (h Hooks) emit(e Event) {
	if h.Emit != nil {
		h.Emit(e)
	}
}

// Secrets 是内存里的 RDP 密码，按隧道标识存放。隧道断开时立即清除（4.11）。
type Secrets struct {
	mu sync.Mutex
	m  map[string]secret
}

type secret struct{ user, password string }

func (s *Secrets) put(id, user, pw string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m == nil {
		s.m = map[string]secret{}
	}
	s.m[id] = secret{user, pw}
}

func (s *Secrets) clear(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, id)
}

// Get 返回隧道的 RDP 账号和密码。只供 core 内部写剪贴板用。
func (s *Secrets) Get(id string) (user, password string, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.m[id]
	return v.user, v.password, ok
}
