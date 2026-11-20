English | [简体中文](rpc-protocol.zh-CN.md)

# UI ↔ Core JSON-RPC Protocol (Protocol Version 1)

Corresponds to 5.4 of the design document. The UI runs `ssmt serve --stdio` as a child process, and the two sides exchange [JSON-RPC 2.0](https://www.jsonrpc.org/specification) messages over stdin/stdout, **one per line** (UTF-8, terminated by `\n`, at most 4 MiB each). stderr is used only for the core's own logs; the UI may collect it but must not parse it.

- No socket or port is listened on.
- **Closing the pipe ends everything**: when the UI quits (stdin EOF), the core closes all tunnels, ends all child processes, and exits. If the core exits unexpectedly, the UI shows an error and offers "Restart".
- The core handles requests concurrently: the UI must not send other requests before receiving the reply to `hello`.
- **Messages never contain tokens, credentials, private keys, or RDP passwords.** To copy an RDP password, use `tunnel.copySecret`, and the core writes the clipboard itself.
- The core trusts no value from the UI: undefined fields in params are rejected (`-32602`), and tunnels can only be referenced by identities that already exist in the config.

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
| `tunnel.connect` | `{id, force?, noIdleTimeout?}` | `{}` | Returns immediately; progress is pushed via events. `force` is for "Connect Anyway" |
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
| `config.reload` | `{}` | `{}` | The result is pushed via `notify`; it reports once even if nothing changed |
| `config.path` | `{}` | `{path}` | The UI opens it in the system editor |
| `settings.set` | `{key, value}` | `{}` | `key` is `autoLogin` (value `"true"`/`"false"`) or `ui.<name>` (the UI's own preferences, not interpreted by the core) |

## Events (Core → UI)

Notifications (no `id`):

| Method | Params | Description |
|---|---|---|
| `state.changed` | `{tunnel: TunnelStatus}` or `{accounts: true}` | A tunnel's state changed, and the UI refreshes the menu accordingly; or an account's sign-in status changed (credentials were verified during sign-in, connect, or scan), and the UI fetches the snapshot again |
| `notify` | `{level, tunnel, text, action}` | An event that warrants a system notification. `action` is the suggested button: `login` (Sign In Again), `force-connect` (Connect Anyway), or an empty string for none |
| `log` | `{level, tunnel, text}` | An event that doesn't need a notification but can be shown in a log view |
| `scan.progress` | `{profile, stage, done, total, region?}` | Progress of an ongoing `discovery.scan`. `stage`: `auth` (checking credentials), `regions` (listing enabled regions), `scan` (scanning region by region; `done`/`total` are completed/total, `region` is the one just finished). The UI uses it to show progress in the scan window |

`level` is `info`, `warn`, or `error`.

Requests (core → UI, reply required):

| Method | Params | UI reply | Description |
|---|---|---|---|
| `confirm.request` | `{title, body}` | `{ok: bool}` | Operations that modify the instance (RDP credential provisioning) need user confirmation. The UI closing or not replying counts as a refusal |

## Data Structures

```jsonc
// Snapshot
{
  "accounts": [{"profile":"global","kind":"sso","allowed":true,"loggedIn":true,"accountId":"123456789012","expiresIn":"Expires in 7h","inConfig":true},
               {"profile":"legacy","kind":"static","allowed":false,"reason":"Static keys are not supported","loggedIn":false,"inConfig":false}],
  // inConfig: this profile is used in config.yaml. The UI's account section shows only these, and puts the rest under "Other Profiles"; if there are none, all are shown
  "tunnels":  [TunnelStatus, ...],             // config order
  "groups":   [{"profile":"global","region":"ap-northeast-1","tunnels":["<tunnel id>", ...]}],
  "sshKey":   {"path":"~/.ssh/ssm-tunnel/id_ed25519","fingerprint":"SHA256:...","publicKey":"ssh-ed25519 AAAA... ssmt@host"},   // absent until the key is generated
  "config":   {"path":"/Users/x/.config/ssm-tunnel/config.yaml","error":"line 18: ..."}, // on error, the last valid config stays in use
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
  "pluginPort": 62195,
  "reason": "",               // reason for ending or retrying (human-readable)
  "lastError": "",            // set only for reasons that count as errors
  "rdpUser": "ssmt-alice",    // when credential provisioning is on and has succeeded
  "rdpReady": true,           // the menu shows "•••••••• ready"; the UI never sees the plaintext
  "lastKeyPush": "2026-11-19T13:40:11+08:00",  // time of the most recent public key push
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
{"plugin":"/usr/local/bin/session-manager-plugin","pluginVersion":"1.2.835.0","testedVersion":"1.2.835.0","warnings":[]}
```

```jsonc
// HostKeyView
{"path":"/Users/x/.ssh/known_hosts","entries":[{"line":12,"host":"i-0a1b2c3d4e5f67890","keyType":"ssh-ed25519"}],
 "hashed":0,                          // number of hashed entries whose ownership can't be determined; tell the user to handle them by hand
 "skipped":{"global":"Invalid credentials…"},    // profiles that couldn't be scanned for stale
 "backup":"/Users/x/.ssh/known_hosts.ssm-tunnel-bak"}  // present only after an actual removal
```

```jsonc
// ScanView (scan confirmation dialog)
{"scanId":"…","profile":"global",
 "regions":["ap-northeast-1","us-west-2", …],  // regions actually scanned successfully
 "allRegions":true,                           // scanned every enabled region in the account; when false, the UI offers "Scan All Regions"
 "skipped":["me-central-1"],                  // regions without access (blocked by SCP, opt-in not enabled), skipped silently
 "regionNote":"",                             // e.g. an explanation when ec2:DescribeRegions was denied and the default region was used
 "newRegions":["ap-northeast-1"],             // will be newly recorded into this profile's regions on write
 "failed":{"eu-west-1":"…"},                  // regions that actually failed
 "candidates":[{"instanceId":"i-…","region":"ap-northeast-1","label":"docker test","platform":"Ubuntu 24.04",
                "name":"docker-test","remotePort":22,"osUser":"ubuntu","localPort":23001,"writable":true}],
 "gone":["<tunnel id>"]}
```

For the fields of `Info`, see `internal/connectinfo`.

How `state` maps to menu icons (4.4): `connected` ●, `disconnected` ○, `idle` ◌ Idle disconnected, `server_idle` ◌ Server idle disconnect (must be shown distinctly from a local idle disconnect, 4.7), `error` ⚠, `no_access` ⊗, `retrying` shows "Retrying". When a tunnel isn't running, problems in `instance` take precedence: no longer exists > stopped > not registered with SSM (⚠) > offline (⊘); `oldAgent` adds ① in any state.

## Error Codes

| Code | Meaning |
|---|---|
| `-32700` | Message could not be parsed |
| `-32601` | Unknown method |
| `-32602` | Invalid params (including undefined fields and tunnel identities not in the config) |
| `-32000` | Application error; `message` is a one-line sentence for the user |
| `-32001` | No `hello` yet |
| `-32002` | Protocol version mismatch |
| `-32004` | The profile's credentials are invalid or expired; `data.profile` says which profile. The UI prompts the user to sign in first and retries after sign-in |

## Versioning Rules

The protocol version is an integer, incremented only for **incompatible** changes (removing or renaming methods or fields, changing a field's meaning). Adding methods, optional fields, or events doesn't change the version; both sides must ignore notifications and result fields they don't recognize. The core and the UI are packaged together, so normally the versions always match.
