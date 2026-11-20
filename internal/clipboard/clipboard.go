// Package clipboard lets the core write the system clipboard itself (design doc 4.11): the RDP password only
// ever lives in core memory and the system clipboard, and the UI never sees the plaintext. It must use the
// native system API, not external commands such as pbcopy (section 7, item 8).
package clipboard

import (
	"errors"
	"sync"
	"time"
)

// ErrUnsupported means the current platform is not implemented yet.
var ErrUnsupported = errors.New("core clipboard writes are not supported on this platform yet")

// ClearAfter is how long after writing a password it is automatically cleared.
const ClearAfter = 60 * time.Second

// Board is a clipboard. An empty Name means the system clipboard; tests use a temporarily named private
// pasteboard and never touch the user's system clipboard.
type Board struct {
	Name string
	mu   sync.Mutex
	gen  int64 // clipboard changeCount at the most recent write
}

// WriteSecret writes secret text and clears it after ClearAfter if nobody else has changed the clipboard.
func (b *Board) WriteSecret(s string) error {
	gen, err := writeConcealed(b.Name, s)
	if err != nil {
		return err
	}
	b.mu.Lock()
	b.gen = gen
	b.mu.Unlock()
	time.AfterFunc(ClearAfter, func() { b.ClearIfUnchanged(gen) })
	return nil
}

// ClearIfUnchanged clears the clipboard only if it has not been written since gen: if the user copied
// something else in the meantime, it is left alone. It compares changeCount, so the content never needs
// to be read back. It reports whether it cleared.
func (b *Board) ClearIfUnchanged(gen int64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if gen != b.gen {
		return false // a later password write owns the clear via its own timer
	}
	cur, err := changeCount(b.Name)
	if err != nil || cur != gen {
		return false
	}
	clear(b.Name)
	return true
}
