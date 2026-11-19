//go:build !(darwin && cgo)

package clipboard

// Windows 的 SetClipboardData 随 Windows 界面一起做（阶段 3）；Linux 的 CLI 阶段不用剪贴板，
// ssmt up 直接把密码打到终端（4.11）。

func writeConcealed(string, string) (int64, error) { return 0, ErrUnsupported }
func changeCount(string) (int64, error)            { return 0, ErrUnsupported }
func clear(string)                                 {}
func readForTest(string) (string, bool)            { return "", false }
func releaseForTest(string)                        {}
