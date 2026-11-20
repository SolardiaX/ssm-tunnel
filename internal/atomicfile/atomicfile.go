// Package atomicfile atomically replaces files using a temp file in the same directory + rename.
// Readers see either the old content or the new content, never a half-written file.
package atomicfile

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// Write atomically writes data to path with mode perm.
func Write(path string, data []byte, perm fs.FileMode) error {
	return write(path, data, perm, nil)
}

// WritePreserving atomically replaces an existing file, keeping its original mode and owner.
// A missing file is created with defaultPerm. If the owner cannot be preserved (e.g. the file belongs
// to another user) it returns an error without writing.
func WritePreserving(path string, data []byte, defaultPerm fs.FileMode) error {
	fi, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return write(path, data, defaultPerm, nil)
	}
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return &fs.PathError{Op: "write", Path: path, Err: errors.New("not a regular file")}
	}
	return write(path, data, fi.Mode().Perm(), fi)
}

func write(path string, data []byte, perm fs.FileMode, keepOwnerOf fs.FileInfo) (err error) {
	// Follow symlinks: replace the link target rather than turning the link itself into a regular file.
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
