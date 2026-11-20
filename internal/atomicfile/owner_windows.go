//go:build windows

package atomicfile

import (
	"io/fs"
	"os"
)

// On Windows a new file inherits the directory ACL and is owned by the current user; nothing extra to do.
func chownLike(*os.File, fs.FileInfo) error { return nil }
