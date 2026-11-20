<div align="center">

<img src="docs/images/icon.png" width="96" alt="SSM Tunnel 图标">

# SSM Tunnel

**在菜单栏里，把 AWS Systems Manager 端口转发映射到固定的本地端口。**

`ssh`、VS Code、Termius、Royal TSX、`mstsc` 直接连 `127.0.0.1:<端口>`，就能访问 EC2 实例：
实例不需要 key pair、公网 IP 或入站端口。

[English](README.md) | 简体中文

[![CI](https://img.shields.io/badge/CI-GitHub_Actions-2088FF?logo=githubactions&logoColor=white)](.github/workflows/ci.yml)
![Go](https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white)
![macOS](https://img.shields.io/badge/macOS-13%2B-000000?logo=apple&logoColor=white)
![Languages](https://img.shields.io/badge/UI-English%20%7C%20%E7%AE%80%E4%BD%93%E4%B8%AD%E6%96%87-555)

<img src="docs/images/menu.zh-CN.png" width="500" alt="SSM Tunnel 菜单">

</div>

## 为什么

SSM Session Manager 不用向网络开放实例就能转发端口，但原生用法是每台实例敲一长串 `aws ssm start-session`，
每次端口都不一样，还得另想办法把公钥放到机器上。SSM Tunnel 为每台实例维护一条端口固定不变的隧道，
每次连接时经 EC2 Instance Connect 推送 SSH 公钥，空闲时自动断开。

## 功能

- **地址固定。** 每条隧道监听 `127.0.0.1` 和 `[::1]` 上的固定端口，工具里保存的连接一直可用。
  隧道在菜单或 CLI 里按需建立。
- **实例上不用管理密钥。** SSH 隧道在每次连接前经 EC2 Instance Connect 推送公钥，实例上不保存任何东西。
- **实例发现。** 扫描一个账号（所有已启用的 region，或配置里列出的那些），勾选实例后追加到 `config.yaml`，
  不改动已有的隧道。
- **按账号分组。** 菜单按 AWS profile 显示登录状态和剩余时间，下面是它的隧道和实时状态：连接数、空闲断开、
  实例离线或已不存在、没有权限等。
- **沿用 AWS CLI 的配置登录。** profile 来自 `~/.aws/config`（SSO、`credential_process`、带 MFA 的 assume role）。
  app 不保存任何凭证。
- **连接信息一键复制。** 主机、端口、用户名、私钥路径，`ssh <别名>` 用的 `ssh_config` 片段，完整的 `ssh` / `scp` 命令。
- **可选的 Windows RDP。** 按隧道开启：每次连接时为专用的本地账号设置新密码，断开后让密码失效。
- **稳定。** 失败按退避重试，睡眠唤醒和网络变化后自动恢复，崩溃后残留的会话下次启动时清理。
- **英文和简体中文。** 默认跟随系统语言，随时可以在"设置"里切换。

<details>
<summary>"连接信息"子菜单</summary>

<img src="docs/images/connection-info.zh-CN.png" width="380" alt="连接信息子菜单">

</details>

## 工作原理

```
 ssh / VS Code / RDP 客户端
          │  127.0.0.1:23001
          ▼
 ┌──────────────────────┐   stdio 上的 JSON-RPC   ┌───────────────────────┐
 │ ssmt（core，Go）      │◀───────────────────────▶│ SSM Tunnel.app（Swift）│
 │ 监听 · 转发           │                         │ 菜单栏界面             │
 └──────────┬───────────┘                         └───────────────────────┘
            │ session-manager-plugin
            ▼
   AWS Systems Manager ──▶ EC2 实例（SSM Agent）
```

所有工作都在 core（`ssmt`）里完成，它本身也是一个完整的 CLI。菜单栏 app 只是一个很薄的原生客户端：
以子进程方式启动 core，经管道通信；不监听任何 socket，也接触不到凭证。详见[设计文档](docs/ssm-tunnel-design.zh-CN.md)
和[协议](docs/rpc-protocol.zh-CN.md)。

## 系统要求

- app 需要 macOS 13 或更高版本。CLI 也可以在 Linux 和 Windows 上构建。
- AWS CLI v2，用于 SSO 登录。
- 实例装有 SSM Agent，实例角色带 `AmazonSSMManagedInstanceCore` 策略，并能连到 SSM（NAT 或 VPC 端点）。
  SSH 隧道还需要实例上有 `ec2-instance-connect`（Amazon Linux 和 Ubuntu 的官方 AMI 已预装）。
- IAM 权限：`ssm:StartSession`、`ssm:TerminateSession`、`ec2-instance-connect:SendSSHPublicKey`；实例发现还需要
  `ec2:DescribeInstances`、`ssm:DescribeInstanceInformation`、`ec2:DescribeRegions`。可直接使用的策略见
  [设计文档第 6 节](docs/ssm-tunnel-design.zh-CN.md#6-前提条件)。

`session-manager-plugin` 随 app 打包；CLI 使用 `PATH` 里的那一个。

## 安装

目前还没有发布二进制版本，需要从源码构建（需要 Go 和 Xcode）：

```sh
git clone <仓库地址> ssm-tunnel && cd ssm-tunnel
make macos-app            # 产物是 build/SSM Tunnel.app
open "build/SSM Tunnel.app"
```

只构建 CLI 用 `make build`，产物是 `build/ssmt`。

## 快速开始

1. 确认 `aws sts get-caller-identity --profile <profile>` 能正常返回。
2. 打开 SSM Tunnel，在菜单里选中你的 profile，依次点 **登录…** 和 **刷新实例列表**。
3. 在实例发现窗口里勾选实例，点 **写入**，隧道就出现在这个 profile 下面。
4. 点隧道 ▸ **连接**（或者按住 ⌥ 直接点这一行），然后让工具连 **连接信息** 里的地址。
5. 想用 `ssh <别名>` 的话，把 `Include ~/.ssh/ssm-tunnel/ssh_config` 加到 `~/.ssh/config` 的开头
   （SSH ▸ 复制 Include 行）。

命令行：

```sh
ssmt login dev
ssmt scan dev --apply          # 发现实例并写入配置
ssmt up web-1                  # 前台运行一条隧道，Ctrl-C 退出
ssh -p 23001 ec2-user@127.0.0.1
```

## 配置

`~/.config/ssm-tunnel/config.yaml`（由实例发现生成；随时可以手工编辑，保存后自动重新加载）：

```yaml
defaults:
  port_base: 23000     # 新隧道从这个端口开始分配
  idle_timeout: 30s    # 没有客户端连接这么久就断开；0 表示不断开
profiles:
  - profile: dev       # ~/.aws/config 里的 profile；这里不放凭证
    regions: [us-east-1, eu-west-1]
    tunnels:
      - name: web-1
        region: us-east-1
        target: i-0123456789abcdef0
        remote_port: 22
        local_port: 23001
        ssh:
          os_user: ec2-user
```

全部选项见[设计文档 4.1 节](docs/ssm-tunnel-design.zh-CN.md#41-配置文件)。

## 命令行

```
ssmt login [<profile>] / logout <profile>     登录、注销；不带参数时列出所有 profile
ssmt ls [--json]                              列出隧道及状态
ssmt scan <profile> [--apply]                 发现实例；--apply 才写入配置
ssmt up <name> [--no-idle-timeout] [--force]  前台运行一条隧道
ssmt info <name> [--json]                     连接信息（从不包含 RDP 密码）
ssmt key show|rotate                          app 管理的 SSH 密钥
ssmt hostkey forget <name>|--all|--stale      清除 known_hosts 里的主机密钥记录
ssmt rdp forget <name>                        删除 app 在实例上创建的 ssmt-* 账号
ssmt config path|check|reload                 配置文件
ssmt doctor                                   只读的自检
ssmt version [--json]                         版本、commit 和协议版本（也可以用 --version）
ssmt serve --stdio                            app 使用的 JSON-RPC 服务
```

CLI 的输出始终是英文。

## 安全

- 不保存凭证，界面管道里也不传凭证；RDP 密码只留在 core 的内存里，直接写进剪贴板，60 秒后清除。
- 只监听回环地址；端口已被其他进程占用时拒绝启动，不会共用。
- 任何会修改实例的操作（下发或删除 RDP 账号）都要先确认。
- 日志只存在本机，并且已脱敏。"关于"里的 **复制诊断信息** 只包含版本和路径，不含账号 ID 或实例 ID。

详见[设计文档第 7 节](docs/ssm-tunnel-design.zh-CN.md#7-安全基线mvp-也必须遵守)。

## 开发

```sh
make build lint test     # gofmt + go vet，go test -race ./...
make test-linux          # 在 Linux 容器里跑测试（需要 Docker）
make macos-app           # 打包 app
```

目录：`cmd/ssmt` 和 `internal/`（core 与 CLI）、`ui/macos`（Swift app）、`ui/windows`（计划中）、
`docs`（设计、协议、[界面示意稿](docs/ssm-tunnel-mockup.zh-CN.html)）、`tools`（验证脚本）。
贡献约定（包括如何新增界面文字）见 [CLAUDE.md](CLAUDE.md) 和 [ui/macos/README.zh-CN.md](ui/macos/README.zh-CN.md)。

## 状态

macOS 和 CLI 已经对真实 AWS 账号做过 SSH 端到端测试。Linux 跑通了全部单元测试；Windows 做了交叉编译和 vet，
原生界面在计划中。RDP 凭据下发还需要在真实的 Windows 实例上测试。待定事项见
[设计文档第 10 节](docs/ssm-tunnel-design.zh-CN.md#10-待验证和待决定的事项)。

## 许可证

[Apache License 2.0](LICENSE)，另见 [NOTICE](NOTICE)。

所有 Go 依赖都是宽松许可证（Apache-2.0、BSD-3-Clause、MIT），没有 copyleft 许可证。随 app 打包的 AWS
`session-manager-plugin` 是独立程序，适用它自己的条款（见它的 LICENSE 和 NOTICE）。它们的许可文本都随 app 附带（关于 ▸ 第三方许可）；Go 模块的清单由
`tools/gennotices` 生成。
