package netwatch

import (
	"context"
	"net"
	"sort"
	"strings"
	"time"
)

// Kind 是触发检查的原因。
type Kind int

const (
	// NetworkChanged：地址集变化后稳定下来，并且有可路由地址。
	NetworkChanged Kind = iota
	// WallClockJump：两次 tick 之间的墙钟差值远大于间隔，机器刚睡醒。
	WallClockJump
)

func (k Kind) String() string {
	if k == WallClockJump {
		return "机器刚从睡眠中唤醒"
	}
	return "网络发生了变化"
}

// Watcher 检测睡眠唤醒与网络变化（4.12）。字段都是可注入的缝，方便逐 tick 测试。
type Watcher struct {
	Interval      time.Duration            // 默认 2 秒
	StableTicks   int                      // 默认 3 次
	JumpThreshold time.Duration            // 墙钟差值超出间隔多少算睡醒，默认 30 秒
	Addrs         func() ([]string, error) // 默认读所有 UP 接口的地址
	Now           func() time.Time
	// OnTrigger 在需要做一次存活检查时调用。两个信号合流到这一个入口；
	// Run 是顺序调用的，天然单航班：上一次检查没结束，下一次不会开始。
	OnTrigger func(Kind)

	last     string // 排好序的地址集
	pending  bool
	stable   int
	lastTick time.Time
	started  bool
}

func (w *Watcher) defaults() {
	if w.Interval <= 0 {
		w.Interval = 2 * time.Second
	}
	if w.StableTicks <= 0 {
		w.StableTicks = 3
	}
	if w.JumpThreshold <= 0 {
		w.JumpThreshold = 30 * time.Second
	}
	if w.Addrs == nil {
		w.Addrs = InterfaceAddrs
	}
	if w.Now == nil {
		w.Now = time.Now
	}
}

// Tick 推进一步状态机，返回这一步要上报的触发（可能为空）。Run 每个间隔调用一次。
func (w *Watcher) Tick(now time.Time, addrs []string) []Kind {
	w.defaults()
	var out []Kind
	sorted := append([]string(nil), addrs...)
	sort.Strings(sorted)
	set := strings.Join(sorted, ",")
	if !w.started {
		w.started, w.last, w.lastTick = true, set, now
		return out
	}

	// 墙钟跳变：Ticker 在睡眠期间会停摆，必须看墙钟差值，不能数触发次数。
	jumped := now.Sub(w.lastTick) > w.Interval+w.JumpThreshold
	w.lastTick = now
	if jumped {
		if w.pending || set != w.last || !hasRoutable(sorted) {
			// 醒来时网络还没回来，或者地址正在变：现在检查只会在没有网络时误判隧道已死。
			// 并入挂起状态，等地址稳定且可路由后合成一次上报。
			w.pending = true
		} else {
			// 短睡后回到同一个网络、地址集不变：只有墙钟跳变能发现，立即检查。
			return append(out, WallClockJump)
		}
	}
	switch {
	case set != w.last:
		// 变了：记下新集合、挂起、重开去抖窗口，不上报。
		w.last, w.pending, w.stable = set, true, 0
	case !w.pending:
		// 稳态不是变化。
	case !hasRoutable(sorted):
		// 接口全 down（比如睡前被拆掉），挂起等地址回来，绝不上报。
		w.stable = 0
	default:
		w.stable++
		if w.stable >= w.StableTicks {
			w.pending, w.stable = false, 0
			out = append(out, NetworkChanged)
		}
	}
	return out
}

// Run 每个间隔读一次地址集并推进状态机，直到 ctx 结束。
func (w *Watcher) Run(ctx context.Context) {
	w.defaults()
	t := time.NewTicker(w.Interval)
	defer t.Stop()
	w.step()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			w.step()
		}
	}
}

func (w *Watcher) step() {
	addrs, err := w.Addrs()
	if err != nil {
		addrs = nil
	}
	for _, k := range w.Tick(w.Now(), addrs) {
		if w.OnTrigger != nil {
			w.OnTrigger(k)
			// 检查可能花了很久，别把这段时间误判成墙钟跳变。
			w.lastTick = w.Now()
		}
	}
}

// hasRoutable 判断地址集里有没有可路由的地址。回环、链路本地（169.254.*、fe80::）、
// 未指定地址都不算——这些正是机器挂起后残留的东西，把它们当成网络就会在没有网络时拆掉健康的隧道。
func hasRoutable(addrs []string) bool {
	for _, a := range addrs {
		ip := net.ParseIP(a)
		if ip == nil {
			continue
		}
		if ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
			continue
		}
		return true
	}
	return false
}

// InterfaceAddrs 返回所有 UP 接口上的地址（不含掩码）。
func InterfaceAddrs() ([]string, error) {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var out []string
	for _, ifc := range ifs {
		if ifc.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok {
				out = append(out, n.IP.String())
			}
		}
	}
	return out, nil
}
