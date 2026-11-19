package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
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

// 配置里还没有隧道时，快照里的列表必须是 [] 而不是 null（界面按数组解码，null 会让整份快照解码失败）。
func TestSnapshotEmptyListsAreArrays(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	env := &core.Env{StateDir: filepath.Join(home, "state"), PluginPath: "/nonexistent", Secrets: &core.Secrets{}}
	m := core.NewManager(env, filepath.Join(home, "missing.yaml"), core.Hooks{})
	raw, _ := json.Marshal(m.Snapshot())
	for _, field := range []string{`"accounts":[]`, `"tunnels":[]`, `"groups":[]`} {
		if !strings.Contains(string(raw), field) {
			t.Errorf("快照里应有 %s：%s", field, raw)
		}
	}
	if strings.Contains(string(raw), "null") {
		t.Errorf("快照里不应有 null：%s", raw)
	}
}

// 账号区只显示 config.yaml 里用到的 profile：快照里要标出 inConfig。
func TestSnapshotMarksProfilesInConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	cfgPath := filepath.Join(home, "config.yaml")
	os.WriteFile(cfgPath, []byte("profiles:\n  - profile: global\n    tunnels: []\n"), 0o600)
	env := &core.Env{StateDir: filepath.Join(home, "state"), PluginPath: "/nonexistent", Secrets: &core.Secrets{},
		Profiles: []auth.Profile{{Name: "global", Kind: auth.KindSSO, Allowed: true}, {Name: "other", Kind: auth.KindProcess, Allowed: true}}}
	snap := core.NewManager(env, cfgPath, core.Hooks{}).Snapshot()
	got := map[string]bool{}
	for _, a := range snap.Accounts {
		got[a.Profile] = a.InConfig
	}
	if !got["global"] || got["other"] {
		t.Fatalf("%v", got)
	}
}

// 命令行用 AWS_CONFIG_FILE 指定了别的文件时，界面版（读默认路径）的自检要提示。
func TestSelfCheckWarnsOnAWSFilesMismatch(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("AWS_CONFIG_FILE", "")
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", "")
	stateDir := filepath.Join(home, "Library", "Application Support", "ssm-tunnel")
	if runtime.GOOS != "darwin" {
		t.Skip("状态目录路径按 macOS 写")
	}
	env := &core.Env{StateDir: stateDir, PluginPath: "/nonexistent", Secrets: &core.Secrets{}}
	m := core.NewManager(env, filepath.Join(home, "missing.yaml"), core.Hooks{})
	hasWarning := func() bool {
		for _, w := range m.Check(context.Background()).Warnings {
			if strings.Contains(w, "界面版读的是") {
				return true
			}
		}
		return false
	}

	noteAWSFiles() // 没设环境变量：什么都不记
	if hasWarning() {
		t.Fatal("没设环境变量时不应提示")
	}
	t.Setenv("AWS_CONFIG_FILE", filepath.Join(home, "work", "aws-config"))
	noteAWSFiles() // 命令行设了：记下来
	t.Setenv("AWS_CONFIG_FILE", "")
	if !hasWarning() {
		t.Fatal("命令行和界面读的 AWS 配置不一致时应提示")
	}
	noteAWSFiles() // 命令行又不设了：清掉记录
	if hasWarning() {
		t.Fatal("记录清掉后不应再提示")
	}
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

	// known_hosts 预览和清理：只认配置里的实例 ID，配置之外的条目原样保留。
	os.MkdirAll(filepath.Join(home, ".ssh"), 0o700)
	kh := filepath.Join(home, ".ssh", "known_hosts")
	os.WriteFile(kh, []byte("github.com ssh-ed25519 AAAAa\ni-0a1b2c3d4e5f67890 ssh-ed25519 AAAAb\ni-0fff0000aaaa11112 ssh-ed25519 AAAAc\n"), 0o600)
	prev := c.call(13, "hostkey.preview", map[string]any{"scope": "all"})["result"].(map[string]any)
	if len(prev["entries"].([]any)) != 1 {
		t.Fatalf("%v", prev)
	}
	if got, _ := os.ReadFile(kh); strings.Count(string(got), "\n") != 3 {
		t.Fatal("预览不能改文件")
	}
	done := c.call(14, "hostkey.forget", map[string]any{"scope": "tunnel", "id": id})["result"].(map[string]any)
	if len(done["entries"].([]any)) != 1 || done["backup"] == "" {
		t.Fatalf("%v", done)
	}
	if got, _ := os.ReadFile(kh); string(got) != "github.com ssh-ed25519 AAAAa\ni-0fff0000aaaa11112 ssh-ed25519 AAAAc\n" {
		t.Fatalf("配置之外的条目必须保留：%q", got)
	}
	if r := c.call(15, "hostkey.forget", map[string]any{"scope": "everything"}); r["error"] == nil {
		t.Fatal("未知的范围应拒绝")
	}
	if r := c.call(16, "rdp.list", map[string]any{"id": id}); r["error"] == nil {
		t.Fatal("Linux 隧道没有 RDP 账号可列")
	}
	r := c.call(17, "rdp.forget", map[string]any{"id": "global/ap-northeast-1/i-05c3e9a7b1d2f4e68:3389", "users": []string{"Administrator"}})
	if e, _ := r["error"].(map[string]any); e == nil || !strings.Contains(e["message"].(string), "ssmt-") {
		t.Fatalf("只删 ssmt- 前缀的账号，在连接实例之前就要拒绝：%v", r)
	}
}
