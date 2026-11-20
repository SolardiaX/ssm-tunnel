package tunnel

import (
	"context"
	"sync"
	"testing"
	"time"
)

// scripted returns a scripted result for each tunnel attempt.
func scripted(t *testing.T, script []func(h *harness)) (func() *Tunnel, *int) {
	n := 0
	var mu sync.Mutex
	return func() *Tunnel {
		mu.Lock()
		i := n
		n++
		mu.Unlock()
		h := newHarness(t, Options{}, nil)
		if i < len(script) {
			script[i](h)
		}
		return h.tn
	}, &n
}

func pluginDiesAfterConnect(h *harness) {
	go func() {
		for {
			if s, _ := h.tn.Status(); s == StateConnected {
				h.proc.die(nil)
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
}

func stopsIdle(h *harness) {
	go func() {
		time.Sleep(100 * time.Millisecond)
		h.tn.Stop(ReasonIdle)
	}()
}

func failsWith(code string) func(*harness) {
	return func(h *harness) {
		h.tn.deps.StartSession = func(context.Context) (*Session, error) { return nil, apiErr(code) }
	}
}

func fastRetry(delays *[]time.Duration) Retry {
	var mu sync.Mutex
	return Retry{Base: time.Second, ThrottleBase: 5 * time.Second, Max: time.Minute,
		Sleep:  func(context.Context, time.Duration) bool { return true },
		Jitter: func(d time.Duration) time.Duration { mu.Lock(); *delays = append(*delays, d); mu.Unlock(); return d },
	}
}

func TestRetryPluginDiedUpToFive(t *testing.T) {
	script := make([]func(*harness), 10)
	for i := range script {
		script[i] = pluginDiesAfterConnect
	}
	newT, n := scripted(t, script)
	var delays []time.Duration
	r, err := fastRetry(&delays).Run(context.Background(), newT, nil, nil)
	if r != ReasonPluginDied || err == nil {
		t.Fatalf("%v %v", r, err)
	}
	if *n != 1+MaxRetries {
		t.Fatalf("want %d attempts (first + %d retries), got %d", 1+MaxRetries, MaxRetries, *n)
	}
	want := []time.Duration{1 * time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second}
	if len(delays) != len(want) {
		t.Fatalf("delays %v", delays)
	}
	for i := range want {
		if delays[i] != want[i] {
			t.Fatalf("delays should increase: %v", delays)
		}
	}
}

func TestRetryRecovers(t *testing.T) {
	newT, n := scripted(t, []func(*harness){pluginDiesAfterConnect, stopsIdle})
	var delays []time.Duration
	r, _ := fastRetry(&delays).Run(context.Background(), newT, nil, nil)
	if r != ReasonIdle || *n != 2 {
		t.Fatalf("after the second attempt succeeds it ends idle and does not reconnect: %v n=%d", r, *n)
	}
}

func TestRetryNotForPermanentFailures(t *testing.T) {
	for _, code := range []string{"AccessDeniedException", "TargetNotConnected", "ExpiredTokenException"} {
		newT, n := scripted(t, []func(*harness){failsWith(code)})
		var delays []time.Duration
		fastRetry(&delays).Run(context.Background(), newT, nil, nil)
		if *n != 1 {
			t.Errorf("%s can never succeed on retry and should not be retried: %d attempts", code, *n)
		}
	}
}

func TestRetryThrottledUsesLargerBase(t *testing.T) {
	newT, _ := scripted(t, []func(*harness){failsWith("ThrottlingException"), stopsIdle})
	var delays []time.Duration
	fastRetry(&delays).Run(context.Background(), newT, nil, nil)
	if len(delays) == 0 || delays[0] != 5*time.Second {
		t.Fatalf("throttling goes straight to exponential backoff with a larger start: %v", delays)
	}
}

func TestRetryJitterRange(t *testing.T) {
	for range 100 {
		d := time.Second
		j := Retry{}.withDefaults().Jitter(d)
		if j < d || j >= d*3/2 {
			t.Fatalf("jitter should be within [d, 1.5d): %v", j)
		}
	}
}

func TestRetryCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	newT, _ := scripted(t, nil)
	go func() { time.Sleep(100 * time.Millisecond); cancel() }()
	r, err := DefaultRetry().Run(ctx, newT, nil, nil)
	if r != ReasonUserStop || err != nil {
		t.Fatalf("ctx cancellation counts as a user stop: %v %v", r, err)
	}
}
