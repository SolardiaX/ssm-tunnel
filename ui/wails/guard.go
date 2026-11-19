package main

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
)

// Wails v3 不对前端做任何调用限制：任何脚本都能按名字调用已注册服务的所有导出方法，
// 内置 runtime 的剪贴板、浏览器、窗口、对话框等也全部开放。而界面显示的 EC2 Name 标签
// 是账号里任何有 ec2:CreateTags 权限的人都能改的——一旦渲染出错被注入脚本，就能读剪贴板
// （core 写进去的 RDP 密码）或调用危险方法。
//
// guard 排在 Wails 所有内部 middleware 之前（Assets.Middleware），对 /wails/ 下的请求做白名单：
//   - /wails/runtime：只放行 Call（且只能按名字调用 allowedMethods 里的方法）和 CancelCall；
//   - /wails/runtime.js、/wails/transport.js：静态脚本，放行；
//   - 其余 /wails/ 路径（stream、eventpayload、分片上传……）一律拒绝。
// 所有响应加上严格的 CSP。

// Wails runtime 请求的 object 编号（v3.1.0 pkg/application/messageprocessor.go）。
const (
	objCall       = 0
	objCancelCall = 10
	callBinding   = 0 // Call 对象下唯一的方法（messageprocessor_call.go 的 CallBinding）
)

// allowedMethods 是前端能调用的全部方法。新增方法必须加到这里，并保证它本身不暴露凭证、
// 会修改实例的操作在 Go 侧弹原生确认框（第 7 节第 12 条）。
var allowedMethods = map[string]bool{
	"main.UIService.State":      true,
	"main.UIService.Connect":    true,
	"main.UIService.Disconnect": true,
	"main.UIService.Info":       true,
	"main.UIService.Ready":      true,
}

// CSP：只加载 app 自己的资源，不允许内联脚本和 eval，不允许嵌入任何 frame。
const csp = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; " +
	"connect-src 'self'; frame-src 'none'; frame-ancestors 'none'; object-src 'none'; base-uri 'none'; form-action 'none'"

// 和 Wails 的 HTTPTransport 一样用 encoding/json 解析，避免两边解析结果不一致被绕过。
type runtimeRequest struct {
	Object *int            `json:"object"`
	Method *int            `json:"method"`
	Args   json.RawMessage `json:"args"`
}

type callOptions struct {
	MethodName string `json:"methodName"`
	MethodID   uint32 `json:"methodID"`
}

const maxRuntimeBody = 1 << 20

func guard(log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Security-Policy", csp)
			w.Header().Set("X-Content-Type-Options", "nosniff")
			path := r.URL.Path
			if !strings.HasPrefix(path, "/wails/") {
				next.ServeHTTP(w, r)
				return
			}
			switch path {
			case "/wails/runtime.js", "/wails/transport.js", "/wails/custom.js": // custom.js 在桌面模式下是 404
				next.ServeHTTP(w, r)
				return
			case "/wails/runtime":
				body, ok := checkRuntime(r)
				if !ok {
					log.Warn("拒绝前端调用", "path", path, "body", truncate(string(body), 200))
					http.Error(w, "forbidden", http.StatusForbidden)
					return
				}
				r.Body = io.NopCloser(bytes.NewReader(body))
				next.ServeHTTP(w, r)
				return
			}
			log.Warn("拒绝前端请求", "path", path)
			http.Error(w, "forbidden", http.StatusForbidden)
		})
	}
}

// checkRuntime 读出请求体并判断是否放行。返回读到的内容，放行时原样交给 Wails 处理。
func checkRuntime(r *http.Request) ([]byte, bool) {
	if r.Method != http.MethodPost {
		return nil, false
	}
	// 分片上传（WebView2 的大请求）和查询参数形式（WebKitGTK 的兜底）都不支持：
	// 我们的调用都很小，绕开这两条路就不用在这里重新实现它们的拼装逻辑。
	for h := range r.Header {
		if strings.HasPrefix(strings.ToLower(h), "x-wails-chunk") {
			return nil, false
		}
	}
	if r.URL.RawQuery != "" {
		return nil, false
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxRuntimeBody+1))
	if err != nil || len(body) == 0 || len(body) > maxRuntimeBody {
		return body, false
	}
	return body, allowRuntime(body)
}

func allowRuntime(body []byte) bool {
	var req runtimeRequest
	if err := json.Unmarshal(body, &req); err != nil || req.Object == nil || req.Method == nil {
		return false
	}
	switch *req.Object {
	case objCancelCall:
		return true
	case objCall:
		if *req.Method != callBinding {
			return false
		}
		var opt callOptions
		if err := json.Unmarshal(req.Args, &opt); err != nil {
			return false
		}
		// 只允许按名字调用：按 ID 调用时 Wails 用哈希查方法，这里没法可靠地对照白名单。
		return opt.MethodID == 0 && allowedMethods[opt.MethodName]
	}
	return false
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}
