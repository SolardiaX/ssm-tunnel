package config

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
)

// DefaultDebounce 是收到文件事件后等待的时间。编辑器保存常常是"写临时文件 + rename"
// 外加几次 chmod，会连着来好几个事件（4.8）。
const DefaultDebounce = 500 * time.Millisecond

// Event 是一次重新加载的结果。
type Event struct {
	// Config 是重新加载后生效的配置。Err 不为 nil 时它仍是上一份正确的配置。
	Config *Config
	Diff   Diff
	// Err 是配置错误（Errors，带行号）或读文件失败。出错时继续使用上一份正确的配置。
	Err error
	// Unchanged 为 true 表示是手动重新加载，但内容和上次相同。
	Unchanged bool
}

// Watcher 监听配置文件的变化并重新加载。
type Watcher struct {
	path     string
	opts     Options
	debounce time.Duration
	onEvent  func(Event)

	mu       sync.Mutex
	current  *Config
	lastHash [32]byte
}

// NewWatcher 创建一个 Watcher。current 和 data 是启动时已经加载好的配置及其原始内容。
// debounce <= 0 时用 DefaultDebounce。onEvent 在 Watcher 的 goroutine 里被调用，不要阻塞。
func NewWatcher(path string, opts Options, current *Config, data []byte, debounce time.Duration, onEvent func(Event)) *Watcher {
	if debounce <= 0 {
		debounce = DefaultDebounce
	}
	return &Watcher{path: path, opts: opts, debounce: debounce, onEvent: onEvent,
		current: current, lastHash: sha256.Sum256(data)}
}

// NoteWritten 记下 app 自己写入的内容（比如扫描结果）。随后的文件事件读到同样的内容时不发通知。
// 调用方应在写文件之前或之后立刻调用，并且同时更新 Watcher 持有的配置。
func (w *Watcher) NoteWritten(data []byte, cfg *Config) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.lastHash = sha256.Sum256(data)
	if cfg != nil {
		w.current = cfg
	}
}

// Current 返回当前生效的配置。
func (w *Watcher) Current() *Config {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.current
}

// Reload 立即重新加载。手动触发时（菜单里的"重新加载"）force 为 true，内容没变也会回报一次。
func (w *Watcher) Reload(force bool) {
	data, err := os.ReadFile(w.path)
	w.mu.Lock()
	if err != nil {
		cur := w.current
		w.mu.Unlock()
		w.onEvent(Event{Config: cur, Err: fmt.Errorf("读取配置文件：%w", err)})
		return
	}
	h := sha256.Sum256(data)
	if h == w.lastHash {
		cur := w.current
		w.mu.Unlock()
		if force {
			w.onEvent(Event{Config: cur, Unchanged: true})
		}
		return
	}
	// 坏内容也记下哈希：同样的坏内容不会反复通知。
	w.lastHash = h
	cfg, perr := Parse(data, w.opts)
	if perr != nil {
		cur := w.current
		w.mu.Unlock()
		w.onEvent(Event{Config: cur, Err: perr})
		return
	}
	diff := Compare(w.current, cfg)
	w.current = cfg
	w.mu.Unlock()
	w.onEvent(Event{Config: cfg, Diff: diff})
}

// Run 监听配置文件所在的目录，直到 ctx 结束。只监听文件本身会丢事件：
// 很多编辑器保存时先写临时文件再 rename（4.8）。配置文件是符号链接时（dotfiles 管理），
// 同时监听链接指向的文件所在的目录。
func (w *Watcher) Run(ctx context.Context) error {
	fw, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	defer fw.Close()

	names := map[string]bool{}
	dirs := map[string]bool{}
	add := func(p string) {
		names[filepath.Clean(p)] = true
		dirs[filepath.Dir(p)] = true
	}
	add(w.path)
	if real, err := filepath.EvalSymlinks(w.path); err == nil && real != w.path {
		add(real)
	}
	for d := range dirs {
		if err := fw.Add(d); err != nil {
			return fmt.Errorf("监听 %s：%w", d, err)
		}
	}

	timer := time.NewTimer(time.Hour)
	timer.Stop()
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case ev, ok := <-fw.Events:
			if !ok {
				return errors.New("文件监听已关闭")
			}
			if names[filepath.Clean(ev.Name)] {
				timer.Reset(w.debounce)
			}
		case _, ok := <-fw.Errors:
			if !ok {
				return errors.New("文件监听已关闭")
			}
			// 事件队列溢出等错误：可能漏了事件，保守起见按"可能变了"处理。
			timer.Reset(w.debounce)
		case <-timer.C:
			w.Reload(false)
		}
	}
}
