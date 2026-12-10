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

// ProtocolVersion is the protocol version between the UI and the core. Mismatched versions refuse to
// work (5.4).
const ProtocolVersion = 1

// maxLine is the size limit for a single message.
const maxLine = 4 << 20

// Error codes: the standard JSON-RPC 2.0 codes plus this protocol's own -32000 range.
const (
	CodeParse          = -32700
	CodeInvalidRequest = -32600
	CodeMethodNotFound = -32601
	CodeInvalidParams  = -32602
	CodeInternal       = -32603
	CodeApp            = -32000 // application error; Data carries the reason
	CodeNeedsHello     = -32001
	CodeVersion        = -32002
	CodeNeedsForce     = -32003 // pre-check failed; the UI may offer "connect anyway"
	CodeNeedsLogin     = -32004 // the profile's credentials are invalid or expired; the UI prompts to sign in first (data.profile)
	CodeConflict       = -32010 // config.update: the config file changed since config.get; the UI reloads the settings
	CodeInvalidConfig  = -32011 // config.update: the change would make the config invalid; nothing was written
)

// Error is a JSON-RPC error object.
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

// Handler handles one request. A returned error that is not an *Error is treated as CodeApp.
type Handler func(ctx context.Context, params json.RawMessage) (any, error)

// Conn is a JSON-RPC connection (one message per line). The core uses it to talk to the UI over
// stdin/stdout, without listening on any socket or port (5.4).
type Conn struct {
	r   *bufio.Reader
	w   io.Writer
	wmu sync.Mutex
	log *slog.Logger

	handlers map[string]Handler
	// Gate is called before each request is handled (e.g. to require hello first); an error rejects it.
	Gate func(method string) error

	pmu     sync.Mutex
	pending map[string]chan *message
	nextID  int
}

// NewConn creates a connection.
func NewConn(r io.Reader, w io.Writer, log *slog.Logger) *Conn {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Conn{r: bufio.NewReaderSize(r, 64<<10), w: w, log: log, handlers: map[string]Handler{}, pending: map[string]chan *message{}}
}

// Handle registers a method.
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

// Notify sends a notification (no id, no reply awaited).
func (c *Conn) Notify(method string, params any) error {
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	return c.write(&message{Method: method, Params: raw})
}

// Call sends a request to the peer and waits for the reply (e.g. confirm.request).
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
			return errors.New("connection closed")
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

// Serve reads and dispatches messages until the peer closes (returns nil) or a read fails. Each
// request is handled in its own goroutine.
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
	// Once the UI closes the pipe, in-flight requests (such as an SSO sign-in waiting for browser
	// approval) are canceled immediately instead of making the core wait for them to time out.
	// Defers run last-in first-out: cancel first, then wait for handlers to finish.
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
			c.write(&message{ID: json.RawMessage("null"), Error: &Error{Code: CodeParse, Message: "unparseable message"}})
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
			c.log.Debug("ignoring notification from the UI", "method", m.Method)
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
			return nil, fmt.Errorf("message exceeds %d bytes", maxLine)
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
		reply.Error = &Error{Code: CodeMethodNotFound, Message: "unknown method " + m.Method}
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
		c.log.Warn("reply failed", "method", m.Method, "err", err)
	}
}

func asError(err error) *Error {
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	return &Error{Code: CodeApp, Message: err.Error()}
}

// Decode parses params and rejects unknown fields: the core trusts no value sent by the UI (5.4).
func Decode(params json.RawMessage, v any) error {
	if len(params) == 0 {
		params = json.RawMessage("{}")
	}
	dec := json.NewDecoder(bytes.NewReader(params))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return &Error{Code: CodeInvalidParams, Message: "invalid params: " + err.Error()}
	}
	return nil
}
