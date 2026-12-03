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

	"ssm-tunnel/internal/testenv"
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
	c.t.Fatalf("no reply to %s", method)
	return nil
}

// With no tunnels in the config, the lists in the snapshot must be [] rather than null (the UI decodes them as arrays; a null would make the whole snapshot fail to decode).
func TestSnapshotEmptyListsAreArrays(t *testing.T) {
	home := t.TempDir()
	testenv.Home(t, home)
	env := &core.Env{StateDir: filepath.Join(home, "state"), PluginPath: "/nonexistent", Secrets: &core.Secrets{}}
	m := core.NewManager(env, filepath.Join(home, "missing.yaml"), core.Hooks{})
	raw, _ := json.Marshal(m.Snapshot())
	for _, field := range []string{`"accounts":[]`, `"tunnels":[]`, `"groups":[]`} {
		if !strings.Contains(string(raw), field) {
			t.Errorf("snapshot should contain %s: %s", field, raw)
		}
	}
	if strings.Contains(string(raw), "null") {
		t.Errorf("snapshot should not contain null: %s", raw)
	}
}

// The accounts section only shows profiles used in config.yaml: the snapshot must mark inConfig.
func TestSnapshotMarksProfilesInConfig(t *testing.T) {
	home := t.TempDir()
	testenv.Home(t, home)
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

// When the command line points AWS_CONFIG_FILE at another file, the UI's self-check (which reads the default path) must warn.
func TestSelfCheckWarnsOnAWSFilesMismatch(t *testing.T) {
	home := t.TempDir()
	testenv.Home(t, home)
	t.Setenv("AWS_CONFIG_FILE", "")
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", "")
	stateDir := filepath.Join(home, "Library", "Application Support", "ssm-tunnel")
	if runtime.GOOS != "darwin" {
		t.Skip("state directory path is macOS-specific")
	}
	env := &core.Env{StateDir: stateDir, PluginPath: "/nonexistent", Secrets: &core.Secrets{}}
	m := core.NewManager(env, filepath.Join(home, "missing.yaml"), core.Hooks{})
	hasWarning := func() bool {
		for _, w := range m.Check(context.Background()).Warnings {
			if strings.Contains(w.String(), filepath.Join("work", "aws-config")) { // the warning names the command line's config file
				return true
			}
		}
		return false
	}

	noteAWSFiles() // no environment variable set: record nothing
	if hasWarning() {
		t.Fatal("should not warn when no environment variable is set")
	}
	t.Setenv("AWS_CONFIG_FILE", filepath.Join(home, "work", "aws-config"))
	noteAWSFiles() // set on the command line: record it
	t.Setenv("AWS_CONFIG_FILE", "")
	if !hasWarning() {
		t.Fatal("should warn when the command line and the UI read different AWS configs")
	}
	noteAWSFiles() // unset on the command line again: clear the record
	if hasWarning() {
		t.Fatal("should not warn after the record is cleared")
	}
}

func TestServeMethods(t *testing.T) {
	home := t.TempDir()
	testenv.Home(t, home)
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
		t.Fatalf("should reject before hello: %v", r)
	}
	if r := c.call(2, "hello", map[string]any{"protocol": 99}); r["error"].(map[string]any)["code"].(float64) != rpc.CodeVersion {
		t.Fatalf("should reject a protocol version mismatch: %v", r)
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
			t.Fatalf("state snapshot must not contain credentials: %s", raw)
		}
	}

	id := "global/ap-northeast-1/i-0a1b2c3d4e5f67890:22"
	info := c.call(5, "tunnel.info", map[string]any{"id": id})["result"].(map[string]any)
	if info["kind"] != "ssh" || info["target"] != "i-0a1b2c3d4e5f67890" {
		t.Fatalf("%v", info)
	}
	if r := c.call(6, "tunnel.info", map[string]any{"id": "global/ap-northeast-1/i-0000000000000000f:22"}); r["error"] == nil {
		t.Fatal("only IDs of tunnels already in the config are accepted")
	}
	if r := c.call(7, "tunnel.connect", map[string]any{"id": id, "evil": true}); r["error"] == nil {
		t.Fatal("unknown parameter fields must be rejected")
	}
	if r := c.call(8, "tunnel.copySecret", map[string]any{"id": id}); r["error"] == nil {
		t.Fatal("copySecret should fail when there is no password")
	}
	if r := c.call(9, "config.path", nil); r["result"].(map[string]any)["path"] != cfgPath {
		t.Fatal(r)
	}
	if r := c.call(10, "settings.set", map[string]any{"key": "autoLogin", "value": "true"}); r["error"] != nil {
		t.Fatal(r)
	}
	if r := c.call(11, "settings.set", map[string]any{"key": "evil", "value": "x"}); r["error"] == nil {
		t.Fatal("unknown setting should be rejected")
	}
	if c.call(12, "state.get", nil)["result"].(map[string]any)["state"].(map[string]any)["autoLogin"] != true {
		t.Fatal("autoLogin should have been saved")
	}

	// known_hosts preview and cleanup: only instance IDs from the config count; entries outside the config are kept as is.
	os.MkdirAll(filepath.Join(home, ".ssh"), 0o700)
	kh := filepath.Join(home, ".ssh", "known_hosts")
	os.WriteFile(kh, []byte("github.com ssh-ed25519 AAAAa\ni-0a1b2c3d4e5f67890 ssh-ed25519 AAAAb\ni-0fff0000aaaa11112 ssh-ed25519 AAAAc\n"), 0o600)
	prev := c.call(13, "hostkey.preview", map[string]any{"scope": "all"})["result"].(map[string]any)
	if len(prev["entries"].([]any)) != 1 {
		t.Fatalf("%v", prev)
	}
	if got, _ := os.ReadFile(kh); strings.Count(string(got), "\n") != 3 {
		t.Fatal("preview must not modify the file")
	}
	done := c.call(14, "hostkey.forget", map[string]any{"scope": "tunnel", "id": id})["result"].(map[string]any)
	if len(done["entries"].([]any)) != 1 || done["backup"] == "" {
		t.Fatalf("%v", done)
	}
	if got, _ := os.ReadFile(kh); string(got) != "github.com ssh-ed25519 AAAAa\ni-0fff0000aaaa11112 ssh-ed25519 AAAAc\n" {
		t.Fatalf("entries outside the config must be kept: %q", got)
	}
	if r := c.call(15, "hostkey.forget", map[string]any{"scope": "everything"}); r["error"] == nil {
		t.Fatal("unknown scope should be rejected")
	}
	if r := c.call(16, "rdp.list", map[string]any{"id": id}); r["error"] == nil {
		t.Fatal("a Linux tunnel has no RDP accounts to list")
	}
	r := c.call(17, "rdp.forget", map[string]any{"id": "global/ap-northeast-1/i-05c3e9a7b1d2f4e68:3389", "users": []string{"Administrator"}})
	if e, _ := r["error"].(map[string]any); e == nil || !strings.Contains(e["message"].(string), "ssmt-") {
		t.Fatalf("only ssmt- prefixed accounts may be deleted, and others must be rejected before connecting to the instance: %v", r)
	}
}
