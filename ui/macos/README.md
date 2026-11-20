English | [简体中文](README.zh-CN.md)

# macOS UI (Phase 2)

Swift · AppKit (`NSStatusItem` + `NSMenu`) + SwiftUI windows, `LSUIElement` (not shown in the Dock).
Runs `Contents/Helpers/ssmt serve --stdio` as a child process and communicates over JSON-RPC; see [`docs/rpc-protocol.md`](../../docs/rpc-protocol.md) for the protocol.
The UI doesn't read or write the config, doesn't call AWS, and doesn't handle any credentials or keys (design document 5.2).

## Building

```sh
make macos-app            # output in build/SSM Tunnel.app (ad-hoc signed)
UNIVERSAL=1 make macos-app  # arm64 + x86_64
```

Requires Xcode. The script uses `DEVELOPER_DIR=/Applications/Xcode.app/Contents/Developer` and doesn't change the system's `xcode-select`.
When debugging the UI, you can open `ui/macos/Package.swift` directly in Xcode and set the environment variable `SSMT_PATH` to point at an `ssmt`.

## Files

| File | Contents |
|---|---|
| `CoreClient.swift` | Starts the core, line-delimited JSON-RPC, replies to `confirm.request`; the core's stderr goes to `~/Library/Logs/ssm-tunnel/core.log` |
| `AppController.swift` | The menu (4.4): accounts, tunnels grouped by profile · region, connection info, SSH key, SSH config, bottom actions; offers "Restart" when the core exits unexpectedly |
| `ScanWindow.swift` | Instance discovery confirmation dialog (4.3); appends only the selected new instances |
| `Notifier.swift` | System notifications, with "Sign In Again" and "Connect Anyway" buttons |
| `UI.swift` | Small helpers for menu items, icons, confirmation dialogs, etc. |
| `AboutWindow.swift`, `DetailsWindow.swift` | The About and Details windows (SwiftUI) |
| `L10n.swift` | Localization: string lookup, `Msg` from the core, the language setting |
| `Resources/<lang>.lproj/Localizable.strings` | UI strings, English (`en`, also the fallback) and Simplified Chinese (`zh-Hans`) |

## Localization

Every user-visible string goes through `L("key", args)`; keys are semantic (`menu.quit`) and placeholders are named (`{count}`). Messages from the core arrive as `{key, args}` and are looked up as `msg.<key>` in the same tables (see `docs/rpc-protocol.md`, "Messages"). The language follows the system by default and can be changed under Settings ▸ Language; the change applies at once.

When adding text: add the key to both `Localizable.strings` files. For a new core message, add its English template to `internal/msg/catalog.go` too; `go test ./internal/msg` checks that both UI tables have every core key with the same placeholders and that the English text matches.

## Packaging

`Contents/MacOS/SSMTunnel` (UI), `Contents/Helpers/ssmt` (core), `Contents/Helpers/session-manager-plugin`.
The plugin is the version pinned in `third_party/session-manager-plugin/` (when missing, `tools/fetch-plugin.sh` is called automatically to download and verify it; see the README there), keeping AWS's own signature; the license files go in `Contents/Resources/session-manager-plugin/`.
Only if the download fails does it fall back to copying the locally installed one (with a warning); `FETCH_PLUGIN=0` skips the download.
Official distribution requires switching to Developer ID signing and notarization.

## GUI Tests

Debug builds include a test driver (`SelfTest.swift`, `#if DEBUG`, absent from release builds). It triggers menu items with `NSMenu.performActionForItem` — the same path as a user click — and checks how the menu changes with state. Menu titles are compared through the string tables, so every scenario runs in either language (`SSMT_UI_LANG=en` or `zh-Hans`). Scenarios:

- `SSMT_UI_SELFTEST=<tunnel name>`: menu loading and connection info → refreshing while the menu is open doesn't empty it → connect via the menu → the account section shows signed in → SSH through the tunnel and watch the connection count → disconnect via the menu → quit via the menu (should exit right after the core winds down).
- `SSMT_UI_SELFTEST=@instances`: instance status. Put one healthy instance and one nonexistent instance (`gone-box`, any made-up instance ID) in the config, and preset automatic sign-in in the state file (`{"logged_in_profiles":["<profile>"],"auto_login":true}`). Checks that every tunnel gets instance status, and that the nonexistent instance shows "Instance no longer exists" and can't be connected. Read-only queries; no sessions are created.
- `SSMT_UI_SELFTEST=@empty`: no tunnels in the config yet (a new user's initial state: the config file doesn't exist or the profile has no tunnels). The menu isn't empty at launch, the snapshot loads normally, the menu says "No tunnels in the config yet", and quit via the menu works. Doesn't connect to any AWS instance.
- `SSMT_UI_SELFTEST=@lang`: switching the language applies to the menu at once, in both directions; region names and core messages are translated; unknown keys fall back. Doesn't save the choice.
- `SSMT_UI_SELFTEST=@about` / `@details` / `@scan`: the About window (diagnostics are English and contain no home directory, account or instance IDs), the Details window, the scan window. `@scan` is read-only but calls AWS.

Every scenario starts by checking "the menu isn't empty at launch": AppKit won't show an empty menu at all, so clicking the icon would do nothing.
They don't touch the system clipboard or send system notifications (notification permission isn't requested when running unpackaged).

```sh
make macos-app && (cd ui/macos && swift build)
HOME=<temporary directory, with .aws symlinked to the real ~/.aws> \
SSMT_PATH="$PWD/build/SSM Tunnel.app/Contents/Helpers/ssmt" \
SSMT_UI_SELFTEST=<tunnel name or @empty> ui/macos/.build/debug/SSMTunnel
# add SSMT_UI_SELFTEST_QUIT_CONNECTED=1: quit while the tunnel is still connected, verifying that tunnels are closed and sessions ended before exit
```

The `<tunnel name>` scenario creates a real SSM session to a real instance and pushes a public key, so make sure the target instance can be used for testing before running it; the `@empty` scenario doesn't connect to any instance.

## Not Done Yet

- Modal interactions such as the scan confirmation window, confirmation dialogs, and notification buttons are not yet covered by the test driver
