package clipboard

import (
	"errors"
	"fmt"
	"os"
	"testing"
)

// 每个测试用一个临时命名的私有剪贴板，绝不碰用户的系统剪贴板。
func privateBoard(t *testing.T) *Board {
	b := &Board{Name: fmt.Sprintf("io.github.solardiax.ssm-tunnel.test.%d.%s", os.Getpid(), t.Name())}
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
		t.Fatalf("写入的内容 %q", got)
	}
	b.mu.Lock()
	gen := b.gen
	b.mu.Unlock()
	if !b.ClearIfUnchanged(gen) {
		t.Fatal("没人改过时应清除")
	}
	if got, ok := readForTest(b.Name); ok && got != "" {
		t.Fatalf("应已清除：%q", got)
	}
}

// 用户在这 60 秒里复制了别的东西：不能清掉。
func TestDoesNotClearUserContent(t *testing.T) {
	b := privateBoard(t)
	if err := b.WriteSecret("s3cret"); errors.Is(err, ErrUnsupported) {
		t.Skip(err)
	}
	b.mu.Lock()
	gen := b.gen
	b.mu.Unlock()
	writeConcealed(b.Name, "用户自己复制的内容") // 模拟别的程序写入（changeCount 变了）
	b.mu.Lock()
	b.gen = gen // 恢复成我们那次写入的记录
	b.mu.Unlock()
	if b.ClearIfUnchanged(gen) {
		t.Fatal("剪贴板被别人改过，不应清除")
	}
	if got, _ := readForTest(b.Name); got != "用户自己复制的内容" {
		t.Fatalf("用户的内容被清掉了：%q", got)
	}
}

// 又写了一次密码：旧的计时不能清掉新的。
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
		t.Fatal("旧的计时不应清掉新写入的密码")
	}
	if got, _ := readForTest(b.Name); got != "new" {
		t.Fatalf("%q", got)
	}
}
