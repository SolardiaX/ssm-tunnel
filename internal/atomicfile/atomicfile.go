// Package atomicfile 用"同目录临时文件 + rename"原子替换文件。
// 读者要么看到旧内容，要么看到新内容，不会看到写了一半的文件。
package atomicfile

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// Write 原子地把 data 写到 path，权限为 perm。
func Write(path string, data []byte, perm fs.FileMode) error {
	return write(path, data, perm, nil)
}

// WritePreserving 原子地替换一个已存在的文件，保持它原有的权限和属主。
// 文件不存在时按 defaultPerm 创建。属主无法保持（比如文件属于别的用户）时报错，不写入。
func WritePreserving(path string, data []byte, defaultPerm fs.FileMode) error {
	fi, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return write(path, data, defaultPerm, nil)
	}
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return &fs.PathError{Op: "write", Path: path, Err: errors.New("不是普通文件")}
	}
	return write(path, data, fi.Mode().Perm(), fi)
}

func write(path string, data []byte, perm fs.FileMode, keepOwnerOf fs.FileInfo) (err error) {
	// 跟随符号链接，替换的是链接指向的文件，而不是把链接本身换成普通文件。
	if real, e := filepath.EvalSymlinks(path); e == nil {
		path = real
	}
	dir, base := filepath.Split(path)
	if dir == "" {
		dir = "."
	}
	tmp, err := os.CreateTemp(dir, "."+base+".tmp-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			tmp.Close()
			os.Remove(tmp.Name())
		}
	}()
	if err = tmp.Chmod(perm); err != nil {
		return err
	}
	if keepOwnerOf != nil {
		if err = chownLike(tmp, keepOwnerOf); err != nil {
			return err
		}
	}
	if _, err = tmp.Write(data); err != nil {
		return err
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
