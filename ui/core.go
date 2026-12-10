package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"time"
)

// The core runs as `ssmt serve --stdio`, a child process speaking newline-delimited JSON-RPC 2.0 on stdin/stdout
// (5.4). No sockets. When the UI exits the pipe closes, and the core disconnects every tunnel and exits.

const protocolVersion = 1

// errNeedsLogin is the core's error code for invalid or expired credentials (docs/rpc-protocol.md).
const errNeedsLogin = -32004

// rpcError is an RPC error; Msg is the translatable message from error.data when the core sent one.
type rpcError struct {
	Code    int
	Message string
	Msg     *Msg
}

func (e *rpcError) Error() string {
	if e.Msg != nil {
		return e.Msg.Full()
	}
	return e.Message
}

type core struct {
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	writeMu sync.Mutex

	mu      sync.Mutex
	nextID  int
	pending map[int]chan rpcReply

	// onNotify receives notifications (method, params) and requests from the core (with a reply function), on the
	// reading goroutine; onExit runs once when the core exits.
	onNotify  func(method string, params json.RawMessage)
	onRequest func(method string, params json.RawMessage, reply func(any))
	onExit    func(error)

	exited chan struct{} // closed once the core has exited
}

type rpcReply struct {
	result json.RawMessage
	err    error
}

// corePath finds ssmt: SSMT_PATH, next to the UI (the app bundle's MacOS directory), or the app bundle's Helpers.
func corePath() (string, error) {
	if p := os.Getenv("SSMT_PATH"); p != "" {
		return p, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	dir := filepath.Dir(exe)
	for _, p := range []string{filepath.Join(dir, "ssmt"), filepath.Join(dir, "..", "Helpers", "ssmt"), filepath.Join(dir, "ssmt.exe")} {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return p, nil
		}
	}
	return "", errors.New("ssmt not found next to the UI or in the app bundle's Helpers")
}

func startCore() (*core, error) {
	path, err := corePath()
	if err != nil {
		return nil, err
	}
	c := &core{pending: map[int]chan rpcReply{}, exited: make(chan struct{})}
	c.cmd = exec.Command(path, "serve", "--stdio")
	if c.stdin, err = c.cmd.StdinPipe(); err != nil {
		return nil, err
	}
	out, err := c.cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	// The core writes core.log itself (size-rotated, redacted). stderr only carries crash output (panics): it goes to
	// core-stderr.log, which starts over once it exceeds 1 MB.
	if f := openStderrLog(); f != nil {
		c.cmd.Stderr = f
		defer f.Close() // the child has its own copy once started
	} else {
		c.cmd.Stderr = os.Stderr
	}
	if err := c.cmd.Start(); err != nil {
		return nil, err
	}
	go c.read(out)
	return c, nil
}

func (c *core) read(out io.Reader) {
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 64*1024), 16<<20)
	for sc.Scan() {
		var m struct {
			ID     *json.RawMessage `json:"id"`
			Method string           `json:"method"`
			Params json.RawMessage  `json:"params"`
			Result json.RawMessage  `json:"result"`
			Error  *struct {
				Code    int             `json:"code"`
				Message string          `json:"message"`
				Data    json.RawMessage `json:"data"`
			} `json:"error"`
		}
		if json.Unmarshal(sc.Bytes(), &m) != nil {
			continue
		}
		switch {
		case m.Method != "" && m.ID != nil:
			id := *m.ID
			if c.onRequest != nil {
				c.onRequest(m.Method, m.Params, func(result any) { c.write(map[string]any{"jsonrpc": "2.0", "id": id, "result": result}) })
			}
		case m.Method != "":
			if c.onNotify != nil {
				c.onNotify(m.Method, m.Params)
			}
		case m.ID != nil:
			var id int
			if json.Unmarshal(*m.ID, &id) != nil {
				continue
			}
			c.mu.Lock()
			ch := c.pending[id]
			delete(c.pending, id)
			c.mu.Unlock()
			if ch == nil {
				continue
			}
			if m.Error != nil {
				e := &rpcError{Code: m.Error.Code, Message: m.Error.Message}
				var msg Msg
				if json.Unmarshal(m.Error.Data, &msg) == nil && msg.Key != "" {
					e.Msg = &msg
				}
				ch <- rpcReply{err: e}
			} else {
				ch <- rpcReply{result: m.Result}
			}
		}
	}
	err := c.cmd.Wait()
	close(c.exited)
	c.mu.Lock()
	for id, ch := range c.pending {
		ch <- rpcReply{err: &rpcError{Code: -1, Message: "core exited", Msg: &Msg{Key: "ui.core_exited_short"}}}
		delete(c.pending, id)
	}
	c.mu.Unlock()
	if c.onExit != nil {
		c.onExit(err)
	}
}

func (c *core) write(v any) {
	data, err := json.Marshal(v)
	if err != nil {
		return
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	c.stdin.Write(append(data, '\n'))
}

// call sends a request and waits for its result, decoding it into out (which may be nil). It blocks: call it from a
// goroutine, never from the event loop.
func (c *core) call(method string, params any, out any) error {
	if params == nil {
		params = map[string]any{}
	}
	c.mu.Lock()
	c.nextID++
	id := c.nextID
	ch := make(chan rpcReply, 1)
	c.pending[id] = ch
	c.mu.Unlock()
	c.write(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	r := <-ch
	if r.err != nil {
		return r.err
	}
	if out != nil && len(r.result) > 0 {
		if err := json.Unmarshal(r.result, out); err != nil {
			return fmt.Errorf("%s: %w", method, err)
		}
	}
	return nil
}

// stop closes stdin, which tells the core to disconnect everything and exit.
func (c *core) stop() { c.stdin.Close() }

// wait waits up to d for the core to exit and reports whether it did.
func (c *core) wait(d time.Duration) bool {
	select {
	case <-c.exited:
		return true
	case <-time.After(d):
		return false
	}
}

// hasExited reports whether the core has exited.
func (c *core) hasExited() bool {
	select {
	case <-c.exited:
		return true
	default:
		return false
	}
}

// logDir is where the core writes core.log, and the UI the core's stderr (the same as internal/paths.LogDir).
func logDir() string {
	if runtime.GOOS == "windows" {
		return filepath.Join(os.Getenv("LOCALAPPDATA"), "ssm-tunnel", "logs")
	}
	home, _ := os.UserHomeDir()
	if runtime.GOOS == "darwin" {
		return filepath.Join(home, "Library", "Logs", "ssm-tunnel")
	}
	return filepath.Join(home, ".local", "state", "ssm-tunnel", "logs")
}

func openStderrLog() *os.File {
	dir := logDir()
	if os.MkdirAll(dir, 0o700) != nil {
		return nil
	}
	path := filepath.Join(dir, "core-stderr.log")
	flags := os.O_WRONLY | os.O_CREATE | os.O_APPEND
	if fi, err := os.Stat(path); err == nil && fi.Size() > 1<<20 {
		flags |= os.O_TRUNC
	}
	f, err := os.OpenFile(path, flags, 0o600)
	if err != nil {
		return nil
	}
	return f
}
