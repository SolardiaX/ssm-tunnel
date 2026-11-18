# ssm-tunnel

把 SSM Session Manager 端口转发映射到 `127.0.0.1` 的固定端口，SSH 连接时自动经 EC2 Instance Connect 推送公钥。
现有工具（ssh、VS Code、Termius、Royal TSX、mstsc 等）连固定地址即可使用，实例不需要 key pair、公网 IP 或入站端口。

- 设计文档：[`docs/ssm-tunnel-design.md`](docs/ssm-tunnel-design.md)
- 界面示意稿：[`docs/ssm-tunnel-mockup.html`](docs/ssm-tunnel-mockup.html)

## 目录结构

```
cmd/ssmt/              core 与 CLI 共用的二进制入口（5.2、5.5）
internal/
  cli/                 命令集与退出码（5.5）
  paths/               各平台文件位置（4.1）
  config/              配置加载、校验、写入、热加载（4.1、4.3、4.8）
  state/               state.json 与 pids/（4.1、4.9）
  filelock/            跨进程共享状态锁，sidecar 文件（4.9）
  auth/                profile 类型识别与登录（4.2）
  discovery/           实例发现与取名、端口分配（4.3）
  tunnel/              隧道生命周期、双栈监听、空闲断开、终止原因（4.5、4.7）
  relay/               双向字节转发（4.5）
  plugin/              session-manager-plugin 子进程管理（4.5）
  session/             AWS 侧孤儿会话判定与清理（4.5）
  sshkey/              app 管理的密钥与公钥推送（4.6）
  knownhosts/          known_hosts 清理（4.6）
  sshconfig/           只含数据的 ssh_config 片段（4.10.2）
  connectinfo/         连接信息（4.10.1）
  rdp/                 Windows RDP 凭据下发（4.11）
  netwatch/            睡眠唤醒与网络变化（4.12）
  probe/               三层存活探测（4.13）
  rpc/                 界面 ↔ core 的 JSON-RPC over stdio（5.4）
  doctor/              启动自检（4.9）
ui/macos/              Swift 托盘界面（阶段 2）
ui/windows/            C# / WPF 托盘界面（阶段 3）
third_party/           随 app 打包的 session-manager-plugin
tools/                 设计阶段的验证脚本
```

## 构建

```sh
make build   # 产物在 build/ssmt
make test    # go test -race ./...
make lint    # gofmt + go vet
```

## 推进顺序

阶段 1 是 core + CLI（Go），之后依次是 macOS 界面、Windows 界面。详见设计文档第 11 节。
