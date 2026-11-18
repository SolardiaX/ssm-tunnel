package relay

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"time"
)

// DefaultLinger 是一个方向结束后，等另一个方向自然结束的上限。
const DefaultLinger = 30 * time.Second

type closeWriter interface{ CloseWrite() error }

// Pipe 在 a 和 b 之间双向搬运字节，直到两个方向都结束才返回，返回前关闭两端。
//
// 一个方向读到 EOF 时，只对目标端做半关闭（CloseWrite），另一个方向继续搬运——
// 否则会截断 SSH 的半关闭（`ssh host 'cat > f' < bigfile` 这类命令）。
// 另一个方向在 linger 内仍未结束就强制关闭两端，防止一方永不 EOF。linger <= 0 表示用 DefaultLinger。
//
// 返回值是 a→b 和 b→a 各自搬运的字节数。
func Pipe(a, b net.Conn, linger time.Duration) (aToB, bToA int64) {
	if linger <= 0 {
		linger = DefaultLinger
	}
	type result struct {
		dir int
		n   int64
	}
	// 容量必须等于生产者数量：提前返回时，落后的 goroutine 还要 send，无缓冲会让它永久阻塞。
	done := make(chan result, 2)
	cp := func(dir int, dst, src net.Conn) {
		n, _ := io.Copy(dst, src)
		if cw, ok := dst.(closeWriter); ok {
			cw.CloseWrite()
		} else {
			dst.Close()
		}
		done <- result{dir, n}
	}
	go cp(0, b, a)
	go cp(1, a, b)

	var n [2]int64
	first := <-done
	n[first.dir] = first.n

	timer := time.NewTimer(linger)
	defer timer.Stop()
	select {
	case second := <-done:
		n[second.dir] = second.n
	case <-timer.C:
		a.Close()
		b.Close()
		second := <-done
		n[second.dir] = second.n
	}
	a.Close()
	b.Close()
	return n[0], n[1]
}

// Serve 在 l 上循环 accept，每个连接交给 handle 在独立的 goroutine 里处理。
//
// 只有监听被关闭（net.ErrClosed）或 ctx 取消时才返回。其余错误（如瞬时的 EMFILE）
// 打日志后带退避继续——否则进程还活着、端口还占着，却永远不再接受连接。
func Serve(ctx context.Context, l net.Listener, handle func(net.Conn), log *slog.Logger) error {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	stop := context.AfterFunc(ctx, func() { l.Close() })
	defer stop()

	const minBackoff, maxBackoff = 5 * time.Millisecond, time.Second
	backoff := time.Duration(0)
	for {
		c, err := l.Accept()
		if err == nil {
			backoff = 0
			go handle(c)
			continue
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, net.ErrClosed) {
			return nil
		}
		if backoff == 0 {
			backoff = minBackoff
		} else {
			backoff = min(backoff*2, maxBackoff)
		}
		log.Warn("accept 失败，稍后重试", "addr", l.Addr().String(), "err", err, "backoff", backoff)
		select {
		case <-time.After(backoff):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
