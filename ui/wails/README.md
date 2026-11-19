# Wails v3 界面原型

评估用 Wails v3（v3.1.0）做跨平台界面的原型，采用"原生托盘菜单 + 普通窗口"的折中方案：
托盘菜单放高频操作（账号状态、连接/断开、打开窗口），复杂界面放窗口。不做托盘弹出窗口。

core 仍是独立进程 `ssmt serve --stdio`，界面只是 JSON-RPC 客户端，和 Swift 版的边界相同。
独立的 go module，不影响 core 的依赖。

```sh
ui/wails/build-app.sh /tmp/ssmt-wails   # 组装 app 包并签名（ad-hoc）
go test ./...                          # 在 ui/wails 下：guard 的白名单测试
```

## 文件

| 文件 | 内容 |
|---|---|
| `core.go` | 启动 core 子进程、双向 JSON-RPC（`confirm.request` 在 Go 侧弹原生对话框） |
| `guard.go` | 前端调用白名单和 CSP（见下） |
| `service.go` | 前端唯一能调用的服务 `UIService` |
| `menu.go` | 原生托盘菜单 |
| `frontend/` | 窗口页面；`selftest.js` 是安全自检 |

## 安全：guard

Wails v3 不限制前端调用：任何脚本都能按名字调用已注册服务的所有导出方法，内置 runtime 的剪贴板、
浏览器、窗口、对话框也全部开放。界面显示的 EC2 Name 标签是别人能改的，一旦渲染出错被注入脚本，
就能读剪贴板（core 写进去的 RDP 密码）。

`guard.go` 作为 `Assets.Middleware`（排在 Wails 所有内部处理之前）：

- `/wails/runtime` 只放行 Call（只能按名字调用 `allowedMethods` 里的方法）和 CancelCall；
  分片上传、查询参数形式一律拒绝，不在这里重新实现 Wails 的拼装逻辑；
- 其余 `/wails/` 路径（stream、eventpayload……）拒绝；
- 所有响应加严格 CSP（不允许内联脚本、eval、远程资源、frame）。

前端只用 `textContent` / `createElement` 写入文字。Go → 前端的事件（`state`）不需要前端发任何 runtime 请求。

## 自检

```sh
SSMT_PROTO_SELFTEST=1 [SSMT_PROTO_CONNECT=<隧道名>] "SSM Tunnel (Wails).app/Contents/MacOS/SSMTunnelWails"
```

窗口里模拟注入脚本会做的事，逐项确认被拦住（必须是 guard 的 403 或 CSP，而不是别的原因失败），
可选地通过白名单方法真实连接、断开一条隧道。`SSMT_PROTO_DUMP=1` 把托盘菜单结构打到 stderr。

## 原型结论（macOS，2026-11-19）

| 项目 | 结果 |
|---|---|
| 调用白名单 | 自检 24 项全过：剪贴板读写、打开链接、改窗口、对话框、发事件、退出、白名单外方法、按 ID 调用、stream、直接 POST、分片 / 查询参数 / 重复键绕过、远程脚本、内联脚本、eval 全部被拦；Name 标签里的 HTML 只显示为文字 |
| 真实隧道 | 通过白名单方法连接 docker-test、取连接信息、断开都正常，没有残留 plugin 进程 |
| 签名 | 不用 `--deep` 自己签：plugin 保留 Amazon 签名（TeamIdentifier 94KV3E626L），`codesign --verify --strict --deep` 通过 |
| 子进程生命周期 | 界面被 SIGKILL 后 core 读到 stdin 关闭自己退出，不留孤儿进程；单实例生效 |
| 体积 | 界面二进制 8.6 MB（Swift 版 0.8 MB）；app 包 47 MB，主要是 core 和 plugin |
| 常驻内存（窗口已加载、隐藏） | 界面进程约 28 MB + WebKit 三个进程约 39 MB，合计约 67 MB；Swift 原生菜单版约 12 MB。core 两边相同，约 13 MB |

没验证的：Windows / Linux（需要对应机器）、通知按钮、开机自启、托盘菜单的实际手感（托盘图标在本机被刘海挡住，没法截图）。
