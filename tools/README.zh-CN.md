[English](README.md) | 简体中文

# tools

用于开发和在真实 AWS 账号上做验证的脚本。

测试环境：在测试账号里准备一个私有子网的 VPC（能访问 SSM，不开入站端口），放一台 Ubuntu 和一台 Windows 实例，做端到端测试。
Windows 实例是 4.11 唯一还没验证过的那部分所必需的。环境通过环境变量传入：

| 变量 | 说明 |
|---|---|
| `SSMT_TEST_PROFILE` | `~/.aws/config` 里的 profile 名 |
| `SSMT_TEST_REGION` | 测试实例所在 region |
| `SSMT_TEST_INSTANCE` | 测试实例 ID（Linux，装有 `ec2-instance-connect`） |
| `SSMT_TEST_ACCOUNT` | 账号 ID，仅 `verify-iam-policy.sh` 需要 |

`session-manager-plugin` 的路径仍写死为 `/usr/local/bin/session-manager-plugin`。

| 文件 | 用途 |
|---|---|
| `fetch-plugin.sh` | 下载并校验随 app 打包的 session-manager-plugin（锁定版本、哈希、Amazon 签名），见 `third_party/session-manager-plugin/README.zh-CN.md` |
| `test-linux.sh` | 在 Linux 容器里跑测试（`make test-linux`）：本机交叉编译测试二进制，容器里不需要 Go；用普通用户跑、仓库只读挂载 |
| `gen-icon.swift` | 生成 macOS app 图标 `ui/macos/Resources/AppIcon.icns`（CoreGraphics 自己画，不用 SF Symbols）：`swift tools/gen-icon.swift ui/macos/Resources/AppIcon.icns` |
| `genmockup/` | 生成界面示意稿 `docs/ssm-tunnel-mockup.html`（英文）和 `docs/ssm-tunnel-mockup.zh-CN.html`（中文）。文字取自 app 的字符串表（`ui/macos/Resources/*.lproj/Localizable.strings`），菜单由移植自 Swift 代码的逻辑生成，所以界面改动后同步修改它，然后运行：`go run ./tools/genmockup`（可选参数：输出目录，默认 `docs/`）。缺字符串 key 时直接报错 |
| `gennotices/` | `go run ./tools/gennotices [--json]` 输出链接进 `ssmt` 的所有 Go 模块的许可证和 NOTICE 文件，供二进制分发使用；`ui/macos/build-app.sh` 把它写进 `Contents/Resources/Licenses/THIRD-PARTY-NOTICES.txt`。`--json` 输出 app 许可证窗口用的组件列表。某个模块没有许可证文件或许可证无法识别时报错 |
| `demostate/` | 生成 `readme-shots.sh` 用的虚构演示数据 |
| `readme-shots.sh` | 用虚构的演示数据拍 README 里的菜单截图（需要 Debug 构建；只截菜单窗口） |
| `verify-plugin.sh` | 验证 `session-manager-plugin` 的直接启动参数、`localPortNumber=0`、`HostKeyAlias` 行为。结论已写入设计文档 4.5 / 4.6 |
| `verify-iam-policy.sh` | 建一个只挂最小权限策略的临时 IAM 角色，跑完整流程验证策略够不够用，测完自动删除角色。结论已写入设计文档第 6 节 |

两个 verify 脚本都会在 AWS 上创建真实资源（IAM 角色、SSM 会话、推送 SSH 公钥），跑之前看清楚脚本内容。
`verify-iam-policy.sh` 目前只覆盖 Linux 实例；4.11 的 `AWS-StartNonInteractiveCommand` 需要一台 Windows 实例才能验。
设计文档里的小节编号可能随版本变动，脚本注释里引用的章节号以 `docs/ssm-tunnel-design.zh-CN.md` 为准。
