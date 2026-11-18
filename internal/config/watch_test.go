package config

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"ssm-tunnel/internal/atomicfile"
)

const watchBase = "profiles:\n  - profile: p\n    tunnels:\n      - {name: a, region: us-east-1, target: i-0123456789abcdef0, remote_port: 22, local_port: 23001}\n"

type watchHarness struct {
	t      *testing.T
	path   string
	w      *Watcher
	events chan Event
}

func startWatcher(t *testing.T, path string) *watchHarness {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg := mustParse(t, string(data))
	h := &watchHarness{t: t, path: path, events: make(chan Event, 16)}
	h.w = NewWatcher(path, Options{}, cfg, data, 50*time.Millisecond, func(e Event) { h.events <- e })
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { h.w.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	time.Sleep(50 * time.Millisecond) // 等 Run 把目录加进监听
	return h
}

func (h *watchHarness) expect() Event {
	h.t.Helper()
	select {
	case e := <-h.events:
		return e
	case <-time.After(3 * time.Second):
		h.t.Fatal("没有收到重新加载事件")
		return Event{}
	}
}

func (h *watchHarness) expectNone() {
	h.t.Helper()
	select {
	case e := <-h.events:
		h.t.Fatalf("不应有事件：%+v", e)
	case <-time.After(300 * time.Millisecond):
	}
}

func writeConfig(t *testing.T, dir string) string {
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(watchBase), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestWatch_EditorStyleSave(t *testing.T) {
	h := startWatcher(t, writeConfig(t, t.TempDir()))
	// 编辑器式保存：写临时文件再 rename。
	if err := atomicfile.Write(h.path, []byte(strings.Replace(watchBase, "23001", "23011", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	e := h.expect()
	if e.Err != nil || len(e.Diff.Changed) != 1 || !e.Diff.Changed[0].Reconnect {
		t.Fatalf("%+v", e)
	}
	if h.w.Current().Tunnels()[0].LocalPort != 23011 {
		t.Fatal("当前配置应已更新")
	}
}

func TestWatch_DebounceAndSameContent(t *testing.T) {
	h := startWatcher(t, writeConfig(t, t.TempDir()))
	next := strings.Replace(watchBase, "23001", "23011", 1)
	for range 5 { // 连续多次写入只产生一次事件
		os.WriteFile(h.path, []byte(next), 0o600)
		time.Sleep(5 * time.Millisecond)
	}
	h.expect()
	h.expectNone()

	os.WriteFile(h.path, []byte(next), 0o600) // 内容没变：不通知
	h.expectNone()
}

func TestWatch_BadConfigKeepsPrevious(t *testing.T) {
	h := startWatcher(t, writeConfig(t, t.TempDir()))
	os.WriteFile(h.path, []byte(strings.Replace(watchBase, "23001", "3389", 1)), 0o600)
	e := h.expect()
	if !IsConfigError(e.Err) || !strings.Contains(e.Err.Error(), "第 4 行") {
		t.Fatalf("应报带行号的配置错误：%v", e.Err)
	}
	if e.Config.Tunnels()[0].LocalPort != 23001 || h.w.Current().Tunnels()[0].LocalPort != 23001 {
		t.Fatal("出错时应继续使用上一份正确的配置")
	}
}

func TestWatch_OwnWriteSuppressed(t *testing.T) {
	h := startWatcher(t, writeConfig(t, t.TempDir()))
	out, err := AppendTunnels([]byte(watchBase), "p", []NewTunnel{{Name: "b", Region: "us-east-1", Target: "i-0123456789abcdef1", RemotePort: 22, LocalPort: 23002}})
	if err != nil {
		t.Fatal(err)
	}
	h.w.NoteWritten(out, mustParse(t, string(out)))
	os.WriteFile(h.path, out, 0o600)
	h.expectNone()
	if len(h.w.Current().Tunnels()) != 2 {
		t.Fatal("NoteWritten 应同时更新当前配置")
	}
}

func TestWatch_ManualReload(t *testing.T) {
	path := writeConfig(t, t.TempDir())
	events := make(chan Event, 4)
	data, _ := os.ReadFile(path)
	w := NewWatcher(path, Options{}, mustParse(t, string(data)), data, 0, func(e Event) { events <- e })
	w.Reload(true)
	if e := <-events; !e.Unchanged {
		t.Fatalf("手动重新加载、内容没变时应回报 Unchanged：%+v", e)
	}
	w.Reload(false)
	select {
	case e := <-events:
		t.Fatalf("非手动触发、内容没变时不应回报：%+v", e)
	default:
	}
	os.Remove(path)
	w.Reload(true)
	if e := <-events; e.Err == nil || e.Config == nil {
		t.Fatalf("文件被删时应报错并保留旧配置：%+v", e)
	}
}

func TestWatch_SymlinkedConfig(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 上创建符号链接需要权限")
	}
	dotfiles := t.TempDir()
	real := writeConfig(t, dotfiles)
	link := filepath.Join(t.TempDir(), "config.yaml")
	os.Symlink(real, link)

	h := startWatcher(t, link)
	// 在 dotfiles 目录里直接改真实文件，链接所在的目录不会有任何事件。
	os.WriteFile(real, []byte(strings.Replace(watchBase, "23001", "23011", 1)), 0o600)
	if e := h.expect(); e.Err != nil || len(e.Diff.Changed) != 1 {
		t.Fatalf("%+v", e)
	}
}
