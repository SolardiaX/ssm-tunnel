[English](ssm-tunnel-design.md) | 简体中文

# SSM Tunnel 设计文档

> 状态：草案 v6.6 · 日期：2026-12-02
> v6.6 的变更：实例已不存在的隧道可以显式移除，入口有菜单、扫描窗口和 `ssmt config prune`，并同时清理对应的 known_hosts 记录；扫描时保留 `pending` 和 `stopping` 的实例，避免误判为已不存在（4.3、4.4、4.6、5.5）。
> v6.5 的变更："启动并连接"失败时使用单独的结束原因 `start_failed`，并按原因给出提示（容量不足、vCPU 配额、KMS 密钥），而不是"Agent 不在线"（4.5）；扫描时已停止的实例即使在 SSM 里没有记录也能添加；平台取自 EC2，登录用户按 AMI 名称推断（`ec2:DescribeImages`，可选）（4.3、第 6 节）。
> v6.4 的变更：`ssmt up` 改名为 `ssmt connect`；新增 `ssmt start` / `ssmt stop` 和菜单项"停止实例…"，用来启动和停止隧道所在的实例，每次都要确认（`ec2:StopInstances`，可选）（4.4、4.5、5.5、第 6 节）。
> v6.3 的变更：连接已停止的实例时提供"启动并连接"（`ec2:StartInstances`，每次都要确认），并等待其 SSM Agent 上线（4.4、4.5）；权限不足时给出各自的提示，而不是空列表或误导性的"无权连接"（4.3、4.5、第 6 节）；第 6 节列出每个功能需要的权限以及缺少时的表现。
> v6.2 的变更：配置里没写 `regions` 时扫描账号里所有已启用的 region（需要 `ec2:DescribeRegions`），被 SCP 禁止的 region 静默跳过，写入时把有实例的 region 记进 `regions`，并提供"扫描全部 region"（4.3、第 6 节）；每个可用 profile 都能刷新实例列表，凭证无效时提示先登录（4.4）；凭证来源只用 `~/.aws/`（4.2）。
> v6.1 的变更：实例发现按实例 ID 全局去重（4.3）；明确 `hostkey forget --stale` 的含义并新增 `--all`，不提供清掉所有 `i-*` 条目（4.6、5.5）；同一实例多条 SSH 隧道时不加实例 ID 别名（4.10.2）；双栈 bind 的 macOS 实测结论与 Windows 的 `SO_EXCLUSIVEADDRUSE`（4.5、第 10 节）。
> v6 的变更：新增"core 生命周期跟随界面"原则，据此去掉独立守护进程和本地 socket 这两个子系统；重写 4.5 的会话管理（孤儿归属判据、session ID 会变、终止原因枚举、错误分类）；新增 4.12 睡眠唤醒与网络变化、4.13 探针分层；补上中继转发的半关闭语义、双栈 bind 的 errno 分类、空闲判定的原子性。
> v5 的变更（一轮评审后）：`::1` 绑定失败按原因分类处理（`EADDRINUSE` 不得降级）；锁粒度拆成管理者锁 / 无全局锁 / 共享状态锁，修正了"单实例锁"和多条 `ssmt up` 的矛盾；写明 `idle_timeout: 0` 挡不住服务端空闲超时；复制的命令补 `HashKnownHosts=no`；转发失败要置为出错而非静默关连接；端口改为直接 bind 避免 TOCTOU；`ssmt key forget` 改名 `ssmt hostkey forget`；RDP 账号名截断加防碰撞哈希；取消定时的凭证过期提醒。
> v4 的变更：第 10 节里 plugin 相关的待验证项已实测通过（见 4.5）；修正第 6 节的 IAM 策略（经 IAM 模拟器和 AWS 文档核实）；新增 CLI 命令集和 known_hosts 清理入口（使用默认的 `~/.ssh/known_hosts`）；监听地址同时覆盖 IPv4 和 IPv6；补上连接失败回滚、空闲计时竞态、实例发现的取名规则等细节。
> v3 的变更：架构改为"统一的 core（Go，同时也是 CLI `ssmt`）+ 每个平台的原生界面"，界面和 core 通过管道通信；`session-manager-plugin` 随 app 打包；新增客户端工具支持（连接信息、SSH 配置片段）和推进顺序。
> v2 的变更：新增用户操作流程、账号与凭证、实例发现、SSH 公钥推送和配置监听；隧道改为由 app 自己监听本地端口（中继）；技术选型改为 SDK + plugin。

## 1. 背景

- 在 EC2 上创建或导入**静态 key pair** 会被安全检查标为高风险。原因有四点：静态私钥没有 MFA，私钥文件容易丢失或泄露，无法集中管理，也没有审计记录。
- 推荐的替代方案是 **SSM Session Manager**：不需要 key pair，不用开放 22 或 3389 端口，实例也不需要公网 IP；认证走 IAM，CloudTrail 会记录审计日志。
- 团队习惯用传统的 SSH 工具（Royal TSX、Termius 等）和 Microsoft Remote Desktop 连接 EC2，这些工具都不原生支持 SSM。
- 实例没有 key pair 后，SSH 登录要改用 **EC2 Instance Connect** 临时推送公钥（有效期 60 秒）。手动操作很繁琐。

**目标**：做一个本地工具，把 SSM 端口转发映射到 `127.0.0.1` 的固定端口，并在需要时自动推送 SSH 公钥。这样，现有工具连固定地址就能用。交付形态是 CLI（`ssmt`，所有平台）加上 macOS 和 Windows 的托盘界面（见第 5 节和第 11 节）。

## 2. 设计原则

app 只做一件事：**一个本地使用的 SSM 隧道**，外加让隧道能用起来的最少的辅助功能。

- app 负责：**登录 AWS 凭证、发现实例、维护隧道列表、按用户点击建立和断开隧道、SSH 连接时推送公钥**。
- **打开哪个工具、怎么打开，完全由用户决定**。用户在自己的工具里保存 `127.0.0.1:端口` 书签即可。
- 不代替用户打开工具，不生成 `.rdp` 文件，不执行用户自定义的命令。复杂度和大部分安全风险都来自这几项（见第 8 节）。
- **逻辑全部放在统一的 core 里，界面只是一层外壳**。每个平台用自己的原生技术做托盘和窗口，core 只写一份（见第 5 节）。
- **core 的生命周期跟随界面**：界面退出、崩溃或被强杀时，core 随之退出并断开所有隧道。**不做独立的后台守护进程，不注册系统服务，不监听任何本地 socket**。想让隧道在后台长期存在，用 `ssmt connect` 在终端里跑。这条原则整块省掉了守护进程化、服务注册与退出码语义、本地 socket 的权限与残留清理、以及"CLI 不可用时在客户端复制一份 core 决策逻辑"这四个子系统。
- 为了让 CLI 和 IDE 能直接使用隧道，app 会生成一个**只含数据、不含任何可执行指令**的 SSH 配置片段，由用户自己决定是否 `Include`（见 4.10）。
- 会话结束就是结束：空闲断开或服务端断开后，app **不自动重新建立会话**，客户端会立即连接失败，用户在菜单里重新连接即可。这和 `aws ssm start-session`、`aws sso login` 的行为一致。
- **core 启动的外部进程只有** `session-manager-plugin`（另外只在设置了退路 `SSMT_SSO_LOGIN=aws-cli` 时启动 `aws sso login`，`ssmt login` 用 `open` / `xdg-open` 打开浏览器）；界面唯一启动的子进程就是 core 自己。启动时一律用参数数组，**不经过 shell**。
- **app 不触碰实例上既有的身份**：不加入域，不修改 `Administrator`、任何域账号或任何已存在的账号。唯一的例外是用户在配置里逐条显式开启的 Windows RDP 凭据下发，它只管理一个 app 专用的本地账号（见 4.11）。
- app **不保存任何凭证**。SSH 方面，app 只生成和管理自己专用的那一把密钥，**不读取用户的其他私钥**；生成之后也不再读取这把私钥，推送只用公钥。

## 3. 用户操作流程

| 步骤 | 用户操作 | app 的行为 | 对应章节 |
|---|---|---|---|
| 1 | 运行 app | 自检 `session-manager-plugin` 是否存在、版本是否够；加载配置；获取单实例锁。如果上次选择了自动登录，就检查凭证是否有效 | 4.9 |
| 2 | 在菜单里选择 profile 并登录 | 列出 `~/.aws/config` 里允许使用的 profile（SSO、`credential_process`、AssumeRole）；按类型发起登录；记住选择 | 4.2 |
| 3 | 首次登录（或点"刷新实例列表"） | 扫描该 profile 的实例（配置里没写 `regions` 时扫描账号里所有已启用的 region），从 `port_base`（默认 23000）开始分配本地端口，经用户确认后写入配置 | 4.3 |
| 4 | 点击实例，连接或断开 | 建立 SSM 会话并开始监听 `127.0.0.1:端口`。SSH 客户端连进来时自动推送公钥；Windows 隧道如果开了凭据下发，这时生成并显示 RDP 密码 | 4.5、4.6、4.11 |
| 5 | 在自己的工具里连接 `127.0.0.1:端口` | 转发流量，统计连接数；没有连接一段时间后自动断开 | 4.7 |
| 6 | "编辑配置"，手动修改后保存 | 检测到配置文件变化后自动重新加载，通知改动内容，更新受影响的隧道 | 4.8 |
| 7 | 退出 | 断开所有隧道，结束所有子进程 | 4.5 |

## 4. 功能设计

### 4.1 配置文件

配置文件是唯一的配置来源，不做图形化的配置界面。app 只在用户确认扫描结果时写入配置（4.3）。

| 平台 | 配置文件 | 状态文件 | 日志 |
|---|---|---|---|
| macOS | `~/.config/ssm-tunnel/config.yaml` | `~/Library/Application Support/ssm-tunnel/state.json` | `~/Library/Logs/ssm-tunnel/` |
| Linux | `$XDG_CONFIG_HOME/ssm-tunnel/config.yaml`，默认 `~/.config/...` | `~/.local/state/ssm-tunnel/state.json` | `~/.local/state/ssm-tunnel/logs/` |
| Windows | `%APPDATA%\ssm-tunnel\config.yaml` | `%LOCALAPPDATA%\ssm-tunnel\state.json` | `%LOCALAPPDATA%\ssm-tunnel\logs\` |

- 可以用环境变量 `SSM_TUNNEL_CONFIG` 覆盖配置文件的路径。
- Go 的 `os.UserConfigDir()` 在 macOS 上返回 `~/Library/Application Support`，所以配置文件路径要在代码里明确指定为 `~/.config`。
- **状态文件**只保存运行状态，**不保存任何 token、密码或私钥**，文件权限 0600。内容包括：
  - 上次登录了哪些 profile、是否开启自动登录、窗口和菜单的偏好；
  - app 管理的 SSH 密钥指纹和生成时间（见 4.6）；
  - 实例发现取名用的**顺序号水位**（见 4.3，"不复用已删掉的号码"要靠它）；
  - 已经确认过 RDP 凭据下发的隧道（见 4.11）；
  - 各个 API 的 `AccessDenied` 记忆，比如某账号未授权凭据下发（见第 6 节）；
  - 各种"只提示一次"的标记，比如 agent 版本过旧的提醒（见 4.5）。
  - 这个文件丢了不影响功能，只会退化成"再提示一次""顺序号从配置里重新推断"。

**SSH 相关的持久化文件**统一放在 `~/.ssh/ssm-tunnel/` 下（Windows 是 `%USERPROFILE%\.ssh\ssm-tunnel\`）。放在 `~/.ssh` 下面，是因为 SSH 工具和用户都习惯在这里找密钥，备份和权限管理也和其他 SSH 文件一致：

| 文件 | 权限 | 说明 |
|---|---|---|
| 目录本身 | 0700 | Windows 上用 ACL 只允许当前用户访问 |
| `id_ed25519` | 0600 | app 管理的私钥（见 4.6） |
| `id_ed25519.pub` | 0644 | 对应的公钥，推送时用它 |
| `ssh_config` | 0600 | app 生成的 SSH 配置片段，只含数据（见 4.10） |

以后新增的 SSH 相关持久化文件，也都放在这个目录下。**主机密钥记录是个例外**：用系统默认的 `~/.ssh/known_hosts`，不单独建文件（见 4.6）。

```yaml
defaults:
  port_base: 23000          # 自动分配本地端口的起点，可以修改
  idle_timeout: 30s         # 没有客户端连接后多久自动断开；0 表示 app 不自动断开
                            # 注意：设为 0 也挡不住服务端的空闲超时（默认 20 分钟），见 4.7
  startup_grace: 120s       # 隧道建立后，等待第一个连接的宽限期
  idle_session_window: 60s  # 会话结束前这段时间内一直没有连接，就当作服务端空闲超时（见 4.5）
  generate_ssh_config: true # 生成 ~/.ssh/ssm-tunnel/ssh_config，供 Include 使用（见 4.10.2）
  notify_on_idle: false     # 空闲断开时是否发通知
  ssh:
    # public_key: ~/.ssh/my_key.pub   # 不写就用 app 管理的密钥（~/.ssh/ssm-tunnel/id_ed25519.pub）；
    #                                 # 写了就用自己的密钥，app 不负责轮换
    key_rotation: 0         # app 管理的密钥多久自动轮换一次，比如 30d；0 表示不自动轮换（默认）
  rdp:                      # RDP 凭据下发的默认值（见 4.11）；这里不开关功能，开关在每条隧道上
    # os_user: ssmt-devuser # 不写就按 AWS 调用者身份派生，例如 ssmt-<SSO 用户名>
    group: Remote Desktop Users    # 新建账号加入的本地组；可以写成列表加多个组
    scramble_on_disconnect: true   # 断开时把密码改成随机值并丢弃

profiles:
  - profile: global         # ~/.aws/config 里的 profile 名，不写任何凭证
    regions: [ap-northeast-1, us-west-2]      # 实例发现时扫描的 region；不写就用 profile 的默认 region
    tunnels:
      - name: docker-test   # 只用于显示，可以改
        region: ap-northeast-1
        target: i-0a1b2c3d4e5f67890           # 只写实例 ID
        remote_port: 22
        local_port: 23001
        ssh:                # 只有 SSH 隧道需要；配置了这项才推送公钥
          os_user: ubuntu
          # public_key: ...  按隧道覆盖 defaults.ssh.public_key
      - name: win-jump
        region: ap-northeast-1
        target: i-05c3e9a7b1d2f4e68
        remote_port: 3389
        local_port: 23002
        idle_timeout: 5m    # 可以按隧道单独设置
        rdp:                # 不写这一项就完全不碰实例（默认）
          provision_account: true     # 唯一的开关：建立隧道时创建/重置专用账号的密码（见 4.11）
          # os_user: ssmt-win-jump    # 覆盖 defaults.rdp.os_user
          # group: [Remote Desktop Users, Administrators]
          # scramble_on_disconnect: false
```

**加载时的校验：**
- `profile` 必须存在于 `~/.aws/config`，并且是允许使用的类型（见 4.2）。名称只允许 `[A-Za-z0-9._-]`。
- `target` 必须匹配 `^i-[0-9a-f]{8,17}$`；`region` 必须匹配 `^[a-z]{2}(-[a-z]+)+-\d$`。
- `name` 只允许 `[A-Za-z0-9._-]`（不能有空格），最长 32 个字符，**在整个配置里必须唯一**，因为它会成为 SSH 配置片段里的 Host 别名（见 4.10）。不能以 `i-` 开头，避免和实例 ID 混淆。
- `local_port` 在整个配置里不能重复，必须大于等于 1024，**不能是 3389**（见 7.1）。
- `ssh.os_user` 必须匹配 `^[a-z_][a-z0-9_-]{0,31}$`；`rdp.os_user` 必须匹配 `^ssmt-[a-z0-9._-]{1,15}$`，不能以 `.` 结尾。
- **`ssmt-` 前缀是强制的**，总长度不超过 20 字符（Windows 本地用户名的上限）。强制前缀是让第 7 节第 4 条"绝不碰既有账号"能真正落地的护栏：配置再怎么写，也不可能指到 `Administrator` 或某个域账号上。
- `defaults.rdp.*` 和隧道的 `rdp.*` 同样用一套键名，隧道级覆盖默认值。但 **`provision_account` 只能写在隧道上**，`defaults` 里不接受这个键——这个功能必须逐条实例显式开启，不能一次性全开。
- `rdp.group` 可以是一个字符串或一个字符串列表，每一项必须匹配 `^[A-Za-z][A-Za-z0-9 _-]{0,63}$`。**组必须已经存在**，app 不创建组。
- **`rdp` 块只允许出现在 Windows 隧道上**：`remote_port` 必须是 3389，或者实例发现时拿到的 `PlatformName` 是 Windows。配在 Linux 隧道上要直接报配置错误，否则那段 PowerShell 到了 Linux 上只会莫名失败。
- **`defaults.ssh.*` 和隧道的 `ssh.*` 用同一套键名**，隧道级覆盖默认值。目前有 `public_key`（公钥路径）和 `key_rotation`（只在 defaults 里有意义）。
- 端口占用检查**只针对未连接的隧道**，因为已连接隧道的端口被 app 自己占着。**检查要同时覆盖 `127.0.0.1` 和 `::1`**（见 4.5）。这里的检查只是为了尽早给出配置错误提示；真正的判定是连接时直接 bind（见 4.5 第 3 步），避免 TOCTOU。
- 端口是系统级资源，而单实例锁是按用户的。**同一台机器上的多个用户**如果都用默认的 `port_base`，端口会互相冲突。检测到冲突时，提示用户改 `port_base`。
- 配置写错时，继续使用上一份正确的配置，并在通知里给出出错的行号。

**隧道的唯一标识**是 `profile + region + target + remote_port`。热加载时用它来判断一条隧道是新增、修改还是删除。

### 4.2 账号与凭证

**允许使用的凭证类型**

app 读取 `~/.aws/config` 和 `~/.aws/credentials`，判断每个 profile 的类型：

| 类型 | 判断依据 | 是否允许 | 登录方式 |
|---|---|---|---|
| IAM Identity Center（SSO） | 有 `sso_session`，或者有 `sso_start_url` | ✅ 推荐 | 用 OAuth 设备授权流程原生登录（SDK 的 `ssooidc`）：core 注册客户端，浏览器打开 AWS 的验证页并显示一个验证码（菜单里显示同一个验证码），用户确认后，core 按 AWS CLI 的格式把 token 写进 `~/.aws/sso/cache/<sha1(sso-session 名或 start URL)>.json`，CLI、各语言 SDK 和 app 共用同一次登录。不监听本地端口；只打开 https 的 AWS 登录页。不再需要 AWS CLI；设置 `SSMT_SSO_LOGIN=aws-cli` 时退回 `aws sso login`，保留一个版本（先在 `PATH` 里找，再到标准安装位置找，因为从 Finder 启动的 app 只有 launchd 给的最小 `PATH`） |
| `credential_process`（企业内部的凭证工具） | 有 `credential_process` | ✅ | 由 SDK 调用。如果凭证工具背后的身份认证过期，提示用户按该工具的方式重新认证 |
| AssumeRole | 有 `role_arn` + `source_profile` 或 `credential_source` | ✅ 有条件 | 源 profile 必须是上面两类之一，或者配了 `mfa_serial` |
| 静态密钥 | 自己或源 profile 有 `aws_access_key_id` | ❌ 不可用 | 菜单里**灰显并写明原因**（"静态密钥不受支持"），不要直接隐藏——否则只有静态密钥 profile 的用户会看到一个空列表，不知道为什么自己的 profile 不见了 |

**凭证来源：只用 `~/.aws/`，不另起一套**
- profile 定义和 SSO 令牌缓存都用 AWS CLI / SDK 的共享文件（`~/.aws/config`、`~/.aws/credentials`、`~/.aws/sso/cache`），和 `aws` CLI 完全互通：任何一边登录，另一边都能用。这样 app 始终只记 profile 名、不保存任何凭证（第 2 节）；自己维护一套就得自己存令牌，安全评审范围随之扩大，还要重抄一遍 credential_process 的配置。
- 代价一：`~/.aws/config` 里常有别的工具写进去的 profile。**菜单的账号区只显示 `config.yaml` 里用到的 profile**，其余收进"其他 profile"子菜单；配置里一个 profile 都没有时（第一次使用）全部显示。
- 代价二：**从 Finder 或登录项启动的界面版不继承 shell 的环境变量**。shell 里设了 `AWS_CONFIG_FILE` / `AWS_SHARED_CREDENTIALS_FILE` 时，命令行和界面会读到不同的文件。界面版不能去执行 shell 读环境（第 7 节第 8 条），所以由命令行在每次运行时把实际路径记进状态文件，界面版自检时比对，不一致就在菜单顶部提示；`ssmt doctor` 发现设了这两个变量时也会提醒。
- 以后如果要团队统一下发 profile，用 SDK 的多配置文件（`config.WithSharedConfigFiles`）在 `~/.aws/config` 之外**叠加**一个只含 profile 定义、不含任何令牌的文件，令牌缓存仍然共用。

**登录和状态**
- **用户选的是 profile，不是 sso-session**。凭证是按 profile 换取的，选好 profile 后，app 再找到它对应的 sso-session 去登录。
- 可以同时登录多个 profile，菜单按 profile 分组。
- 登录后调用 `sts:GetCallerIdentity`，显示账号 ID。SSO profile 的过期时间从 SSO 缓存里读取。
- **过期提醒只在真正有影响时才发**。菜单里常显剩余时间（"7h 后过期"）就够了；固定"还剩 15 分钟"的提醒对 1 小时有效期的 `credential_process` 凭证等于每小时弹一次，纯属噪音——而且已建立的 SSM 会话在凭证过期后通常还能继续用（见下），过期本身往往没有后果。所以：
  - **不做定时提醒**；
  - 只在**凭证过期导致某个操作真的失败时**通知，比如隧道需要重连、用户点了连接、或者 RDP 凭据下发发不出去。
  - 这和第 7 节第 12 条"不要制造点击疲劳"是同一条取舍。

**自动登录（可选）**
- 状态文件里记住上次登录了哪些 profile。启动时或凭证过期时，先尝试静默续期：SDK 可以用 sso-session 的 refresh token 续期，`credential_process` 会被重新调用。
- 静默续期失败时，**只发通知，不自动打开浏览器**，用户点通知里的"登录"后才开始授权。启动时自动弹出浏览器的授权页面，用户分不清这是不是钓鱼页面。
- 已建立的 SSM 会话在凭证过期后通常还能继续用，只有重连时才需要有效凭证。
- **运行期间也续期**：每分钟检查一次已登录 profile 的凭证。开了自动登录时，剩不到 5 分钟就静默续期（SSO 用缓存的刷新令牌，`credential_process` 重新运行，**不打开浏览器**），成功就更新菜单里的剩余时间；续不上、或者没开自动登录而已经过期，就把账号标成未登录。都**不发通知**——按上面的取舍，只在凭证过期导致某个操作真的失败时才通知。判断用墙钟差值，睡眠醒来后也正确（4.12）。

### 4.3 实例发现

**什么时候触发**：某个 profile 首次登录、配置里还没有它的隧道时；或者用户点"刷新实例列表"时。**每个可用的 profile 都能刷新**，不只靠登录触发：菜单里每个账号的子菜单都有"刷新实例列表"（见 4.4），CLI 是 `ssmt scan <profile>`。凭证无效或过期时不是只报一个错，而是提示"需要先登录"、提供登录，登录成功后接着扫描。

**扫描哪些 region**：**profile 的默认 region 和实例所在 region 经常不一致**（实测就撞上过：默认 region 是 us-west-2，实例都在 ap-northeast-1，只扫默认 region 时什么都找不到），所以：

| 情形 | 扫描范围 |
|---|---|
| 配置里写了这个 profile 的 `regions` | 只扫这些。范围可预期，刷新也快 |
| 没写 `regions`（第一次扫描），或者用户选了"扫描全部 region" | 用 `ec2:DescribeRegions` 列出账号里**所有已启用的 region**（不含没开通的 opt-in region），**并行**扫描。实测 18 个 region 用时约 17 秒 |
| 没有 `ec2:DescribeRegions` 权限 | 退回 profile 的默认 region，并提示"可以授权这个 action，或者在配置的 regions 里写上实例所在的 region" |

- **被 SCP 禁掉的 region 静默跳过**（`UnauthorizedOperation`、`AccessDenied`；没开通的 opt-in region 是 `AuthFailure` 之类）：这不算扫描失败，确认框里只说"跳过了 N 个无权访问的 region"。其他错误（网络等）才按失败列出。
- **但如果所有 region 都被拒绝，那是缺权限而不是 SCP**：IAM 策略里缺 `ec2:DescribeInstances` 或 `ssm:DescribeInstanceInformation`，这时返回空列表会被误以为"没有实例"。所以扫描直接报错"<profile> 在所有区域都无权列出实例"，并写明被拒绝的 action（第 6 节）。
- **写入时把有隧道的 region 记进这个 profile 的 `regions`**（已有的顺序不变，新的接在后面；没有实例的 region 不记），以后刷新只扫这些。确认框里会写明"写入时会把 X 记进 regions"。代价是 app 对配置的改动从"只追加隧道"扩大到"追加隧道 + 补充 regions"；这两项都只增不减，已有内容不改。
- **配置里写了 `regions` 时，新实例开在别的 region 就扫不到**，所以确认框里提供"扫描全部 region"，CLI 是 `ssmt scan <profile> --all-regions`。
- 结果跨多个 region，确认框和 CLI 输出里每台实例都带上 region。

**数据来源**（对要扫描的每个 region）：
1. `ssm:DescribeInstanceInformation`：查出已注册到 SSM 的实例，拿到 `PingStatus`、`PlatformName`、`AgentVersion`。
2. `ec2:DescribeInstances`：补充 Name 标签和实例状态。在 EC2 里存在、但**没有注册到 SSM** 的实例，也一并列出来，标注"未注册到 SSM"。**只保留存在的实例**（`pending`、`running`、`stopping`、`stopped`），`terminated` 和 `shutting-down` 的要过滤掉，否则列表里会出现已经销毁的实例。保留 `pending` 和 `stopping` 很重要：扫描里没出现的实例会被当成已不存在，而已不存在的隧道是可以被移除的。
3. **已停止的实例在 SSM 里没有记录**（`DescribeInstanceInformation` 不返回它们），所以和未注册的实例分不开。不把它们标成"未注册到 SSM"并禁止添加，而是**允许添加**，标注"已停止：是否注册到 SSM 要等它启动后才能确认"；连接时提供"启动并连接"（4.5），启动后 agent 一直不上线就以超时结束。没有 SSM 的 `PlatformName` 时，平台取自 EC2 的 `PlatformDetails`（`Windows` → RDP 隧道），登录用户通过 `ec2:DescribeImages` 按 AMI 名称推断（尽力而为，按 `image-id` 过滤；没有权限或 AMI 已删除时不推断，这一行会提示设置 `ssh.os_user`）。**运行中**却没有 SSM 记录的实例仍然是"未注册到 SSM"。

**生成的隧道配置**

| 字段 | 规则 |
|---|---|
| `remote_port` | 平台是 Windows 用 3389，其他用 22 |
| `ssh.os_user` | 按 `PlatformName` 推断：Ubuntu 用 `ubuntu`；Amazon Linux、RHEL、SUSE 用 `ec2-user`；Debian 用 `admin`。推断不出来就留空，连接时提示用户填写 |
| `local_port` | 从 `port_base` 开始按顺序取第一个空闲端口，跳过已经写进配置的端口、系统里已占用的端口，以及 3389 |
| `name` | 见下面的"取名规则" |
| 无权连接的实例 | **实例发现是账号级的**——`ec2:DescribeInstances` 和 `ssm:DescribeInstanceInformation` 都不支持资源级权限，只能 `Resource: *`；而 `ssm:StartSession` 可以被限定到子集（见附录 9.5）。所以列表里**必然会出现用户无权连接的实例**，这是正常的，不是 bug |
| `AgentVersion` | 低于 **3.0.222** 的记下来：这类实例不支持多路复用，一个会话只能承载一条 TCP 连接（见 7.1）。菜单里给这些实例加标记，详情里写明原因 |
| `ssh` / `rdp` 块 | Windows 实例**两个块都不生成**：它不需要推送公钥，而 `rdp` 的凭据下发必须由用户手工开启（见 4.11）。扫描确认框里要对 Windows 实例提示这一点，免得用户以为连上就能登录 |

**取名规则**（`name` 会成为 SSH 配置片段里的 Host 别名，所以要满足 4.1 的约束）

1. 取 EC2 的 `Name` 标签，依次处理：空格转成 `-`；去掉 `[A-Za-z0-9._-]` 以外的字符；合并连续的 `-`；去掉首尾的 `-`；截断到 32 个字符。
2. 处理后为空，或者以 `i-` 开头，就改用**自动顺序号** `ssm-<N>`。
3. 和配置里已有的名字重复时，加顺序号后缀，比如 `web-1` 已存在就用 `web-1-2`。
4. 顺序号在整个配置范围内递增，不复用已经删掉的号码，避免新实例占用旧名字。

```
Name 标签 "docker test"  → docker-test
Name 标签 "web-1"（已存在）→ web-1-2
Name 标签 "日本 (东京)"   → ssm-1     # 过滤后为空
没有 Name 标签            → ssm-2
```

SSM 这一侧的名字不用：`DescribeInstanceInformation` 的 `Name` 字段只给混合激活的实例使用，EC2 实例是空的；`ComputerName` 是内网主机名（形如 `ip-10-20-35-176.ap-northeast-1.compute.internal`），不适合做显示名。

**写入规则**
- 扫描完先弹出确认，列出"发现 N 台实例，其中新增 M 台"，用户确认后才写入。
- **只追加新实例**。已有隧道的 `local_port` 和其他字段一律不改，否则用户在工具里保存的书签会失效。
- **"新实例"按实例 ID 在整个配置里判断，不分 profile**。同一个账号常有多个 profile（比如两个权限集 `dev-readonly` 和 `dev-admin`），各扫一遍就会把同一批实例写两次，每台占两个本地端口，`ssh_config` 里的实例 ID 别名也会有歧义（见 4.10.2）。所以实例 ID 已经出现在配置里（不管属于哪个 profile）就不追加，确认框里标"已在 `<profile>` / `<name>` 中"。真要用另一个 profile 连同一台实例，用户手工改那条隧道的 `profile` 即可。
- 已经不存在的实例**不会自动从配置里删除**，只在菜单里标注"实例已不存在"，由用户决定。"已不存在"指实例在一个扫描成功的 region 里没有出现；扫描失败或被跳过的 profile、region 不会产生"已不存在"的隧道。
- **移除是显式操作**，每次都要确认：已不存在的隧道的子菜单里有"从配置中移除…"（4.4）；扫描窗口里列出这个 profile 中已不存在的隧道，带复选框，**默认不勾选**，勾选后单独确认再移除（拒绝移除时仍会写入勾选的新实例）；以及 `ssmt config prune [--yes]`，检查所有 profile，先列出已不存在的隧道再询问。确认框写明要移除的隧道，并说明它们的本地端口和 SSH 别名会随之消失。
- 移除和追加一样直接修改文本：只删掉被移除的列表项所在的行，其余内容逐字节不变（包括紧挨着的注释），列表被删空时写成 `tunnels: []`，写入前重新解析校验，并在共享状态锁里执行。**同时删掉不再被任何隧道使用的实例的 known_hosts 记录**（4.6）：隧道一旦从配置里删掉，"清理 known_hosts"就找不到这些记录了。状态文件里按隧道记的信息（RDP 确认、"无权连接"）也一并删除。
- **记下 regions**：把这个 profile 下有隧道的 region 并进它的 `regions`（见上面"扫描哪些 region"）。和追加隧道一样只拼接文本：`regions` 键不存在时紧跟在 `profile` 那一行后面插入 `regions: [...]`；写成 `[a, b]` 的就地替换（保留行尾注释）；写成块列表的在后面接新项。拼接后重新解析，确认只有这个 profile 的 `regions` 变了。追加隧道和记下 regions 在内存里一起拼好，**一次**原子写入。
- **不整体重新编码配置文件**。实测 `yaml.v3` 用 Node API 重新编码时注释虽然保留，但对齐空格、空行和续行注释的位置都会变，用户每扫一次，自己排版的文件就被改一遍。所以只用 Node API **定位插入点**，把新隧道的文本拼接进原文件（和已有的列表项对齐，保持原有换行符），其余内容逐字节不变。拼接后重新解析校验：原有隧道必须完全不变、新隧道必须全部出现，否则拒绝写入。flow 风格的非空列表这类无法安全拼接的写法，直接提示用户手工添加。写入时先写临时文件，再 rename，保证原子性。

**关于标签的安全约束**：Name 标签**只用于显示**，并且显示时总是带上实例 ID。标签不参与命令拼接，也不参与匹配实例。实例由用户确认时看到的实例 ID 唯一确定，之后有人改了标签，也不会让隧道连到别的实例。

### 4.4 托盘菜单

```
⚠ 2 个问题 ▸（橙色；自检警告、配置错误；完整内容在子菜单的 tooltip 和弹窗里）
─────────
✓ dev       123456789012   7 小时后过期      ▸
    东京 · ap-northeast-1
    ● web-1     :23001  2 个连接                         ▸
    ● win-jump  :23002  RDP 凭据已就绪 · 1 个连接        ▸
    ◌ db-1              已空闲断开                       ▸
    ↻ bastion           连接中…                          ▸
    俄勒冈 · us-west-2
    ○ build-1   :23005  ①                                ▸
    ⚠ batch-1           未注册到 SSM                     ▸
    ⊘ legacy-1          实例离线                         ▸
─────────
✓ prod      210987654321   45 分钟后过期     ▸
    ⦸ api-1             无权连接                         ▸
    ⚠ api-2             出错                             ▸
    ⦸ old-box           实例已不存在   （变暗）          ▸
─────────
◌ sandbox                  未登录            ▸
    还没有隧道：刷新实例列表
─────────
全部断开（有隧道在运行时才显示）
其他 profile ▸（~/.aws/config 里其他的 profile）
SSH ▸（密钥：指纹 · 复制公钥 · 轮换… · 打开密钥目录 │ ssh_config：复制 Include 行 · 打开 ssh_config │ known_hosts：清理已不存在的实例… · 清除全部主机密钥记录…）
设置 ▸（自动登录上次的 profile · 登录 Mac 时启动 · 语言 ▸ │ 编辑配置 ⌘E · 重新加载配置 ⌘R）
─────────
关于 SSM Tunnel（版本、复制诊断信息、打开日志目录、第三方许可）
退出 ⌘Q
```

这个菜单、各个子菜单、窗口和通知的效果图见 [`ssm-tunnel-mockup.zh-CN.html`](ssm-tunnel-mockup.zh-CN.html)（由 `go run ./tools/genmockup` 根据 app 的字符串表生成）。

菜单按账号分组：账号行显示登录状态、账号 ID 和剩余时间，下面直接列出它的隧道。同一个账号的隧道跨 region 时，每个 region 一个小标题（"东京 · ap-northeast-1"，地名取 AWS 控制台的叫法，不认识的 region 只显示代码），只有一个 region 时不标。只显示 `config.yaml` 里用到的 profile，其余收进"其他 profile"，子菜单相同（见 4.2）；配置里一个 profile 都没有时（新用户）全部显示。配置里有、但还没有隧道的 profile 下面有一行"还没有隧道：刷新实例列表"，点它开始实例发现。还没有任何账号有账号 ID 时，去掉账号 ID 这一列。菜单行只放最常用的信息：名字、本地端口（`:23001`，只有正常的已连接 / 未连接隧道才显示；完整地址在"连接信息"里）、状态；实例 ID、端口映射（`127.0.0.1:23010 → 实例端口 8080`，同一台实例可以有多条隧道）和完整的错误信息在 tooltip 和"详情…"里。长文字（自检警告、不可用的原因）在菜单里截成一行，完整内容放 tooltip 或弹窗，不把菜单撑宽。

菜单的视觉约定：未登录用灰色虚线圆（是常态，不用红色），已过期用橙色；不可用的 profile 变灰并显示原因，没有子菜单；红色、橙色只留给需要处理的问题；已连接的状态文字用绿色，空闲断开用黄色；① 追加在状态文字后面，颜色与状态文字相同；列宽按实际内容计算，长名字不会把后面的列挤到下一行；底部的全部断开、其他 profile、SSH、设置、关于 SSM Tunnel、退出带 SF Symbols 图标（设置里面的各项没有图标）。按住 ⌥ 时隧道行变成"连接 <名字>" / "断开 <名字>"，点一下直接生效（隧道行本身带子菜单，点它没有动作）；实例已不存在的隧道没有这个替换项。

**语言**：界面提供英文和简体中文，默认跟随系统语言（设置 ▸ 语言 ▸ 跟随系统）；选定语言后立即生效，不用重启。core 从不发送显示用的文字：通知、错误等消息都是 key 加参数，由界面翻译（见 `rpc-protocol.zh-CN.md` 的"消息"一节），所以切换语言后，已经显示的状态也会换成新语言。CLI、日志和"复制诊断信息"始终是英文。

每个账号的子菜单（`▸`）：登录… / 重新登录、**刷新实例列表**，已登录时隔一条分隔线再加注销。"刷新实例列表"只在这里（以及"还没有隧道"那一行），不在每个分组下重复。

**操作要立刻有反馈**：登录和扫描都要调用 AWS，要几秒到十几秒（实测：验证身份 1～2 秒，扫 2 个 region 约 4 秒，扫全部 18 个 region 约 13 秒）。点下去之后：
- 账号行立刻显示"登录中…"（SSO 是"登录中…（在浏览器里完成）"）/"扫描中…"，托盘图标变成进行中（上面的点会移动），操作结束后恢复；进行中这个账号子菜单里的登录和刷新实例列表不能点（注销仍然可以）。
- "刷新实例列表"立刻打开扫描窗口显示进度（正在验证凭证 → 正在列出 region →"正在扫描 region：3/18"），扫完原地换成结果；扫描中关掉窗口就丢弃结果。
- "重新登录"直接打开浏览器走 SSO 授权，不先验身份（凭证还有效时验身份会直接成功，用户点了却什么都没发生）。
- 刚验证过凭证的 profile（菜单显示已登录、离过期还早）扫描时不再重复验身份；全部 region 都失败时补查一次，凭证失效就照常提示登录。

每个实例的子菜单（`▸`）：
- 连接 / 断开；实例已不存在时换成一行不能点的"实例已不存在"，后面跟着"从配置中移除…"（4.3）
- 连接：点击的同时，这一行就显示"连接中…"，托盘图标开始动，不等 core 回复。core 推送的每个状态都带一个递增的 `rev`，所以之前请求、之后才到达的快照不会把这一行改回"未连接"。
- 连接信息 ▸：手动配置工具时需要的所有信息，每一项点击即可复制（见 4.10）。每行是复制图标、名称和值；说明（比如需要加 Include 那一行）只在 tooltip 里。分隔线之后，SSH 隧道有"复制 SSH 命令" / "复制 scp 命令"（命令太长，完整命令在 tooltip 里），所有隧道都有"复制全部"；复制后托盘图标短暂变成对勾
- 详情…：一个独立窗口。顶部是状态图标、名字、类型和本地地址，以及状态文字。**隧道**：本地地址、远程端口、登录用户（RDP 隧道是 RDP 用户）、空闲断开、最近推送公钥、结束原因、最近错误。**实例**：实例 ID、Name 标签（和隧道名不同时才显示，注明只用于显示）、实例类型（带架构）、EC2 状态、平台、私有 IP、公有 IP、可用区、启动时间、实例配置文件、SSM（PingStatus 和 agent 版本）、最后心跳。**账号**：Profile、Region、账号 ID。底部是"实例信息查询于 N 分钟前"和"刷新"，以及连接 / 断开、复制连接信息、清除主机密钥记录（仅 SSH，见 4.6）和"AWS 控制台"链接。实例信息来自 4.4 已有的两次调用里的更多字段，**不需要新的 IAM 权限**；不放进快照，打开详情时由 `tunnel.details` 单独取。打开时先显示缓存，再在后台刷新一次；同一条隧道两次刷新至少隔 10 秒。"AWS 控制台"只是一个固定格式的链接（region 和实例 ID 都先校验格式），不带任何凭证
- 仅 RDP 隧道（见 4.11），分隔线之后：复制 RDP 密码（只在凭据就绪、也就是已连接时出现）、删除实例上的 ssmt-* 账号…（只在开启 `rdp.provision_account` 时出现；关掉之后，残留的账号用 `ssmt rdp forget` 清理）。两项都没有时不加分隔线
- 停止实例…（只在 EC2 状态是 `running` 时出现），分隔线之后：每次都要确认；确认框写明实例、profile 和 region，同一台实例上的其他隧道，以及会被断开的隧道。core 先断开自己在这台实例上的隧道，再调用 `ec2:StopInstances`（普通停止，不休眠、不强制），显示"实例正在停止"，停止后再刷新一次状态（4.5）

状态图标（SF Symbols；上面的纯文本示意用第一列的字符代替）：

| 图标 | SF Symbol | 状态 |
|---|---|---|
| ● | `circle.fill`，绿色 | 已连接（文字是连接数，或"已连接"） |
| ○ | `circle` | 未连接（没有状态文字） |
| ↻ | `arrow.triangle.2.circlepath`，蓝色 | 连接中… / 重试中… |
| ◌ | `circle.dotted`，黄色 | 已空闲断开 / 服务端空闲断开 |
| ⚠ | `exclamationmark.triangle.fill`，橙色 | 出错，或者未注册到 SSM（红色文字） |
| ⦸ | `nosign`，灰色 | **无权连接**：`StartSession` 返回过 `AccessDenied`（见 4.5） |
| ⊘ | `slash.circle`，灰色 | 实例离线（来自 SSM 的 `PingStatus`）或实例已停止；整行变暗 |
| ⦸ | `nosign`，变暗 | 实例已不存在；整行变暗 |
| ① | （文字） | SSM Agent 低于 3.0.222，只支持单条连接（见 4.3、7.1）；追加在状态文字后面 |

- **实例层面的状态（⊘ ⚠ ① 和"实例已不存在"）从哪来**：对配置里已有的实例做轻量查询——按 region 分组，每个 region 一次 `ec2:DescribeInstances`（用 `instance-id` 过滤，查不到的实例不会让整个调用报错）和一次 `ssm:DescribeInstanceInformation`，比完整扫描便宜得多。凭证验证成功时（登录、连接、扫描）和每 5 分钟查一次，只针对已登录的 profile。隧道没在运行时，实例层面的问题优先显示：已不存在 > 已停止 > 未注册到 SSM > 离线；旧版 agent 的 ① 在任何状态下都显示。点"连接"一台已停止的实例时先确认"启动并连接"（4.5）；显示为离线或未注册的实例则确认"仍然连接"（PingStatus 是缓存值，4.5）。没有这两个只读调用的权限时无法显示这些图标，app 对每个 profile 只提示一次（第 6 节），不在每次刷新时提示；"实例已不存在"的隧道不提供连接，由用户自己决定要不要从配置里删（4.3）。"详情…"里显示平台、agent 版本、PingStatus 和最近一次推送公钥的时间。
- "RDP 凭据已就绪"只在开了凭据下发的 Windows 隧道已连接时显示，放在连接数前面（`RDP 凭据已就绪 · 1 个连接`）；会话结束就消失。
- **会修改实例的操作要确认**（见第 7 节第 12 条）：RDP 凭据下发、删除 `ssmt-*` 账号，以及启动或停止实例属于这一类。菜单里不做环境标记——profile 名和账号 ID 已经是环境的识别信息，而一个用户自己能改的标签既拦不住有意的操作，又会把人训练成无脑点确定。真正的环境边界由 IAM 划（见第 6 节）。
- 出错时发系统通知，比如凭证过期、实例离线、端口被占用、公钥推送失败。标题是翻译后的消息加" · <隧道名>"，正文是未翻译的详细信息（AWS 错误等），没有就空着；建议的操作是通知上的按钮："重新登录"、"仍然尝试连接"、"启动并连接"（真正启动前仍会弹确认框）或"编辑配置"。
- core 还没发来第一份状态时，菜单只有"正在启动…"和退出；读取状态失败时是"⚠ 读取状态失败"、打开日志目录、退出；core 退出或启动失败时是"⚠ <原因>"、重新启动、打开日志目录、退出。其他时候"打开日志目录"在关于窗口里，挨着"复制诊断信息"。

### 4.5 隧道管理

> 本节说的"app"都指 **core**（见 5.2）。界面不参与隧道的建立和转发，只通过 RPC 下发指令、显示状态。

**架构：由 core 自己监听本地端口，中继到 plugin**

```
客户端（Termius / ssh / mstsc）
   │ TCP
   ▼
core 监听 127.0.0.1:23001 和 [::1]:23001  ← 统计连接数；SSH 隧道先推送公钥
   │ 转发
   ▼
session-manager-plugin 监听 127.0.0.1:<随机端口>（仅 IPv4）
   │ WebSocket（SSM 数据通道）
   ▼
ssmmessages ──▶ 实例上的 SSM Agent ──▶ 实例的 22 或 3389 端口
```

为什么由 core 自己监听：
1. **推送公钥的时机**：只有 core 自己接受客户端连接，才能在每个连接进来时推送公钥（见 4.6）。
2. **精确统计连接数**：空闲检测不用再靠 lsof 轮询和查找进程 PID（见 4.7）。
3. **监听地址由自己掌握**：只绑回环地址，而且能同时覆盖 IPv4 和 IPv6（plugin 只监听 IPv4，见下）。

**连接流程**
1. 检查 profile 的凭证；无效就引导登录。菜单刚验证过、离过期还早时，跳过这次 `sts:GetCallerIdentity`（要一到几秒）；万一凭证其实已失效，`StartSession` 会失败，照常归为凭证过期。角色凭证按 profile 在连接、扫描、刷新之间共用缓存，登录、注销或被 AWS 拒绝时丢弃。
2. 检查实例的 `PingStatus`。不是 Online 时直接提示原因，不调用 `StartSession`，因为它在 region 错误或实例未注册时都只会返回含义模糊的 `TargetNotConnected`。
   - 第一次因为 `AccessDenied` 连接失败时，把这条隧道标成"**无权连接**"记在状态文件里，之后菜单里直接显示这个状态，不再每次都失败一遍。这和"未注册到 SSM""实例离线"一样是一种正常状态——组织限定了范围就会出现（见附录 9.5）。用户点一下可以强制重试，以防权限刚被授予。
   - 注意 `PingStatus` 是**缓存值**，受 agent 心跳间隔影响：显示 `Online` 的实例也可能已经掉线，显示 `ConnectionLost` 的也可能其实能连。所以这一步只是**提前给出更清楚的提示，不是保证**；提示里要提供"仍然尝试连接"，不能把用户堵死。
   - 这一步只是提示，所以**没有 `ssm:DescribeInstanceInformation` 权限时跳过**，而不是当成失败：缺一个只读权限不能让隧道被标成"无权连接"，`StartSession` 本身可能是允许的。
   - **已停止的实例。** 实例不是 Online 时，读取它的 EC2 状态（`ec2:DescribeInstances`，按 `instance-id` 过滤）。`stopped` 的实例提示"实例已停止"并提供"**启动并连接**"按钮，而不是"仍然尝试连接"——后者只会以 `TargetNotConnected` 失败。启动会改动 AWS 资源，所以**每次都要确认**（第 7 节第 12 条；CLI 以 `ssmt connect --start` 作为确认）。确认后调用 `ec2:StartInstances`，然后每 5 秒轮询一次，直到实例 `running` 且 agent 报告 `Online`，最多等 5 分钟；期间菜单显示"正在启动实例…"。失败时用单独的结束原因 `start_failed`（"实例无法启动"），并给出说明该怎么办的消息：EC2 错误以及启动后退回 `stopped` 时的状态原因都会映射——`InsufficientInstanceCapacity` →"所在可用区暂时没有空余容量，稍后再试或更换实例类型"，`VcpuLimitExceeded` →"vCPU 配额已用完"，`Client.InvalidKMSKey.*` / `Client.InternalError` →"无权使用 EBS 卷的 KMS 密钥"，`IncorrectInstanceState` →"状态发生了变化，请重试"；其他情况显示原始错误。用户还没同意启动的已停止实例没有结束原因，只显示"实例已停止"。等待期间断开只会停止等待，不会停止实例。`pending` 的实例直接等待；`stopping` 的提示"等它完全停止后再连接"。**app 从不自行停止实例**（断开、空闲或退出时都不会）：只有用户通过"停止实例…"或 `ssmt stop` 明确要求时才停止（4.4、5.5）。
   - `ec2:StartInstances` 被拒绝时用单独的消息说明（"无权启动这台实例"），**不要**标成"无权连接"：那个状态说的是 `StartSession`，而它很可能是允许的。没有 `ec2:DescribeInstances` 权限时跳过已停止检查，按原流程继续。
3. **直接尝试 bind 两个栈的监听**（见下面的监听地址），不要先查空闲再 bind——那中间有竞态。bind 失败就按上面的规则处理。
4. 用 SDK 调用 `ssm:StartSession`，文档为 `AWS-StartPortForwardingSession`，参数 `portNumber=<remote_port>`、`localPortNumber=0`，让 plugin 随机选一个本地端口。`localPortNumber` 的默认值本来就是 `0`，文档的说明是 "An open port is chosen at run-time if not provided"，所以不传也可以。
5. 直接启动 `session-manager-plugin`，把 `StartSession` 的返回内容传给它，**不经过 `aws` CLI**（参数格式见下）。从 plugin 的 stdout 里读出它实际监听的端口，输出格式是 `Port 62195 opened for sessionId <id>.`。
6. 如果这条隧道开了 `rdp.provision_account`，下发 RDP 凭据（见 4.11）。失败只降级提示，不影响隧道可用。
   - 如果这台实例的 agent 低于 3.0.222，**首次连接时提示一次**："这台实例的 SSM Agent 版本较旧，同一时间只支持一条连接，多开终端或 RDP 重连可能失败。"提示过就记在状态文件里，不再重复。不阻止连接——单条连接的场景完全可用。
7. 每接受一个客户端连接，就转发到 plugin 的端口。

**直接启动 plugin 的参数格式**（已用 PATH shim 截获 `aws` CLI 的调用并实测复现，plugin 版本 1.2.835.0）：

| 位置 | 内容 |
|---|---|
| argv[1] | `StartSession` 响应的 JSON：`{"SessionId":..., "TokenValue":..., "StreamUrl":...}` |
| argv[2] | region，如 `ap-northeast-1` |
| argv[3] | 固定字符串 `StartSession` |
| argv[4] | profile 名 |
| argv[5] | 原始请求参数的 JSON：`{"Target":"i-...","DocumentName":"AWS-StartPortForwardingSession","Parameters":{"portNumber":["22"],"localPortNumber":["0"]}}`。注意 `Parameters` 的每个值都是**数组** |
| argv[6] | endpoint URL，如 `https://ssm.ap-northeast-1.amazonaws.com` |

实测确认：用 SDK 自己调 `StartSession`，再把响应交给单独启动的 plugin，会话能正常建立——token 在有效期内不是一次性的。要锁定支持的 plugin 版本范围，并在启动自检里校验版本。

**失败回滚**：第 4、5 步任何一步失败，都要关闭已经开启的监听、结束已经启动的 plugin、调用 `TerminateSession`，再把状态置为"出错"。**不能留下一个在监听但无法转发的端口**，否则客户端会连上来然后挂住。

**监听地址：IPv4 和 IPv6 都要监听**
- `localhost` 在 macOS 和 Windows 上同时解析到 `127.0.0.1` 和 `::1`，而且不少客户端**优先尝试 `::1`**。只监听 IPv4 的话，OpenSSH 会回退到 IPv4（多花几百毫秒），但一些 Java、.NET 写的客户端可能直接失败。
- **plugin 自己只监听 IPv4**（实测 `lsof` 只看到 `TCP 127.0.0.1:62195 (LISTEN)`，直接连 `::1` 会被拒绝）。所以让 plugin 直接对外监听时，优先走 IPv6 的客户端连不上——这是中继方案的又一个好处。
- app 在 `127.0.0.1` 和 `::1` 上各开一个 listener，共用同一套连接计数和转发逻辑，再统一转发到 plugin 的 IPv4 端口。
- **必须用显式分族监听**：`net.Listen("tcp4", "127.0.0.1:<port>")` 和 `net.Listen("tcp6", "[::1]:<port>")` 两次。不能用 `"tcp"`——v4-mapped 地址的交互会让 `[::1]` 的 `EADDRINUSE` 和"v4 监听已经覆盖了它"混在一起，而这恰好是下面要靠 errno 区分的那个判断点。
- **`::1` 绑定失败必须分清原因，不能一律降级**（用 `errors.As` 取 `syscall.Errno`）：

| 错误 | 含义 | 处理 |
|---|---|---|
| `EAFNOSUPPORT` / `EADDRNOTAVAIL` | 系统没有 IPv6 | 降级为只用 IPv4，不算错误 |
| **`EADDRINUSE`** | `[::1]:<port>` **被别的进程占着** | **按端口被占用报错，并回滚已经建立的 IPv4 监听**，绝不降级。错误文案要写明"本机已有进程占用 `[::1]:<port>`，拒绝启动以避免流量被截获"，不要只抛一个看起来像配置错误的裸 `address already in use` |

  为什么 `EADDRINUSE` 不能降级：很多客户端解析 `localhost` 时优先连 `::1`，流量会**静默流向那个进程**。本机上的攻击者只要抢先绑定 `[::1]:23001`，就能截获 SSH 或 RDP 握手。虽然我们对外展示的地址统一是 `127.0.0.1`，不会主动把用户导向 `::1`，但手敲 `localhost` 或自己解析 `localhost` 的工具仍会命中；而且首次连接是 TOFU，`HostKeyAlias` 这时救不了。
- **端口空闲检查要覆盖两个栈**（见 4.1）：只查 IPv4 会漏掉 `::1` 被占的情况。
- **Windows 上监听要设 `SO_EXCLUSIVEADDRUSE`**：否则同一用户的其他进程可以用 `SO_REUSEADDR` 绑定完全相同的地址和端口，在隧道建立**之后**抢走连接。Unix 上 Go 不设 `SO_REUSEPORT`，不存在这个问题。
- 对外展示的地址（连接信息、SSH 配置片段）统一用 **`127.0.0.1`**，不用 `localhost`，避免解析顺序带来的不确定性。

**断开**：关闭 app 的监听，结束 plugin 进程，再用 SDK 调用 `ssm:TerminateSession`，让服务端立即清理会话。

**转发层的实现要点**

- **双向转发必须等两个方向都结束**，不能"先关者胜"。只等一个方向就返回、然后两端 `Close()` 的写法，会把还在搬运的那个方向硬切断，**从而截断 SSH 的半关闭**——`ssh host 'cat > f' < bigfile` 这类命令，客户端发完数据 `shutdown(WR)`，服务端还要继续写输出。等两个方向结束，顺带也让连接计数的生命周期和真实 TCP 生命周期一致，这正是空闲判定需要的。再加一个 linger 上限兜底，防止一方永不 EOF。
- **半关闭用匿名接口断言** `interface{ CloseWrite() error }`，而不是断言 `*net.TCPConn`——这样包装过的 conn 也能命中，不支持就跳过。
- **结果 channel 的容量必须等于生产者数量**。两个搬运 goroutine 就用 `make(chan struct{}, 2)`：只等到第一个就返回时，落后的那个还要 send，无缓冲会让它**永久阻塞**——每条连接泄漏一个 goroutine 加一个 32KB 缓冲。
- **accept 循环不能在任何错误上退出**。只有 `errors.Is(err, net.ErrClosed)` 或 ctx 取消才 return；其余错误打日志后**带退避 continue**。否则一次瞬时的 `EMFILE` 就让监听器永久停止 accept，而进程还活着、端口还占着——**从外面探测显示"端口有人监听"**，实际永远不接受连接。
- **转发层不设超时**，保持纯字节搬运；时间相关的判断属于空闲计时器和存活探测。上游 dial 的超时要短（几秒），**失败立刻关掉客户端连接**——SSH 协议里没法回错误文本，挂住比快速失败糟糕得多。
- `io.Copy` 的默认 32KB 缓冲足够（回环到回环，真正的瓶颈是 SSM 通道本身），不用调也不用 pool。

**子进程管理**
- macOS 和 Linux 把 plugin 放进单独的进程组（`Setpgid`）；Windows 用 Job Object，并设置 `KILL_ON_JOB_CLOSE`。这样 app 崩溃时，plugin 也会被一起结束。
  - `Setpgid` 还有第二个理由：**不设时，终端 Ctrl-C 的 SIGINT 会广播到整个前台进程组**，plugin 会在我们的清理逻辑跑之前就死掉，"先取 session ID、后 `TerminateSession`"的顺序被打破，直接产生孤儿会话。
- 杀进程用 **SIGTERM → 3 秒 → SIGKILL** 的阶梯。
- **`cmd.Wait()` 只能有一个所有者**：`os/exec` 禁止并发或重复调用。用单个 reaper goroutine 调用它、存下结果、然后 `close(reaped)` 广播；其他所有等待方（空闲计时器、信号处理、accept 循环、CLI 的停止）都只读这个已关闭的 channel。我们的并发收割方不少，不这样做必然 data race。
- **tee plugin 输出时的陷阱**：`os/exec` 只有在 `cmd.Stdout` 和 `cmd.Stderr` 是**同一个 interface 值**时才复用一个拷贝 goroutine。如果为了区分来源做了任何包装，就会有**两个 goroutine 并发写同一个 writer**，session ID 和错误分类的更新立刻变成 data race，而且 `-race` 不一定每次抓到。**在 writer 里老老实实加锁**，不要依赖标准库的这个特判。

**等待 plugin 就绪**

我们用 `localPortNumber=0`，所以**没有一个已知端口可以 dial**。从 plugin 的 stdout 刮它打印的端口（已实测格式：`Port 62195 opened for sessionId <id>.`），和刮 session ID 用同一个 writer。

等待循环要有四路 `select`：ctx 取消、总超时、**`<-reaped`**、以及轮询拨号。`<-reaped` 这一路很关键——**进程比端口先死时立刻失败并带上错误分类**，而不是傻等满整个超时。就绪判定必须是"真的能连上"，不是"进程还活着"。
- 每条隧道在状态目录（见 4.1）的 `pids/` 子目录下记一个文件，内容包含 plugin 的 pid、**拉起它的 ssmt 进程的 pid（主人）**、profile、region、启动时间、隧道标识和**最新的 session ID**（供下次启动清理 AWS 侧的孤儿会话，见 4.5）。
- **启动清理不要 grep 进程命令行**。命令行里参数的序列化格式不受我们控制（空格、引号、键序都可能变），子串匹配很容易静默失配——**清理逻辑会空转而没人发现**。实现用的是记录里的 pid，再按**完整的可执行文件名**确认身份（macOS 用 `kern.procargs2`，`p_comm` 只有 16 个字符会截断；Linux 用 `/proc/<pid>/exe`）。
- **主人还活着的记录绝不动**：多个 `ssmt connect` 可以并存，别的进程的 plugin 不是孤儿。
- **SIGTERM 之前必须验证进程身份**确实是 `session-manager-plugin`，否则会杀掉恰好复用了这个 pid 的无关程序。杀完给内核一点时间释放端口再去 bind。

**会话 ID 会变，必须持续更新**

`StartSession` 的响应里有 `SessionId`，但它**只能当初始值**。一个 plugin 进程在自己的生命周期内会重建 SSM 会话（凭证轮换、远端挂断），每次重建都会打印一条新的 `Starting session with SessionId: ...` banner，而**不会回来通知我们当初那次 SDK 调用**。

这里有个陷阱：因为 ID 是 API 权威返回的，很容易认为"存下来就完事"。但锁定初始值之后，记录的 ID 会指向一个 AWS 已经不再列出的会话，于是孤儿清理会把这条隧道**当前活着的**会话判成孤儿并终止——表现为健康的隧道被周期性杀掉。

所以：
- tee plugin 的 stdout **和 stderr**，每出现一次 banner 就更新记录的 session ID；
- 所有"这个会话是不是我的"的判断，用的必须是**当前值**，不是初始值；
- 扫描要**按行缓冲**，不能对每次 `Write` 的原始 chunk 做正则——banner 被管道切成两次写入就会漏抓，后果同上。

**终止必须完整：杀进程不等于结束会话**

杀掉 plugin **不会**结束 AWS 侧的会话。不显式终止的话，每次主动 kill 都会留下一个 Active 会话。而我们的正常路径就是频繁 kill（空闲断开），累积速度比长期保活的工具快得多，很容易撞上账号的并发会话配额。

固定顺序，每一条终止路径（空闲断开、用户断开、界面退出、plugin 自死、信号）都走同一个函数：

1. **锁内**取出并清空记录的 session ID（否则后台清理会看到一个还"活着"的 ID 指向已死会话）；
2. 杀 plugin 的**进程组**；
3. 等进程真正被回收；
4. 调 `ssm:TerminateSession`——**放后台 goroutine**，不让空闲断开的决策路径阻塞在 AWS 调用上；失败只记日志，由兜底清理处理。

进程被 SIGKILL 或 panic 时跑不到第 4 步，所以 session ID 要落到状态文件，让下次启动能清理。

**孤儿会话的归属判据（这里不能照抄别人）**

`DescribeSessions` **只能按 `Owner` 过滤，而 Owner 是身份不是机器**。所以"同一个人在另一台机器上开的会话"和"我自己泄漏的会话"长得一模一样。

一个看起来自然的判据是"会话指向的实例是否在我使用的实例集里"——但它只在实例是一组专属机群时才成立。**对我们恒不成立**：我们一条隧道固定一台**用户自己的 EC2 实例**，而同一个人从笔记本和跳板机同时连同一台实例是完全正常的用法。用这个判据，两台机器会互相把对方的会话当孤儿终止，一方杀、另一方立刻重连，**无限循环**。

我们的判据：

| 分类 | 判据 | 处理 |
|---|---|---|
| 活跃 | 本地有记录，且记录的主人（ssmt 进程）还活着 | 不动 |
| 孤儿 | **本地状态文件里有记录**，但主人已经不在了 | 结束残留的 plugin，用记录的 session ID 调 `TerminateSession` |
| 外来 | 本地没有记录 | **不碰，也不去查**。只终止本地有记录的会话 |

**实现不调用 `ssm:DescribeSessions`**：第 6 节的最小权限策略不授权它（实测被拒绝），而本地记录已经足够判定孤儿。代价是看不到"外来"会话，但那一类本来就只报告、不处理。`TerminateSession` 失败时（比如凭证过期）保留记录，下次启动再试；会话已经不存在时直接删除记录。

两条加固：
- **`StartSession` 时传自定义 `Reason`**（形如 `ssmt/<主机名>/<隧道名>`）。清理逻辑不靠它（见上），但在控制台和 CloudTrail 里能一眼看出会话来自哪台机器的哪条隧道。走 SDK 才有这个口子，经由 `aws` CLI 拿不到。
- **宽限窗口不能为 0**：刚建立的会话会短暂看起来像孤儿（AWS 已列出它，但我们还没解析到 banner）。容错方向必须是**放过**——时间戳解析失败也放过，因为误杀会触发"重连→重建→再杀"的循环。周期清理用宽限窗口，用户手动 `purge` 才传 0。

**会话结束时，按原因分别处理**

终止原因要做成**枚举，不是布尔标志**。我们的正常收尾就是主动杀进程（空闲断开），如果不区分"我主动杀的"和"它自己死的"，状态里 **100% 的终止都会显示成 `signal: terminated` 错误**，真实故障全被埋掉。

| 结束原因 | 判断方式 | 算错误吗 | 处理 |
|---|---|---|---|
| `reasonIdle` 空闲断开 | app 自己发起 | 否 | 菜单显示"已空闲断开"，不重连 |
| `reasonUserStop` 用户断开 | app 自己发起 | 否 | 不重连 |
| `reasonShutdown` 界面退出 | app 自己发起 | 否 | 断开全部，退出 |
| `reasonServerIdle` 服务端空闲超时 | 断开前 `idle_session_window`（默认 60 秒）内都没有客户端连接 | 否 | 当作空闲断开，**不重连**。菜单要和本地空闲断开**区分显示**（见 4.7） |
| `reasonCredentials` 凭证过期或无权限 | `StartSession` 的 SDK 错误类型，或 plugin 输出里的 `ExpiredToken` | 是 | 停止重试，提示登录（`credential_process` 背后的身份认证过期时，提示按该工具的方式重新认证） |
| `reasonTargetNotConnected` 实例未注册或 agent 离线 | SDK 错误类型 `TargetNotConnected` | 是 | **不重试**。重试是字节级相同的请求，永远不会成功。提示用户：实例的 SSM Agent 不在线；**如果实例可能已被销毁重建，提示刷新实例列表**（实例 ID 变了） |
| `reasonThrottled` 限流 | SDK 错误类型 `ThrottlingException` / `Rate exceeded` | 是 | **直接进指数退避**，不烧快速重试次数——"我们就是负载"。同时要**收紧 SDK 自带的 retryer**，否则两层重试叠乘会把限流放大 |
| `reasonAccessDenied` 权限不足 | SDK 错误类型 | 是 | 立刻失败，重试永远不会成功。按附录 9.5 提示检查权限集 |
| `reasonPluginDied` plugin 异常退出 | 以上都不符合 | 是 | 按递增间隔重试，最多 5 次，**退避要加抖动**（在 `[d, 1.5d)` 区间取随机值）。失败后显示"出错"并通知 |
| `reasonStartFailed` 实例无法启动 | "启动并连接"失败时由连接流程设置（4.5），从不根据会话错误推断 | 否 | 说明原因：容量不足、vCPU 配额、实例无权使用的 KMS 密钥、无权限、超时；EC2 的原始错误作为详细信息保留。不能显示成"Agent 不在线"，那会把用户引到错误的方向 |

- **只有"算错误"的那几类才写入 `lastError`**，菜单上显示的就是这个字段。
- **分类之后才补救，不要用一个万能动作应付所有失败**。尤其"凭证过期"必须是**判定出来的类别**，不能当成所有失败的默认解释——否则网络抖动时用户会收到一堆假的"请重新登录"。

### 4.6 SSH 公钥推送

实例没有 key pair，SSH 登录靠 EC2 Instance Connect 推送的公钥，**这把公钥只在 60 秒内有效**。隧道往往在用户真正连接之前很久就建立了，所以**每次有客户端连进来时推送**，而不是在建立隧道时推送。

```go
func (t *Tunnel) handle(ctx context.Context, client net.Conn) {
    defer client.Close()
    if !t.connOpened() { // 隧道已经在断开，直接拒绝
        return
    }
    defer t.connClosed()

    if t.SSH != nil {
        // 45 秒内推送过就复用，留出 SSH 握手的时间，也避免触发频率限制
        if err := t.ensureKeyPushed(ctx); err != nil {
            t.notify("公钥推送失败", err) // 实例没装 ec2-instance-connect、IAM 没权限等
            return
        }
    }
    upstream, err := net.Dial("tcp", t.pluginAddr)
    if err != nil {
        // 不能静默失败：plugin 可能已经死了或卡住，而监听还在。
        // 连续拨号失败就把整条隧道置为"出错"并通知，而不是一个个关掉客户端连接。
        t.dialFailed(err)
        return
    }
    defer upstream.Close()
    relay(client, upstream) // 双向转发，直到任一方关闭
}
```

- 推送大约需要 0.5 秒。推送完成前，客户端连接一直在等，SSH 握手还没开始，所以不会出现认证失败。
- **这个调用在连接路径上，必须有独立超时，而且要远小于 60 秒**（建议 5–10 秒）。一个挂住的 `SendSSHPublicKey` 会同时做到三件坏事：卡住这条 SSH 连接、让公钥在重试时已经过期、占着一个连接计数不放。
- **失败必须立刻关掉客户端连接**。SSH 协议里没法给客户端回错误文本，所以"快速关闭 + 日志里写清原因 + 状态里能查到"是唯一可行的组合——挂住比快速失败糟糕得多。
- **不要读客户端的任何字节**。公钥推送由"连接到达"这个事件触发，不依赖内容。一旦为了嗅探协议而读了字节（比如 peek SSH 版本横幅），缓冲里残留的字节就必须显式转发给上游，否则 SSH 握手会无声地丢字节然后以奇怪的方式失败。
- 推送时 app **只读公钥文件**。私钥由用户的 SSH 客户端或 ssh-agent 使用。
- 公钥推送失败要单独提示具体原因，不要让用户只看到 SSH 客户端报的 `Permission denied (publickey)`。
- RDP 隧道不推送公钥。
- **转发失败要让用户看见**：`net.Dial` 连接 plugin 失败时不能静默关掉客户端。plugin 进程退出的情况由 4.5 的"会话结束"表覆盖，但 plugin **卡住或变成僵尸**时进程还在、监听也还在——这正是 4.5 的失败回滚想避免的"监听着但转发不了"。所以连续拨号失败（比如 3 次）就把隧道状态置为"出错"、发通知、关闭监听。

**app 管理的密钥**
- 首次需要 SSH 时，app 在 `~/.ssh/ssm-tunnel/` 下生成一把 ed25519 密钥（见 4.1）。生成后，app 不再读取私钥。
- 私钥默认不设 passphrase，只靠文件权限 0600 保护。用户也可以在生成时设置 passphrase，之后由 SSH 客户端或 ssh-agent 负责解密，比如 macOS 上用 `ssh-add --apple-use-keychain` 存进钥匙串。
- 用户也可以在配置里指定自己的公钥（`defaults.ssh.public_key` 或隧道的 `ssh.public_key`），这时 app 只负责推送，不负责轮换。配置的公钥如果带有证书（比如企业 SSH CA 签发的证书），或者是 `id_*` 这类常用的默认密钥，就提示用户换成专用密钥。
- **每台设备一把密钥**，不要在设备之间同步私钥。设备丢失时，实例上没有需要撤销的东西，只需要撤销这台设备的 AWS 会话。不同设备用不同的公钥，在 CloudTrail 里也能区分是哪台设备连接的。
- 每次推送同一把公钥就可以。安全性来自 IAM 对推送的控制和 60 秒有效期，不需要每次都生成临时密钥。

**轮换**
- 实例上不保存任何公钥，所以轮换只是本地操作：生成新密钥后，下一次推送就用新公钥，旧密钥最多 60 秒后失效。**不需要去任何实例上更新或撤销**。已经建立的 SSH 连接不受影响。
- 菜单里提供"轮换"，疑似泄露时可以一键轮换。也可以开启定期自动轮换（`ssh.key_rotation: 30d`），**默认关闭**。
- 轮换时文件路径保持不变：先在同一目录写临时文件，再 rename 覆盖私钥和公钥。轮换期间持有推送锁，避免某次推送用了旧公钥，客户端却读到了新私钥。旧密钥直接删除，不保留。
- 应用日志里记录每次推送的公钥指纹，可以和 CloudTrail 里的 `SendSSHPublicKey` 记录对照，看出用的是哪一代密钥。
- **工具兼容性**：每次连接时从文件路径读私钥的工具（OpenSSH、scp、rsync、VS Code Remote-SSH），轮换后不需要任何操作。把私钥导入自己密钥库的工具（比如 Termius），轮换后要重新导入，所以轮换完成后要发通知提醒。
- 轮换的作用是缩短"私钥泄露，攻击者之后又拿到 AWS 凭证"的时间窗口，属于纵深防御，不是关键措施，因为单独拿到私钥并不能登录。

**主机密钥校验**

主机密钥（实例上的 `/etc/ssh/ssh_host_*_key`）和 app 推送的用户密钥是两回事：主机密钥向你证明服务器的身份，用户密钥向服务器证明你的身份。app 只接管了后者，所以主机密钥校验照旧要考虑。

**按实例 ID 记录，而不是按地址和端口。** 所有隧道的地址都是 `127.0.0.1`，只有端口不同。如果按 `[127.0.0.1]:23001` 记录，一旦这个端口被分配给了另一台实例，就会报主机密钥不匹配。所以 app 给出的 SSH 命令和 SSH 配置片段都带上 `-o HostKeyAlias=<实例 ID>`。`man ssh_config` 对 `HostKeyAlias` 的说明就是 "useful for tunneling SSH connections"，这正是它的用途。

**记录写在默认的 `~/.ssh/known_hosts` 里**，不另开文件。因为条目是按实例 ID 存的（`i-0a1b2c3d4e5f67890 ssh-ed25519 ...`），和真实主机名不可能冲突；而且附录 9.1 那套 `Host i-*` 的 ProxyCommand 方式写入的也是同样的键，两条路径共用一份记录就不会出现"同一台实例在两个文件里各记一份、日后不一致"的情况。代价是 app 要改一个用户共享的文件，所以下面的清理操作有额外约束。

实测结果（通过隧道连一台 Ubuntu 实例）：ssh 提示和 `known_hosts` 记录用的都是实例 ID，和端口无关。

```
Warning: Permanently added 'i-0a1b2c3d4e5f67890' (ED25519) to the list of known hosts.
known_hosts: i-0a1b2c3d4e5f67890 ssh-ed25519 AAAAC3NzaC1lZDI1NTE5...
```

**第一次连接仍然是信任提示（TOFU），和普通 SSH 一致。** 有了 `HostKeyAlias` 之后，绑定关系是"实例 ID → 主机密钥"，和普通 SSH 的"主机名 → 主机密钥"在结构上等价：首次确认，之后密钥变更就报错拒绝。提示里显示的也是别名（实例 ID），不是 `127.0.0.1:23001`，用户看到的上下文和平时一样。所以这里不做额外处理（见第 8 节"预填 known_hosts"）。

**什么时候会出现不匹配**，以及怎么处理：

| 情形 | 说明 |
|---|---|
| 实例原地重装系统 | 实例 ID 不变、主机密钥变了，ssh 报 `REMOTE HOST IDENTIFICATION HAS CHANGED`。这是正确行为，需要清掉旧记录。实例销毁重建不会撞上，因为实例 ID 也变了 |
| 端口换给了另一台实例 | 对 OpenSSH 不会发生，因为记录是按实例 ID 存的。对下面说的 GUI 工具会发生，**逻辑上和两台 EC2 先后使用同一个 EIP 完全一样**，按常规处理即可 |

**app 提供的清理入口**
- 实例的子菜单里："清除主机密钥记录"。实例原地重装系统后用这个。
- 菜单底部"SSH 配置"子菜单里："清理 known_hosts"，删掉**已经不存在的实例**所对应的记录。"已经不存在"指**配置里还有这条隧道、但实例在 AWS 上已经没了**（4.3：这类隧道会留在配置里、标"实例已不存在"，直到用户移除；移除时会一并清理这些记录），由实例发现的结果判定。这样它和下面"只认配置里的实例 ID"那条约束一致。执行前列出将要删除的条目让用户确认，完成后报告删了几条。
- "清除全部主机密钥记录"：范围是**配置里所有隧道的实例 ID**，用于批量重装了多台实例的情形。同样先列出条目再确认。**不提供"清掉所有 `i-*` 条目"**：那会删到 app 之外写入的记录（附录 9.1 的 `Host i-*` 用法、其他 SSM 工具），而且一次性让所有实例回到首次连接的信任提示，等于批量关掉主机密钥校验。
- CLI 对应 `ssmt hostkey forget <name>`、`ssmt hostkey forget --stale` 和 `ssmt hostkey forget --all`。这里特意不挂在 `ssmt key` 下面——`key` 管的是用户自己的密钥（`show`、`rotate`），`hostkey` 管的是主机密钥记录，混在一起用户容易误以为 `forget` 会删掉自己的密钥。

**因为改的是用户共享的 `~/.ssh/known_hosts`，清理必须满足以下约束**：

| 约束 | 说明 |
|---|---|
| 只认实例 ID 形状的条目 | 第一个字段必须完整匹配 `^i-[0-9a-f]{8,17}$`，并且这个实例 ID 必须出现在 app 自己的配置里。其他任何行一律不碰 |
| 原样保留其他内容 | 注释、空行、行序都不改，只删掉目标行 |
| 原子写入 | 先写同目录的临时文件，再 rename 覆盖，并保持原有的权限和属主 |
| 删除前备份 | 每次清理前复制一份 `~/.ssh/known_hosts.ssm-tunnel-bak`，只保留最近一份 |
| 不调用 `ssh-keygen -R` | 直接在代码里读写文件，符合第 7 节第 8 条"不执行任意命令" |
| 哈希条目 | 部分系统会开启 `HashKnownHosts`，条目首字段变成 `\|1\|<salt>\|<hash>`，没法按实例 ID 前缀匹配。所以 app 生成的 SSH 配置片段里显式写 `HashKnownHosts no`，保证**经由 app 写入的条目一定是明文**。实例 ID 本来就以明文存在配置文件里，不哈希它不损失什么。遇到已有的哈希条目时，app 不去猜，提示用户手工处理 |

**GUI 工具不受以上机制保护**：Termius、Royal TSX、WinSCP、PuTTY、Cyberduck 都不支持 `HostKeyAlias`，它们有自己的主机密钥库，按"主机 + 端口"存，也不读 `~/.ssh/known_hosts`。所以端口复用时它们会报不匹配，而且只能在各自的工具里清理，app 帮不上。RDP 客户端的证书警告（`mstsc`、Windows App）同理，也是按地址记住的。这一点要写进附录 9.4。

**多个终端**：端口转发本身支持多个连接同时进来（需要 agent 版本 ≥ 3.0.222）。每个新连接都会走一遍上面的流程，45 秒内的连接复用同一次推送。SSH 客户端的 `ControlMaster` 连接复用由用户自己配置，app 不需要管。

### 4.7 空闲自动断开

连接都由 app 接受，所以连接数直接在进程内统计，**不需要轮询**。

```go
// 返回 false 表示隧道已经在断开，调用方要直接关掉这个客户端连接
func (t *Tunnel) connOpened() bool {
    t.mu.Lock()
    defer t.mu.Unlock()
    if t.state != stateConnected {
        return false
    }
    t.active++
    t.idleTimer.Stop() // Stop 返回 false（计时已触发）也没关系：
                       // 计时回调要拿同一把锁，并且会先把 state 改掉
    return true
}

func (t *Tunnel) connClosed() {
    t.mu.Lock()
    defer t.mu.Unlock()
    t.active--
    t.lastActive = time.Now() // 给 4.5 判断服务端空闲超时用
    if t.state != stateConnected {
        return // 隧道已经在断开，不要再激活计时器
    }
    if t.active == 0 && t.idleTimeout > 0 {
        t.idleTimer.Reset(t.idleTimeout) // 到期后调用 t.Stop(reasonIdle)
    }
}

// Stop 必须幂等：空闲计时器、plugin 退出、用户操作、界面断开都可能触发它。
// 第一次调用改掉 state 并记录结束原因，后续调用直接返回。

// 隧道建立时：t.idleTimer = time.AfterFunc(t.startupGrace, func() { t.Stop(reasonIdle) })
```

| 规则 | 说明 |
|---|---|
| 启动宽限期 | 隧道建立后，`startup_grace` 时间内一直没有连接，就自动断开 |
| 空闲超时 | 从最后一个连接断开时开始计时，默认 30 秒。RDP 调整分辨率或者短暂重连都在这个时间内 |
| 空闲断开后 | **不自动重连**，菜单里显示"已空闲断开"。**立即关闭本地监听**，客户端再连接会立刻得到 `Connection refused`，不会卡住等超时。可以开启 `notify_on_idle` 在断开时发通知，默认关闭 |
| 不想被自动断开 | 调大 `idle_timeout`，或者对单条隧道设为 0。是否保持连接由用户明确决定，app 不会在断开后自动重建会话 |
| **判定必须原子** | `活跃连接数 == 0 && 空闲时长 >= idle_timeout` 的**检查**和**状态切换**必须在同一个临界区内完成。否则：计时器判定"0 连接、已超时" → 解锁 → 此时一个新连接被 accept → 计时器继续执行拆隧道 → **用户刚建立的连接被打断**。切到 `stateDraining` 之后，accept 路径看到这个状态就拒绝新连接 |
| 判据是连接数，不是流量 | 一个 SSH 会话可以静默几分钟而用户仍在用，RDP 也可能长时间无包。**只看本地监听上的活跃连接数**，连接数从 >0 掉到 0 才开始计时，accept 到新连接立刻复位 |
| **`idle_timeout: 0` 不等于隧道永不断** | 它只关掉 **app 这一侧**的空闲断开。**Session Manager 服务端自己还有空闲超时**（默认 20 分钟，按会话流量算），没有客户端连接时照样会把会话掐掉，而按 4.5 的规则这会被判成"服务端空闲超时 → 不重连"。结果就是用户明明关掉了空闲断开，隧道还是会在 20 分钟后悄悄死掉。所以：配置注释里要写明这一点；菜单和通知里要**区分"本地空闲断开"和"服务端空闲断开"**，后者还要提示"可以在账号的 Session Manager 首选项里调大服务端空闲超时"。对应 4.5 的 `reasonIdle` 和 `reasonServerIdle` 两个枚举值 |
| 客户端一直连着不动 | 不会断开，这是符合预期的。以后可以加一个可选的 `max_duration` 来限制 |
| 服务端超时 | Session Manager 本身有空闲超时（默认 20 分钟）和最长会话时长，两者同时生效。按 4.5 的规则区分处理 |

### 4.8 配置监听与热加载

- 用 fsnotify 监听**配置文件所在的目录**，而不只是文件本身。很多编辑器保存时是先写临时文件再 rename，只监听文件会丢事件。收到事件后去抖 500ms。
- 读到新内容后先算哈希值。和 app 上次写入的内容相同（扫描结果写入），就不发通知。
- 校验通过：按隧道的唯一标识比较新旧配置，通知"配置已重新加载：新增 N / 修改 M / 删除 K"。
  - 删除的隧道：如果已连接就断开。
  - 修改的隧道：如果改的是 `local_port` 或 `ssh` 这类连接参数，而且隧道已连接，就先断开，不自动用新配置重连；只改了 `name`、`idle_timeout` 的，直接生效。改 `name` 时要提醒用户：**SSH 别名会跟着变**，在 VS Code、脚本或工具里保存的目标会失效。
  - 改了 `rdp` 块：已连接的隧道**不重新下发**，下次连接才生效。改了 `os_user` 或 `group` 的，按 4.11 重新要求确认一次。
  - 任何影响 SSH 配置片段的改动（新增、删除隧道，修改 `name`、`local_port`、`ssh`），都要重新生成 `ssh_config`（见 4.10）。
- 校验失败：继续使用上一份正确的配置，通知里给出出错的行号。
- 菜单里保留"重新加载"，用于在 fsnotify 不可靠的网络文件系统上手动触发。

### 4.9 启动、自检与其他

- **锁的粒度**（修正了早期版本里"同一用户只能运行一个 core"的说法，它和 5.5 允许多个 `ssmt connect` 相矛盾）：

| 锁 | 谁取 | 作用 |
|---|---|---|
| 界面层保证唯一 | 平台原生的单实例机制 | core 是界面的子进程，界面唯一就意味着管理者唯一。**不需要单独的管理者锁**——这是"生命周期跟随界面"（见第 2 节）省掉的东西之一 |
| 无全局锁 | `ssmt connect` 和 `ssmt serve` 都不取全局锁 | 多个 `ssmt connect` 可以并存，互斥由端口 bind 天然保证（见 4.5 第 3 步）。想同时开多条隧道就是靠这个 |
| **共享状态锁** | 任何要写共享文件的操作都要短暂持有 | 见下 |

- **共享状态锁**：`config.yaml`、`~/.ssh/known_hosts`、app 管理的密钥这三样会被 `serve` 和 CLI 同时碰到。任何写操作（`scan --apply`、`key rotate`、`hostkey forget`，以及 4.3 的扫描写入）都要先取一把基于文件的 advisory 锁，写完释放；`serve` 在锁释放后重新读取受影响的文件（配置文件走 4.8 的热加载，密钥和 known_hosts 在下次用到时重读）。没有这把锁，CLI 的 `key rotate` 和 `serve` 正在进行的公钥推送会互相撕裂——4.6 说的"轮换期间持有推送锁"只在单进程内有效，跨进程必须靠文件锁。

  **锁必须打在旁置的 sidecar 文件上**（`.../ssmt/state.lock`），**绝不能打在被保护的文件本身上**。因为 `flock` 绑的是 **inode 而不是路径**，而 `config.yaml`、`known_hosts`、密钥这三样恰恰都是我们自己规定要"写临时文件 + rename"原子替换的——一旦被替换，旧锁留在已 unlink 的 inode 上，第二个进程在新 inode 上照样拿到锁，**互斥静默失效**。这个失效是静默的——第二个进程不会报错，两边都认为自己持有锁。sidecar 锁和"被保护文件用 rename 替换"这两件事不冲突，反而互补。实现时要为"锁文件被替换或删除后互斥仍然成立"写一个专门的测试。
- **`state.json` 不纳入这把锁**，按 **last-write-wins** 处理。`serve` 和多个 `ssmt connect` 都会写它（`pids/`、"只提示一次"标记、`AccessDenied` 记忆），并发写可能互相覆盖，但里面没有不可重建的信息——最坏结果就是某个提示多弹一次、顺序号从配置里重新推断（见 4.1）。每次写仍然走"临时文件 + rename"，保证文件本身不会被写坏。`pids/` 下每条隧道一个独立文件，天然不冲突。
- **启动自检**：检查 `session-manager-plugin` 是否存在，版本是否满足最低要求。如果有 SSO profile，再检查 `aws` CLI v2 是否可用（MVP 只在 SSO 登录时用到它）。缺少时在菜单顶部显示安装指引。
- **睡眠唤醒、网络切换**：唤醒后检查每条隧道的 plugin 进程。进程已经退出的，按"其他异常"重试；凭证已过期的，提示登录。
- **开机自启（可选）**：macOS 用 `SMAppService` 或 LaunchAgent，Windows 用注册表的 Run 键，Linux 用 XDG autostart。
- **每个外部调用都要有独立 deadline**，全部派生自一个根 ctx。没有 per-call deadline 时，一个挂住的调用（网络停滞、企业身份认证提示、VPN 暂停）会**永久阻塞发起它的 goroutine**，而那个 goroutine 可能正是凭证刷新、会话清理或启动流程所在——之后只能重启才能恢复。给可能交互的操作更长的预算（`aws sso login` 会等用户点浏览器，**没有超时就是永久挂死**），只读查询给短预算。
  - 另外要**收紧 AWS SDK 自带的 retryer**：它默认会重试很久，和我们自己的重试叠乘会把限流放大。
- **关于**：一个独立的小窗口。显示版本（打在 tag 上时是 tag，开发构建显示 commit；`CFBundleVersion` 用提交数）、core 是否与 app 同版本、plugin 版本是否已验证以及是随 app 打包还是本机安装、macOS 版本和架构；"复制诊断信息"给 issue 用，路径里的用户目录换成 `~`，不含账号 ID、实例 ID 或凭证；"第三方许可"在 Finder 里选中 plugin 的 NOTICE、LICENSE（Apache-2.0 要求分发时附带）；项目主页链接由打包时的 `REPO_URL` 决定，为空时不显示。版权写"© ssm-tunnel contributors"，不写个人名字。

### 4.10 客户端工具支持

隧道建好之后，真正要交付的是：**任何工具用一个固定的地址就能连上**。各类工具的接入方式不同：

| 工具类型 | 例子 | 怎么用 |
|---|---|---|
| OpenSSH 命令行 | ssh、scp、sftp、rsync | 通过 SSH 配置片段，用别名连接：`ssh docker-test`、`scp f docker-test:/tmp/` |
| IDE | VS Code Remote-SSH、JetBrains Gateway | 通过 SSH 配置片段，列表里直接出现 `docker-test` |
| GUI SSH 客户端 | Termius、Royal TSX、SecureCRT、PuTTY、MobaXterm | 按"连接信息"手动建书签。部分工具号称能从 `~/.ssh/config` 导入主机，但**是否会跟随 `Include` 引入的片段尚未确认**（见 9.4 和第 10 节） |
| GUI 文件传输 | Cyberduck、FileZilla、Transmit、WinSCP | 按"连接信息"手动配置，协议选 SFTP |
| RDP 客户端 | Windows App、mstsc | 按"连接信息"填写 `127.0.0.1:端口`，用户名和密码由工具自己保存 |

所有方式都要求**隧道处于已连接状态**。隧道断开时会立即连接失败（见 4.7）。

#### 4.10.1 连接信息

每条隧道的子菜单里都有"连接信息"，每一项点击即可复制。最后一项"复制全部"会复制一段文本，方便贴到文档或工单里。

SSH 隧道：

```
主机            127.0.0.1
端口            23001
用户名          ubuntu
私钥            ~/.ssh/ssm-tunnel/id_ed25519
SSH 别名        docker-test（需要 Include，见 4.10.2）
HostKeyAlias    i-0a1b2c3d4e5f67890
SSH 命令        ssh -p 23001 -i ~/.ssh/ssm-tunnel/id_ed25519 -o HostKeyAlias=i-0a1b2c3d4e5f67890 -o HashKnownHosts=no ubuntu@127.0.0.1
scp 命令        scp -P 23001 -i ~/.ssh/ssm-tunnel/id_ed25519 -o HostKeyAlias=i-0a1b2c3d4e5f67890 -o HashKnownHosts=no <本地文件> ubuntu@127.0.0.1:<远程路径>
```

RDP 隧道只有主机和端口两项，比如 `127.0.0.1:23002`，外加两项：
- 一行说明："用户名和密码由实例自己的账号体系提供，app 不参与（见附录 9.1.1）"。
- "复制 Fleet Manager 链接"：控制台深链，只由校验过的 region 和实例 ID 拼成，**只复制到剪贴板、不打开浏览器**。Fleet Manager 在以 IAM Identity Center 登录控制台时可以免密码连接，但有自己的限制（见 9.1.1）。
- 开启了 `rdp.provision_account` 时，多出"RDP 用户名"（明文显示）和"复制 RDP 密码"（遮蔽显示，由 core 写剪贴板，见 4.11）。

其他隧道（普通 TCP，比如 8080 端口上的 HTTP 服务）有主机、端口、地址，外加"远程端口"：实例上的端口。它不像 SSH（22）和 RDP（3389）那样能从类型看出来。

app **不按 profile 类型推断该用哪种凭据**：域成员身份要靠 SSM Inventory 才看得到，而 Inventory 需要单独配置采集；Fleet Manager 能否免密码取决于用户怎么登录控制台，app 看不到。所以只陈述事实，不做推荐。

- 连接信息里所有的值都来自经过 4.1 校验的配置，**只复制到剪贴板，不执行**。
- 复制的命令里**必须带 `-o HashKnownHosts=no`**：4.6 的 `known_hosts` 清理依赖"经由 app 写入的条目一定是明文"，而这些命令不经过 SSH 配置片段，在 Debian、Ubuntu 这类默认 `HashKnownHosts yes` 的系统上会写入哈希条目，之后 app 就清不掉了。
- 私钥那一项旁边要标注：Termius 这类把私钥导入自己密钥库的工具，轮换密钥后要重新导入（见 4.6）。
- 各类常见工具的填写说明（比如 Termius 填在哪里、WinSCP 选什么协议）放在附录 9.4，不放进 app。
- 以后有 CLI 时，提供 `ssmt info <name>` 和 `ssmt info <name> --json`，输出同样的内容，方便脚本使用。

#### 4.10.2 SSH 配置片段（Include）

app 根据配置生成 `~/.ssh/ssm-tunnel/ssh_config`，为每条 SSH 隧道写一个 Host 块，**直接指向本地隧道，不包含 `ProxyCommand` 或任何其他会被执行的指令**：

```
# 由 SSM Tunnel 自动生成，请勿手动修改。
# 使用方法：在 ~/.ssh/config 的开头加一行
#   Include ~/.ssh/ssm-tunnel/ssh_config

Host docker-test i-0a1b2c3d4e5f67890
  HostName 127.0.0.1
  Port 23001
  User ubuntu
  IdentityFile ~/.ssh/ssm-tunnel/id_ed25519
  IdentitiesOnly yes
  HostKeyAlias i-0a1b2c3d4e5f67890
  HashKnownHosts no
```

- 用 Name 或实例 ID 都能连接。**同一台实例有多条 SSH 隧道时**（比如实例上同时有 22 和 2222 两个 sshd），这些 Host 块只写 name、不加实例 ID：ssh 对同一个别名只取第一个匹配的块，加了会让 `ssh <实例 ID>` 总是连到排在前面的那条。生成时给出提示。profile 和 region 不出现在 SSH 配置里，由 app 在建立隧道时处理，所以不需要环境变量，也不需要按账号或 region 分开配置。
- `Include` 行要放在 `~/.ssh/config` 的**开头**，也就是第一个 `Host` 块之前，否则会被前面的 `Host` 块吞掉。app **不修改**用户的 `~/.ssh/config`，只在菜单里提供"复制 Include 行"，由用户自己添加。
- **生成时机**：core 启动时检查一次（内容有差异才写入），`ssmt scan --apply` 之后，`config reload` 之后，以及每次 `ssmt connect` 启动时。这样纯 CLI 用户不跑 `ssmt serve` 也能拿到最新的片段。配置变化时重新生成（见 4.8）。写入时先写临时文件再 rename。文件第一行是"自动生成"标记，写入前先检查这个标记，没有就拒绝覆盖，并提示用户，避免覆盖用户手写的内容。
- 可以用配置项 `generate_ssh_config: false` 关闭生成，默认开启。不 `Include` 的话，这个文件不会有任何作用。
- **安全约束**：片段里的每个值都来自经过 4.1 白名单校验的配置。`name` 只允许 `[A-Za-z0-9._-]`、实例 ID 和用户名匹配正则、端口是数字、路径是 app 自己管理的固定路径，**标签值绝不参与**。生成后再用正则检查一遍：每一行都只能是允许的那几个关键字（`Host`、`HostName`、`Port`、`User`、`IdentityFile`、`IdentitiesOnly`、`HostKeyAlias`、`HashKnownHosts`）或注释，不符合就拒绝写入。

### 4.11 Windows RDP 凭据下发（可选，默认关闭）

**为什么需要**：实例如果是**不指定 key pair** 创建的（这正是本项目的前提），Administrator 的密码就永远拿不到（见 9.1.1）。此时如果实例既没加域、也没有你已知的本地账号，唯一的办法是手工开一个 SSM shell 跑 `net user`——这和手工推送公钥是同一类苦工。

**三条硬约束**

| 约束 | 说明 |
|---|---|
| **默认关闭，按隧道显式开启** | 必须在配置里为这条隧道写 `rdp.provision_account: true`。app 判断不出实例是不是域成员（要靠 SSM Inventory，通常没开），所以由用户为合适的实例逐条开启。注意这**只是防手滑，不是安全控制**——配置用户自己能改，真正的开关是 IAM 里那个文档 ARN（见第 6 节） |
| **只管 app 专用账号** | 账号名必须是 `ssmt-` 前缀（见 4.1 的校验），所以**绝不可能指到 `Administrator`、域账号或任何已存在的账号上** |
| **密码不进任何日志** | 见下面的加密往返。明文密码只存在于 core 的内存和用户的剪贴板里 |

**账号名怎么定**：三级解析，隧道的 `rdp.os_user` → `defaults.rdp.os_user` → 按 AWS 调用者身份派生。

派生规则是取 `sts:GetCallerIdentity` 返回 ARN 的最后一段（也就是角色会话名：SSO 是 SSO 用户名，`credential_process` 类工具通常形如 `<用户名>-<角色或后缀>`），转小写、去掉 `[a-z0-9._-]` 以外的字符，拼成 `ssmt-<标识>`。

**截断时必须加短哈希防碰撞**：Windows 本地用户名上限 20 字符，`ssmt-` 占 5 个，留给标识只有 15 个。直接截断会让 `zhangsan1-devrole` 和 `zhangsan1-devroleadmin` 这类长名字派生出同一个账号名，正好踩中下面表格里"互相把对方的密码改掉"那一格。

所以**只要发生截断，就改用 `ssmt-<前缀>-<原始标识的 4 位十六进制哈希>`**（SHA-256 的前 2 个字节）：前缀取标识的前 10 个字符，**再去掉尾部的 `.` 和 `-`**（否则会出现 `ssmt-zhangsan1--1876` 这种，而且以 `.` 结尾还违反 4.1 的校验规则）。总长不超过 20。

```
alice                  → ssmt-alice              # 没超长，直接用
zhangsan1-devrole      → ssmt-zhangsan1-1876     # 前 10 字符是 "zhangsan1-"，去掉尾部 "-" 得 "zhangsan1"
zhangsan1-devroleadmin → ssmt-zhangsan1-4e63     # 同前缀，哈希不同
li.wei.devrole-admin   → ssmt-li.wei.dev-aea7    # 前 10 字符尾部不是 . 或 -，原样保留
```

两种默认值的取舍，团队可以在 `defaults.rdp.os_user` 里按自己的情况定：

| | 固定名字（比如 `ssmt-devuser`） | 按身份派生（不配置时的默认） |
|---|---|---|
| 多人用同一台实例 | 共用一个账号，各自连接都会轮换密码，**互相把对方的密码改掉** | 各有各的账号，互不影响 |
| 审计 | Windows 事件日志里只看到同一个名字，看不出是谁 | 账号名直接对应到人 |
| 可预期性 | 好，写在配置里一眼可见 | 取决于凭据类型，首次使用时需要看一下菜单里显示的名字 |
| 残留账号数量 | 每台实例最多一个 | 每个用过的人一个 |

**确认时机**：第一次为某条隧道启用时弹一次确认，写明 profile、实例 ID、将要创建或重置的账号名和加入的组；用户确认后记在状态文件里。之后每次连接**不再弹窗**，只发一条通知（"已为 `ssmt-x` 设置新密码"），避免把用户训练成无脑点确定。如果之后改了 `os_user` 或 `group`，重新确认一次。删除账号是破坏性操作，**每次都要确认**并列出待删的账号名。

**加入哪个组**：`rdp.group` 可配置，**默认 `Remote Desktop Users`**，取的是最小权限。

| 取值 | 能做什么 | 代价 |
|---|---|---|
| `Remote Desktop Users`（默认） | 能 RDP 登录，不能做管理操作 | 需要管理权限时要改配置 |
| `Administrators` | 登录后直接有管理员权限 | 多数场景用不到；密码一旦泄露，拿到的就是管理员 |
| `[Remote Desktop Users, Administrators]` | 两个都加 | 同上 |

注：`Administrators` 的成员默认就能 RDP，不必再加 `Remote Desktop Users`。AWS 自己那套等价机制（Fleet Manager 的 Identity Center 认证）是直接加进 `Administrators` 的——但这也正是 AWS 提醒"不要用于已加入域的实例"的原因。

**流程**（在 4.5 连接流程第 6 步执行）

1. core 在内存里生成一对一次性 RSA 密钥（2048 位），**不落盘**。
2. 用 SDK 发起一个 `AWS-StartNonInteractiveCommand` 会话。`command` 参数是**模板固定**的 PowerShell，只插入两个经白名单校验的值：账号名和 RSA 公钥。
3. 实例侧脚本：账号不存在就创建并加入 `group` 列出的每个组 → 用 `RNGCryptoServiceProvider` 生成一个随机强密码（18 字节随机数的 base64，再接一个固定的 `Aa1!`，保证满足 Windows 默认的复杂度要求）→ `Set-LocalUser` 设上 → 用传入的公钥加密这个密码（`RSACryptoServiceProvider.Encrypt($bytes, $true)`，即 OAEP-SHA1）→ 把密文以 base64 打到 stdout。脚本里会再检查一遍账号名的 `ssmt-` 前缀。插入的三个值（账号名、组、公钥 XML）都先过白名单，再放进 PowerShell 单引号字符串。
4. core 读出密文，用内存里的私钥解开，显示在托盘里。私钥和明文都不落盘。
5. 断开隧道时（`scramble_on_disconnect`，默认开）再跑一次同样的脚本，但**不解密、直接丢弃**返回的密文，让刚显示过的密码立即失效（实现上用一把生成后立刻丢掉私钥的公钥，密文谁也解不开）。**空闲断开（见 4.7）也照样执行**。plugin 异常退出后自动重连时**不重新下发**，密码仍然有效。

**为什么必须加密往返**：实测 `ssm:ListCommands` 会**原样回显** Run Command 的 `Parameters`，命令输出也会被保存；`StartSession` 的请求参数同样会进 CloudTrail，会话日志（如果账号开了）还会记下整个会话流。所以无论用 Run Command 还是会话，只要密码以明文出现在参数或输出里，就等于写进了审计日志。反过来，参数里只有公钥（不敏感）、输出里只有密文（没有私钥解不开），两边都干净。

这套机制本质上是把 EC2 用 key pair 加密 Administrator 密码那一套重做一遍，只是密钥是一次性的、只存在内存里。

**为什么用会话而不是 Run Command**：`ssm:StartSession` 用户本来就有（隧道要用），只需多授权一个文档 ARN，不用新增 `ssm:SendCommand` 这个 action——IAM 面积更小。而且会话的 I/O 不进命令历史。输出用该文档的 `separateOutputStream` 参数分离出来。

**明文密码不经过界面：由 core 直接写剪贴板**

5.4 规定 RPC 消息里不含任何凭证。RDP 密码必须遵守这条，所以：

- 菜单里只显示**遮蔽的占位符**（比如 `•••••••• 已就绪`）和一个"复制 RDP 密码"的操作。界面**看不到明文**，没有"点击展开"这个交互。
- 用户点"复制"时，界面只发一个 `tunnel.copySecret` 指令，**由 core 自己调用系统剪贴板 API 写入**。明文全程只存在于 core 的内存和系统剪贴板里。
- 剪贴板在 60 秒后由 core 清除，清除前要**先确认剪贴板里还是那串密码**，否则不动——免得把用户期间复制的其他内容清掉。
- 隧道断开时，core 立即从内存里清除密码，菜单上的占位符也消失，不保留历史。
- **core 必须用系统原生剪贴板 API**（macOS 的 `NSPasteboard`、Windows 的 `SetClipboardData`），不能调 `pbcopy` 这类外部命令，否则违反第 7 节第 8 条。
- **Linux 的 CLI 阶段不用剪贴板**：`ssmt connect` 直接把密码打到终端。无 GUI 环境下取得剪贴板所有权需要连上 X11/Wayland 并跑事件循环，不值得为此引入依赖。

**RDP 用户名**不是秘密，照常经 RPC 传递并直接显示。

**失败和不适用的情况**
- 脚本失败（实例有密码策略不接受生成的密码、`group` 不存在、PowerShell 版本太老）时**降级而不是阻断**：隧道照常可用，通知里给出实例返回的原始错误。
- **已加入域的实例不要开这项**。AWS 对自己那套等价机制（Fleet Manager 的 Identity Center 认证）也明确不建议用于域成员实例，因为授予本地管理员权限可能覆盖域里更严格的设置；域控制器上直接不要用。文档里要写明，并在首次为某条隧道开启时提示一次。
- 日志只记"在 T 时刻为账号 X 设置了密码"，**不记密码本身**。
- **scramble 不是必然执行的**，下面几种情况会跳过，实例上就留下一个刚显示过、仍然有效的密码：
  - app 崩溃或被强杀；
  - `ssmt connect` 被连按两次 Ctrl-C 或被强制杀掉——**优雅退出会等 scramble 完成**（带几秒超时），强制退出不保证；
  - 凭证已经过期，发不出那次会话。这种情况只记日志，不弹错误。
  影响有限：下一次连接就会轮换掉。但不能让人以为密码一定会失效，文档里要写明。

**清理入口**：`ssmt-*` 账号创建后会一直留在实例上。实例的子菜单里提供"删除这台实例上的 `ssmt-*` 账号"，CLI 对应 `ssmt rdp forget <name>`。执行前列出将要删除的账号名让用户确认；**只删 `ssmt-` 前缀的账号**，和 4.1 的校验是同一条护栏。自动清理列在第 8 节的加强项里。

### 4.12 睡眠唤醒与网络变化

笔记本合盖、WiFi 切换、VPN 开关都会让已建立的会话静默失效。

**不要用"原始的网络变化"当触发器。** macOS 在挂起**之前**就会拆掉网络接口，所以一次普通的睡眠看起来和"换了网络"一模一样。如果一看到接口变化就去重建隧道，结果是：**在完全没有网络的时刻把所有健康的隧道杀掉**，每个重建都连不上 SSM 直到超时；机器睡前一切正常，醒来之后一条都没连上。

**状态机**（三个变量：上次地址集、是否挂起、连续稳定次数）：

1. 每 2 秒读一次所有 `UP` 接口的地址集合（排序后比较）
2. 地址集**变了** → 记下新集合、置 `pending`、稳定计数清零，**不上报**（重开去抖窗口）
3. 没变且没有 `pending` → 什么都不做（稳态不是变化）
4. 没变、有 `pending`、但**没有可路由地址** → 稳定计数清零，**绝不上报**（接口全 down，挂起等地址回来）
5. 没变、有 `pending`、有可路由地址 → 稳定计数加一；达到 **3 次**才清 `pending` 并上报一次变化

"可路由"要排除回环、链路本地（`169.254.*`、`fe80::`）和未指定地址——**这些正是机器挂起后残留的东西，把它们当成网络就是上面那个事故的起因**。

这个"挂起到地址回来"的机制就是**睡眠唤醒处理的全部**：不监听任何睡眠事件，而是把"睡前接口被拆掉"和"醒后地址回来"自然合成一次、且只在醒后触发的检查。第 5 条的去抖窗口顺带吞掉了一次 WiFi 关联或 VPN 握手过程中地址集的多次抖动。

**还要补一个纯轮询覆盖不到的情形：墙钟跳变**

短时睡眠后回到同一个 WiFi、DHCP 续上同一个租约 → 地址集完全不变 → 上面的状态机永不触发，而 SSM 会话可能已经死了。所以再加一个固定间隔的计时器，每次比较 `time.Now()` 的实际增量和期望间隔，增量远大于间隔（比如超出 30 秒）就判定机器刚睡醒，触发一次存活检查。

**墙钟跳变发生时网络可能还没回来**：醒来的第一个 tick 往往接口还没起来，这时立刻检查，就是上面那个"在没有网络时拆掉健康隧道"的事故。所以跳变时如果**没有可路由地址、或者地址集正在变化**，就不立即上报，而是并入 `pending`，等第 5 条的稳定条件满足后合成**一次**上报；只有"地址集没变、而且可路由"（短睡后同一个租约）才立即上报。

**凡是基于时间的判断，都用墙钟差值，不要数计时器触发次数**——`time.Ticker` 在机器睡眠期间会停摆，笔记本每天合盖的话，真实流逝的时间会远超触发次数。这条在本文档里出现了多次（空闲判定、墙钟跳变、凭证有效期），应该作为项目级约定。

**两个信号合流到同一个入口，并且要单航班**：网络变化和墙钟跳变可能几乎同时触发，没有单航班保护就会双倍重建。

**可测试性**：轮询间隔、稳定次数阈值、以及"读地址集"这个函数都要做成可注入的字段。有了这三个缝，就能把"只有在真机上睡一次才能复现"的问题变成毫秒级单元测试——按剧本逐 tick 喂地址集，覆盖睡眠拆除、WiFi 抖动、唤醒等各种序列。

### 4.13 存活探测分三层

三个独立会坏的东西，要用三个不同强度的探针：

| 层 | 探什么 | 怎么探 |
|---|---|---|
| core 的本地监听 | 端口上有没有人监听 | 裸 TCP connect |
| plugin 的随机端口 | plugin 进程是否还在服务 | 裸 TCP connect |
| 端到端 | 字节能不能真的通到实例 | 经由隧道的一次实际往返 |

**最容易搞反的一点**：**core 自己就在 `127.0.0.1:<port>` 上监听，所以"能连上本地端口"永远为真**，哪怕背后的 SSM 隧道已经死了。隧道存活必须探 plugin 的那个随机端口或者端到端，绝不能探 core 自己的监听端口。这类错误很隐蔽：探针连上的是我们自己，所以它永远给出"健康"。

**慢不等于死。** 在高延迟链路上，一次**只是跑得慢**的往返和一个**已经死掉**的会话，在探针看来完全一样。而每次误判的代价是一次完整的 `StartSession` 加等待就绪（我们还要再推一次 SSH 公钥）——于是**隧道不可用恰恰是检查本身造成的**，而且会自我维持。所以：

- **端到端探测慢或失败**：记一次 miss，连续 3 次才动手，成功**立刻清零**；
- **plugin 的随机端口连接被拒**：这是确证（没人监听，plugin 已死），不用等。

注意我们和它的策略相反：它探测的用途是"该不该**重启**"，我们是"该不该**结束**"——plugin 死了就结束隧道并 `TerminateSession`，不自动重连（见第 2 节）。对我们来说"结束"比"重启"更诚实。

探针要做成**可注入的函数字段**，并且**成功时也返回一句人话原因**，菜单和日志直接用这个字符串。

## 5. 技术选型

### 5.1 会话的实现方式

一条 SSM 隧道分两层：
- **控制面**：`StartSession` 等 API 调用，用 SDK 实现。
- **数据面**：和 `ssmmessages` 建立 WebSocket，跑 SSM 的二进制协议，包括消息帧、握手、确认重传、smux 多路复用。这部分 SDK 里没有，只在 `session-manager-plugin` 里实现。这个协议没有公开文档。

| 方案 | 做法 | 结论 |
|---|---|---|
| ① CLI + plugin | 启动 `aws ssm start-session` 子进程 | 不采用。依赖两个外部程序，错误只能解析 stderr |
| ② SDK + plugin + 中继 | SDK 负责控制面，直接启动 plugin，app 自己监听本地端口 | **MVP 采用**。协议兼容性由 AWS 负责，安全评审范围小，中继解决了空闲检测和推送公钥的时机问题 |
| ③ SDK + 内嵌数据通道 | 把官方 plugin 的数据通道代码当作库编进来，或者自己实现协议 | 以后再考虑。好处是单个二进制、token 不出现在命令行；代价是要长期跟进没有公开文档的协议 |

方案 ② 唯一无法消除的缺点是：**`StartSession` 返回的 token 会出现在 plugin 的命令行参数里**（见 7.1）。

### 5.2 整体架构：core + 原生界面

```
┌──────── macOS ────────┐  ┌─────── Windows ───────┐  ┌──── Linux ────┐
│ Swift                 │  │ C#                    │  │ 先只提供 CLI   │
│ AppKit / SwiftUI      │  │ WPF                   │  │               │
│ 菜单、窗口、通知       │  │ 托盘、窗口、Toast 通知  │  │               │
└───────────┬───────────┘  └───────────┬───────────┘  └───────┬───────┘
            │ stdin/stdout 管道（JSON-RPC，见 5.4）│              │
            ▼                          ▼                      ▼
     ┌──────────────── core（Go）· 同一个二进制也就是 CLI `ssmt` ────────────────┐
     │ 凭证与登录 · 实例发现 · 隧道与中继 · 公钥推送 · 空闲断开 · 配置读写和监听      │
     │ SSH 密钥管理 · 生成 SSH 配置片段 · 日志                                     │
     └──────────────────────────────────┬────────────────────────────────────────┘
                                        ▼
                          session-manager-plugin（随 app 打包）
```

**为什么这样分**：这个 app 的界面很小（菜单、一两个对话框、通知），逻辑都在底层。分开之后：
- 每个平台都能用最原生的体验：彩色菜单文字和 SF Symbols 图标、带按钮的通知、原生窗口、开机自启、钥匙串。跨平台托盘库（`fyne.io/systray`、Tauri 等）在这些方面都有短板。
- 逻辑只写一份，各平台行为一致。core 同时也是 CLI，可以单独测试。
- 不需要使用 Qt（LGPL 合规负担重，和 macOS 签名的库验证有冲突）或其他跨平台 GUI 框架。

**core：Go**
- AWS SDK for Go v2 成熟，原生支持 SSO、`credential_process`、AssumeRole。
- `gopkg.in/yaml.v3` 的 Node API，修改配置时能保留注释；`fsnotify` 监听文件变化。
- `golang.org/x/crypto/ssh` 生成 ed25519 密钥；网络转发、子进程管理（进程组、Job Object）都很直接。
- 为每个平台和架构编译成单个二进制：macOS arm64/x64、Windows x64/arm64、Linux x64/arm64。

**各平台界面**

| 平台 | 技术 | 要点 |
|---|---|---|
| macOS | Swift，AppKit（`NSStatusItem` + `NSMenu`）+ SwiftUI 窗口 | 菜单支持彩色文字和 SF Symbols；`UNUserNotificationCenter` 支持带按钮的通知；`SMAppService` 开机自启；app 设为 `LSUIElement`，不在 Dock 里显示 |
| Windows | C#，WPF + 托盘图标（`NotifyIcon` 或 H.NotifyIcon） | WinUI 3 本身没有托盘控件，所以用 WPF；Toast 通知支持按钮；开机自启用注册表 Run 键或 MSIX 启动任务 |
| Linux | 第一阶段只提供 CLI `ssmt` | 以后有需求时，再用 Go 的 systray 或 GTK 做一个简单的托盘 |

界面层只负责：显示菜单和窗口、把用户操作转成 RPC 调用、显示 core 推送的状态和通知。**界面不读写配置文件，不调用 AWS，不处理任何凭证或密钥**——连 RDP 密码也拿不到，复制密码是让 core 自己写剪贴板（见 4.11）。

**打包**
- macOS：`SSM Tunnel.app/Contents/MacOS/` 下放界面程序，`Contents/Helpers/` 下放 `ssmt` 和 `session-manager-plugin`（只放可执行代码，放了普通文件会破坏签名的封装），plugin 的 NOTICE、LICENSE、THIRD-PARTY 放 `Contents/Resources/session-manager-plugin/`。所有二进制都要签名，整个 app 要公证。
- **plugin 的锁定版本**：`third_party/session-manager-plugin/VERSION`（当前 1.2.835.0，就是 4.5 实测过参数格式的版本），由 `tools/fetch-plugin.sh` 按版本号从 AWS 下载 arm64 和 x86_64 两个包，三层校验——下载包的 SHA-256 与入库的 `SHA256SUMS` 一致、二进制是 Amazon 的 Developer ID 签名（Team ID `94KV3E626L`）且 `codesign` 严格校验通过、包里的版本号一致——再用 `lipo` 合成通用二进制（每个架构保留各自原有的签名，不重签）。升级版本时 `VERSION` 和代码里的 `plugin.TestedVersion` 要一起改（有测试检查），并重新验证参数格式。
- Windows：MSIX 或 MSI 安装包，三个程序都做 Authenticode 签名。
- CLI 单独分发时（比如通过 Homebrew 或组织内部的工具分发渠道），`ssmt` 和 `session-manager-plugin` 一起分发。
- `session-manager-plugin` 遵守 Apache 2.0 许可证，保留 NOTICE 文件。默认使用自带的锁定版本，也可以通过配置改用系统里安装的版本。

### 5.3 命名

| 用在哪里 | 名字 |
|---|---|
| 项目、仓库、文档 | `ssm-tunnel` |
| 托盘 app | macOS 上是 `SSM Tunnel.app`，Windows 上是 `ssm-tunnel.exe`（显示名为 SSM Tunnel）。托盘 app 不放进 PATH，所以不会和 aws-ssm-tools 的 `ssm-tunnel` 命令冲突 |
| core / CLI | `ssmt`（core 和 CLI 是同一个二进制，见 5.2） |
| 配置目录、环境变量 | `ssm-tunnel`（见 4.1）、`SSM_TUNNEL_CONFIG` |
| bundle ID | `org.ssm-tunnel.app`（不含个人账号名；打包时可用 `BUNDLE_ID` 覆盖）。改 bundle ID 后，系统会把它当成另一个 app：登录项、通知权限要重新授予 |

定名前要确认 `ssmt` 没有重名：搜一下 Homebrew、PyPI、npm 和 GitHub。

### 5.4 界面与 core 的通信

**传输方式**
- 界面启动时，以子进程方式运行 `ssmt serve --stdio`，通过 **stdin/stdout 管道**交换 JSON-RPC 2.0 消息，每行一条。stderr 只用于 core 自己的日志。
- 管道只有父子进程能访问，**不监听任何 socket 或端口**，这是最安全的 IPC 方式。
- 生命周期：界面退出时管道关闭，core 随之断开所有隧道并退出。core 意外退出时，界面显示错误并提供"重新启动"。
- 启动时先握手，交换协议版本。版本不一致时拒绝工作，并提示重新安装。core 和界面打包在一起，正常情况下版本总是一致的。

**请求（界面 → core）**

| 方法 | 作用 |
|---|---|
| `hello` | 握手，交换协议版本和 core 版本 |
| `state.get` | 获取完整的状态快照：账号、隧道、SSH 密钥、自检结果 |
| `profile.login` / `profile.logout` | 登录或注销 profile |
| `discovery.scan` / `discovery.apply` | 扫描实例；用户确认后，把选中的实例写入配置 |
| `tunnel.connect` / `tunnel.disconnect` / `tunnel.disconnectAll` | 连接和断开隧道 |
| `tunnel.info` | 获取连接信息（见 4.10.1），由界面负责复制到剪贴板。**返回值里不含 RDP 密码** |
| `tunnel.copySecret` | 让 core 把这条隧道的 RDP 密码直接写进系统剪贴板（见 4.11）。界面只发指令，拿不到明文 |
| `sshkey.generate` / `sshkey.rotate` | 生成或轮换 app 管理的密钥 |
| `config.reload` / `config.path` | 重新加载配置；获取配置文件路径，由界面用系统编辑器打开 |
| `settings.set` | 修改状态文件里的偏好，比如是否自动登录 |

**事件（core → 界面）**

| 事件 | 作用 |
|---|---|
| `state.changed` | 状态有变化时推送增量，界面据此刷新菜单 |
| `notify` | 需要通知用户的事件：凭证即将过期、公钥推送失败、配置已重新加载、空闲断开等。带上建议的操作按钮，比如"重新登录""编辑配置" |
| `confirm.request` | 需要用户确认的操作，比如 RDP 凭据下发。这是 core 发给界面的**请求**，界面回复 `{ok}` |
| `log` | 不需要通知、但可以显示在日志视图里的事件 |

完整的协议（消息格式、每个方法的参数和结果、事件、错误码、版本规则）见 [`rpc-protocol.zh-CN.md`](rpc-protocol.zh-CN.md)。

**安全约束**
- 所有参数都由 core 再校验一遍，**不信任界面传来的任何值**。比如 `tunnel.connect` 只接受配置里已有隧道的 ID。
- RPC 消息里不包含任何 token、凭证或私钥内容，**RDP 密码也不例外**：界面只能发 `tunnel.copySecret`，由 core 自己写剪贴板（见 4.11）。
- 以后让 CLI 控制正在运行的 core 时（见第 8 节），才额外开放本地 socket，并遵守那里写的权限要求。

### 5.5 CLI（`ssmt`）

core 和 CLI 是同一个二进制。第一阶段只有 CLI，所以这套命令就是第一阶段的交付界面。

| 命令 | 作用 |
|---|---|
| `ssmt login [<profile> [--force]]` / `ssmt logout <profile>` | 登录、注销（见 4.2）；`--force` 在当前登录仍有效时也重新登录 SSO profile |
| `ssmt ls [--json]` | 列出所有隧道及状态 |
| `ssmt scan <profile> [--all-regions] [--apply]` | 扫描实例。默认只打印将要写入的内容，加 `--apply` 才写入配置，并把有实例的 region 记进这个 profile 的 `regions`。配置里没写 `regions` 时扫描所有已启用的 region；写了就只扫那些，`--all-regions` 强制扫全部（见 4.3） |
| `ssmt connect <name> [--start]` | **前台**建立隧道并转发，Ctrl-C 退出。`--start` 先启动已停止的实例（4.5），带上这个参数就算确认 |
| `ssmt start <name>` / `ssmt stop <name>` `[--yes] [--no-wait]` | 启动或停止隧道所在的实例。先打印实例、Name 标签、profile、账号、region 和状态，`stop` 还会列出这台实例上的隧道以及正在任何 ssmt 进程里运行的隧道（来自进程记录，4.5），然后询问；`--yes` 跳过询问。默认等到 agent 上线 / 实例停止，`--no-wait` 不等；Ctrl-C 只停止等待，不影响实例。实例只能通过配置里的隧道指定 |
| `ssmt info <name> [--json]` | 输出连接信息（见 4.10.1）。**不含 RDP 密码**——`--json` 常被重定向到文件，密码只在 `ssmt connect` 的前台输出里出现一次 |
| `ssmt key show` / `ssmt key rotate` | 显示指纹、轮换密钥（见 4.6） |
| `ssmt hostkey forget <name>` / `--stale` / `--all` | 清除某台实例的主机密钥记录；或清掉配置里有、但实例在 AWS 上已不存在的记录；或清掉配置里所有实例的记录。后两者执行前列出条目并确认（见 4.6）。**独立于 `ssmt key`**：`key` 管的是用户自己的密钥，`hostkey` 管的是 `known_hosts` 里的主机密钥记录，两者是完全不同的东西 |
| `ssmt rdp forget <name>` | 删除这台实例上 app 创建的 `ssmt-*` 账号（见 4.11） |
| `ssmt config path` / `reload` / `check` | 配置文件路径、重新加载、只校验不运行 |
| `ssmt config prune [--yes]` | 移除实例已不存在的隧道，并清理对应的 known_hosts 记录（4.3）。检查所有有隧道的 profile，列出要移除的内容后询问；无法检查的 profile 会被列出并保持不动 |
| `ssmt doctor` | 启动自检（见 4.9）：plugin 版本、`aws` CLI 可用性、配置合法性、端口占用，以及已知的 `AccessDenied`（比如该账号未授权 RDP 凭据下发，见第 6 节） |
| `ssmt version` | 版本（构建所用的 git tag）、commit、界面与 core 的协议版本、Go 版本和平台；`--json` 供脚本使用；`ssmt --version` 效果相同 |
| `ssmt serve --stdio` | 给界面用的 JSON-RPC 服务（见 5.4），不面向用户 |

- **`ssmt connect` 在空闲超时或服务端断开时，打印原因并退出**，退出码非 0。这和"会话结束就是结束"一致（见第 2 节），不会留下一个空转的进程。不想被断开就用 `--no-idle-timeout`，等价于 `idle_timeout: 0`。
- **没有 `ssmt disconnect`**：`ssmt connect` 是前台进程，Ctrl-C 就是断开；残留的 plugin 进程由 core 启动时自动清理（见 4.5）。要断开别的进程里的隧道，就得让 CLI 控制正在运行的 core，而第 8 节已经否决了这个做法；只按 pid 杀掉 `ssmt connect` 进程的版本又管不到菜单里的隧道，反而误导。
- `ssmt connect` **不取管理者锁**，所以多个终端各跑一条隧道是支持的；写共享文件的命令要取共享状态锁（都见 4.9）。
- `ssmt connect` 一次只带一条隧道。要同时开多条，用多个终端或 shell 的后台任务；多条隧道的统一管理由界面版负责。
- 退出码（暂定）：0 用户主动结束，1 配置或参数错误，2 凭证问题，3 实例不可达，4 会话异常结束。

## 6. 前提条件

**实例端**
- 安装 SSM Agent。Amazon Linux、较新的 Ubuntu 和 Windows AMI 默认自带。如果要支持多路复用，Agent 版本需要 ≥ 3.0.222。
- 实例角色挂上 `AmazonSSMManagedInstanceCore` 策略。
- 实例能访问 SSM 服务：通过 NAT，或者 VPC Endpoint（`ssm`、`ssmmessages`、`ec2messages` 三个）。实例不需要公网 IP，也不需要开放任何入站端口。
- SSH 隧道：实例要装 `ec2-instance-connect` 包，Ubuntu 和 Amazon Linux 的官方 AMI 默认就有。SSH 只允许密钥登录。
- Windows 实例强制开启 NLA（网络级身份验证）。
- **RDP 的登录凭据得由实例自己提供**，app 不参与（见第 2 节）。实例上要有一个你能用的账号：域账号、已有的本地账号，有什么用什么。
  - 注意：**没有 key pair 时拿不到 Administrator 的密码**。AWS 文档写明，默认密码由 EC2Launch v2 / EC2Launch / EC2Config 在首次启动时随机生成，再用 key pair 的公钥加密，你用私钥解开；没有 key pair 就没有公钥去加密它，`GetPasswordData` 永远返回空。官方的 `AWSSupport-ResetAccess` 同样依赖 key pair，而且要停机、建临时 VPC。
  - 几种可用的凭据来源，以及完全不需要密码的 Fleet Manager 路径，见附录 9.1.1。
  - 如果实例既没加域、也没有你已知的本地账号，可以开启 **RDP 凭据下发**（见 4.11），由 app 管理一个专用本地账号。这一项默认关闭，要按隧道显式开启，且**不要用于已加入域的实例**。

**本地**
- `session-manager-plugin`：随 app 打包，用户不需要另外安装（见 5.2）。
- `~/.aws/config` 里有可用的 profile，类型见 4.2。

**app 需要哪些 action**

下面这些是 **app 的硬需求**：用到什么就必须授权什么，少一个对应的功能就不可用。

| Action | 哪个功能用它 | 不授权会怎样 |
|---|---|---|
| `ssm:StartSession`（实例 + `AWS-StartPortForwardingSession` 文档） | 建立隧道 | 整个工具不可用 |
| `ssmmessages:OpenDataChannel` | 数据通道 | 隧道建得起来但转发不了数据 |
| `ssm:TerminateSession` | 断开时让服务端立即清理会话 | 会话只能等服务端超时 |
| `ssm:DescribeInstanceInformation`、`ec2:DescribeInstances` | 实例发现（见 4.3）；菜单里的实例状态（4.4）；连接前的预检（4.5） | 扫描时提示"无权列出实例"并写明被拒绝的 action；菜单无法显示已停止或离线的实例（每个 profile 提示一次）；跳过连接前的预检 |
| `ec2:DescribeRegions` | 配置里没写 `regions` 时列出账号里已启用的 region（见 4.3） | 退回只扫 profile 的默认 region |
| `ec2:DescribeImages`（可选） | 扫描时按 AMI 名称推断已停止实例的登录用户（见 4.3） | 已停止的 Linux 实例添加时没有登录用户，需要手动设置 `ssh.os_user` |
| `ec2-instance-connect:SendSSHPublicKey` | SSH 公钥推送（见 4.6） | SSH 隧道连不上（除非实例上已有可用的公钥）；通知里写明这个 action 和 `ec2:osuser` 条件 |
| `ec2:StartInstances`（可选） | "启动并连接"和 `ssmt start`（见 4.5、5.5） | 只有启动不可用（"无权启动这台实例"），其余照常。EBS 卷用客户托管 KMS 密钥加密的实例，可能还需要对该密钥的 `kms:CreateGrant` |
| `ec2:StopInstances`（可选） | "停止实例…"和 `ssmt stop`（见 4.4、5.5） | 只有停止不可用（"无权停止这台实例"） |
| `ssm:StartSession`（`AWS-StartNonInteractiveCommand` 文档） | Windows RDP 凭据下发（见 4.11） | 这一个功能不可用，其余照常 |

**范围怎么限定（账号、region、标签、ABAC）是组织给人授权时的决定，app 不读、不判断、不依赖**，换哪种划法都照常工作。写权限集时的选择见附录 9.5。

下面这份策略是一个可直接用的模板，经 IAM 策略模拟器验证并实测跑通，实例范围用的是最简单的"账号 + region"。

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Sid": "StartSessionOnInstances",
      "Effect": "Allow",
      "Action": "ssm:StartSession",
      "Resource": "arn:aws:ec2:<region>:<account>:instance/*"
    },
    {
      "Sid": "AllowedSessionDocuments",
      "Effect": "Allow",
      "Action": "ssm:StartSession",
      "Resource": [
        "arn:aws:ssm:*::document/AWS-StartPortForwardingSession",
        "arn:aws:ssm:*::document/AWS-StartNonInteractiveCommand"
      ]
    },
    {
      "Sid": "OwnSessionsOnly",
      "Effect": "Allow",
      "Action": ["ssm:TerminateSession", "ssm:ResumeSession", "ssmmessages:OpenDataChannel"],
      "Resource": "arn:aws:ssm:*:*:session/*",
      "Condition": {
        "StringEquals": { "ssm:resourceTag/aws:ssmmessages:session-id": "${aws:userid}" }
      }
    },
    {
      "Sid": "Discovery",
      "Effect": "Allow",
      "Action": ["ssm:DescribeInstanceInformation", "ec2:DescribeInstances", "ec2:DescribeRegions", "ec2:DescribeImages"],
      "Resource": "*"
    },
    {
      "Sid": "PushSshKey",
      "Effect": "Allow",
      "Action": "ec2-instance-connect:SendSSHPublicKey",
      "Resource": "arn:aws:ec2:*:<account>:instance/*",
      "Condition": { "StringEquals": { "ec2:osuser": ["ubuntu", "ec2-user"] } }
    },
    {
      "Sid": "StartStopInstances",
      "Effect": "Allow",
      "Action": ["ec2:StartInstances", "ec2:StopInstances"],
      "Resource": "arn:aws:ec2:<region>:<account>:instance/*"
    }
  ]
}
```

**已实测确认**（用一个只挂这份策略的临时 IAM 角色跑完整流程，测完删除）：

| 验证项 | 结果 |
|---|---|
| 发现实例、推送公钥、建隧道并**实际转发数据** | 全部通过，**没有缺失的 action**。最担心的 `ssmmessages:OpenDataChannel` 够用 |
| `sts:GetCallerIdentity` | 不需要在策略里授权，任何主体都能调 |
| `TerminateSession` 的 session-id 条件 | **对 assumed-role 成立**。注意会话 ID（形如 `<角色会话名>-<随机后缀>`）和 `${aws:userid}`（形如 `AROA…:<角色会话名>`）**字面完全不同但条件通过**，说明那个隐式标签的值就是 userid——所以不要写成 `session/${aws:userid}-*` 去猜前缀 |
| 限制是否真的生效 | 未授权的文档、`osuser=root`、`ssm:DescribeSessions`、`ec2:StopInstances` 全部被 `AccessDenied` |
| 未验证 | 4.11 用到的 `AWS-StartNonInteractiveCommand`——账号里没有 Windows 实例。另外实测用的实例限定是**显式 ARN**，不是下面的标签条件。`ec2:DescribeRegions` 是 v6.2 加的、`ec2:StartInstances` / `ec2:StopInstances` 是 v6.3 / v6.4 加的，都还没在只挂这份策略的角色上跑过（Admin 凭证下实测可用） |

实测时顺带踩到一个坑，对实现有意义：**每个 SDK 调用都要显式带 region**，不能依赖 `AWS_DEFAULT_REGION` 或 profile 的默认 region——第一次测试就是因为这个，`DescribeInstances` 报 `InvalidInstanceID.NotFound`、`DescribeInstanceInformation` 返回空，和之前排查 `TargetNotConnected` 踩的是同一个坑。

写这份策略时有几个容易出错的地方：

| 要点 | 说明 |
|---|---|
| **实例和文档必须分成两个 statement** | `StartSession` 会**分别**对实例和文档做授权检查。如果把文档 ARN 和实例 ARN 放进同一个 statement，再加上标签条件，那么检查文档时条件不成立，整个请求会被拒绝。IAM 模拟器实测：对文档 ARN 的判定是 `implicitDeny` |
| **条件键是 `ssm:resourceTag/`** | 这是 Session Manager 专用的键，不是全局的 `aws:ResourceTag/` |
| **`ssmmessages:OpenDataChannel` 不能漏** | 数据通道需要它，AWS 的每个用户侧示例都带这条 |
| **"只能操作自己的会话"用 `ssm:resourceTag/aws:ssmmessages:session-id` 匹配 `${aws:userid}`** | 不要用 `session/<前缀>-*` 去猜会话 ID 的格式。另外 `${aws:username}` 只对长期 IAM 用户有效，**SSO 和 AssumeRole 用不了**，必须用 `${aws:userid}` |
| `ssm:ResumeSession` 其实用不到 | 这个设计从不恢复会话，AWS 示例带上它是因为 Session Manager 控制台会用。按最小权限可以去掉；保留只是方便用户在控制台里接管会话 |
| `StartStopInstances` 是可选的 | 只有"启动并连接"、"停止实例…"、`ssmt start` 和 `ssmt stop`（见 4.5、5.5）需要。它们是策略里仅有的 EC2 写操作；不希望用户启动或停止实例，就去掉这条或其中一个 action。实例范围和 `StartSessionOnInstances` 保持一致，这样能启动的实例也一定能连 |
| `AWS-StartNonInteractiveCommand` | 只有开启了 Windows RDP 凭据下发（见 4.11）才需要。不用这个功能就去掉这个 ARN。注意它等于"在实例上执行任意命令"——但 `ssm:StartSession` 本来就等于管理员权限（见第 7 节），所以这不是权限提升，只是把 app 自身的影响面从转发字节扩大到了执行命令 |
| **实例范围默认用账号 + region，不用标签** | 理由和其他选择见附录 9.5 |

如果组织要求使用自定义的会话文档，以后可以在配置里为每个 profile 指定文档名。

## 7. 安全基线（MVP 也必须遵守）

1. **只监听本机回环地址**：app 监听 `127.0.0.1` 和 `::1`，plugin 的随机端口也只在回环地址上。不监听任何外部地址。
2. **不存储任何 AWS 凭证或密码**。配置和状态文件里只有 profile 名，不含 token；RDP 和 SSH 的登录凭据由用户自己的工具管理。app 自己管理的 SSH 密钥见下一条。
3. **只管理 app 专用的密钥**：密钥放在 `~/.ssh/ssm-tunnel/`，目录 0700、私钥 0600；不读取用户的其他私钥；生成后不再读取这把私钥，推送只用公钥。
4. **不触碰实例上既有的身份**：不加入域，不修改 `Administrator`、域账号或任何已存在的账号。RDP 凭据下发默认关闭，开启后也只管理 app 专用的 `ssmt-*` 账号；**密码不落盘、不进日志、不进 CloudTrail**（见 4.11）。
5. **改用户共享文件时严格限定范围**：只会删除 `~/.ssh/known_hosts` 里实例 ID 形状、且在自己配置里的条目，改前备份、原子写入（见 4.6）；**不修改** `~/.ssh/config`，只提供 `Include` 行让用户自己加（见 4.10.2）。
6. **不提供静态密钥的 profile**，只允许 SSO、`credential_process`，以及以它们为源的 AssumeRole。
7. **配置里只用实例 ID 确定实例**。标签只用于显示，并且要过滤字符；标签不参与命令拼接，也不参与匹配实例。
8. **不执行任意命令**。外部进程只有 `session-manager-plugin`，以及 `ssmt login` 打开浏览器用的命令（设置了退路 `SSMT_SSO_LOGIN=aws-cli` 时还有 `aws sso login`），用参数数组启动，不经过 shell；所有参数都按 4.1 的规则校验过。生成的 SSH 配置片段只含数据，不含 `ProxyCommand`、`LocalCommand`、`Match exec` 等任何会被执行的指令（见 4.10.2）。
9. **不映射本地 3389 端口**（见 7.1）。
10. **日志里不记录 token 和 `StartSession` 的返回内容**，日志要做轮转。
11. **空闲自动断开**，缩短隧道暴露的时间窗口。
12. **会修改实例的操作必须先确认**，确认框里要写明改什么、改哪台实例。目前有四个：RDP 凭据下发（见 4.11）、删除 `ssmt-*` 账号，以及启动或停止实例（见 4.5）。推送 SSH 公钥不算——它只往 IMDS 注入 60 秒、不落盘，性质上属于认证过程本身。
13. **`ssm:StartSession` 实际上等于 root 权限**：`ssm-user` 有免密 sudo，通过隧道 SSH 登录的用户通常也有 sudo。所以要在 IAM 里按实例限定授权范围（见第 6 节）。
14. **客户端的配置项只能防手滑，防不了有意为之**。配置文件在用户手里，任何"开关"都能被改掉。真正的边界只有 IAM：不授权某个实例或某个会话文档，功能就彻底不可用（见第 6 节"按环境分权"）。所以不要把任何配置项当成安全控制来设计。

### 7.1 已知的坑

| 问题 | 说明 |
|---|---|
| Windows 上 RDP 连本机 3389 | 会被 `mstsc` 拒绝，所以本地端口不能用 3389 |
| 不支持 UDP | SSM 端口转发只支持 TCP，RDP 会自动回退到 TCP |
| 旧版 Agent 不支持多路复用 | 一个会话只能承载一条 TCP 连接 |
| 带宽有限 | 通过 SSM 传大文件很慢 |
| `TargetNotConnected` 含义模糊 | region 不对、实例没有注册到 SSM、实例离线都会报这个错误。所以连接前要先检查 `PingStatus`（见 4.5） |
| 会话 token 出现在命令行参数里 | plugin 的启动参数里有 `StartSession` 的返回内容，同机其他用户用 `ps` 能看到。token 有效期很短，在单用户机器上可以接受；方案 ③ 可以消除这个问题 |
| 回环端口没有认证 | 隧道打开期间，本机任何进程都能连 app 的端口和 plugin 的随机端口，但还要通过远程主机的 SSH 或 RDP 认证。空闲断开可以缩短暴露时间 |
| 公钥只在 60 秒内有效 | 所以在每个连接进来时推送，而不是在建立隧道时推送（见 4.6） |
| 主机密钥校验 | 隧道地址都是回环地址，必须用 `HostKeyAlias` 按实例 ID 记录到 `~/.ssh/known_hosts`，否则端口复用会导致误报（见 4.6）。首次连接仍是信任提示，和普通 SSH 一致。**GUI 工具和 RDP 客户端不支持这套机制**，它们按地址记住主机密钥或证书，只能在各自的工具里清理 |
| SSH over SSM 不记录会话内容 | SSM 只看到加密后的 SSH 数据，CloudTrail 只记录会话的开始和结束。需要命令级审计时，应该用 SSM shell（`aws ssm start-session`），它可以把完整的会话内容记录到 S3 或 CloudWatch Logs |

## 8. 讨论过、暂不实现的功能

| 功能 | 不做的原因 / 以后做时要注意 |
|---|---|
| 按需建立会话（有连接进来才调用 `StartSession`） | 端口会一直监听，需要配套做进程识别和首次连接确认才安全。另外，每次建立会话要 1–2 秒，RDP 重连时体验差 |
| 待命状态（空闲断开后保留本地监听，有连接进来时自动重建会话） | **决定不做**。会话结束就是结束，和 `aws ssm start-session`、`aws sso login` 的行为一致；端口只在用户主动连接期间监听。代替办法是调大 `idle_timeout`，或者设为 0 |
| 本地监听加密码 | 纯 TCP 转发上没法加密码，SSH 和 RDP 客户端不支持；真正起保护作用的是远程主机的认证 |
| 进程识别 + 首次连接确认 | 只在做按需建立会话时才需要。如果做，要按**代码签名身份**记住授权；`ssh`、`nc`、`curl`、`powershell` 这类通用工具只能"允许一次" |
| 按标签匹配实例 | 标签不可信：有打标签权限的人，可以把自己控制的实例标成目标名字。现在的实例发现只把标签当作显示名，实例由实例 ID 确定 |
| 生成带指令的 SSH config、生成 `.rdp` 文件、打开工具 | 标签值写进 SSH config 的 `ProxyCommand` 等指令会导致**本地命令执行**；写进 `.rdp` 会导致磁盘重定向或目标地址被改。现在只生成只含数据的 SSH 配置片段（见 4.10.2） |
| 在终端中打开 SSH / SFTP / SSM Shell | **决定不做**。有了 SSH 配置片段和连接信息，命令行用户自己运行 `ssh docker-test` 或 `aws ssm start-session` 就够了；而启动系统终端要传入命令字符串，在 macOS 上必须经过 shell，有注入风险 |
| `ssmt proxy` 作为 `ProxyCommand` | 有 CLI 以后可以考虑：不需要事先建好隧道，每次 ssh 时按需通过 `AWS-StartSSHSession` 建立会话。ProxyCommand 里只有 `ssmt proxy` 和经过校验的别名 |
| "上传文件…" | 用系统的文件选择框选本地文件，只能上传到固定目录，在后台运行 scp。下载要用户输入远程路径，有注入风险，不做 |
| URL scheme、自定义命令模板 | 任意网页都能触发，存在命令注入风险 |
| ~~SSO 登录的原生实现~~ | **已完成**（v0.3）：用 `ssooidc` 的设备授权流程，token 写进和 CLI 兼容的 `~/.aws/sso/cache`（见 4.2）。需要在本机回环地址上监听端口的浏览器回调（PKCE）流程没有实现 |
| 内嵌数据通道（方案 ③） | 见 5.1 |
| 预填 `known_hosts`（通过 SSM 读实例的主机公钥，省掉首次信任提示） | **决定不做**。加上 `HostKeyAlias` 之后，"实例 ID → 主机密钥"的绑定和普通 SSH 的"主机名 → 主机密钥"在结构上等价，首次信任提示是 SSH 的通行做法。攻击门槛也没有变低：能抢占本地端口的程序已经以当前用户身份在运行，本来就能读到 0600 的私钥和 SSO 缓存。而且这套机制对 GUI 工具无效（它们不读 `known_hosts`）。如果以后要做，用 `AWS-StartNonInteractiveCommand` 会话执行写死的 `cat /etc/ssh/ssh_host_*_key.pub`，IAM 要多授权这个文档 ARN，Windows 实例要跳过 |
| Windows RDP 凭据下发的加强项 | 以后可以考虑：断开时直接禁用账号（`/active:no`）而不是只改密码；不再使用时自动删除 `ssmt-*` 账号；把下发能力做成单独的开关权限，和隧道权限分离 |
| 本地端口只增不减（退役端口不复用） | **决定不做**。端口复用导致 GUI 工具报主机密钥不匹配，逻辑上和两台 EC2 先后使用同一个 EIP 一样，是云上的常规情况，用户在工具里清一下记录即可。为此引入端口水位线和额外状态不划算 |
| app 充当 ssh-agent | 私钥不落盘，存在系统钥匙串里；macOS 上可以放进 Secure Enclave，私钥无法导出。app 提供 agent socket（macOS 和 Linux 用 `SSH_AUTH_SOCK`，Windows 用命名管道），轮换对所有支持 agent 的工具都透明。代价：实现复杂；本机上能以当前用户身份运行程序的进程都能借 agent 签名；不是所有 GUI 工具都支持 agent；Secure Enclave 只支持 ECDSA P-256，要先确认 EC2 Instance Connect 是否接受这种密钥 |
| CLI 控制正在运行的 core（本地 socket） | **决定不做**。根据第 2 节"core 生命周期跟随界面"，没有需要被控制的常驻进程。这一条省掉的不只是 socket 本身，还有它牵连的一串：socket 权限与对端校验、认证 token、残留 socket 文件的存活探测与清理（无条件删除会和单实例保护失效叠加，变成两个 core 都认为自己"健康"的状态分裂）、macOS `sockaddr_un` 的 104 字节路径上限、以及"socket 可能 bind 失败"逼出来的降级路径——那条降级路径会迫使客户端**复制一份 core 的决策逻辑**，而两份逻辑必然分歧。`ssmt status` 想看界面里跑着的隧道，用下面那条只读方案 |
| `ssmt status` 读取界面里 core 的状态 | 以后可做，**不用 IPC**：core 把状态快照原子写入状态文件（临时文件 + rename），`ssmt status` 直接读文件。只读、无 socket、无权限问题；代价是有几秒延迟且不能下发指令，但对"看一眼"足够。要下指令就在菜单里点 |
| 独立的后台守护进程 / 注册系统服务 | **决定不做**（见第 2 节）。顺带省掉：守护进程化（Go 没法干净 `fork`，只能 re-exec + `Setsid`，而且父进程要等子进程的就绪信号才能报告成功）、服务管理器的重启策略、以及**用退出码编码"是否是用户主动停止"**——在 launchd 的 `KeepAlive{SuccessfulExit: false}` 这类策略下，用户主动停止和系统发来的 SIGTERM 都是同一个信号，无法区分，必须额外靠一个"停止标记文件"，否则被系统杀掉后会**无声躺死、再也不被拉起** |
| 跨平台 GUI 框架（Qt、wxWidgets、Tauri、`fyne.io/systray`、Avalonia 等） | **决定不用**，改为每个平台写原生界面（见 5.2）。Qt 是 LGPLv3，要动态链接、提供源代码，还和 macOS 签名的库验证有冲突；其他框架在彩色菜单、带按钮的通知、窗口能力上各有短板。界面层很薄，每个平台单独写的成本可以接受 |
| 团队共享配置 | 如果做，共享文件里只能有数据，不能有命令，并且要防止被篡改 |
| 启动已停止的实例 | 这是写操作，MVP 不做 |

## 9. 附录

### 9.1 不用这个 app、直接用 SSM 的方法

```bash
# 交互式 Shell（以 ssm-user 登录，有免密 sudo）
aws ssm start-session --profile <profile> --region <region> --target i-xxx

# 端口转发
aws ssm start-session --profile <profile> --region <region> --target i-xxx \
  --document-name AWS-StartPortForwardingSession \
  --parameters portNumber=22,localPortNumber=22001

# 通过实例跳板访问内网资源（比如 RDS）
aws ssm start-session --target i-xxx \
  --document-name AWS-StartPortForwardingSessionToRemoteHost \
  --parameters host=mydb.xxx.rds.amazonaws.com,portNumber=5432,localPortNumber=15432
```

**SSH over SSM**：不需要隧道，适合 VS Code、scp 等会读 SSH config 的工具。先生成专用密钥 `ssh-keygen -t ed25519 -f ~/.ssh/ssm_ed25519`，再在 `~/.ssh/config` 末尾加：

```
# macOS / Linux
Host i-*
  User ubuntu                    # Amazon Linux 用 ec2-user
  IdentityFile ~/.ssh/ssm_ed25519
  IdentitiesOnly yes
  ControlMaster auto             # 多个终端复用同一条连接（Windows 不支持）
  ControlPath ~/.ssh/cm-%C
  ControlPersist 10m
  ProxyCommand sh -c "aws ec2-instance-connect send-ssh-public-key --instance-id %h --instance-os-user %r --ssh-public-key file://$HOME/.ssh/ssm_ed25519.pub >/dev/null && aws ssm start-session --target %h --document-name AWS-StartSSHSession --parameters portNumber=%p"
```

连接时用环境变量指定 profile 和 region，例如 fish 下：`env AWS_PROFILE=global AWS_REGION=ap-northeast-1 ssh i-xxx`。

Windows 上没有 `sh`，`ProxyCommand` 要改成用 `powershell.exe -Command "...; ..."` 执行。用这种方式需要：实例安装了 `ec2-instance-connect` 包；IAM 权限包含 `ec2-instance-connect:SendSSHPublicKey`，并用 `ec2:osuser` 条件限定用户名。

`ControlMaster` 的连接复用是在本机的 socket 文件上实现的：本机上能以你的用户身份运行程序的进程，都能借它登录到实例，不需要私钥。只在个人电脑上开启。

#### 9.1.1 Windows 实例的 RDP 登录凭据

**问题**：RDP 的认证走 Windows 自己的账号体系（NTLM/Kerberos，经 CredSSP/NLA），协议里**没有公钥认证**这个概念，Windows 登录也没有 sshd 的 `AuthorizedKeysCommand` 这种挂载点，而 **EC2 Instance Connect 只支持 Linux**。所以 SSH 那套"临时推送公钥"搬不过来。

而 Administrator 的默认密码由 EC2Launch v2 / EC2Launch / EC2Config 在首次启动时随机生成，再用 **key pair 的公钥**加密；没有 key pair 就没有公钥去加密它，`GetPasswordData` 永远返回空。官方的 `AWSSupport-ResetAccess` 也仍然依赖 key pair，而且会停机、建临时 VPC、留下两个 AMI。

下面几种来源**平级列出，有什么用什么**。app 不创建、不修改、不下发任何账号或密码（见第 2 节）。

| 来源 | 需要什么 | 走隧道吗 | 注意 |
|---|---|---|---|
| 域账号 | 实例已加入 AD 或 AWS Managed Microsoft AD | ✅ | 和 profile 类型无关。**app 不负责把实例加入域**，这是基础设施层面的决定 |
| 已有的本地账号 | 账号和密码你已经知道 | ✅ | 最直接 |
| 新建一个本地账号 | 一次性操作，见下面的步骤 | ✅ | 兜底方案，任何情况都可用。**app 可以自动完成这件事**，见 4.11 |
| Fleet Manager Remote Desktop | 控制台以 **IAM Identity Center** 登录 | ❌ 浏览器里的 Amazon DCV | **完全不需要密码**，但有一串限制，见下 |

**新建一个本地账号**（SSM shell 不需要隧道也不需要凭据，Windows 上的会话默认以 `ssm-user` 身份运行，它在 Administrators 组里）：

```powershell
# 本地：打开一个 SSM shell
aws ssm start-session --profile <p> --region <r> --target i-xxx

# 会话里：
net user devadmin "<临时强密码>" /add
net localgroup Administrators devadmin /add
```

⚠️ **如果账号开启了 Session Manager 的会话日志**（写到 S3 或 CloudWatch Logs），你在会话里敲的密码会被完整记录。所以设一个临时密码、首次 RDP 登录后立刻改掉，或者用 `Set-LocalUser` 配合交互式读入的 SecureString。

**Fleet Manager Remote Desktop**：三种认证方式——手输 Windows 凭据、上传 key pair 的 `.pem`、或 **IAM Identity Center**。第三种不需要填任何凭据，文档原话是 "you can connect to your instances without providing additional credentials"。

它的实现方式值得知道：**以 Identity Center 认证时，Fleet Manager 会在实例上创建一个以 SSO 用户名命名的本地账号并加入 Administrators 组，而且这个账号在连接结束后会一直留着**（底层用 `ssm:SendCommand` 调 `AWSSSO-CreateSSOUser` 文档）。

| 方面 | Fleet Manager（Identity Center 认证） | 本 app 的 RDP 隧道 |
|---|---|---|
| 凭据 | 不需要 | 由实例的账号体系提供 |
| 客户端 | 浏览器（Chrome / Edge 可双向粘贴文本，Firefox 只能从实例复制到本地） | 本地 `mstsc` / Windows App |
| 会话时长 | **最长 60 分钟**，空闲 10 分钟断开，可手动续期 | 不受此限制 |
| 并发 | 默认每账号每 region **5 个**（可申请提到 50） | 受 Windows 自身两个管理会话的许可限制 |
| 多显示器、本地磁盘和打印机重定向 | 不支持 | 支持 |
| 输入法 | **只支持英文输入** | 正常 |
| 适用范围 | 仅当该账号的控制台登录走 Identity Center。`credential_process` 这类用不上 | 任何 profile 类型 |
| 其他限制 | agent 需 ≥ 3.0.222；Identity Center 要和实例同 region；SSO 用户名 ≤ 16 字符，只能含字母数字和 `.` `-` `_`（含 `+` `=` `,` 会失败，`@` 及其后内容会被截断）；**不允许用于域控制器**，AWS 也**不建议用于已加入域的实例**，因为它授予的管理员权限可能覆盖域里更严格的设置 | — |

所以这两条路不是替代关系：实例已经加了域就用域账号，别再用 Fleet Manager 的 SSO 认证去旁路它；需要本地客户端、多显示器、中文输入或长会话时，用本 app 的隧道。

**本项目的结论**：团队的 Windows 用户需要本地客户端，所以 RDP 隧道和 4.11 的凭据下发都在范围内；Fleet Manager 只作为参考路径写在这里。

### 9.2 可以参考的开源工具

| 工具 | 说明 |
|---|---|
| gossm | Go 写的，交互式 TUI，支持 shell、ssh、scp 和端口转发 |
| aws-gate | Python 写的，可以按名字连接，自带 ssh-proxy |
| aws-ssm-tools | Python 写的，提供 `ssm-session`、`ec2-ssh`、`ssm-tunnel` 等命令 |
| ssm-session-client | Go 写的 SSM 数据通道实现，方案 ③ 可以参考 |
| basti | 专门用来通过 SSM 连接 RDS 或 ElastiCache |
| Leapp | 桌面应用，管理多账号凭证，并能直接发起 SSM 会话 |
| AWS Toolkit for VS Code | 官方插件，可以直接打开 SSM 终端 |

在组织内使用任何第三方工具前，先确认符合所在组织的第三方软件政策。

### 9.3 推广前的检查项

- 明确工具的负责人，并完成安全评审（这个工具会接触凭证，会打开本地监听端口，还会推送 SSH 公钥）。
- `session-manager-plugin` 随 app 打包：遵守 Apache 2.0 许可证，保留 NOTICE 文件；macOS 上内嵌的二进制也要签名和公证。
- 确定分发渠道：CLI 可以通过 Homebrew 或 GitHub Releases 分发；macOS 和 Windows 的 app 可以走组织的软件分发系统（MDM 等）。
- 先确认没有现成的同类工具可以直接用或扩展。Windows 实例也可以评估 Fleet Manager 的浏览器 RDP 能否满足需求。
- 默认不收集任何遥测数据。
- 准备卸载说明：删除 app 后，`~/.ssh/ssm-tunnel/` 目录和 `~/.ssh/config` 里的 `Include` 行会残留。`Include` 指向不存在的文件时，OpenSSH 会**静默忽略**（已实测），所以不会报错，但仍建议在文档里给出清理步骤。

### 9.4 常见工具的配置说明

下面是手动配置时的通用填法，所有值都可以从"连接信息"里复制（见 4.10.1）。各工具界面里的具体位置，要在实际使用时逐个确认后补充。

| 工具 | 协议 / 类型 | 主机 | 端口 | 用户名 | 认证 | 备注 |
|---|---|---|---|---|---|---|
| Termius | SSH | 127.0.0.1 | 隧道端口 | 实例的登录用户 | 导入 `~/.ssh/ssm-tunnel/id_ed25519` | 私钥是导入到 Termius 的，轮换后要重新导入。是否支持从 `~/.ssh/config` 导入主机，待确认 |
| Royal TSX | SSH（Terminal） | 127.0.0.1 | 隧道端口 | 同上 | 私钥文件 | 是读取私钥文件路径还是导入私钥，待确认 |
| PuTTY | SSH | 127.0.0.1 | 隧道端口 | 同上 | 需要先用 PuTTYgen 把私钥转换成 `.ppk` | 轮换后要重新转换 |
| WinSCP | SFTP | 127.0.0.1 | 隧道端口 | 同上 | 私钥文件（可以直接读 OpenSSH 格式，会提示转换） | |
| Cyberduck / Transmit / FileZilla | SFTP | 127.0.0.1 | 隧道端口 | 同上 | 私钥文件 | |
| VS Code Remote-SSH | — | `docker-test`（SSH 别名） | — | — | — | 需要先 `Include` 配置片段（见 4.10.2） |
| Windows App / mstsc | RDP | 127.0.0.1 | 隧道端口 | Windows 账号；开了凭据下发时是 `ssmt-*`（见 4.11） | 密码，由工具保存；凭据下发的密码每次连接都会变，不要让工具记住 | 本地端口不能是 3389（见 7.1） |

**关于主机密钥和证书**：上面这些 GUI 工具都不支持 `HostKeyAlias`，而是按"主机 + 端口"把主机密钥（RDP 是证书）存在自己的库里，也不读 `~/.ssh/known_hosts`。所以某个端口换给另一台实例后，这些工具会提示身份不匹配——这和两台 EC2 先后使用同一个 EIP 是一样的情况。**只能在各自的工具里删掉旧记录**，app 的"清理 known_hosts"只作用于 `~/.ssh/known_hosts`，帮不到它们。

### 9.5 写权限集时的选择（app 不依赖）

这一节是给**写权限集的人**看的。**app 对这里的任何选择都没有依赖**：它只要求第 6 节那几个 action 被允许，范围怎么划都照常工作。

**怎么限定实例范围**

能限定 `ssm:StartSession` 的只有三样东西，各有适用场景：

| 方式 | 强度 | 适用 |
|---|---|---|
| **账号 + region**（默认） | **真边界**，账号 ID 和 region 用户改不了 | 一个账号就是一个信任域时够用。这也是 AWS 推荐的按环境拆账号模型下的自然结果 |
| 显式列实例 ARN | 最强，没有任何间接性 | 实例少且稳定；实例一多就没法维护 |
| `ssm:resourceTag/<key>` 条件 | **等于 `ec2:CreateTags` 的强度** | 只在一个账号里混了多个访问级别时才需要 |

**为什么默认不用标签。** 标签条件是自我指涉的：谁能给实例打标签，谁就能把自己的实例纳入授权范围。很多团队把 `ec2:CreateTags` 开放给开发，这时标签条件看着像一道锁，钥匙却人人都有——这正是第 7 节第 14 条要避免的"把挡不住的东西写成边界"。要用标签，就必须同时收紧 `ec2:CreateTags`，并且清楚它的强度**不会超过**那套权限。

**为什么不能靠"能列出什么就操作什么"。** `ec2:DescribeInstances`、`ssm:DescribeInstanceInformation`、`ec2:DescribeRegions` 和 `ec2:DescribeImages` **都不支持资源级权限**，`Resource` 只能写 `*`（上面 Discovery 那条就是这个原因）。所以"能列出的实例"永远是账号加 region 内的全部，它不是一个有意义的子集，没法充当边界。

**真要硬隔离就拆账号。** 生产和非生产分成不同账号，权限集自然分开，比任何条件键都可靠。

**按环境分权**：客户端的配置项挡不住有意的操作（见第 7 节第 14 条），真正的边界在这份策略里。两个可裁剪的开关：

| 想禁止什么 | 从策略里去掉什么 |
|---|---|
| 某个账号完全不能用这个工具 | `AWS-StartPortForwardingSession` 的文档 ARN，或者整条 `StartSessionOnInstances` |
| 某个账号不能用 RDP 凭据下发（见 4.11） | `AWS-StartNonInteractiveCommand` 的文档 ARN |
| 用户不能启动或停止实例（见 4.5） | 整条 `StartStopInstances`（或其中一个 action） |

所以"生产环境不允许改实例账号"这种要求，做法是**在生产账号的权限集里不授权 `AWS-StartNonInteractiveCommand`**，而不是依赖配置文件里的某个标记。同理，"生产环境完全不许用这个工具"的做法是在那个账号的权限集里不授权 `ssm:StartSession`。拿到 `AccessDenied` 之后，app 要记住这个结果，之后在菜单里直接显示"此账号未授权 RDP 凭据下发"，而不是每次都失败一遍。


**这份策略防的是什么。** 容易误读成"app 的安全模型"，其实不是——app 以用户身份运行、用用户的凭证，策略允许什么，用户直接敲 `aws ssm start-session` 一样能做。按威胁来源拆开：

| 威胁 | 谁能挡 | 和 app 的关系 |
|---|---|---|
| 用户自己有意为之 | 只有 IAM，而 IAM 是组织授予的 | **无关**，用户不装 app 也能做同样的事 |
| 用户手滑（点错实例、配置复制粘贴） | app 的确认流程和配置项（见第 7 节第 12 条） | 这是 app 唯一能贡献的 |
| 凭证被盗、电脑被入侵 | IAM 的范围直接决定损失大小 | **这是写最小权限最主要的理由** |
| app 自身有 bug 或被篡改 | IAM 的范围兜底 | app 不可能超出用户本来就有的权限 |

所以第 6 节那份策略真正的价值是：**让使用这个工具的人不需要 Admin**。实测证明它够用，把 `AdministratorAccess` 换成它，凭证被盗时的影响面就从整个账号缩到几台实例的 root 加几个只读 API。

**怎么交付给具体的人。** 控制的不是"人"而是**主体**，人到主体的映射在身份系统里：

- **Identity Center**：把这份策略做成一个权限集（比如 `SSMTunnelUser`），按 **(用户或组) × 账号** 分配。所以"某人在账号 A 能用、在账号 B 不能用"是直接能表达的。角色会话名就是 SSO 用户名，CloudTrail 能追到人，4.11 派生 `ssmt-<标识>` 用的也是它。
- **同一个账号里要按人区分实例范围**：用 ABAC 比写死标签值干净得多——

  ```json
  "Condition": { "StringEquals": { "ssm:resourceTag/Team": "${aws:PrincipalTag/Team}" } }
  ```

  一个权限集发给所有人，每个人只能连 `Team` 标签和自己 `Team` 属性相同的实例。`aws:PrincipalTag` 来自 Identity Center 的用户属性，**用户自己改不了**，避开了 `ssm-tunnel=allowed` 那种自我指涉。弱点只剩资源那一侧：谁能改实例的 `Team` 标签，谁就能把实例挪进自己的范围，所以 `ec2:CreateTags` 仍要收紧。
- **`credential_process` 类的企业凭证工具**：粒度通常是 人 × 账号 × 角色。能不能像权限集那样自定义窄角色，待确认（见第 10 节）——如果不行，这些账号只能继续用预置的 Admin 角色。

## 10. 待验证和待决定的事项

"何时需要"对应第 11 节的阶段。标**阻塞**的两项要在动手前有答案：一项决定最小权限够不够用，一项决定要不要做 RDP 隧道。

| 事项 | 何时需要 | 说明 |
|---|---|---|
| `SendSSHPublicKey` 的频率限制 | 阶段 1 | 确认限制的具体数值，再调整 45 秒复用窗口 |
| 凭证过期时的错误识别 | 阶段 1 | 收集 SSO、`credential_process`（背后身份认证过期）、AssumeRole 三种情况下实际的错误类型和错误文本 |
| `idle_session_window` 的默认值 | 阶段 1 | 暂定 60 秒，根据实际的服务端空闲超时行为调整 |
| `PlatformName` 和默认登录用户名的对应关系 | 阶段 1 | 补全 RHEL、SUSE、Debian、Rocky 等发行版 |
| 各平台界面的技术验证 | 阶段 0 | macOS：`NSMenu` 彩色文字和子菜单、带按钮的通知、`LSUIElement`；Windows：WPF 托盘图标和多级菜单、带按钮的 Toast 通知（非打包应用需要注册 AUMID）。各做一个最小原型 |
| ~~JSON-RPC 协议的细节~~ | **已完成** | 见 `docs/rpc-protocol.zh-CN.md`（协议版本 1） |
| 分发渠道 | 阶段 0 | CLI（Homebrew / GitHub Releases）和 app（组织的软件分发系统）的接入方式，以及对签名、公证、自动更新的要求 |
| ~~第 6 节策略的端到端实测~~ | **已完成** | 用只挂这份策略的临时角色实测通过，没有缺失的 action（见第 6 节「已实测确认」）。4.11 用到的 `AWS-StartNonInteractiveCommand` 还没验——账号里没有 Windows 实例 |
| `::1` 监听的实际表现 | 阶段 1 | plugin 只监听 IPv4 已经实测确认（见 4.5）。还要确认各客户端（Termius、Windows App、WinSCP）在 app 双栈监听下的行为 |
| 4.11 的 PowerShell 兼容性 | 阶段 1 | Windows PowerShell 5.1（.NET Framework）没有 `ImportSubjectPublicKeyInfo`，导入 RSA 公钥要用 `RSACryptoServiceProvider.FromXmlString`，所以公钥可能得以 .NET XML 格式传入。要在 Server 2016/2019/2022 上分别验证脚本 |
| core 写剪贴板是否可行 | macOS 已实现，Windows 待阶段 3 | **macOS**：没有窗口的命令行进程能通过 cgo 写 `NSPasteboard`（测试用私有命名剪贴板验证）；写入时带 `org.nspasteboard.ConcealedType`。60 秒后清除前用 `changeCount` 判断剪贴板有没有被别人写过，不需要把内容读出来比对。**Windows**：`SetClipboardData` 是否需要消息循环仍待验证 |
| 4.11 的 RSA 填充方式 | 阶段 1 | 两端必须对齐。PS 5.1 的 `RSACryptoServiceProvider.Encrypt($bytes, $true)` 是 **OAEP-SHA1**，而 Go 侧 `rsa.DecryptOAEP` 常用 SHA-256。确认用哪种，或者在实例侧改用 `RSACng` 以支持 SHA-256 |
| 4.11 的输出读取 | 阶段 1 | 确认 `AWS-StartNonInteractiveCommand` 配合 `separateOutputStream` 能稳定取回 base64 密文，以及超时该设多少 |
| `credential_process` 类企业凭证工具能否自定义窄角色 | 阶段 0 | 如果不行，这些账号只能继续用预置的 Admin 角色，最小权限策略只在 Identity Center 的账号里落得了地（见附录 9.5） |
| ~~服务端空闲超时会不会掐掉"无客户端连接"的端口转发会话~~ | **已实测：会**。账号未配置 Session Manager 首选项（默认 20 分钟），`startup_grace` 和 `idle_timeout` 都设为 0、不连任何客户端，会话在 20 分 24 秒后被服务端终止。plugin 自己的保活不算会话活动，4.7 的写法成立。`ssmt` 正确判为服务端空闲超时（不重试，退出码 4） | 已完成 |
| `StartSession` 的参数是否进 CloudTrail | 以后 | 本设计已假定会进，所以无论如何都走加密往返。但值得实测确认，以便在文档里给出准确结论 |
| ~~Fleet Manager 能否满足 Windows 的需求~~ | **已决定** | **Windows 用户需要本地客户端**，所以 RDP 隧道和 4.11 的凭据下发都要做。Fleet Manager 保留为 9.1.1 里的参考路径（免密码，但只能在浏览器里用、60 分钟上限、不支持多显示器和磁盘重定向、只支持英文输入） |
| 服务端是否真的会把 banner 切断 | 4.5 要求按行缓冲扫描 plugin 输出。要构造一次 banner 被管道切成两次写入的情形，验证行缓冲确实不漏抓 | 阶段 1 |
| ~~`StartSession` 的 `Reason` 字段~~ | **已实测**：`ssmt/<主机名>/<隧道名>` 被接受，`DescribeSessions` 原样返回 | 已完成 |
| ~~`ssmt connect` 端到端~~ | **macOS 上已实测**（Ubuntu 24.04 实例）：SSO 登录、实例发现、建隧道、每个连接推送公钥、IPv4 和 `::1`、两条并发连接、SSH 半关闭（2 MB 上传后服务端回写）、`HostKeyAlias` 按实例 ID 记录、空闲断开（退出码 4）、Ctrl-C 优雅断开（退出码 0）、断开后立即 `Connection refused`、`TerminateSession` 在断开那一刻生效、无残留进程和进程记录 | 已完成；RDP、Linux、Windows 待测 |
| ~~双栈 bind 的 errno 实测~~ | **macOS 已完成**（`internal/tunnel/listen_test.go`）：IPv6 正常时双栈都能连上；`[::1]:port` 被占时报 `PortInUseError` 并回滚 IPv4，错误链保留 `EADDRINUSE`；`127.0.0.1:port` 被占同样报错。"系统禁用 IPv6"在真机上不好复现，用注入 `EAFNOSUPPORT` / `EADDRNOTAVAIL` 覆盖；未知 errno 按失败处理（fail closed）。附带发现：别的进程占着**通配地址**（`[::]`、`0.0.0.0`）时，macOS 上我们对具体回环地址的 bind 照样成功，而且连接全部落到我们这边，不会被截获。**还没验证**：Linux（预期通配占用会直接报 `EADDRINUSE`）和 Windows（错误码是 Winsock 的 10047/10048/10049，已单独映射；监听设了 `SO_EXCLUSIVEADDRUSE`，防止同一用户的进程用 `SO_REUSEADDR` 绑定完全相同的地址抢连接） | 阶段 1（Linux、Windows 待验证） |
| GUI 工具能否跟随 `Include` | 阶段 2 | Termius、Royal TSX 等号称支持从 `~/.ssh/config` 导入主机，要实测它们会不会读 `Include` 引入的片段（见 4.10、9.4） |
| `HashKnownHosts` 的实际分布 | 阶段 1 | 确认常见 Linux 发行版和 macOS 的默认值（本机实测 macOS 是 `no`），以及用户已有哈希条目时的提示文案 |
| plugin 版本兼容范围 | 阶段 1 | 1.2.835.0 上已验证 6 个位置参数的格式。要确认更低和更高版本是否一致，并定下自检时的最低版本 |
| ~~再分发 session-manager-plugin 二进制~~ | **已完成** | app 随包附带 AWS 编译好的 plugin。它的 LICENSE 是 Apache-2.0，NOTICE 写明这个二进制"constitutes AWS Content as defined in the AWS Customer Agreement"，按该协议授权。正式构建只附带 `tools/fetch-plugin.sh` 校验过哈希和 Amazon 签名的固定版本，并附上它的 LICENSE、NOTICE 和 THIRD-PARTY 文件。Linux 和 Windows 的 CLI 压缩包不附带，使用 `PATH` 里的那一个。推送版本 tag 时由 `.github/workflows/release.yml` 构建发布 |

## 11. 推进顺序

| 阶段 | 内容 | 产出 |
|---|---|---|
| 0. 准备 | ~~查找是否已有同类工具~~（已完成）；找安全团队初步评审架构 | 两项阻塞已清除：**最小权限策略实测够用**（见第 6 节）、**范围已定**（Windows 需要本地客户端，RDP 隧道和 4.11 都在范围内）。plugin 相关的两项验证也已完成，见 4.5 |
| 1. core + CLI | 在 Go 里实现第 4 节的全部逻辑，用 `ssmt` 在命令行里跑通：登录、发现实例、连接隧道、推送公钥、空闲断开、生成 SSH 配置片段。4.11 的 RDP 凭据下发也在这一阶段做完 core 侧（`ssmt connect` 直接把密码打到终端），界面上的遮蔽显示和复制随各平台界面一起做。同时定下 5.4 的 JSON-RPC 协议 | 开发者可以先用 CLI 加 Include。通过 GitHub Releases 分发试用 |
| 2. macOS 界面 | Swift 实现托盘菜单、扫描确认窗口、通知 | macOS 用户可以用 Termius、Royal TSX 和 RDP 等 GUI 工具 |
| 3. Windows 界面 | C# / WPF 实现同样的功能 | Windows 用户可用 |
| 4. 按需 | Linux 托盘、CLI 控制正在运行的 core、app 充当 ssh-agent、SSO 登录原生实现等（见第 8 节） | — |

测试环境：在测试账号里准备一个私有子网的 VPC（能访问 SSM，不开入站端口），放一台 Ubuntu 和一台 Windows 实例，做端到端测试。Windows 实例是 4.11 唯一还没验证过的那部分所必需的。
