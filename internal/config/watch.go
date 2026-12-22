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

// DefaultDebounce is how long to wait after a file event. Editors often save by "write temp file +
// rename" plus a few chmods, producing several events in a row (4.8).
const DefaultDebounce = 500 * time.Millisecond

// Event is the result of one reload.
type Event struct {
	// Config is the effective config after the reload. When Err is non-nil it is still the last valid config.
	Config *Config
	Diff   Diff
	// Err is a config error (Errors, with line numbers) or a file read failure. On error the last valid config stays in use.
	Err error
	// Unchanged is true for a manual reload whose content is the same as last time.
	Unchanged bool
}

// Watcher watches the config file for changes and reloads it.
type Watcher struct {
	path     string
	opts     Options
	debounce time.Duration
	onEvent  func(Event)

	mu       sync.Mutex
	current  *Config
	lastHash [32]byte
}

// NewWatcher creates a Watcher. current and data are the config already loaded at startup and its raw content.
// debounce <= 0 means DefaultDebounce. onEvent is called on the Watcher's goroutine and must not block.
func NewWatcher(path string, opts Options, current *Config, data []byte, debounce time.Duration, onEvent func(Event)) *Watcher {
	if debounce <= 0 {
		debounce = DefaultDebounce
	}
	return &Watcher{path: path, opts: opts, debounce: debounce, onEvent: onEvent,
		current: current, lastHash: sha256.Sum256(data)}
}

// NoteWritten records content written by the app itself (e.g. scan results). Later file events that read
// the same content produce no notification. Call it immediately before or after writing the file; it
// also updates the config held by the Watcher.
func (w *Watcher) NoteWritten(data []byte, cfg *Config) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.lastHash = sha256.Sum256(data)
	if cfg != nil {
		w.current = cfg
	}
}

// Current returns the effective config.
func (w *Watcher) Current() *Config {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.current
}

// Reload reloads immediately. For a manual trigger (the "Reload" menu item) force is true and an event is
// reported even if the content is unchanged.
func (w *Watcher) Reload(force bool) {
	data, err := os.ReadFile(w.path)
	w.mu.Lock()
	if err != nil {
		cur := w.current
		w.mu.Unlock()
		w.onEvent(Event{Config: cur, Err: fmt.Errorf("read config file: %w", err)})
		return
	}
	h := sha256.Sum256(data)
	if h == w.lastHash {
		cur := w.current
		w.mu.Unlock()
		if !force {
			return
		}
		// The same content can still be invalid (it was at startup, or the last reload said so): say so again
		// rather than "unchanged", which would hide the error.
		if _, perr := Parse(data, w.opts); perr != nil {
			w.onEvent(Event{Config: cur, Err: perr})
			return
		}
		w.onEvent(Event{Config: cur, Unchanged: true})
		return
	}
	// Record the hash of bad content too, so the same bad content is not reported repeatedly.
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

// Run watches the config file's directory until ctx is done. Watching only the file itself would miss
// events: many editors save by writing a temp file and renaming it (4.8). When the config file is a
// symlink (dotfiles management), the directory of the link target is watched as well.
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
			return fmt.Errorf("watch %s: %w", d, err)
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
				return errors.New("file watcher closed")
			}
			if names[filepath.Clean(ev.Name)] {
				timer.Reset(w.debounce)
			}
		case _, ok := <-fw.Errors:
			if !ok {
				return errors.New("file watcher closed")
			}
			// Errors such as event queue overflow may mean missed events; conservatively treat it as "may have changed".
			timer.Reset(w.debounce)
		case <-timer.C:
			w.Reload(false)
		}
	}
}
