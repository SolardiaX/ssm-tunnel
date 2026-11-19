// Package clipboard 让 core 自己写系统剪贴板（设计文档 4.11）：RDP 密码全程只在 core 的内存和系统剪贴板里，
// 界面拿不到明文。必须用系统原生 API，不能调用 pbcopy 这类外部命令（第 7 节第 8 条）。
package clipboard

import (
	"errors"
	"sync"
	"time"
)

// ErrUnsupported 表示当前平台还没有实现。
var ErrUnsupported = errors.New("当前平台还不支持由 core 写剪贴板")

// ClearAfter 是写入密码后自动清除的时间。
const ClearAfter = 60 * time.Second

// Board 是一个剪贴板。Name 为空表示系统剪贴板；测试用一个临时命名的私有剪贴板，绝不碰用户的系统剪贴板。
type Board struct {
	Name string
	mu   sync.Mutex
	gen  int64 // 最近一次写入时剪贴板的 changeCount
}

// WriteSecret 写入一段机密文本，ClearAfter 后如果剪贴板没有被别人改过就清除。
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

// ClearIfUnchanged 只有剪贴板在 gen 之后没有被写过时才清除：用户期间复制了别的内容，就不动。
// 用 changeCount 判断，不需要把剪贴板内容读出来比对。返回是否清除了。
func (b *Board) ClearIfUnchanged(gen int64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if gen != b.gen {
		return false // 之后又写过一次密码，由那一次的计时负责
	}
	cur, err := changeCount(b.Name)
	if err != nil || cur != gen {
		return false
	}
	clear(b.Name)
	return true
}
