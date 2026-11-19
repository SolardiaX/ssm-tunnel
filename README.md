# ssm-tunnel

把 SSM Session Manager 端口转发映射到 `127.0.0.1` 的固定端口，SSH 连接时自动经 EC2 Instance Connect 推送公钥。
现有工具（ssh、VS Code、Termius、Royal TSX、mstsc 等）连固定地址即可使用，实例不需要 key pair、公网 IP 或入站端口。

- 设计文档：[`docs/ssm-tunnel-design.md`](docs/ssm-tunnel-design.md)
- 界面示意稿：[`docs/ssm-tunnel-mockup.html`](docs/ssm-tunnel-mockup.html)

## 目录结构

```
cmd/ssmt/              core 与 CLI 共用的二进制入口（5.2、5.5）
internal/
  cli/                 命令集与退出码（5.5）；serve 是界面用的 JSON-RPC 服务
  core/                连接流程的唯一实现；Manager 管理多条隧道（serve 用）
  rpc/                 每行一条的 JSON-RPC 2.0，双向调用（5.4）
  paths/               各平台文件位置（4.1）
  config/              配置解析校验、追加写入（逐字节保留原文）、热加载与差异比较（4.1、4.3、4.8）
  state/               state.json 与 pids/ 进程记录（4.1、4.9）
  atomicfile/          临时文件 + rename 的原子写入
  filelock/            跨进程共享状态锁，打在旁置文件上（4.9）
  proc/                进程存活、完整可执行文件名、父进程、结束进程
  auth/                profile 类型识别、登录与身份（4.2）
  discovery/           实例发现、取名、端口分配、按实例 ID 去重（4.3）
  tunnel/              双栈监听、隧道生命周期、空闲断开、终止原因、重试（4.5、4.7）
  relay/               双向字节转发与 accept 循环（4.5）
  plugin/              session-manager-plugin 子进程管理（4.5）
  session/             StartSession / TerminateSession、PingStatus 预检、启动清理（4.5）
  sshkey/              app 管理的密钥与公钥推送（4.6）
  knownhosts/          known_hosts 清理（4.6）
  sshconfig/           只含数据的 ssh_config 片段（4.10.2）
  connectinfo/         连接信息（4.10.1）
  rdp/                 Windows RDP 凭据下发（4.11）
  netwatch/            睡眠唤醒与网络变化（4.12）
  probe/               存活探测（4.13）
ui/macos/              Swift 托盘界面（阶段 2）
ui/windows/            C# / WPF 托盘界面（阶段 3）
third_party/           随 app 打包的 session-manager-plugin
tools/                 设计阶段的验证脚本
docs/                  设计文档、界面示意稿、JSON-RPC 协议
```

## 命令

```
ssmt login [<profile>] / logout <profile>     登录、注销；不带参数列出所有 profile
ssmt ls [--json]                              列出所有隧道及状态
ssmt scan <profile> [--apply]                 扫描实例；--apply 才写入配置
ssmt up <name> [--no-idle-timeout] [--force]  前台建立隧道并转发，Ctrl-C 退出
ssmt info <name> [--json]                     连接信息（不含 RDP 密码）
ssmt key show|rotate                          app 管理的 SSH 密钥
ssmt hostkey forget <name>|--all|--stale      清除 known_hosts 里的主机密钥记录
ssmt rdp forget <name>                        删除实例上 app 创建的 ssmt-* 账号
ssmt config path|check|reload                 配置文件
ssmt doctor                                   启动自检（只读）
ssmt serve --stdio                            界面用的 JSON-RPC 服务，见 docs/rpc-protocol.md
```

## 尚未验证

macOS 上做过对真实 AWS 的端到端测试（SSH 隧道）；Linux 在容器里跑过全部单元测试；Windows 只做了交叉编译的 `go vet`，要靠 CI 第一次真正运行。
需要实测的项目见设计文档第 10 节，其中 RDP 凭据下发（4.11）必须有一台 Windows 实例。

## 构建

```sh
make build   # 产物在 build/ssmt，版本号取自 git describe
make test    # go test -race ./...
make lint    # gofmt + go vet
make test-linux  # 在 Linux 容器里跑测试（需要 Docker）
make macos-app   # macOS 托盘 app（需要 Xcode）
```

CI（`.github/workflows/ci.yml`）在 Linux、macOS、Windows 上跑 `go test -race`，并完整打包一次 macOS app。

## 推进顺序

阶段 1 是 core + CLI（Go），之后依次是 macOS 界面、Windows 界面。详见设计文档第 11 节。
