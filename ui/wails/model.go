package main

import "encoding/json"

// 只解出菜单需要的字段；完整的快照原样转给前端（docs/rpc-protocol.md 的 Snapshot）。

type stateResult struct {
	State     snapshot        `json:"state"`
	SelfCheck json.RawMessage `json:"selfCheck"`
}

type snapshot struct {
	Accounts  []account `json:"accounts"`
	Tunnels   []tunnel  `json:"tunnels"`
	Groups    []group   `json:"groups"`
	AutoLogin bool      `json:"autoLogin"`
	Config    struct {
		Error string `json:"error"`
	} `json:"config"`
}

type account struct {
	Profile   string `json:"profile"`
	Kind      string `json:"kind"`
	Allowed   bool   `json:"allowed"`
	Reason    string `json:"reason"`
	LoggedIn  bool   `json:"loggedIn"`
	AccountID string `json:"accountId"`
	ExpiresIn string `json:"expiresIn"`
	InConfig  bool   `json:"inConfig"`
}

type tunnel struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	State     string `json:"state"`
	Active    int    `json:"active"`
	LocalPort int    `json:"localPort"`
	Instance  *struct {
		Gone bool `json:"gone"`
	} `json:"instance"`
}

type group struct {
	Profile string   `json:"profile"`
	Region  string   `json:"region"`
	Tunnels []string `json:"tunnels"`
}

func (t tunnel) running() bool {
	return t.State == "connected" || t.State == "connecting" || t.State == "retrying"
}

func stateText(t tunnel) string {
	switch t.State {
	case "connected":
		if t.Active > 0 {
			return itoa(t.Active) + " 个连接"
		}
		return "已连接"
	case "connecting":
		return "连接中…"
	case "retrying":
		return "重试中…"
	case "idle":
		return "已空闲断开"
	case "server_idle":
		return "服务端空闲断开"
	case "error":
		return "出错"
	case "no_access":
		return "无权连接"
	}
	return ""
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}
