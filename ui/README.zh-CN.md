[English](README.md) | 简体中文

# 托盘 app

Go，一个单独的模块（`ssm-tunnel/ui`）。托盘菜单用各平台自己的：macOS 上是通过 cgo 构建的 `NSStatusItem` +
`NSMenu`、提示面板和通知；Windows 和 Linux 暂时用 Viva 的托盘图标。窗口（详情、实例发现、关于、许可证，以及 macOS
以外的对话框）用 [Viva](https://github.com/vivaui/viva)（Apache-2.0）绘制。macOS 上 app 设为 `LSUIElement`
（不在 Dock 里显示）。以子进程运行 `ssmt serve --stdio`，通过 JSON-RPC 通信，协议见
[`docs/rpc-protocol.zh-CN.md`](../docs/rpc-protocol.zh-CN.md)。界面不读写配置、不调用 AWS、不处理任何凭证或密钥
（设计文档 5.2）。

## 构建

```sh
make macos-app              # 产物在 build/SSM Tunnel.app（ad-hoc 签名）
UNIVERSAL=1 make macos-app  # arm64 + x86_64
make ui-demo                # 用虚构的演示数据运行，不启动 core，也不连 AWS
make lint test              # 同时对这个模块做 vet（macOS、Windows、Linux）和测试
```

需要 Go 和 Xcode 命令行工具（cgo 要用 clang 和 macOS SDK）。单独运行界面（在这里 `go run .`）时，用 `SSMT_PATH`
指向一个 `ssmt`。

## 文件

| 文件 | 内容 |
|---|---|
| `main.go`、`controller.go`、`core.go` | 启动、状态、以子进程运行 core（它的 stderr 写到 `~/Library/Logs/ssm-tunnel/core-stderr.log`），core 退出时提供"重启" |
| `model.go` | RPC 数据结构 |
| `menu.go`、`display.go` | 平台无关的菜单模型（4.4）和显示规则（状态文字、颜色、图标） |
| `tray_darwin.{go,m}` | macOS 菜单：按模型构建的 `NSStatusItem` + `NSMenu` |
| `tray_viva.go`、`tray_other.go` | 其他平台：Viva 的托盘图标和系统普通菜单 |
| `actions.go`、`scan.go`、`details.go`、`about.go`、`dialog.go`、`windows.go` | 用户操作和各个窗口 |
| `hints.go`、`hint_darwin.{go,m}`、`hint_viva.go`、`notify.go` | 操作提示（4.4）和系统通知 |
| `theme*.go`、`theme_darwin.m`、`lucide.go`、`icons.go` | 窗口外观：macOS 上的系统颜色、窗口材质、`NSAlert` 和 SF Symbols；其他平台用 Lucide 图标；托盘图标 |
| `l10n.go`、`Resources/<语言>.lproj/Localizable.strings` | 本地化：英文（`en`，也是兜底）和简体中文（`zh-Hans`） |
| `Resources/AppIcon.icns` | app 图标，由 `tools/gen-icon.swift` 生成 |
| `packaging/macos/build-app.sh` | 组装 app 包并签名（`make macos-app`） |

## 本地化

所有用户可见的文字都经过 `L("key", args)`；key 是语义化的（`menu.quit`），占位符带名字（`{count}`）。core 发来的消息是
`{key, args}`，在同一张表里按 `msg.<key>` 查找（见 `docs/rpc-protocol.zh-CN.md` 的"消息"一节）。语言默认跟随系统，
可以在 设置 ▸ 语言 里切换，立即生效。

新增文字时：两个 `Localizable.strings` 都要加上这个 key。新增 core 消息时，还要在 `internal/msg/catalog.go` 里加上英文模板；
`go test ./internal/msg` 会检查两种语言的界面表都有 core 的每个 key、占位符一致、英文文字一致。

## 打包

`Contents/MacOS/SSMTunnel`（界面）和 `Contents/Helpers/ssmt`（core）。没有单独的 plugin 二进制：session-manager-plugin
的源码编译进了 `ssmt`，每个会话由 `ssmt session-worker` 运行（设计文档 5.1）。所有链接进来的代码（包括 Viva）的许可证和
NOTICE 文件放在 `Contents/Resources/Licenses/`。正式分发需要改用 Developer ID 签名并公证。

## 测试

`go test ./...`（`make test` 的一部分）运行 `ui_test.go` 里的自测，不需要 core、AWS 或登录：用虚构状态检查两种语言的菜单、
操作提示、辅助函数，并通过 Viva 的测试驱动检查各窗口页面。

测试构建（`go build -tags vivahead`，正式构建里没有）可以自己打开界面，用来检查真实外观：`SSMT_UI_OPEN=menu`、`details`、
`scan`、`about`、`licenses`、`dialog`、`hints` 等（见 `headless.go`），配合
`SSMT_UI_DEMO=<go run ./tools/demostate 生成的文件>` 使用虚构状态。`SSMT_UI_OPEN=shot` 用来拍 README 截图
（`tools/readme-shots.sh`）。截图只截 app 自己的窗口，从不截全屏。

## 尚未完成

- Windows 上的原生托盘菜单（Win32，自绘以支持颜色和列）。
- 对真实 core 和实例的端到端自测（连接、经隧道 SSH、断开、退出），以前的 Swift app 有这项。
