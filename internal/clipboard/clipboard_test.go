package clipboard

import (
	"errors"
	"fmt"
	"os"
	"testing"
)

// Each test uses a temporarily named private pasteboard and never touches the user's system clipboard.
func privateBoard(t *testing.T) *Board {
	b := &Board{Name: fmt.Sprintf("org.ssm-tunnel.test.%d.%s", os.Getpid(), t.Name())}
	t.Cleanup(func() { releaseForTest(b.Name) })
	return b
}

func TestWriteAndClearIfUnchanged(t *testing.T) {
	b := privateBoard(t)
	if err := b.WriteSecret("s3cret-Aa1!"); errors.Is(err, ErrUnsupported) {
		t.Skip(err)
	} else if err != nil {
		t.Fatal(err)
	}
	if got, ok := readForTest(b.Name); !ok || got != "s3cret-Aa1!" {
		t.Fatalf("written content %q", got)
	}
	b.mu.Lock()
	gen := b.gen
	b.mu.Unlock()
	if !b.ClearIfUnchanged(gen) {
		t.Fatal("should clear when nobody changed it")
	}
	if got, ok := readForTest(b.Name); ok && got != "" {
		t.Fatalf("should be cleared: %q", got)
	}
}

// The user copied something else within the 60 seconds: must not clear it.
func TestDoesNotClearUserContent(t *testing.T) {
	b := privateBoard(t)
	if err := b.WriteSecret("s3cret"); errors.Is(err, ErrUnsupported) {
		t.Skip(err)
	}
	b.mu.Lock()
	gen := b.gen
	b.mu.Unlock()
	writeConcealed(b.Name, "content the user copied") // simulate another program writing (changeCount changes)
	b.mu.Lock()
	b.gen = gen // restore the record of our own write
	b.mu.Unlock()
	if b.ClearIfUnchanged(gen) {
		t.Fatal("clipboard was changed by someone else; should not clear")
	}
	if got, _ := readForTest(b.Name); got != "content the user copied" {
		t.Fatalf("user content was cleared: %q", got)
	}
}

// A password was written again: the old timer must not clear the new one.
func TestNewerWriteWins(t *testing.T) {
	b := privateBoard(t)
	if err := b.WriteSecret("old"); errors.Is(err, ErrUnsupported) {
		t.Skip(err)
	}
	b.mu.Lock()
	old := b.gen
	b.mu.Unlock()
	b.WriteSecret("new")
	if b.ClearIfUnchanged(old) {
		t.Fatal("old timer should not clear the newly written password")
	}
	if got, _ := readForTest(b.Name); got != "new" {
		t.Fatalf("%q", got)
	}
}
