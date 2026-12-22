English | [简体中文](rpc-protocol.zh-CN.md)

# UI ↔ Core JSON-RPC Protocol (Protocol Version 1)

Corresponds to 5.4 of the design document. The UI runs `ssmt serve --stdio` as a child process, and the two sides exchange [JSON-RPC 2.0](https://www.jsonrpc.org/specification) messages over stdin/stdout, **one per line** (UTF-8, terminated by `\n`, at most 4 MiB each). stderr is used only for the core's own logs; the UI may collect it but must not parse it.

- No socket or port is listened on.
- **Closing the pipe ends everything**: when the UI quits (stdin EOF), the core closes all tunnels, ends all child processes, and exits. If the core exits unexpectedly, the UI shows an error and offers "Restart".
- The core handles requests concurrently: the UI must not send other requests before receiving the reply to `hello`.
- **Messages never contain tokens, credentials, private keys, or RDP passwords.** To copy an RDP password, use `tunnel.copySecret`, and the core writes the clipboard itself.
- The core trusts no value from the UI: undefined fields in params are rejected (`-32602`), and tunnels can only be referenced by identities that already exist in the config.
- **The core never sends prose for display.** Text meant for the user is a message (`Msg`, below) that the UI translates.

## Messages

A `Msg` is a stable key plus named arguments:

```json
{"key":"tunnel.renamed","args":{"old":"web-1","new":"web"}}
```

- The UI looks the key up in its own catalog (`ui/Resources/<lang>.lproj/Localizable.strings`, as `msg.<key>`), fills the `{name}` placeholders and falls back to English, then to the key itself.
- The English templates live in `internal/msg/catalog.go`; they are what the CLI prints and what the English UI shows. `TestUICatalogs` checks that both UI languages have every key with the same placeholders.
- An `error` argument is untranslated detail (an AWS SDK error and so on). When the template doesn't contain `{error}`, the UI shows it after the message (as a notification body, or after ": " in a tooltip). For an AWS API error it is only `Code: message` (e.g. `InsufficientInstanceCapacity: Insufficient capacity.`); the SDK's full text, with the operation, retry count, HTTP status and request ID, goes to the core's log only.
- Argument values are strings, numbers, booleans, lists (joined with the language's list separator), or nested `Msg` objects (rendered in place).
- The generic key `error` (template `{error}`) wraps errors that have no key of their own.
- **Keys are part of the protocol**: never rename or repurpose one; add a new key instead.

## Handshake

```json
→ {"jsonrpc":"2.0","id":1,"method":"hello","params":{"protocol":1,"client":"SSM Tunnel.app 1.0"}}
← {"jsonrpc":"2.0","id":1,"result":{"protocol":1,"version":"1.0.0"}}
```

If the protocol versions differ, `-32002` is returned and the UI should suggest reinstalling. Any other request before the handshake returns `-32001`.

## Requests (UI → Core)

| Method | Params | Result | Description |
|---|---|---|---|
| `hello` | `{protocol, client}` | `{protocol, version}` | See above |
| `state.get` | `{}` | `{state: Snapshot, selfCheck: SelfCheck}` | Full state snapshot |
| `profile.login` | `{profile, force?}` | `{accountId}` | Opens the browser for authorization when SSO is invalid — call it only when the user clicked "Sign In". When `force` is true ("Sign In Again"), an SSO profile skips the identity check and opens the browser directly |
| `profile.logout` | `{profile}` | `{}` | Removes the profile from the automatic sign-in list; the credential cache stays in the AWS CLI / SDK |
| `discovery.scan` | `{profile, allRegions?}` | `ScanView` | Read-only; results are held in the core. When the config has no `regions`, scans every enabled region; when `allRegions` is true, scans all even if `regions` is set. Returns `-32004` when credentials are invalid, and the UI prompts the user to sign in first |
| `discovery.apply` | `{scanId, instanceIds: [...]}` | `{written}` | Appends only the selected new instances, and records the regions that have tunnels under this profile into its `regions`; errors if the scan result has expired |
| `tunnel.connect` | `{id, force?, startInstance?, noIdleTimeout?}` | `{}` | Returns immediately; progress is pushed via events. `force` is for "Connect Anyway". `startInstance` starts the instance first if it is stopped (`ec2:StartInstances`): send it **only after the user confirmed** "Start and Connect" |
| `tunnel.add` | `{from, remotePort, localPort?, name?, pushKey?, osUser?}` | `{id, name, localPort}` | Adds a port mapping: a tunnel for another `remotePort` of the instance of tunnel `from` (design doc 4.3, "Port mappings"). Empty `name` and `localPort` are chosen by the core; `pushKey` writes an `ssh` block (`osUser` defaults to the one of `from`). Applied at once, like a hot reload |
| `profile.add` | `{profile, regions?}` | `{}` | Adds a usable profile of `~/.aws/config` to the config with no tunnels (design doc 4.1, "Editing from the app"); refused when the config already has it |
| `profile.remove` | `{profile}` | `{removed: [names], hostKeys}` | Removes the profile and its tunnels from the config, like `tunnel.remove`. Send it **only after the user confirmed** |
| `regions.list` | `{profile}` | `{regions: [...]}` | The regions enabled in the profile's account (`ec2:DescribeRegions`), for the regions picker. `-32004` when the credentials are invalid or expired |
| `tunnel.remove` | `{ids: [...]}` | `{removed: [names], hostKeys}` | Removes the tunnels from the config, and the known_hosts entries of instances no remaining tunnel uses (4.3). Send it **only after the user confirmed**; running tunnels are disconnected first |
| `instance.stop` | `{id}` | `{}` | Stops the instance behind the tunnel (`ec2:StopInstances`) after disconnecting this core's tunnels on it. Send it **only after the user confirmed**. Returns once EC2 accepted the stop; the status follows in snapshots |
| `tunnel.disconnect` | `{id}` | `{}` | Returns only after wind-down completes (up to about 40 seconds) |
| `tunnel.disconnectAll` | `{}` | `{}` | |
| `tunnel.info` | `{id}` | `Info` | Connection info, **without the RDP password**; the UI copies it to the clipboard |
| `tunnel.details` | `{id, refresh?}` | `DetailsView` | Contents of the "Details" window: tunnel state and settings, more instance info (instance type, IPs, Availability Zone, launch time, instance profile, last SSM heartbeat), account ID. When `refresh` is true, the instance is queried again first, at least 10 seconds apart for the same tunnel; returns `-32004` when credentials are invalid. Instance info is not part of the snapshot |
| `tunnel.copySecret` | `{id}` | `{}` | The core writes the RDP password to the clipboard (with `org.nspasteboard.ConcealedType`, so clipboard managers don't keep it in history), and clears it after 60 seconds only if the clipboard hasn't changed. Currently implemented only on macOS; other platforms return an error |
| `sshkey.generate` | `{}` | `{path, fingerprint}` | Returns the existing key if there is one |
| `sshkey.rotate` | `{}` | `{path, fingerprint}` | |
| `hostkey.preview` | `{scope, id?}` | `HostKeyView` | Lists the records that would be removed from `~/.ssh/known_hosts`, without changing the file. `scope` is `tunnel` (requires `id`; use after an instance's OS is reinstalled), `all` (every instance in the config), or `stale` (in the config but the instance no longer exists; scans each profile, slower) |
| `hostkey.forget` | `{scope, id?}` | `HostKeyView` | Actually removes them. For `all` and `stale`, **preview first and have the user confirm** before calling |
| `rdp.list` | `{id}` | `{users: [...]}` | Lists the `ssmt-` accounts on the instance (needs credentials; runs a read-only script on the instance) |
| `rdp.forget` | `{id, users: [...]}` | `{deleted: [...]}` | Deletes these accounts. Destructive, **confirm every time**; accounts without the `ssmt-` prefix are rejected outright |
| `config.reload` | `{}` | `{}` | The result is pushed via `notify`; it reports once even if nothing changed (`config.unchanged`), and again if the file still has errors |
| `config.path` | `{}` | `{path}` | The UI opens it in the system editor |
| `config.get` | `{}` | `ConfigView` | The editable settings for the Settings window, with the file's `revision`. When the config has errors, `error` is set and there are no settings |
| `config.update` | `{revision, changes: [Change], dryRun?}` | `{revision?, disconnect?, renamed?}` | Validates and writes the changes (design doc 4.1, "Editing from the app"); with `dryRun` it only validates and reports the effects: `disconnect` (connected tunnels whose connection settings change) and `renamed` (`[{old, new}]`, the SSH alias changes). `revision` is the written file's. `-32010` when the file changed since `revision`, `-32011` when the result would be invalid |
| `settings.set` | `{key, value}` | `{}` | `key` is `autoLogin` (value `"true"`/`"false"`) or `ui.<name>` (the UI's own preferences, not interpreted by the core) |

## Events (Core → UI)

Notifications (no `id`):

| Method | Params | Description |
|---|---|---|
| `state.changed` | `{tunnel: TunnelStatus}` or `{accounts: true}` | A tunnel's state changed, and the UI refreshes the menu accordingly; or an account's sign-in status changed (credentials were verified during sign-in, connect, or scan), and the UI fetches the snapshot again |
| `notify` | `{level, tunnel?, profile?, key, args?, action?}` | An event that warrants a system notification; `key` and `args` are a `Msg`. `action` is the suggested button: `login` (Sign In Again; `profile` says which, or it follows from `tunnel`), `force-connect` (Connect Anyway), `start-connect` (Start and Connect: the instance is stopped; the UI confirms, then calls `tunnel.connect` with `startInstance`), `edit-config` (Edit Config), or absent for none |
| `login.prompt` | `{profile, url, userCode, expiresAt}` | During `profile.login` of an SSO profile: the AWS page to confirm the sign-in on and the code it shows. The UI opens the page only if it is an AWS sign-in page over https, and shows the code so the user can check it matches |
| `log` | `{level, tunnel, text}` | Diagnostic English for the UI's own log. Not translated and not meant for display |
| `scan.progress` | `{profile, stage, done, total, region?}` | Progress of an ongoing `discovery.scan`. `stage`: `auth` (checking credentials), `regions` (listing enabled regions), `scan` (scanning region by region; `done`/`total` are completed/total, `region` is the one just finished). The UI uses it to show progress in the scan window |

`level` is `info`, `warn`, or `error`.

Requests (core → UI, reply required):

| Method | Params | UI reply | Description |
|---|---|---|---|
| `confirm.request` | `Msg` | `{ok: bool}` | Operations that modify the instance (RDP credential provisioning) need user confirmation. The key gives the title; `<key>.body` and `<key>.ok` are the body and the confirm button, with the same args. The UI closing or not replying counts as a refusal |

## Data Structures

```jsonc
// Snapshot
{
  "accounts": [{"profile":"global","kind":"sso","allowed":true,"loggedIn":true,"accountId":"123456789012","expiresAt":"2026-11-19T21:40:00Z","inConfig":true},
               {"profile":"legacy","kind":"static","allowed":false,"reason":{"key":"profile.reason.static_keys"},"loggedIn":false,"inConfig":false}],
  // expiresAt: when the credentials expire (absent when they don't); the UI shows the time left. expired: true once past it (loggedIn is then false)
  // inConfig: this profile is used in config.yaml. The UI's account section shows only these, and puts the rest under "Other Profiles"; if there are none, all are shown
  "tunnels":  [TunnelStatus, ...],             // config order
  "groups":   [{"profile":"global","region":"ap-northeast-1","tunnels":["<tunnel id>", ...]}],
  "sshKey":   {"path":"~/.ssh/ssm-tunnel/id_ed25519","fingerprint":"SHA256:...","publicKey":"ssh-ed25519 AAAA... ssmt@host"},   // absent until the key is generated
  "config":   {"path":"/Users/x/.config/ssm-tunnel/config.yaml","error":{"key":"error","args":{"error":"line 18: ..."}}}, // on error, the last valid config stays in use
  "autoLogin": true,
  "plugin":   "/Applications/SSM Tunnel.app/Contents/Helpers/session-manager-plugin"
}

// TunnelStatus
{
  "id": "global/ap-northeast-1/i-0a1b2c3d4e5f67890:22",   // profile/region/target:remote_port; hot reload matches on it
  "name": "docker-test",
  "state": "connected",       // disconnected · connecting · connected · retrying · idle · server_idle · error · no_access
  "active": 2,                // current number of connections
  "localPort": 23001,
  "remotePort": 22,           // the port on the instance
  "pluginPort": 62195,
  "starting": false,          // with state connecting: waiting for a stopped instance the core started ("Starting instance…")
  "reason": "idle",           // why the session ended or is retrying, as a code: idle · user_stop · shutdown · server_idle · credentials · target_not_connected · throttled · access_denied · port_in_use · plugin_died · start_failed. The UI shows Msg "reason.<code>"
  "lastError": {"key":"error","args":{"error":"…"}},   // Msg; set only for reasons that count as errors
  "rdpUser": "ssmt-alice",    // when credential provisioning is on and has succeeded
  "rdpReady": true,           // the menu shows "•••••••• ready"; the UI never sees the plaintext
  "lastKeyPush": "2026-11-19T13:40:11+08:00",  // time of the most recent public key push
  "rev": 42,                  // increases with every status change the core publishes (all tunnels share one counter); state.changed and state.get can arrive out of order, so keep the higher rev
  "instance": {               // instance status; absent if never queried. Queried on successful sign-in, connect, or scan, and every 5 minutes
    "gone": false,            // the instance no longer exists in EC2 (or is terminated)
    "state": "running",       // EC2 state
    "registered": true,       // whether it is registered with SSM
    "pingStatus": "Online",   // SSM's cached value; a hint, not a guarantee
    "agentVersion": "3.3.4793.0", "oldAgent": false,   // oldAgent: below 3.0.222, supports only a single connection
    "platform": "Ubuntu 24.04", "checkedAt": "…"
  }
}

// SelfCheck
{"plugin":"/usr/local/bin/session-manager-plugin","pluginVersion":"1.2.835.0","testedVersion":"1.2.835.0","warnings":[Msg, ...]}
```

```jsonc
// HostKeyView
{"path":"/Users/x/.ssh/known_hosts","entries":[{"line":12,"host":"i-0a1b2c3d4e5f67890","keyType":"ssh-ed25519"}],
 "hashed":0,                          // number of hashed entries whose ownership can't be determined; tell the user to handle them by hand
 "skipped":{"global":{"key":"profile.credentials_invalid","args":{"profile":"global","error":"…"}}},    // profiles that couldn't be scanned for stale (Msg)
 "backup":"/Users/x/.ssh/known_hosts.ssm-tunnel-bak"}  // present only after an actual removal
```

```jsonc
// ScanView (scan confirmation dialog)
{"scanId":"…","profile":"global",
 "regions":["ap-northeast-1","us-west-2", …],  // regions actually scanned successfully
 "allRegions":true,                           // scanned every enabled region in the account; when false, the UI offers "Scan All Regions"
 "skipped":["me-central-1"],                  // regions without access (blocked by SCP, opt-in not enabled), skipped silently
 "regionNote":{"key":"scan.region_fallback","args":{"regions":["ap-northeast-1"]}},  // optional Msg, e.g. when ec2:DescribeRegions was denied
 "newRegions":["ap-northeast-1"],             // will be newly recorded into this profile's regions on write
 "failed":{"eu-west-1":Msg},                  // regions that actually failed
 "candidates":[{"instanceId":"i-…","region":"ap-northeast-1","label":"docker test","platform":"Ubuntu 24.04",
                "name":"docker-test","remotePort":22,"osUser":"ubuntu","localPort":23001,"writable":true,
                "notes":[{"key":"scan.note.old_agent","args":{"version":"3.0.222.0"}}]}],   // notes: optional Msg list
 "gone":["<tunnel id>"],                      // tunnels whose instance no longer exists in a scanned region
 "goneTunnels":[{"id":"<tunnel id>","name":"old-box","target":"i-…","region":"ap-northeast-1","localPort":23003}]}  // the same, for the window to offer removal
```

```jsonc
// ConfigView (config.get): every editable setting as {value, set}. value is the effective value (inherited or
// built in when set is false); durations are strings ("30s", "5m", "30d", "0"), lists are string arrays.
{
  "revision": "<sha256 of the file>", "path": "/Users/x/.config/ssm-tunnel/config.yaml",
  "defaults": {"port_base":{"value":23000,"set":false}, "idle_timeout":{"value":"30m","set":true}, ...},
  "profiles": [{"profile":"dev", "values":{"regions":{"value":["us-east-1"],"set":true}},
                "tunnels":[{"id":"<tunnel id>","region":"us-east-1","target":"i-…","remotePort":22,
                            "values":{"name":{"value":"web-1","set":true}, "ssh":{"value":true,"set":true}, ...}}]}]
}
// Change (config.update): value null removes the key so the default applies again; a "block" setting ("ssh")
// takes {} to add it.
{"scope":"defaults"|"profile"|"tunnel", "id":"<profile name or tunnel id; empty for defaults>", "key":"ssh.os_user", "value":"ec2-user"}
```

Editable keys: `defaults`: `port_base`, `idle_timeout`, `startup_grace`, `idle_session_window`, `generate_ssh_config`, `notify_on_idle`, `ssh.public_key`, `ssh.key_rotation`, `rdp.os_user`, `rdp.group`, `rdp.scramble_on_disconnect`. `profile`: `regions`. `tunnel`: `name`, `local_port`, `idle_timeout`, `ssh`, `ssh.os_user`, `ssh.public_key`, `rdp.provision_account`, `rdp.os_user`, `rdp.group`, `rdp.scramble_on_disconnect`. The identity fields are not editable.

For the fields of `Info`, see `internal/connectinfo`: each item is `{key, value, note?}` (the UI labels it as `info.<key>`; `note` is a `Msg`), plus an optional `remark` (`Msg`) and `warnings` (`[Msg]`). `rdpProvision: true` marks RDP tunnels with `rdp.provision_account` (the UI offers deleting the `ssmt-*` accounts only then). For those, an `rdp_user` item is present once the user is known: the provisioned account, or one derived from the signed-in identity before connecting.

How `state` maps to menu icons (4.4): `connected` ●, `disconnected` ○, `idle` ◌ Idle disconnected, `server_idle` ◌ Server idle disconnect (must be shown distinctly from a local idle disconnect, 4.7), `error` ⚠, `no_access` ⊗, `retrying` shows "Retrying". When a tunnel isn't running, problems in `instance` take precedence: no longer exists > stopped > not registered with SSM (⚠) > offline (⊘); `oldAgent` adds ① in any state.

## Error Codes

| Code | Meaning |
|---|---|
| `-32700` | Message could not be parsed |
| `-32601` | Unknown method |
| `-32602` | Invalid params (including undefined fields and tunnel identities not in the config) |
| `-32000` | Application error |
| `-32001` | No `hello` yet |
| `-32002` | Protocol version mismatch |
| `-32004` | The profile's credentials are invalid or expired; `data.profile` says which profile. The UI prompts the user to sign in first and retries after sign-in |
| `-32010` | `config.update`: the config file changed since the `revision` the changes were made against. The UI reads the settings again |
| `-32011` | `config.update`: the change would make the config invalid (or touches a layout the app can't edit safely); nothing was written. `data.args.error` is the validation message |

Errors from methods carry `message` in English (for logs) and `data: {key, args, profile?}`, a `Msg` that the UI shows instead.

## Versioning Rules

The protocol version is an integer, incremented only for **incompatible** changes (removing or renaming methods or fields, changing a field's meaning). Adding methods, optional fields, or events doesn't change the version; both sides must ignore notifications and result fields they don't recognize. The core and the UI are packaged together, so normally the versions always match.
