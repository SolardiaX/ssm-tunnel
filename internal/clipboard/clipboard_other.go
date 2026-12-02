//go:build !(darwin && cgo)

package clipboard

// Windows SetClipboardData comes with the Windows UI (phase 3). The Linux CLI phase does not use the clipboard;
// ssmt connect prints the password to the terminal (4.11).

func writeConcealed(string, string) (int64, error) { return 0, ErrUnsupported }
func changeCount(string) (int64, error)            { return 0, ErrUnsupported }
func clear(string)                                 {}
func readForTest(string) (string, bool)            { return "", false }
func releaseForTest(string)                        {}
