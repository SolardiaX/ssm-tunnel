package atomicfile

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestWrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f")
	if err := Write(path, []byte("v1"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Write(path, []byte("v2"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(path)
	if string(got) != "v2" {
		t.Fatalf("内容 %q", got)
	}
	if runtime.GOOS != "windows" {
		if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
			t.Fatalf("权限 %v", fi.Mode().Perm())
		}
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Fatalf("不应残留临时文件：%v", entries)
	}
}

func TestWritePreservingKeepsMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 不用 Unix 权限位")
	}
	path := filepath.Join(t.TempDir(), "known_hosts")
	os.WriteFile(path, []byte("old"), 0o644)
	if err := WritePreserving(path, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o644 {
		t.Fatalf("应保持原有权限 0644，实际 %v", fi.Mode().Perm())
	}
}

func TestWriteFollowsSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 上创建符号链接需要权限")
	}
	dir := t.TempDir()
	real := filepath.Join(dir, "real")
	link := filepath.Join(dir, "link")
	os.WriteFile(real, []byte("v1"), 0o600)
	os.Symlink(real, link)
	if err := WritePreserving(link, []byte("v2"), 0o600); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Lstat(link); fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("符号链接本身不应被替换成普通文件")
	}
	if got, _ := os.ReadFile(real); string(got) != "v2" {
		t.Fatalf("应写入链接指向的文件：%q", got)
	}
}
