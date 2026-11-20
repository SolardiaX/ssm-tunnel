[English](README.md) | 简体中文

# session-manager-plugin

随 app 打包的锁定版本（Apache 2.0，NOTICE、LICENSE、THIRD-PARTY 随二进制一起放进 app 包）。

| 文件 | 入库 | 说明 |
|---|---|---|
| `VERSION` | ✓ | 锁定的版本。直接启动的参数格式只在这个版本上实测过（设计文档 4.5），升级前要重新验证 |
| `SHA256SUMS` | ✓ | 下载包的 SHA-256 |
| `session-manager-plugin`、`NOTICE`、`LICENSE`、`THIRD-PARTY` | ✗ | 由 `tools/fetch-plugin.sh` 下载生成，`build-app.sh` 缺少时会自动调用 |

```sh
tools/fetch-plugin.sh          # 下载、校验哈希和签名、合成通用二进制
tools/fetch-plugin.sh --pin    # 升级版本后第一次运行：签名校验通过后记下新哈希，提交 SHA256SUMS
```

校验三层：下载包的哈希与 `SHA256SUMS` 一致；二进制是 Amazon 的 Developer ID 签名（Team ID `94KV3E626L`）且 `codesign` 严格校验通过；包里的版本号一致。
