//go:build windows

package atomicfile

import (
	"io/fs"
	"os"
)

// Windows 上新文件继承所在目录的 ACL，属主就是当前用户，不做额外处理。
func chownLike(*os.File, fs.FileInfo) error { return nil }
