package main

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAllowRuntime(t *testing.T) {
	cases := []struct {
		body string
		ok   bool
	}{
		{`{"object":0,"method":0,"args":{"call-id":"a","methodName":"main.UIService.State","args":[]}}`, true},
		{`{"object":10,"method":0,"args":{"call-id":"a"}}`, true},
		{`{"object":0,"method":0,"args":{"call-id":"a","methodName":"main.UIService.ServiceStartup"}}`, false},
		{`{"object":0,"method":0,"args":{"call-id":"a","methodID":12345}}`, false},
		{`{"object":0,"method":0,"args":{"methodName":"main.UIService.State","methodID":1}}`, false},
		{`{"object":0,"method":1,"args":{"methodName":"main.UIService.State"}}`, false},
		{`{"object":1,"method":1}`, false}, // Clipboard.Text
		{`{"object":9,"method":0,"args":{"url":"x"}}`, false},
		{`{"object":3,"method":0,"args":{"name":"x"}}`, false},
		// 重复键：encoding/json 取最后一个，和 Wails 的解析一致
		{`{"object":0,"method":0,"args":{"methodName":"main.UIService.State"},"object":1}`, false},
		{`{"object":1,"method":1,"object":0,"method":0,"args":{"methodName":"main.UIService.State"}}`, true},
		// 键名大小写：encoding/json 不区分，Wails 也一样
		{`{"OBJECT":0,"Method":0,"args":{"MethodName":"main.UIService.State"}}`, true},
		{`{"object":0,"method":0,"args":{"methodName":"main.UIService.State","MethodName":"main.UIService.Evil"}}`, false},
		{`not json`, false},
		{`{}`, false},
	}
	for _, c := range cases {
		if got := allowRuntime([]byte(c.body)); got != c.ok {
			t.Errorf("%s：期望 %v，得到 %v", c.body, c.ok, got)
		}
	}
}

func TestGuardPaths(t *testing.T) {
	var reached []string
	h := guard(slog.New(slog.NewTextHandler(io.Discard, nil)))(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached = append(reached, r.URL.Path)
		b, _ := io.ReadAll(r.Body)
		w.Write(b) // 放行时请求体要原样交给 Wails
	}))
	do := func(method, target string, body string, hdr map[string]string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, target, strings.NewReader(body))
		for k, v := range hdr {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	ok := `{"object":0,"method":0,"args":{"methodName":"main.UIService.State"}}`
	if w := do("POST", "/wails/runtime", ok, nil); w.Code != 200 || w.Body.String() != ok {
		t.Fatalf("白名单调用应放行且请求体不变：%d %q", w.Code, w.Body.String())
	}
	if w := do("GET", "/index.html", "", nil); w.Code != 200 || w.Header().Get("Content-Security-Policy") == "" {
		t.Fatal("页面要放行并带 CSP")
	}
	for _, c := range []struct {
		method, target, body string
		hdr                  map[string]string
	}{
		{"POST", "/wails/runtime", ok, map[string]string{"x-wails-chunk-id": "a"}},
		{"POST", "/wails/runtime?object=1&method=1", "", nil},
		{"POST", "/wails/runtime?x=1", ok, nil},
		{"GET", "/wails/runtime", ok, nil},
		{"POST", "/wails/runtime", strings.Repeat(" ", maxRuntimeBody) + ok, nil},
		{"GET", "/wails/stream/poll", "", nil},
		{"POST", "/wails/stream/send", "", nil},
		{"GET", "/wails/eventpayload/1", "", nil},
		{"GET", "/wails/anything", "", nil},
	} {
		if w := do(c.method, c.target, c.body, c.hdr); w.Code != http.StatusForbidden {
			t.Errorf("%s %s 应被拒绝，得到 %d", c.method, c.target, w.Code)
		}
	}
}
