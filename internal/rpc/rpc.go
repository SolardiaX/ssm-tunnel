package rpc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"sync"
)

// ProtocolVersion 是界面和 core 之间的协议版本。版本不一致时拒绝工作（5.4）。
const ProtocolVersion = 1

// maxLine 是单条消息的上限。
const maxLine = 4 << 20

// 错误码：JSON-RPC 2.0 的标准码，加上本协议自己的 -32000 段。
const (
	CodeParse          = -32700
	CodeInvalidRequest = -32600
	CodeMethodNotFound = -32601
	CodeInvalidParams  = -32602
	CodeInternal       = -32603
	CodeApp            = -32000 // 业务错误，Data 里带 reason
	CodeNeedsHello     = -32001
	CodeVersion        = -32002
	CodeNeedsForce     = -32003 // 预检没通过，界面可以提供"仍然尝试连接"
	CodeNeedsLogin     = -32004 // profile 的凭证无效或过期，界面提示先登录（data.profile）
)

// Error 是 JSON-RPC 错误对象。
type Error struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

func (e *Error) Error() string { return e.Message }

type message struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
}

// Handler 处理一个请求。返回的 error 不是 *Error 时按 CodeApp 处理。
type Handler func(ctx context.Context, params json.RawMessage) (any, error)

// Conn 是一条 JSON-RPC 连接（每行一条消息）。core 用它通过 stdin/stdout 和界面通信，
// 不监听任何 socket 或端口（5.4）。
type Conn struct {
	r   *bufio.Reader
	w   io.Writer
	wmu sync.Mutex
	log *slog.Logger

	handlers map[string]Handler
	// Gate 在每个请求处理前调用（比如要求先 hello）；返回错误就拒绝。
	Gate func(method string) error

	pmu     sync.Mutex
	pending map[string]chan *message
	nextID  int
}

// NewConn 创建连接。
func NewConn(r io.Reader, w io.Writer, log *slog.Logger) *Conn {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Conn{r: bufio.NewReaderSize(r, 64<<10), w: w, log: log, handlers: map[string]Handler{}, pending: map[string]chan *message{}}
}

// Handle 注册一个方法。
func (c *Conn) Handle(method string, h Handler) { c.handlers[method] = h }

func (c *Conn) write(m *message) error {
	m.JSONRPC = "2.0"
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	_, err = c.w.Write(append(data, '\n'))
	return err
}

// Notify 发一个通知（没有 id，不等回复）。
func (c *Conn) Notify(method string, params any) error {
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	return c.write(&message{Method: method, Params: raw})
}

// Call 向对端发一个请求并等待回复（比如 confirm.request）。
func (c *Conn) Call(ctx context.Context, method string, params, result any) error {
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	c.pmu.Lock()
	c.nextID++
	id := "s" + strconv.Itoa(c.nextID)
	ch := make(chan *message, 1)
	c.pending[id] = ch
	c.pmu.Unlock()
	defer func() {
		c.pmu.Lock()
		delete(c.pending, id)
		c.pmu.Unlock()
	}()
	idRaw, _ := json.Marshal(id)
	if err := c.write(&message{ID: idRaw, Method: method, Params: raw}); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case m, ok := <-ch:
		if !ok {
			return errors.New("连接已关闭")
		}
		if m.Error != nil {
			return m.Error
		}
		if result != nil {
			return json.Unmarshal(m.Result, result)
		}
		return nil
	}
}

// Serve 读取并分发消息，直到对端关闭（返回 nil）或读出错。请求在各自的 goroutine 里处理。
func (c *Conn) Serve(ctx context.Context) error {
	defer func() {
		c.pmu.Lock()
		for id, ch := range c.pending {
			close(ch)
			delete(c.pending, id)
		}
		c.pmu.Unlock()
	}()
	var wg sync.WaitGroup
	defer wg.Wait()
	// 界面关掉管道后，进行中的请求（比如等浏览器授权的 SSO 登录）立即取消，而不是让 core 一直等到它们自己超时。
	// defer 后进先出：先取消，再等 handler 收尾。
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	for {
		line, err := c.readLine()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var m message
		if err := json.Unmarshal(line, &m); err != nil || m.JSONRPC != "2.0" {
			c.write(&message{ID: json.RawMessage("null"), Error: &Error{Code: CodeParse, Message: "无法解析的消息"}})
			continue
		}
		switch {
		case m.Method != "" && len(m.ID) > 0:
			wg.Add(1)
			go func() {
				defer wg.Done()
				c.dispatch(ctx, &m)
			}()
		case m.Method != "":
			c.log.Debug("忽略界面发来的通知", "method", m.Method)
		default:
			var id string
			json.Unmarshal(m.ID, &id)
			c.pmu.Lock()
			ch := c.pending[id]
			c.pmu.Unlock()
			if ch != nil {
				ch <- &m
			}
		}
	}
}

func (c *Conn) readLine() ([]byte, error) {
	var buf []byte
	for {
		part, isPrefix, err := c.r.ReadLine()
		if err != nil {
			return nil, err
		}
		buf = append(buf, part...)
		if len(buf) > maxLine {
			return nil, fmt.Errorf("消息超过 %d 字节", maxLine)
		}
		if !isPrefix {
			return buf, nil
		}
	}
}

func (c *Conn) dispatch(ctx context.Context, m *message) {
	reply := &message{ID: m.ID}
	h, ok := c.handlers[m.Method]
	switch {
	case !ok:
		reply.Error = &Error{Code: CodeMethodNotFound, Message: "未知的方法 " + m.Method}
	default:
		if c.Gate != nil {
			if err := c.Gate(m.Method); err != nil {
				reply.Error = asError(err)
				break
			}
		}
		res, err := h(ctx, m.Params)
		if err != nil {
			reply.Error = asError(err)
			break
		}
		raw, err := json.Marshal(res)
		if err != nil {
			reply.Error = &Error{Code: CodeInternal, Message: err.Error()}
			break
		}
		reply.Result = raw
	}
	if err := c.write(reply); err != nil {
		c.log.Warn("回复失败", "method", m.Method, "err", err)
	}
}

func asError(err error) *Error {
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	return &Error{Code: CodeApp, Message: err.Error()}
}

// Decode 解析参数，不认识的字段报错：core 不信任界面传来的任何值（5.4）。
func Decode(params json.RawMessage, v any) error {
	if len(params) == 0 {
		params = json.RawMessage("{}")
	}
	dec := json.NewDecoder(bytes.NewReader(params))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return &Error{Code: CodeInvalidParams, Message: "参数不对：" + err.Error()}
	}
	return nil
}
