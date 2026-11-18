package netwatch

import (
	"context"
	"reflect"
	"testing"
	"time"
)

var (
	wifi    = []string{"127.0.0.1", "::1", "192.168.1.10", "fe80::1"}
	wifi2   = []string{"127.0.0.1", "::1", "10.0.0.5", "fe80::2"}
	vpn     = []string{"127.0.0.1", "::1", "192.168.1.10", "fe80::1", "10.8.0.2"}
	asleep  = []string{"127.0.0.1", "::1", "fe80::1"} // 睡前接口被拆，只剩回环和链路本地
	dhcpGap = []string{"127.0.0.1", "::1", "169.254.3.4"}
)

type step struct {
	addrs []string
	gap   time.Duration // 距上一个 tick 的墙钟时间，默认 2 秒
	want  []Kind
}

func play(t *testing.T, steps []step) {
	t.Helper()
	w := &Watcher{}
	now := time.Date(2026, 11, 18, 9, 0, 0, 0, time.UTC)
	for i, s := range steps {
		gap := s.gap
		if gap == 0 {
			gap = 2 * time.Second
		}
		now = now.Add(gap)
		got := w.Tick(now, s.addrs)
		if len(got) == 0 {
			got = nil
		}
		if !reflect.DeepEqual(got, s.want) {
			t.Fatalf("第 %d 个 tick：得到 %v，期望 %v", i, got, s.want)
		}
	}
}

func TestSteadyStateIsNotAChange(t *testing.T) {
	play(t, []step{{addrs: wifi}, {addrs: wifi}, {addrs: wifi}, {addrs: wifi}})
}

// 睡眠：睡前接口被拆（不上报），睡了一小时，醒来时网络还没回来（不上报），
// 地址回来并稳定 3 次后只报一次——"睡前拆除"和"醒后回来"合成一次、且只在醒后触发的检查。
func TestSleepWake(t *testing.T) {
	play(t, []step{
		{addrs: wifi},
		{addrs: asleep},                 // 拆掉了：挂起，不上报
		{addrs: asleep, gap: time.Hour}, // 醒了，但还没有网络：绝不上报
		{addrs: wifi},                   // 地址回来：重开去抖窗口
		{addrs: wifi},
		{addrs: wifi},
		{addrs: wifi, want: []Kind{NetworkChanged}},
		{addrs: wifi},
	})
}

// 绝不在没有可路由地址的时刻上报——那会在完全没有网络时把健康的隧道拆掉。
func TestNoRoutableNeverReports(t *testing.T) {
	steps := []step{{addrs: wifi}, {addrs: asleep}}
	for range 10 {
		steps = append(steps, step{addrs: asleep})
	}
	steps = append(steps, step{addrs: dhcpGap}, step{addrs: dhcpGap}, step{addrs: dhcpGap}, step{addrs: dhcpGap})
	play(t, steps)
}

// WiFi 切换：地址集抖动几次，稳定 3 次后只报一次。
func TestWifiSwitchDebounced(t *testing.T) {
	play(t, []step{
		{addrs: wifi},
		{addrs: dhcpGap},
		{addrs: wifi2},
		{addrs: wifi2},
		{addrs: wifi2},
		{addrs: wifi2, want: []Kind{NetworkChanged}},
		{addrs: wifi2},
		{addrs: wifi2},
	})
}

// VPN 连上：多了一个地址，稳定后报一次。
func TestVPN(t *testing.T) {
	play(t, []step{
		{addrs: wifi}, {addrs: vpn}, {addrs: vpn}, {addrs: vpn}, {addrs: vpn, want: []Kind{NetworkChanged}},
	})
}

// 短睡后回到同一个 WiFi、续上同一个租约：地址集不变，只能靠墙钟跳变发现。
func TestShortSleepSameLease(t *testing.T) {
	play(t, []step{
		{addrs: wifi}, {addrs: wifi},
		{addrs: wifi, gap: 5 * time.Minute, want: []Kind{WallClockJump}},
		{addrs: wifi},
	})
}

// 网络变化和墙钟跳变同时到达时只报一次（单航班）。
func TestSimultaneousSignalsMerged(t *testing.T) {
	play(t, []step{
		{addrs: wifi}, {addrs: wifi2}, {addrs: wifi2}, {addrs: wifi2},
		{addrs: wifi2, gap: 10 * time.Minute, want: []Kind{NetworkChanged}},
		{addrs: wifi2},
	})
}

func TestRunCallsTrigger(t *testing.T) {
	seq := [][]string{wifi, wifi2, wifi2, wifi2, wifi2, wifi2}
	i := 0
	got := make(chan Kind, 4)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w := &Watcher{Interval: 10 * time.Millisecond, Addrs: func() ([]string, error) {
		a := seq[min(i, len(seq)-1)]
		i++
		return a, nil
	}, OnTrigger: func(k Kind) { got <- k }}
	go w.Run(ctx)
	select {
	case k := <-got:
		if k != NetworkChanged {
			t.Fatal(k)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("没有触发")
	}
}

func TestInterfaceAddrs(t *testing.T) {
	addrs, err := InterfaceAddrs()
	if err != nil || len(addrs) == 0 {
		t.Fatalf("%v %v", addrs, err)
	}
}
