//go:build !darwin && !linux && !windows

package proc

func Alive(int) bool              { return false }
func ExeName(int) (string, error) { return "", ErrUnsupported }
func Parent(int) (int, error)     { return 0, ErrUnsupported }
