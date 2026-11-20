package relay

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"time"
)

// DefaultLinger is how long to wait, after one direction ends, for the other to end on its own.
const DefaultLinger = 30 * time.Second

type closeWriter interface{ CloseWrite() error }

// Pipe copies bytes between a and b in both directions and returns only after both directions have
// ended, closing both ends before it returns.
//
// When one direction reads EOF, only the destination is half-closed (CloseWrite) and the other
// direction keeps copying; otherwise SSH half-close would be truncated (commands such as
// `ssh host 'cat > f' < bigfile`). If the other direction has not ended within linger, both ends are
// closed forcibly so a side that never sends EOF cannot hang us. linger <= 0 means DefaultLinger.
//
// It returns the number of bytes copied a->b and b->a.
func Pipe(a, b net.Conn, linger time.Duration) (aToB, bToA int64) {
	if linger <= 0 {
		linger = DefaultLinger
	}
	type result struct {
		dir int
		n   int64
	}
	// Capacity must equal the number of producers: after an early return the lagging goroutine still
	// sends, and an unbuffered channel would block it forever.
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

// Serve accepts on l in a loop and hands each connection to handle in its own goroutine.
//
// It returns only when the listener is closed (net.ErrClosed) or ctx is canceled. Other errors (such
// as a transient EMFILE) are logged and retried with backoff; otherwise the process would stay alive
// holding the port but never accept another connection.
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
		log.Warn("accept failed; retrying", "addr", l.Addr().String(), "err", err, "backoff", backoff)
		select {
		case <-time.After(backoff):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
