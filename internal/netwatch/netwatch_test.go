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
	asleep  = []string{"127.0.0.1", "::1", "fe80::1"} // interfaces torn down before sleep; only loopback and link-local remain
	dhcpGap = []string{"127.0.0.1", "::1", "169.254.3.4"}
)

type step struct {
	addrs []string
	gap   time.Duration // wall-clock time since the previous tick; defaults to 2 seconds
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
			t.Fatalf("tick %d: got %v, want %v", i, got, s.want)
		}
	}
}

func TestSteadyStateIsNotAChange(t *testing.T) {
	play(t, []step{{addrs: wifi}, {addrs: wifi}, {addrs: wifi}, {addrs: wifi}})
}

// Sleep: interfaces are torn down before sleep (not reported), the machine sleeps for an hour, the
// network is not back on wake (not reported), and once the addresses return and are stable for 3
// ticks it reports exactly once: "torn down before sleep" and "back after wake" merge into one
// check that fires only after waking.
func TestSleepWake(t *testing.T) {
	play(t, []step{
		{addrs: wifi},
		{addrs: asleep},                 // torn down: pending, not reported
		{addrs: asleep, gap: time.Hour}, // awake but no network yet: never report
		{addrs: wifi},                   // addresses back: restart the debounce window
		{addrs: wifi},
		{addrs: wifi},
		{addrs: wifi, want: []Kind{NetworkChanged}},
		{addrs: wifi},
	})
}

// Never report while there is no routable address; that would tear down healthy tunnels while there
// is no network at all.
func TestNoRoutableNeverReports(t *testing.T) {
	steps := []step{{addrs: wifi}, {addrs: asleep}}
	for range 10 {
		steps = append(steps, step{addrs: asleep})
	}
	steps = append(steps, step{addrs: dhcpGap}, step{addrs: dhcpGap}, step{addrs: dhcpGap}, step{addrs: dhcpGap})
	play(t, steps)
}

// WiFi switch: the address set flaps a few times and is reported once after 3 stable ticks.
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

// VPN connects: one extra address, reported once after it stabilizes.
func TestVPN(t *testing.T) {
	play(t, []step{
		{addrs: wifi}, {addrs: vpn}, {addrs: vpn}, {addrs: vpn}, {addrs: vpn, want: []Kind{NetworkChanged}},
	})
}

// Short sleep, back on the same WiFi with the same lease: the address set is unchanged, so only the
// wall-clock jump can detect it.
func TestShortSleepSameLease(t *testing.T) {
	play(t, []step{
		{addrs: wifi}, {addrs: wifi},
		{addrs: wifi, gap: 5 * time.Minute, want: []Kind{WallClockJump}},
		{addrs: wifi},
	})
}

// A network change and a wall-clock jump arriving together are reported once (single flight).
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
		t.Fatal("not triggered")
	}
}

func TestInterfaceAddrs(t *testing.T) {
	addrs, err := InterfaceAddrs()
	if err != nil || len(addrs) == 0 {
		t.Fatalf("%v %v", addrs, err)
	}
}
