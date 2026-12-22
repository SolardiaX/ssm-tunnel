[English](rpc-protocol.md) | 简体中文

# 界面 ↔ core 的 JSON-RPC 协议（协议版本 1）

对应设计文档 5.4。界面以子进程方式运行 `ssmt serve --stdio`，双方通过 stdin/stdout 交换 [JSON-RPC 2.0](https://www.jsonrpc.org/specification) 消息，**每行一条**（UTF-8，以 `\n` 结尾，单条不超过 4 MiB）。stderr 只用于 core 自己的日志，界面可以收集但不要解析。

- 不监听任何 socket 或端口。
- **管道关闭即结束**：界面退出（stdin EOF）时，core 断开所有隧道、结束所有子进程后退出。core 意外退出时，界面显示错误并提供"重新启动"。
- core 是并发处理请求的：界面在收到 `hello` 的回复之前不要发其他请求。
- **消息里永远不含 token、凭证、私钥或 RDP 密码**。复制 RDP 密码用 `tunnel.copySecret`，由 core 自己写剪贴板。
- core 不信任界面传来的任何值：参数里出现未定义的字段会被拒绝（`-32602`），隧道只能用配置里已有的标识。
- **core 从不发送给人看的成段文字。** 给用户看的内容都是消息（下面的 `Msg`），由界面翻译。

## 消息

`Msg` 是一个固定的 key 加上具名参数：

```json
{"key":"tunnel.renamed","args":{"old":"web-1","new":"web"}}
```

- 界面在自己的字符串表里查这个 key（`ui/Resources/<语言>.lproj/Localizable.strings`，键名为 `msg.<key>`），填入 `{name}` 占位符；当前语言没有就用英文，英文也没有就显示 key 本身。
- 英文模板在 `internal/msg/catalog.go`，CLI 输出和英文界面用的都是它。`TestUICatalogs` 检查界面的两种语言都包含所有 key，且占位符一致。
- `error` 参数是不翻译的详情（AWS SDK 的错误等）。模板里没有 `{error}` 时，界面把它放在消息后面（通知正文，或者 tooltip 里冒号之后）。AWS API 错误只保留 `错误码: 消息`（例如 `InsufficientInstanceCapacity: Insufficient capacity.`）；SDK 的完整错误文本（含操作名、重试次数、HTTP 状态码和请求 ID）只写进 core 的日志。
- 参数值可以是字符串、数字、布尔值、列表（按当前语言的分隔符连接）或嵌套的 `Msg` 对象（原地展开）。
- 通用 key `error`（模板为 `{error}`）用来包装没有专门 key 的错误。
- **key 是协议的一部分**：不能改名，也不能挪作他用；需要时新增 key。

## 握手

```json
→ {"jsonrpc":"2.0","id":1,"method":"hello","params":{"protocol":1,"client":"SSM Tunnel.app 1.0"}}
← {"jsonrpc":"2.0","id":1,"result":{"protocol":1,"version":"1.0.0"}}
```

协议版本不一致时返回 `-32002`，界面应提示重新安装。握手之前的其他请求一律返回 `-32001`。

## 请求（界面 → core）

| 方法 | 参数 | 结果 | 说明 |
|---|---|---|---|
| `hello` | `{protocol, client}` | `{protocol, version}` | 见上 |
| `state.get` | `{}` | `{state: Snapshot, selfCheck: SelfCheck}` | 完整状态快照 |
| `profile.login` | `{profile, force?}` | `{accountId}` | SSO 无效时会打开浏览器授权——只在用户点了"登录"时调用。`force` 为 true（"重新登录"）时 SSO profile 不先验身份，直接打开浏览器 |
| `profile.logout` | `{profile}` | `{}` | 从自动登录列表中移除；凭证缓存在 AWS CLI / SDK 里 |
| `discovery.scan` | `{profile, allRegions?}` | `ScanView` | 只读；结果暂存在 core 里。配置里没写 `regions` 时扫描所有已启用的 region；`allRegions` 为 true 时写了也扫全部。凭证无效时返回 `-32004`，界面提示先登录 |
| `discovery.apply` | `{scanId, instanceIds: [...]}` | `{written}` | 只追加勾选的新实例，并把这个 profile 下有隧道的 region 记进它的 `regions`；扫描结果过期时报错 |
| `tunnel.connect` | `{id, force?, startInstance?, noIdleTimeout?}` | `{}` | 立即返回，进度通过事件推送。`force` 用于"仍然尝试连接"。`startInstance` 表示实例已停止时先启动它（`ec2:StartInstances`）：**只在用户确认"启动并连接"之后**才能带上 |
| `tunnel.add` | `{from, remotePort, localPort?, name?, pushKey?, osUser?}` | `{id, name, localPort}` | 添加端口映射：为隧道 `from` 所在实例的另一个 `remotePort` 新增一条隧道（设计文档 4.3"端口映射"）。`name` 和 `localPort` 为空时由核心选定；`pushKey` 会写入 `ssh` 块（`osUser` 默认取 `from` 的）。立即生效，和热加载一样 |
| `profile.add` | `{profile, regions?}` | `{}` | 把 `~/.aws/config` 里一个可用的 profile 加进配置，不带隧道（设计文档 4.1"在 app 里编辑"）；配置里已有时拒绝 |
| `profile.remove` | `{profile}` | `{removed: [名称], hostKeys}` | 把这个 profile 和它的隧道移出配置，和 `tunnel.remove` 一样。**只在用户确认之后**才能调用 |
| `regions.list` | `{profile}` | `{regions: [...]}` | profile 所在账号已启用的 region（`ec2:DescribeRegions`），供 region 选择器使用。凭证无效或过期时返回 `-32004` |
| `tunnel.remove` | `{ids: [...]}` | `{removed: [名称], hostKeys}` | 从配置中移除这些隧道，并删掉不再被任何隧道使用的实例的 known_hosts 记录（4.3）。**只在用户确认之后**才能调用；正在运行的隧道会先被断开 |
| `instance.stop` | `{id}` | `{}` | 先断开本 core 在这台实例上的隧道，再停止隧道所在的实例（`ec2:StopInstances`）。**只在用户确认之后**才能调用。EC2 接受停止请求后即返回，之后的状态通过快照推送 |
| `tunnel.disconnect` | `{id}` | `{}` | 等收尾完成才返回（最多约 40 秒） |
| `tunnel.disconnectAll` | `{}` | `{}` | |
| `tunnel.info` | `{id}` | `Info` | 连接信息，**不含 RDP 密码**；由界面复制到剪贴板 |
| `tunnel.details` | `{id, refresh?}` | `DetailsView` | "详情"窗口的内容：隧道状态和设置、实例的更多信息（实例类型、IP、可用区、启动时间、实例配置文件、SSM 最后心跳）、账号 ID。`refresh` 为 true 时先重新查询这台实例，同一条隧道两次至少隔 10 秒；凭证无效时返回 `-32004`。实例信息不放进快照 |
| `tunnel.copySecret` | `{id}` | `{}` | 由 core 把 RDP 密码写进剪贴板（带 `org.nspasteboard.ConcealedType`，剪贴板管理工具不记历史），60 秒后剪贴板没被改过才清除。目前只有 macOS 实现，其他平台返回错误 |
| `sshkey.generate` | `{}` | `{path, fingerprint}` | 已有密钥时直接返回 |
| `sshkey.rotate` | `{}` | `{path, fingerprint}` | |
| `hostkey.preview` | `{scope, id?}` | `HostKeyView` | 列出将要从 `~/.ssh/known_hosts` 删除的记录，不改文件。`scope` 是 `tunnel`（需要 `id`，实例重装系统后用）、`all`（配置里所有实例）或 `stale`（配置里有、但实例已不存在，要扫描各 profile，较慢） |
| `hostkey.forget` | `{scope, id?}` | `HostKeyView` | 实际删除。`all` 和 `stale` **必须先预览、让用户确认**再调用 |
| `rdp.list` | `{id}` | `{users: [...]}` | 列出实例上的 `ssmt-` 账号（需要凭证，会在实例上跑一段只读脚本） |
| `rdp.forget` | `{id, users: [...]}` | `{deleted: [...]}` | 删除这些账号。破坏性操作，**每次都要确认**；不是 `ssmt-` 前缀的账号直接拒绝 |
| `config.reload` | `{}` | `{}` | 结果通过 `notify` 推送；内容没变也会回报一次（`config.unchanged`），文件仍有错误时会再报一次错误 |
| `config.path` | `{}` | `{path}` | 由界面用系统编辑器打开 |
| `config.get` | `{}` | `ConfigView` | 设置窗口用的可编辑设置项，以及文件的 `revision`。配置有错误时设置 `error`，不返回设置项 |
| `config.update` | `{revision, changes: [Change], dryRun?}` | `{revision?, disconnect?, renamed?}` | 校验并写入修改（设计文档 4.1"在 app 里编辑"）；带 `dryRun` 时只校验并报告影响：`disconnect`（连接设置会变的已连接隧道）和 `renamed`（`[{old, new}]`，SSH 别名会变）。`revision` 是写入后文件的版本。文件在 `revision` 之后被改过时返回 `-32010`，结果不合法时返回 `-32011` |
| `settings.set` | `{key, value}` | `{}` | `key` 是 `autoLogin`（值 `"true"`/`"false"`）或 `ui.<名字>`（界面自己的偏好，core 不解释） |

## 事件（core → 界面）

通知（没有 `id`）：

| 方法 | 参数 | 说明 |
|---|---|---|
| `state.changed` | `{tunnel: TunnelStatus}` 或 `{accounts: true}` | 一条隧道的状态变了，界面据此刷新菜单；或者账号的登录状态变了（登录、连接、扫描时验证过凭证），界面重新拉取快照 |
| `notify` | `{level, tunnel?, profile?, key, args?, action?}` | 需要发系统通知的事件，`key` 和 `args` 是一条 `Msg`。`action` 是建议的按钮：`login`（重新登录；`profile` 指明哪个，没有时按 `tunnel` 推出）、`force-connect`（仍然尝试连接）、`start-connect`（启动并连接：实例已停止；界面先确认，再带 `startInstance` 调用 `tunnel.connect`）、`edit-config`（编辑配置），没有时省略 |
| `login.prompt` | `{profile, url, userCode, expiresAt}` | SSO profile 执行 `profile.login` 期间：用来确认登录的 AWS 页面和它显示的验证码。界面只在它是 https 的 AWS 登录页时才打开，并显示验证码，让用户核对是否一致 |
| `log` | `{level, tunnel, text}` | 给界面自己记日志用的英文诊断信息，不翻译，也不用于显示 |
| `scan.progress` | `{profile, stage, done, total, region?}` | `discovery.scan` 进行中的进度。`stage`：`auth`（验证凭证）、`regions`（列出已启用的 region）、`scan`（逐个 region 扫描，`done`/`total` 是已完成/总数，`region` 是刚完成的那个）。界面据此在扫描窗口里显示进度 |

`level` 是 `info`、`warn` 或 `error`。

请求（core → 界面，需要回复）：

| 方法 | 参数 | 界面回复 | 说明 |
|---|---|---|---|
| `confirm.request` | `Msg` | `{ok: bool}` | 会修改实例的操作（RDP 凭据下发）要用户确认。key 对应标题，`<key>.body` 和 `<key>.ok` 是正文和确认按钮，参数相同。界面关闭或不回复视为拒绝 |

## 数据结构

```jsonc
// Snapshot
{
  "accounts": [{"profile":"global","kind":"sso","allowed":true,"loggedIn":true,"accountId":"123456789012","expiresAt":"2026-11-19T21:40:00Z","inConfig":true},
               {"profile":"legacy","kind":"static","allowed":false,"reason":{"key":"profile.reason.static_keys"},"loggedIn":false,"inConfig":false}],
  // expiresAt：凭证的过期时间（不会过期时没有），界面据此显示剩余时间。过期后 expired 为 true（此时 loggedIn 为 false）
  // inConfig：config.yaml 里用到了这个 profile。界面的账号区只显示这些，其余收进"其他 profile"；一个都没有时全部显示
  "tunnels":  [TunnelStatus, ...],             // 配置顺序
  "groups":   [{"profile":"global","region":"ap-northeast-1","tunnels":["<隧道标识>", ...]}],
  "sshKey":   {"path":"~/.ssh/ssm-tunnel/id_ed25519","fingerprint":"SHA256:...","publicKey":"ssh-ed25519 AAAA... ssmt@host"},   // 还没生成时没有这个字段
  "config":   {"path":"/Users/x/.config/ssm-tunnel/config.yaml","error":{"key":"error","args":{"error":"line 18: ..."}}}, // 有错时继续用上一份正确的配置
  "autoLogin": true,
  "plugin":   "/Applications/SSM Tunnel.app/Contents/Helpers/session-manager-plugin"
}

// TunnelStatus
{
  "id": "global/ap-northeast-1/i-0a1b2c3d4e5f67890:22",   // profile/region/target:remote_port，热加载用它匹配
  "name": "docker-test",
  "state": "connected",       // disconnected · connecting · connected · retrying · idle · server_idle · error · no_access
  "active": 2,                // 当前连接数
  "localPort": 23001,
  "remotePort": 22,           // 实例上的端口
  "pluginPort": 62195,
  "starting": false,          // 与 state connecting 同时出现：正在等待 core 启动的已停止实例（"正在启动实例…"）
  "reason": "idle",           // 结束或重试的原因代码：idle · user_stop · shutdown · server_idle · credentials · target_not_connected · throttled · access_denied · port_in_use · plugin_died · start_failed。界面显示 Msg "reason.<代码>"
  "lastError": {"key":"error","args":{"error":"…"}},   // Msg；只有算错误的原因才有
  "rdpUser": "ssmt-alice",    // 开了凭据下发、已经下发成功时
  "rdpReady": true,           // 菜单显示"•••••••• 已就绪"，界面看不到明文
  "lastKeyPush": "2026-11-19T13:40:11+08:00",  // 最近一次推送公钥的时间
  "rev": 42,                  // core 每推送一次状态变化就加一（所有隧道共用一个计数）；state.changed 和 state.get 的到达顺序不固定，保留 rev 大的那个
  "instance": {               // 实例的状态；没查过时没有这个字段。登录、连接、扫描成功时和每 5 分钟查一次
    "gone": false,            // EC2 里已经没有这台实例（或已终止）
    "state": "running",       // EC2 状态
    "registered": true,       // 是否注册到了 SSM
    "pingStatus": "Online",   // SSM 的缓存值，只是提示，不是保证
    "agentVersion": "3.3.4793.0", "oldAgent": false,   // oldAgent：低于 3.0.222，只支持单条连接
    "platform": "Ubuntu 24.04", "checkedAt": "…"
  }
}

// SelfCheck
{"plugin":"/usr/local/bin/session-manager-plugin","pluginVersion":"1.2.835.0","testedVersion":"1.2.835.0","warnings":[Msg, ...]}
```

```jsonc
// HostKeyView
{"path":"/Users/x/.ssh/known_hosts","entries":[{"line":12,"host":"i-0a1b2c3d4e5f67890","keyType":"ssh-ed25519"}],
 "hashed":0,                          // 无法判断归属的哈希条目数，提示用户手工处理
 "skipped":{"global":{"key":"profile.credentials_invalid","args":{"profile":"global","error":"…"}}},    // stale 时没能扫描的 profile（Msg）
 "backup":"/Users/x/.ssh/known_hosts.ssm-tunnel-bak"}  // 实际删除后才有
```

```jsonc
// ScanView（扫描确认框）
{"scanId":"…","profile":"global",
 "regions":["ap-northeast-1","us-west-2", …],  // 实际扫描成功的 region
 "allRegions":true,                           // 扫的是账号里所有已启用的 region；false 时界面提供"扫描全部 region"
 "skipped":["me-central-1"],                  // 无权访问（SCP 禁掉、opt-in 没开通）、静默跳过的 region
 "regionNote":{"key":"scan.region_fallback","args":{"regions":["ap-northeast-1"]}},  // 可选的 Msg，比如没有 ec2:DescribeRegions 权限时
 "newRegions":["ap-northeast-1"],             // 写入时会新记进这个 profile 的 regions
 "failed":{"eu-west-1":Msg},                  // 真正失败的 region
 "candidates":[{"instanceId":"i-…","region":"ap-northeast-1","label":"docker test","platform":"Ubuntu 24.04",
                "name":"docker-test","remotePort":22,"osUser":"ubuntu","localPort":23001,"writable":true,
                "notes":[{"key":"scan.note.old_agent","args":{"version":"3.0.222.0"}}]}],   // notes：可选的 Msg 列表
 "gone":["<隧道标识>"],                       // 实例在扫描过的 region 里已不存在的隧道
 "goneTunnels":[{"id":"<隧道标识>","name":"old-box","target":"i-…","region":"ap-northeast-1","localPort":23003}]}  // 同上，供界面提供移除
```

```jsonc
// ConfigView（config.get）：每个可编辑的设置项都是 {value, set}。value 是生效值（set 为 false 时是继承的或内置的默认值）；
// 时长是字符串（"30s"、"5m"、"30d"、"0"），列表是字符串数组。
{
  "revision": "<文件的 sha256>", "path": "/Users/x/.config/ssm-tunnel/config.yaml",
  "defaults": {"port_base":{"value":23000,"set":false}, "idle_timeout":{"value":"30m","set":true}, ...},
  "profiles": [{"profile":"dev", "values":{"regions":{"value":["us-east-1"],"set":true}},
                "tunnels":[{"id":"<隧道 id>","region":"us-east-1","target":"i-…","remotePort":22,
                            "values":{"name":{"value":"web-1","set":true}, "ssh":{"value":true,"set":true}, ...}}]}]
}
// Change（config.update）：value 为 null 表示删掉这个键，恢复默认值；"块"类设置项（"ssh"）传 {} 表示加上它。
{"scope":"defaults"|"profile"|"tunnel", "id":"<profile 名或隧道 id；defaults 为空>", "key":"ssh.os_user", "value":"ec2-user"}
```

可编辑的键：`defaults`：`port_base`、`idle_timeout`、`startup_grace`、`idle_session_window`、`generate_ssh_config`、`notify_on_idle`、`ssh.public_key`、`ssh.key_rotation`、`rdp.os_user`、`rdp.group`、`rdp.scramble_on_disconnect`。`profile`：`regions`。`tunnel`：`name`、`local_port`、`idle_timeout`、`ssh`、`ssh.os_user`、`ssh.public_key`、`rdp.provision_account`、`rdp.os_user`、`rdp.group`、`rdp.scramble_on_disconnect`。身份字段不可编辑。

`Info` 的字段见 `internal/connectinfo`：每一项是 `{key, value, note?}`（界面用 `info.<key>` 作标签，`note` 是 `Msg`），另有可选的 `remark`（`Msg`）和 `warnings`（`[Msg]`）。`rdpProvision: true` 表示这条 RDP 隧道开启了 `rdp.provision_account`（只有这时界面才提供删除 `ssmt-*` 账号）。这类隧道在知道用户名后会带 `rdp_user` 项：已下发的账号，或者连接前按已登录身份推导出的账号。

`state` 与菜单图标的对应（4.4）：`connected` ●、`disconnected` ○、`idle` ◌ 已空闲断开、`server_idle` ◌ 服务端空闲断开（要和本地空闲断开区分显示，4.7）、`error` ⚠、`no_access` ⊗、`retrying` 显示"重试中"。隧道没在运行时，`instance` 里的问题优先显示：已不存在 > 已停止 > 未注册到 SSM（⚠）> 离线（⊘）；`oldAgent` 在任何状态下都加上 ①。

## 错误码

| 码 | 含义 |
|---|---|
| `-32700` | 消息无法解析 |
| `-32601` | 未知的方法 |
| `-32602` | 参数不对（含未定义的字段、配置里不存在的隧道标识） |
| `-32000` | 业务错误 |
| `-32001` | 还没有 `hello` |
| `-32002` | 协议版本不一致 |
| `-32004` | profile 的凭证无效或过期，`data.profile` 是哪个 profile；界面提示先登录，登录后重试 |
| `-32010` | `config.update`：配置文件在修改所基于的 `revision` 之后被改过。界面重新读取设置 |
| `-32011` | `config.update`：修改会让配置无效（或涉及 app 无法安全编辑的写法），没有写入任何内容。`data.args.error` 是校验信息 |

方法返回的错误里，`message` 是英文（用于日志），`data: {key, args, profile?}` 是一条 `Msg`，界面显示它。

## 版本规则

协议版本是一个整数，只在**不兼容**的改动时加一（删除或改名方法、字段，改变字段含义）。新增方法、新增可选字段、新增事件不改版本；双方都必须忽略不认识的通知和结果字段。core 和界面打包在一起，正常情况下版本总是一致的。
