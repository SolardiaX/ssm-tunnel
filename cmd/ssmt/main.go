// ssmt 是 core 和 CLI 共用的二进制（设计文档 5.2、5.5）。
// 第一阶段只交付 CLI；`ssmt serve --stdio` 是给各平台界面用的 JSON-RPC 入口。
package main

import (
	"fmt"
	"os"

	"ssm-tunnel/internal/cli"
)

func main() {
	code, err := cli.Run(os.Args[1:])
	if err != nil && err.Error() != "" {
		fmt.Fprintln(os.Stderr, "ssmt:", err)
	}
	os.Exit(code)
}
