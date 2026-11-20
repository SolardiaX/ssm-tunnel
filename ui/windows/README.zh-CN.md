[English](README.md) | 简体中文

# Windows 界面（阶段 3）

C# · WPF + 托盘图标（`NotifyIcon` / H.NotifyIcon），Toast 通知（非打包应用需注册 AUMID）。
以子进程运行 `ssmt serve --stdio`，通过 JSON-RPC 通信（设计文档 5.4）。

打包：MSIX 或 MSI，三个程序都做 Authenticode 签名。
