[English](README.md) | 简体中文

# macOS 界面（阶段 2）

Swift · AppKit（`NSStatusItem` + `NSMenu`）+ SwiftUI 窗口，`LSUIElement`（不在 Dock 里显示）。
以子进程运行 `Contents/Helpers/ssmt serve --stdio`，通过 JSON-RPC 通信，协议见 [`docs/rpc-protocol.zh-CN.md`](../../docs/rpc-protocol.zh-CN.md)。
界面不读写配置、不调用 AWS、不处理任何凭证或密钥（设计文档 5.2）。

## 构建

```sh
make macos-app            # 产物在 build/SSM Tunnel.app（ad-hoc 签名）
UNIVERSAL=1 make macos-app  # arm64 + x86_64
```

需要安装 Xcode。脚本用 `DEVELOPER_DIR=/Applications/Xcode.app/Contents/Developer`，不改系统的 `xcode-select`。
调试界面时可以直接用 Xcode 打开 `ui/macos/Package.swift`，并设置环境变量 `SSMT_PATH` 指向一个 `ssmt`。

## 文件

| 文件 | 内容 |
|---|---|
| `CoreClient.swift` | 启动 core、每行一条的 JSON-RPC、回复 `confirm.request`；core 的 stderr 写到 `~/Library/Logs/ssm-tunnel/core.log` |
| `AppController.swift` | 菜单（4.4）：账号、按 profile · region 分组的隧道、连接信息、SSH 密钥、SSH 配置、底部操作；core 意外退出时提供"重新启动" |
| `ScanWindow.swift` | 实例发现确认框（4.3），只追加勾选的新实例 |
| `Notifier.swift` | 系统通知，带"重新登录""仍然尝试连接"按钮 |
| `UI.swift` | 菜单项、图标、确认框等小工具 |
| `AboutWindow.swift`、`DetailsWindow.swift` | 关于窗口和详情窗口（SwiftUI） |
| `L10n.swift` | 本地化：字符串查找、core 发来的 `Msg`、语言设置 |
| `Resources/<语言>.lproj/Localizable.strings` | 界面字符串，英文（`en`，也是回退语言）和简体中文（`zh-Hans`） |

## 本地化

所有用户能看到的文字都经过 `L("key", args)`；key 按含义命名（`menu.quit`），占位符是具名的（`{count}`）。core 发来的消息是 `{key, args}`，在同一张表里按 `msg.<key>` 查找（见 `docs/rpc-protocol.zh-CN.md` 的"消息"一节）。语言默认跟随系统，可以在 设置 ▸ 语言 里更改，立即生效。

新增文字时：在两个 `Localizable.strings` 里都加上这个 key。新增 core 消息时，还要在 `internal/msg/catalog.go` 里加英文模板；`go test ./internal/msg` 会检查界面的两张表都包含所有 core key、占位符一致、英文文本相同。

## 打包

`Contents/MacOS/SSMTunnel`（界面）、`Contents/Helpers/ssmt`（core）、`Contents/Helpers/session-manager-plugin`。
plugin 用 `third_party/session-manager-plugin/` 里锁定的版本（缺少时自动调用 `tools/fetch-plugin.sh` 下载并校验，见那里的 README），保留 AWS 自己的签名；许可证文件放在 `Contents/Resources/session-manager-plugin/`。
下载失败时才退回复制本机安装的那份（会提示）；`FETCH_PLUGIN=0` 可以跳过下载。
正式分发要换成 Developer ID 签名并公证。

## GUI 测试

Debug 构建里有一个测试驱动（`SelfTest.swift`，`#if DEBUG`，发布构建里没有）。它用 `NSMenu.performActionForItem` 触发菜单项——和用户点击走同一条路径——检查菜单随状态的变化。菜单标题通过字符串表比对，所以每个场景都能在两种语言下运行（`SSMT_UI_LANG=en` 或 `zh-Hans`）。场景：

- `SSMT_UI_SELFTEST=<隧道名>`：菜单加载与连接信息 → 菜单打开期间刷新不清空菜单 → 通过菜单连接 → 账号区显示已登录 → 通过隧道 SSH，观察连接数 → 通过菜单断开 → 通过菜单退出（应在 core 收尾后立刻退出）。
- `SSMT_UI_SELFTEST=@instances`：实例状态。配置里放一台正常的实例和一台不存在的实例（`gone-box`，随便写一个实例 ID），状态文件里预置自动登录（`{"logged_in_profiles":["<profile>"],"auto_login":true}`）。检查所有隧道都拿到实例状态、不存在的实例显示"实例已不存在"且不能连接。只读查询，不建立会话。
- `SSMT_UI_SELFTEST=@empty`：配置里还没有隧道（新用户的初始状态，配置文件不存在或 profile 下没有隧道）。启动瞬间菜单不为空、快照能正常加载、菜单提示"配置里还没有隧道"、通过菜单退出。不连 AWS 实例。
- `SSMT_UI_SELFTEST=@lang`：切换语言后菜单立即跟着变，来回切都可以；region 名和 core 消息都有翻译；不认识的 key 能回退。不保存所选语言。
- `SSMT_UI_SELFTEST=@about` / `@details` / `@scan`：关于窗口（诊断信息是英文，且不含用户目录、账号 ID、实例 ID）、详情窗口、扫描窗口。`@scan` 只读，但会调用 AWS。

每个场景开头都会检查"启动瞬间菜单不为空"：空菜单 AppKit 根本不会显示，用户点了图标没反应。
不碰系统剪贴板，不发系统通知（未打包运行时不请求通知权限）。

```sh
make macos-app && (cd ui/macos && swift build)
HOME=<临时目录，.aws 软链接到真实的 ~/.aws> \
SSMT_PATH="$PWD/build/SSM Tunnel.app/Contents/Helpers/ssmt" \
SSMT_UI_SELFTEST=<隧道名 或 @empty> ui/macos/.build/debug/SSMTunnel
# 加 SSMT_UI_SELFTEST_QUIT_CONNECTED=1：隧道还连着时直接退出，验证退出前会断开隧道、结束会话
```

`<隧道名>` 场景会对真实实例建立 SSM 会话并推送公钥，跑之前确认目标实例可以用来测试；`@empty` 场景不连实例。

## 尚未做

- 扫描确认窗口、确认框、通知按钮这类模态交互还没有纳入测试驱动
