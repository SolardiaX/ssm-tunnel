package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

// ProtocolVersion 和 core 的 rpc.ProtocolVersion 一致（docs/rpc-protocol.md）。
const ProtocolVersion = 1

// RPCError 是 core 返回的错误。
type RPCError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *RPCError) Error() string { return e.Message }

// CodeNeedsLogin 是凭证无效时的错误码（-32004）。
const CodeNeedsLogin = -32004

type message struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

// Core 启动 `ssmt serve --stdio` 子进程并和它交换 JSON-RPC（每行一条，双向）。
// 和 Swift 版的 CoreClient 对应：界面不读写配置、不调用 AWS、不碰任何凭证。
type Core struct {
	log *slog.Logger

	// OnNotify 收到 core 的通知（state.changed、notify、scan.progress……）。在读循环的 goroutine 里调用。
	OnNotify func(method string, params json.RawMessage)
	// OnRequest 处理 core 发来的请求（confirm.request），返回结果。可以阻塞：每个请求一个 goroutine。
	OnRequest func(method string, params json.RawMessage) (any, error)
	// OnExit 在 core 退出时调用。
	OnExit func(err error)

	mu      sync.Mutex
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	nextID  int
	pending map[string]chan *message
	exited  chan struct{}
}

// CorePath 找 ssmt：环境变量 SSMT_PATH，其次是 app 包里的 Contents/Helpers/ssmt，再次是同目录。
func CorePath() (string, error) {
	if p := os.Getenv("SSMT_PATH"); p != "" {
		return p, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	dir := filepath.Dir(exe)
	for _, p := range []string{filepath.Join(dir, "..", "Helpers", "ssmt"), filepath.Join(dir, "ssmt")} {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, nil
		}
	}
	return "", errors.New("找不到 ssmt（应在 app 包的 Contents/Helpers 下），请重新安装")
}

func (c *Core) Start(logDir string) error {
	path, err := CorePath()
	if err != nil {
		return err
	}
	cmd := exec.Command(path, "serve", "--stdio")
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	// core 的 stderr（aws sso login 的输出等）写到日志目录，不混进 stdout 这条 RPC 通道。
	if logDir != "" {
		os.MkdirAll(logDir, 0o700)
		if f, err := os.OpenFile(filepath.Join(logDir, "core-stderr.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
			cmd.Stderr = f
		}
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	c.mu.Lock()
	c.cmd, c.stdin, c.pending, c.exited = cmd, in, map[string]chan *message{}, make(chan struct{})
	c.mu.Unlock()
	c.log.Info("core 已启动", "path", path, "pid", cmd.Process.Pid)
	go c.readLoop(out)
	return nil
}

func (c *Core) readLoop(out io.Reader) {
	r := bufio.NewReaderSize(out, 64*1024)
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 0 {
			c.handle(line)
		}
		if err != nil {
			break
		}
	}
	err := c.cmd.Wait()
	c.mu.Lock()
	for id, ch := range c.pending {
		ch <- &message{Error: &RPCError{Code: -1, Message: "core 已退出"}}
		delete(c.pending, id)
	}
	close(c.exited)
	c.mu.Unlock()
	c.log.Info("core 已退出", "err", err)
	if c.OnExit != nil {
		c.OnExit(err)
	}
}

func (c *Core) handle(line []byte) {
	var m message
	if err := json.Unmarshal(line, &m); err != nil {
		c.log.Warn("无法解析 core 的消息", "err", err)
		return
	}
	switch {
	case m.Method != "" && len(m.ID) > 0:
		go func() {
			var res any
			var rerr error
			if c.OnRequest != nil {
				res, rerr = c.OnRequest(m.Method, m.Params)
			} else {
				rerr = errors.New("界面不支持这个请求")
			}
			reply := map[string]any{"jsonrpc": "2.0", "id": m.ID}
			if rerr != nil {
				reply["error"] = map[string]any{"code": -32601, "message": rerr.Error()}
			} else {
				reply["result"] = res
			}
			c.write(reply)
		}()
	case m.Method != "":
		if c.OnNotify != nil {
			c.OnNotify(m.Method, m.Params)
		}
	default:
		var id string
		json.Unmarshal(m.ID, &id)
		c.mu.Lock()
		ch := c.pending[id]
		delete(c.pending, id)
		c.mu.Unlock()
		if ch != nil {
			ch <- &m
		}
	}
}

func (c *Core) write(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stdin == nil {
		return errors.New("core 没有在运行")
	}
	_, err = c.stdin.Write(append(b, '\n'))
	return err
}

// Call 调用 core 的方法，返回原始的 result。timeout 为 0 表示不限时（登录、扫描可能很久）。
func (c *Core) Call(method string, params any, timeout time.Duration) (json.RawMessage, error) {
	c.mu.Lock()
	if c.pending == nil {
		c.mu.Unlock()
		return nil, errors.New("core 没有在运行")
	}
	c.nextID++
	id := strconv.Itoa(c.nextID)
	ch := make(chan *message, 1)
	c.pending[id] = ch
	c.mu.Unlock()
	if params == nil {
		params = struct{}{}
	}
	if err := c.write(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
		return nil, err
	}
	var after <-chan time.Time
	if timeout > 0 {
		after = time.After(timeout)
	}
	select {
	case m := <-ch:
		if m.Error != nil {
			return nil, m.Error
		}
		return m.Result, nil
	case <-after:
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, fmt.Errorf("%s 超时", method)
	}
}

// Stop 关闭 stdin：core 断开所有隧道、结束子进程后自己退出（第 3 节第 7 步）。最多等 wait。
func (c *Core) Stop(wait time.Duration) {
	c.mu.Lock()
	in, exited, cmd := c.stdin, c.exited, c.cmd
	c.stdin = nil
	c.mu.Unlock()
	if in == nil {
		return
	}
	in.Close()
	select {
	case <-exited:
	case <-time.After(wait):
		c.log.Warn("core 没有按时退出，强制结束")
		cmd.Process.Kill()
	}
}
