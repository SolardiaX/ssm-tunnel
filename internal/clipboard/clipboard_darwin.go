//go:build darwin && cgo

package clipboard

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework AppKit
#import <AppKit/AppKit.h>
#include <stdlib.h>

static NSPasteboard *board(const char *name) {
	if (name == NULL || name[0] == 0) return [NSPasteboard generalPasteboard];
	return [NSPasteboard pasteboardWithName:[NSString stringWithUTF8String:name]];
}

// Returns the new changeCount after writing, or -1 on failure.
// org.nspasteboard.ConcealedType tells clipboard managers the content is secret and must not be kept in history (nspasteboard.org convention).
static long writeConcealed(const char *name, const char *text) {
	@autoreleasepool {
		NSPasteboard *pb = board(name);
		[pb clearContents];
		NSPasteboardItem *item = [[NSPasteboardItem alloc] init];
		[item setString:[NSString stringWithUTF8String:text] forType:NSPasteboardTypeString];
		[item setString:@"" forType:@"org.nspasteboard.ConcealedType"];
		if (![pb writeObjects:@[item]]) return -1;
		return (long)[pb changeCount];
	}
}

static long changeCount(const char *name) {
	@autoreleasepool { return (long)[board(name) changeCount]; }
}

static void clearBoard(const char *name) {
	@autoreleasepool { [board(name) clearContents]; }
}

// Test-only: read the content back. Production code never reads the clipboard.
static char *readString(const char *name) {
	@autoreleasepool {
		NSString *s = [board(name) stringForType:NSPasteboardTypeString];
		return s == nil ? NULL : strdup([s UTF8String]);
	}
}

static void releaseBoard(const char *name) {
	@autoreleasepool {
		if (name != NULL && name[0] != 0) [board(name) releaseGlobally];
	}
}
*/
import "C"

import (
	"errors"
	"unsafe"
)

func cstr(s string) (*C.char, func()) {
	if s == "" {
		return nil, func() {}
	}
	c := C.CString(s)
	return c, func() { C.free(unsafe.Pointer(c)) }
}

func writeConcealed(name, s string) (int64, error) {
	n, freeN := cstr(name)
	defer freeN()
	t := C.CString(s)
	defer func() {
		// Avoid leaving a plaintext copy outside the Go heap.
		b := unsafe.Slice((*byte)(unsafe.Pointer(t)), len(s))
		for i := range b {
			b[i] = 0
		}
		C.free(unsafe.Pointer(t))
	}()
	gen := C.writeConcealed(n, t)
	if gen < 0 {
		return 0, errors.New("failed to write clipboard")
	}
	return int64(gen), nil
}

func changeCount(name string) (int64, error) {
	n, freeN := cstr(name)
	defer freeN()
	return int64(C.changeCount(n)), nil
}

func clear(name string) {
	n, freeN := cstr(name)
	defer freeN()
	C.clearBoard(n)
}

func readForTest(name string) (string, bool) {
	n, freeN := cstr(name)
	defer freeN()
	p := C.readString(n)
	if p == nil {
		return "", false
	}
	defer C.free(unsafe.Pointer(p))
	return C.GoString(p), true
}

func releaseForTest(name string) {
	n, freeN := cstr(name)
	defer freeN()
	C.releaseBoard(n)
}
