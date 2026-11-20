English | [简体中文](README.zh-CN.md)

# Windows UI (Phase 3)

C# · WPF + tray icon (`NotifyIcon` / H.NotifyIcon), Toast notifications (unpackaged apps must register an AUMID).
Runs `ssmt serve --stdio` as a child process and communicates over JSON-RPC (design document 5.4).

Packaging: MSIX or MSI, with all three programs Authenticode-signed.
