package main

import (
	"encoding/json"
	"strings"
	"time"
)

// UIService 是前端唯一能调用的服务。**这个类型上的每个导出方法都对网页开放**（Wails 没有调用限制），
// guard.go 的 allowedMethods 再做一层白名单。不要在这里加任何返回凭证、密码的方法；
// 会修改实例的操作必须在 Go 侧弹原生确认框，不能依赖网页里的确认。
type UIService struct{ a *App }

// State 返回 core 的快照（state.get 的原始结果）。
func (s *UIService) State() (json.RawMessage, error) {
	return s.a.core.Call("state.get", nil, 10*time.Second)
}

func (s *UIService) Connect(id string) error {
	_, err := s.a.core.Call("tunnel.connect", map[string]any{"id": id, "force": false}, 2*time.Minute)
	return err
}

func (s *UIService) Disconnect(id string) error {
	_, err := s.a.core.Call("tunnel.disconnect", map[string]any{"id": id}, 30*time.Second)
	return err
}

// Info 返回连接信息（不含 RDP 密码，4.10.1）。
func (s *UIService) Info(id string) (json.RawMessage, error) {
	return s.a.core.Call("tunnel.info", map[string]any{"id": id}, 10*time.Second)
}

// Report 只在自检模式下放行（guard 的白名单里才有它）：前端把各项探测结果交回来，打印后退出。
func (s *UIService) Report(results []string) {
	if !s.a.selfTest {
		return
	}
	pass := 0
	for _, r := range results {
		println(r)
		if strings.HasPrefix(r, "PASS") {
			pass++
		}
	}
	println("== 自检结果：PASS", pass, "/", len(results))
	go func() {
		time.Sleep(300 * time.Millisecond)
		s.a.app.Quit()
	}()
}
