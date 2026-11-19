// Package logfile 是按大小轮转的日志文件（设计文档第 7 节第 10 条：日志里不记录 token 和
// StartSession 的返回内容，日志要做轮转）。
package logfile

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sync"
)

// 默认每个文件 5 MB，保留 5 个（name、name.1 … name.4）。
const (
	DefaultMaxBytes = 5 << 20
	DefaultKeep     = 5
)

// Writer 是一个按大小轮转的日志文件。写入前做脱敏。并发安全。
type Writer struct {
	path     string
	maxBytes int64
	keep     int

	mu   sync.Mutex
	f    *os.File
	size int64
}

// Open 打开（或创建）日志文件。目录 0700，文件 0600。
func Open(path string, maxBytes int64, keep int) (*Writer, error) {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	if keep <= 0 {
		keep = DefaultKeep
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	w := &Writer{path: path, maxBytes: maxBytes, keep: keep}
	if err := w.open(); err != nil {
		return nil, err
	}
	return w, nil
}

func (w *Writer) open() error {
	f, err := os.OpenFile(w.path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	w.f, w.size = f, fi.Size()
	return nil
}

// rotate 把 name → name.1 → … → name.(keep-1)，最老的丢掉。调用方持有锁。
func (w *Writer) rotate() error {
	w.f.Close()
	os.Remove(fmt.Sprintf("%s.%d", w.path, w.keep-1))
	for i := w.keep - 2; i >= 1; i-- {
		os.Rename(fmt.Sprintf("%s.%d", w.path, i), fmt.Sprintf("%s.%d", w.path, i+1))
	}
	os.Rename(w.path, w.path+".1")
	return w.open()
}

func (w *Writer) Write(p []byte) (int, error) {
	clean := Redact(p)
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.f == nil {
		return 0, os.ErrClosed
	}
	if w.size > 0 && w.size+int64(len(clean)) > w.maxBytes {
		if err := w.rotate(); err != nil {
			return 0, err
		}
	}
	n, err := w.f.Write(clean)
	w.size += int64(n)
	if err != nil {
		return 0, err
	}
	return len(p), nil
}

// Close 关闭文件。
func (w *Writer) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.f == nil {
		return nil
	}
	err := w.f.Close()
	w.f = nil
	return err
}

var (
	// StartSession 的返回内容里的 token（plugin 的命令行参数就是这段 JSON）。
	// slog 的文本格式会把引号转义成 \"，两种写法都要匹配。
	reTokenJSON = regexp.MustCompile(`(\\?"TokenValue\\?"\s*:\s*\\?")[^"\\]*(\\?")`)
	// 很长的 base64 串：会话 token、STS 的 SessionToken 都是几百个字符。正常日志里不会出现这么长的串。
	reLongB64 = regexp.MustCompile(`[A-Za-z0-9+/]{120,}={0,2}`)
	// 临时凭证的 Access Key ID。
	reAccessKey = regexp.MustCompile(`\b(ASIA|AKIA)[A-Z0-9]{16}\b`)
)

// Redact 去掉日志里不该出现的凭证。我们自己的日志本来就不该带 token，这一层是兜底。
func Redact(p []byte) []byte {
	out := reTokenJSON.ReplaceAll(p, []byte(`${1}<REDACTED>${2}`))
	out = reLongB64.ReplaceAll(out, []byte("<REDACTED>"))
	return reAccessKey.ReplaceAll(out, []byte("${1}<REDACTED>"))
}

// Logger 返回写到 w 的 slog.Logger（文本格式，带时间）。w 为 nil 时丢弃。
func Logger(w io.Writer) *slog.Logger {
	if w == nil {
		return slog.New(slog.DiscardHandler)
	}
	return slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: slog.LevelInfo}))
}
