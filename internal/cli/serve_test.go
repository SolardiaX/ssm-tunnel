package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ssm-tunnel/internal/auth"
	"ssm-tunnel/internal/core"
	"ssm-tunnel/internal/rpc"
)

type rpcClient struct {
	t *testing.T
	w io.Writer
	r *bufio.Scanner
}

func (c *rpcClient) call(id int, method string, params any) map[string]any {
	c.t.Helper()
	raw, _ := json.Marshal(params)
	msg, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": json.RawMessage(raw)})
	c.w.Write(append(msg, '\n'))
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && c.r.Scan() {
		var m map[string]any
		json.Unmarshal(c.r.Bytes(), &m)
		if v, ok := m["id"].(float64); ok && int(v) == id {
			return m
		}
	}
	c.t.Fatalf("没有收到 %s 的回复", method)
	return nil
}

func TestServeMethods(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	cfgPath := filepath.Join(home, "config.yaml")
	data, _ := os.ReadFile("../config/testdata/design-4.1.yaml")
	os.WriteFile(cfgPath, data, 0o600)
	env := &core.Env{StateDir: filepath.Join(home, "state"), PluginPath: "/nonexistent/session-manager-plugin",
		Profiles: []auth.Profile{{Name: "global", Kind: auth.KindSSO, Allowed: true}}, Secrets: &core.Secrets{}}

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	conn := rpc.NewConn(inR, outW, nil)
	m := core.NewManager(env, cfgPath, core.Hooks{})
	registerMethods(conn, m)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go conn.Serve(ctx)
	t.Cleanup(func() { inW.Close(); outW.Close() })
	c := &rpcClient{t: t, w: inW, r: bufio.NewScanner(outR)}

	if r := c.call(1, "state.get", nil); r["error"].(map[string]any)["code"].(float64) != rpc.CodeNeedsHello {
		t.Fatalf("握手之前应拒绝：%v", r)
	}
	if r := c.call(2, "hello", map[string]any{"protocol": 99}); r["error"].(map[string]any)["code"].(float64) != rpc.CodeVersion {
		t.Fatalf("协议版本不一致应拒绝：%v", r)
	}
	if r := c.call(3, "hello", map[string]any{"protocol": rpc.ProtocolVersion, "client": "test"}); r["error"] != nil {
		t.Fatal(r)
	}

	st := c.call(4, "state.get", nil)["result"].(map[string]any)["state"].(map[string]any)
	tunnels := st["tunnels"].([]any)
	if len(tunnels) != 2 || tunnels[0].(map[string]any)["state"] != "disconnected" {
		t.Fatalf("%v", tunnels)
	}
	if len(st["groups"].([]any)) != 1 || st["config"].(map[string]any)["path"] != cfgPath {
		t.Fatalf("%v", st)
	}
	raw, _ := json.Marshal(st)
	for _, secret := range []string{"TokenValue", "password", "Password"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("状态快照里不能有凭证：%s", raw)
		}
	}

	id := "global/ap-northeast-1/i-0a1b2c3d4e5f67890:22"
	info := c.call(5, "tunnel.info", map[string]any{"id": id})["result"].(map[string]any)
	if info["kind"] != "ssh" || info["target"] != "i-0a1b2c3d4e5f67890" {
		t.Fatalf("%v", info)
	}
	if r := c.call(6, "tunnel.info", map[string]any{"id": "global/ap-northeast-1/i-0000000000000000f:22"}); r["error"] == nil {
		t.Fatal("只接受配置里已有隧道的标识")
	}
	if r := c.call(7, "tunnel.connect", map[string]any{"id": id, "evil": true}); r["error"] == nil {
		t.Fatal("不认识的参数字段要拒绝")
	}
	if r := c.call(8, "tunnel.copySecret", map[string]any{"id": id}); r["error"] == nil {
		t.Fatal("没有密码时 copySecret 应报错")
	}
	if r := c.call(9, "config.path", nil); r["result"].(map[string]any)["path"] != cfgPath {
		t.Fatal(r)
	}
	if r := c.call(10, "settings.set", map[string]any{"key": "autoLogin", "value": "true"}); r["error"] != nil {
		t.Fatal(r)
	}
	if r := c.call(11, "settings.set", map[string]any{"key": "evil", "value": "x"}); r["error"] == nil {
		t.Fatal("未知的设置应拒绝")
	}
	if c.call(12, "state.get", nil)["result"].(map[string]any)["state"].(map[string]any)["autoLogin"] != true {
		t.Fatal("autoLogin 应已保存")
	}
}
