// Package logfile provides size-rotated log files (design doc section 7, item 10: logs must not record
// tokens or StartSession responses, and logs must be rotated).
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

// By default each file is 5 MB and 5 are kept (name, name.1 ... name.4).
const (
	DefaultMaxBytes = 5 << 20
	DefaultKeep     = 5
)

// Writer is a size-rotated log file. It redacts before writing and is safe for concurrent use.
type Writer struct {
	path     string
	maxBytes int64
	keep     int

	mu   sync.Mutex
	f    *os.File
	size int64
}

// Open opens (or creates) the log file. The directory is 0700 and the file 0600.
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

// rotate shifts name -> name.1 -> ... -> name.(keep-1), dropping the oldest. The caller holds the lock.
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

// Close closes the file.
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
	// The token in the StartSession response (the plugin's command-line argument is this JSON).
	// slog's text format escapes quotes as \", so both forms must match.
	reTokenJSON = regexp.MustCompile(`(\\?"TokenValue\\?"\s*:\s*\\?")[^"\\]*(\\?")`)
	// Very long base64 strings: session tokens and STS SessionTokens are hundreds of characters. Normal
	// log lines never contain strings this long.
	reLongB64 = regexp.MustCompile(`[A-Za-z0-9+/]{120,}={0,2}`)
	// Access Key ID of temporary credentials.
	reAccessKey = regexp.MustCompile(`\b(ASIA|AKIA)[A-Z0-9]{16}\b`)
)

// Redact removes credentials that must not appear in logs. Our own logs should never carry tokens;
// this layer is a safety net.
func Redact(p []byte) []byte {
	out := reTokenJSON.ReplaceAll(p, []byte(`${1}<REDACTED>${2}`))
	out = reLongB64.ReplaceAll(out, []byte("<REDACTED>"))
	return reAccessKey.ReplaceAll(out, []byte("${1}<REDACTED>"))
}

// Logger returns a slog.Logger writing to w (text format, with timestamps). A nil w discards output.
func Logger(w io.Writer) *slog.Logger {
	if w == nil {
		return slog.New(slog.DiscardHandler)
	}
	return slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: slog.LevelInfo}))
}
