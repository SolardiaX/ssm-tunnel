package probe

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

// MissesToDead 是端到端探测连续失败多少次才判定隧道已死（4.13）。
const MissesToDead = 3

// Result 是一次探测的结论。成功时也带一句人话原因，菜单和日志直接用（4.13）。
type Result struct {
	Dead   bool
	Reason string
}

// Prober 探测一条隧道是否还活着。
//
// 绝不探 core 自己在 127.0.0.1:<port> 上的监听：那永远能连上（连上的是我们自己），
// 哪怕背后的 SSM 隧道已经死了。只探 plugin 的随机端口，以及端到端。
type Prober struct {
	// PluginPort 返回 plugin 当前监听的端口。
	PluginPort func() int
	// EndToEnd 做一次经由隧道的实际往返；nil 表示这条隧道不做端到端探测
	// （RDP 服务端不先说话；agent 低于 3.0.222 时一个会话只能承载一条连接，探测会把它占掉）。
	EndToEnd func(ctx context.Context, pluginPort int) error
	Timeout  time.Duration

	mu     sync.Mutex
	misses int
}

// Check 做一次探测。
//
// 慢不等于死：在高延迟链路上，跑得慢的往返和已经死掉的会话在探针看来一样，而每次误判的代价是
// 一次完整的重建——隧道不可用恰恰是检查本身造成的。所以端到端失败要连续 3 次才判死，成功立刻清零；
// 只有 plugin 端口"连接被拒"才是确证，不用等。
func (p *Prober) Check(ctx context.Context) Result {
	timeout := p.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	port := p.PluginPort()
	if port == 0 {
		return Result{Dead: true, Reason: "plugin 没有在监听"}
	}
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	c, err := (&net.Dialer{Timeout: timeout}).DialContext(ctx, "tcp4", addr)
	if err != nil {
		if errors.Is(err, errConnRefused) {
			return Result{Dead: true, Reason: "plugin 的端口拒绝连接：plugin 已经不在了"}
		}
		return p.miss(fmt.Sprintf("连接 plugin 端口失败：%v", err))
	}
	c.Close()
	if p.EndToEnd == nil {
		p.reset()
		return Result{Reason: "plugin 的端口正常"}
	}
	ectx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := p.EndToEnd(ectx, port); err != nil {
		return p.miss(fmt.Sprintf("端到端探测失败：%v", err))
	}
	p.reset()
	return Result{Reason: "端到端正常"}
}

func (p *Prober) miss(why string) Result {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.misses++
	if p.misses >= MissesToDead {
		return Result{Dead: true, Reason: fmt.Sprintf("%s（连续 %d 次）", why, p.misses)}
	}
	return Result{Reason: fmt.Sprintf("%s（第 %d 次，连续 %d 次才判定断开）", why, p.misses, MissesToDead)}
}

func (p *Prober) reset() {
	p.mu.Lock()
	p.misses = 0
	p.mu.Unlock()
}

// SSHBanner 是 SSH 隧道的端到端探测：直接连 plugin 的端口，读服务端先发的版本横幅。
// 不经过 core 的监听，所以不会触发公钥推送，也不占连接计数。
func SSHBanner(ctx context.Context, pluginPort int) error {
	var d net.Dialer
	c, err := d.DialContext(ctx, "tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(pluginPort)))
	if err != nil {
		return err
	}
	defer c.Close()
	if dl, ok := ctx.Deadline(); ok {
		c.SetDeadline(dl)
	}
	buf := make([]byte, 64)
	n, err := c.Read(buf)
	if err != nil {
		return fmt.Errorf("没有收到 SSH 横幅：%w", err)
	}
	if !strings.HasPrefix(string(buf[:n]), "SSH-") {
		return fmt.Errorf("收到的不是 SSH 横幅：%q", buf[:n])
	}
	return nil
}
