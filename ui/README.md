English | [简体中文](README.zh-CN.md)

# Tray app

Go, a module of its own (`ssm-tunnel/ui`). The tray menu is the platform's own: on macOS an `NSStatusItem` with
an `NSMenu`, the hint panel and notifications, built through cgo; on Windows and Linux Viva's status item for now. The
windows (Details, instance discovery, About, licenses, dialogs elsewhere than macOS) are drawn with
[Viva](https://github.com/vivaui/viva) (Apache-2.0). On macOS the app is `LSUIElement` (not shown in the Dock).
It runs `ssmt serve --stdio` as a child process and talks to it over JSON-RPC (see
[`docs/rpc-protocol.md`](../docs/rpc-protocol.md)). The UI doesn't read or write the config, doesn't call AWS,
and doesn't handle any credentials or keys (design document 5.2).

## Building

```sh
make macos-app              # build/SSM Tunnel.app (ad-hoc signed)
UNIVERSAL=1 make macos-app  # arm64 + x86_64
make ui-demo                # run it with made-up demo data, without the core or AWS
make lint test              # also vets (macOS, Windows, Linux) and tests this module
```

Needs Go and the Xcode command line tools (clang and the macOS SDK, for cgo). When running the UI on its own
(`go run .` here), point `SSMT_PATH` at an `ssmt`.

## Files

| File | Contents |
|---|---|
| `main.go`, `controller.go`, `core.go` | Startup, the state, the core as a child process (its stderr goes to `~/Library/Logs/ssm-tunnel/core-stderr.log`), "Restart" when it exits |
| `model.go` | The RPC data structures |
| `menu.go`, `display.go` | The menu (4.4) as a platform-neutral model, and the display rules (state text, colors, icons) |
| `tray_darwin.{go,m}` | The macOS menu: `NSStatusItem` + `NSMenu` built from the model |
| `tray_viva.go`, `tray_other.go` | Elsewhere: Viva's status item with the system's plain menu |
| `actions.go`, `scan.go`, `details.go`, `about.go`, `dialog.go`, `windows.go` | User actions, and the windows |
| `hints.go`, `hint_darwin.{go,m}`, `hint_viva.go`, `notify.go` | Operation hints (4.4) and system notifications |
| `theme*.go`, `theme_darwin.m`, `lucide.go`, `icons.go` | The windows' look: system colors, window material, `NSAlert` and SF Symbols on macOS; Lucide icons elsewhere; the tray icon |
| `l10n.go`, `Resources/<lang>.lproj/Localizable.strings` | Localization: English (`en`, also the fallback) and Simplified Chinese (`zh-Hans`) |
| `Resources/AppIcon.icns` | The app icon, from `tools/gen-icon.swift` |
| `packaging/macos/build-app.sh` | Assembles and signs the app bundle (`make macos-app`) |

## Localization

Every user-visible string goes through `L("key", args)`; keys are semantic (`menu.quit`) and placeholders are named
(`{count}`). Messages from the core arrive as `{key, args}` and are looked up as `msg.<key>` in the same tables (see
`docs/rpc-protocol.md`, "Messages"). The language follows the system by default and can be changed under Settings ▸
Language; the change applies at once.

When adding text: add the key to both `Localizable.strings` files. For a new core message, add its English template to
`internal/msg/catalog.go` too; `go test ./internal/msg` checks that both UI tables have every core key with the same
placeholders and that the English text matches.

## Packaging

`Contents/MacOS/SSMTunnel` (UI) and `Contents/Helpers/ssmt` (core). There is no separate plugin binary: the
session-manager-plugin source is compiled into `ssmt`, which runs each session as `ssmt session-worker` (design doc
5.1). The licenses and NOTICE files of everything linked in, Viva's included, go in `Contents/Resources/Licenses/`.
Official distribution requires switching to Developer ID signing and notarization.

## Tests

`go test ./...` (part of `make test`) runs the self-tests in `ui_test.go` without a core, AWS or sign-in: the menu
for a made-up state in both languages, hints, helpers, and the windows' pages through Viva's test driver.

Test builds (`go build -tags vivahead`, never release builds) open things on their own for checking the real look:
`SSMT_UI_OPEN=menu`, `details`, `scan`, `about`, `licenses`, `dialog`, `hints` and others (see `headless.go`), with
`SSMT_UI_DEMO=<file from go run ./tools/demostate>` for made-up state. `SSMT_UI_OPEN=shot` takes the README
screenshots (`tools/readme-shots.sh`). Screenshots capture only the app's own windows, never the whole screen.

## Not Done Yet

- A native tray menu on Windows (Win32, owner-drawn for colors and columns).
- An end-to-end self-test against a real core and instance (connect, SSH through the tunnel, disconnect, quit), as
  the earlier Swift app had.
