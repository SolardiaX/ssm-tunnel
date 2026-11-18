# macOS 界面（阶段 2）

Swift · AppKit（`NSStatusItem` + `NSMenu`）+ SwiftUI 窗口，`LSUIElement`。
以子进程运行 `ssmt serve --stdio`，通过 JSON-RPC 通信（设计文档 5.4）。
界面不读写配置、不调用 AWS、不处理任何凭证或密钥。

打包：`SSM Tunnel.app/Contents/Helpers/` 下放 `ssmt` 和 `session-manager-plugin`，全部签名并公证。
