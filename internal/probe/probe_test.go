package probe

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"
)

func listen(t *testing.T, serve func(net.Conn)) (int, func()) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go serve(c)
		}
	}()
	return l.Addr().(*net.TCPAddr).Port, func() { l.Close() }
}

func TestRefusedIsImmediatelyDead(t *testing.T) {
	port, stop := listen(t, func(c net.Conn) { c.Close() })
	stop()
	p := &Prober{PluginPort: func() int { return port }}
	if r := p.Check(context.Background()); !r.Dead || !strings.Contains(r.Reason, "拒绝连接") {
		t.Fatalf("端口拒绝连接是确证，不用等：%+v", r)
	}
}

func TestEndToEndNeedsThreeMisses(t *testing.T) {
	port, stop := listen(t, func(c net.Conn) { time.Sleep(time.Second); c.Close() })
	defer stop()
	fail := true
	p := &Prober{PluginPort: func() int { return port }, EndToEnd: func(context.Context, int) error {
		if fail {
			return errors.New("超时")
		}
		return nil
	}}
	ctx := context.Background()
	for i := 1; i < MissesToDead; i++ {
		if r := p.Check(ctx); r.Dead {
			t.Fatalf("第 %d 次失败不应判死：%+v", i, r)
		}
	}
	fail = false
	if r := p.Check(ctx); r.Dead || r.Reason != "端到端正常" {
		t.Fatalf("成功要清零并给出原因：%+v", r)
	}
	fail = true
	for i := 1; i < MissesToDead; i++ {
		p.Check(ctx)
	}
	if r := p.Check(ctx); !r.Dead {
		t.Fatalf("连续 %d 次才判死：%+v", MissesToDead, r)
	}
}

func TestNoEndToEnd(t *testing.T) {
	port, stop := listen(t, func(c net.Conn) { c.Close() })
	defer stop()
	p := &Prober{PluginPort: func() int { return port }}
	if r := p.Check(context.Background()); r.Dead || r.Reason == "" {
		t.Fatalf("%+v", r)
	}
}

func TestSSHBanner(t *testing.T) {
	ssh, stop := listen(t, func(c net.Conn) { c.Write([]byte("SSH-2.0-OpenSSH_9.6\r\n")); c.Close() })
	defer stop()
	other, stop2 := listen(t, func(c net.Conn) { c.Write([]byte("HTTP/1.1 400\r\n")); c.Close() })
	defer stop2()
	silent, stop3 := listen(t, func(c net.Conn) { time.Sleep(2 * time.Second); c.Close() })
	defer stop3()

	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	if err := SSHBanner(ctx, ssh); err != nil {
		t.Fatal(err)
	}
	if err := SSHBanner(ctx, other); err == nil {
		t.Fatal("不是 SSH 横幅应失败")
	}
	if err := SSHBanner(ctx, silent); err == nil {
		t.Fatal("没有横幅要按超时失败")
	}
}
