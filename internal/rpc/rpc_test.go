package rpc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

// pipeClient 是测试里扮演界面的一端。
type pipeClient struct {
	w   io.WriteCloser
	r   *bufio.Scanner
	srv *Conn
}

func newPair(t *testing.T) *pipeClient {
	toSrvR, toSrvW := io.Pipe()
	toCliR, toCliW := io.Pipe()
	srv := NewConn(toSrvR, toCliW, nil)
	c := &pipeClient{w: toSrvW, r: bufio.NewScanner(toCliR), srv: srv}
	t.Cleanup(func() { toSrvW.Close(); toCliW.Close() })
	return c
}

func (c *pipeClient) send(t *testing.T, s string) {
	t.Helper()
	if _, err := c.w.Write([]byte(s + "\n")); err != nil {
		t.Fatal(err)
	}
}

func (c *pipeClient) recv(t *testing.T) map[string]any {
	t.Helper()
	if !c.r.Scan() {
		t.Fatal("没有收到消息")
	}
	var m map[string]any
	if err := json.Unmarshal(c.r.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestRequestResponse(t *testing.T) {
	c := newPair(t)
	c.srv.Handle("echo", func(_ context.Context, p json.RawMessage) (any, error) {
		var v struct {
			Msg string `json:"msg"`
		}
		if err := Decode(p, &v); err != nil {
			return nil, err
		}
		return map[string]string{"msg": v.Msg}, nil
	})
	c.srv.Handle("fail", func(context.Context, json.RawMessage) (any, error) { return nil, errors.New("出错了") })
	go c.srv.Serve(context.Background())

	c.send(t, `{"jsonrpc":"2.0","id":1,"method":"echo","params":{"msg":"hi"}}`)
	if m := c.recv(t); m["result"].(map[string]any)["msg"] != "hi" || m["id"].(float64) != 1 {
		t.Fatalf("%v", m)
	}
	c.send(t, `{"jsonrpc":"2.0","id":2,"method":"echo","params":{"msg":"hi","evil":true}}`)
	if m := c.recv(t); m["error"].(map[string]any)["code"].(float64) != CodeInvalidParams {
		t.Fatalf("不认识的参数字段要拒绝：%v", m)
	}
	c.send(t, `{"jsonrpc":"2.0","id":3,"method":"nope"}`)
	if m := c.recv(t); m["error"].(map[string]any)["code"].(float64) != CodeMethodNotFound {
		t.Fatalf("%v", m)
	}
	c.send(t, `{"jsonrpc":"2.0","id":"x","method":"fail"}`)
	if m := c.recv(t); m["error"].(map[string]any)["message"] != "出错了" || m["id"] != "x" {
		t.Fatalf("%v", m)
	}
	c.send(t, `not json`)
	if m := c.recv(t); m["error"].(map[string]any)["code"].(float64) != CodeParse {
		t.Fatalf("%v", m)
	}
}

func TestGate(t *testing.T) {
	c := newPair(t)
	ready := false
	c.srv.Handle("hello", func(context.Context, json.RawMessage) (any, error) { ready = true; return "ok", nil })
	c.srv.Handle("state.get", func(context.Context, json.RawMessage) (any, error) { return "state", nil })
	c.srv.Gate = func(m string) error {
		if m != "hello" && !ready {
			return &Error{Code: CodeNeedsHello, Message: "先 hello"}
		}
		return nil
	}
	go c.srv.Serve(context.Background())
	c.send(t, `{"jsonrpc":"2.0","id":1,"method":"state.get"}`)
	if m := c.recv(t); m["error"].(map[string]any)["code"].(float64) != CodeNeedsHello {
		t.Fatalf("%v", m)
	}
	c.send(t, `{"jsonrpc":"2.0","id":2,"method":"hello"}`)
	c.recv(t)
	c.send(t, `{"jsonrpc":"2.0","id":3,"method":"state.get"}`)
	if m := c.recv(t); m["result"] != "state" {
		t.Fatalf("%v", m)
	}
}

func TestNotifyAndCall(t *testing.T) {
	c := newPair(t)
	go c.srv.Serve(context.Background())

	go c.srv.Notify("notify", map[string]string{"title": "配置已重新加载"})
	if m := c.recv(t); m["method"] != "notify" || m["id"] != nil {
		t.Fatalf("通知没有 id：%v", m)
	}

	done := make(chan bool, 1)
	go func() {
		var res struct {
			OK bool `json:"ok"`
		}
		err := c.srv.Call(context.Background(), "confirm.request", map[string]string{"title": "确认"}, &res)
		done <- err == nil && res.OK
	}()
	m := c.recv(t)
	if m["method"] != "confirm.request" {
		t.Fatalf("%v", m)
	}
	idRaw, _ := json.Marshal(m["id"])
	c.send(t, `{"jsonrpc":"2.0","id":`+string(idRaw)+`,"result":{"ok":true}}`)
	select {
	case ok := <-done:
		if !ok {
			t.Fatal("界面的回复没有送达")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("超时")
	}
}

func TestServeReturnsOnEOF(t *testing.T) {
	srv := NewConn(strings.NewReader(""), io.Discard, nil)
	if err := srv.Serve(context.Background()); err != nil {
		t.Fatal(err)
	}
	// 管道关闭时，等待中的 Call 要返回错误，而不是永远挂住。
	r, w := io.Pipe()
	srv = NewConn(r, io.Discard, nil)
	errc := make(chan error, 1)
	go func() { errc <- srv.Call(context.Background(), "confirm.request", nil, nil) }()
	go srv.Serve(context.Background())
	time.Sleep(50 * time.Millisecond)
	w.Close()
	select {
	case err := <-errc:
		if err == nil {
			t.Fatal("应返回错误")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Call 挂住了")
	}
}

// 管道关闭时，进行中的请求要被取消（比如等浏览器授权的 SSO 登录），Serve 不能一直等它们自己超时。
func TestServeCancelsInFlightOnEOF(t *testing.T) {
	r, w := io.Pipe()
	srv := NewConn(r, io.Discard, nil)
	started := make(chan struct{})
	srv.Handle("slow", func(ctx context.Context, _ json.RawMessage) (any, error) {
		close(started)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Minute):
			return nil, errors.New("没有被取消")
		}
	})
	done := make(chan error, 1)
	go func() { done <- srv.Serve(context.Background()) }()
	w.Write([]byte(`{"jsonrpc":"2.0","id":"1","method":"slow"}` + "\n"))
	<-started
	w.Close()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("管道关闭后 Serve 还在等进行中的请求")
	}
}
