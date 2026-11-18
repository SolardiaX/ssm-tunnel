package tunnel

import (
	"context"
	"math/rand/v2"
	"time"
)

// 重试策略（4.5 的结束原因表）。
const (
	MaxRetries = 5
	// StableAfter：隧道连续正常运行这么久之后，重试计数清零。
	StableAfter = time.Minute
)

// Retry 控制重试的节奏；字段都可以在测试里替换。
type Retry struct {
	// Base 是第一次重试的间隔，之后每次翻倍。
	Base time.Duration
	// ThrottleBase 是限流时的起始间隔：我们就是负载，起点要更大。
	ThrottleBase time.Duration
	Max          time.Duration
	Sleep        func(ctx context.Context, d time.Duration) bool
	Jitter       func(d time.Duration) time.Duration
	Now          func() time.Time
}

// DefaultRetry 是默认的重试节奏。
func DefaultRetry() Retry {
	return Retry{Base: time.Second, ThrottleBase: 5 * time.Second, Max: time.Minute}
}

// retryable 判断一个结束原因是否值得重试。凭证、实例不在线、无权限的重试是字节级相同的请求，
// 永远不会成功；空闲断开和服务端空闲超时按"会话结束就是结束"不重连（第 2 节）。
func retryable(r Reason) bool {
	return r == ReasonPluginDied || r == ReasonThrottled
}

// RetryEvent 在每次决定重试时报告。
type RetryEvent struct {
	Attempt int
	Delay   time.Duration
	Reason  Reason
}

// Run 建立隧道并在可重试的失败上重新建立，直到隧道以不可重试的原因结束，或 ctx 取消。
// newTunnel 每次返回一条新的 Tunnel（Tunnel 只能用一次）。onConnected 在每次连接成功后调用。
func (rt Retry) Run(ctx context.Context, newTunnel func() *Tunnel, onConnected func(*Tunnel), onRetry func(RetryEvent)) (Reason, error) {
	rt = rt.withDefaults()

	attempt := 0
	for {
		tn := newTunnel()
		var started time.Time
		if err := tn.Connect(ctx); err == nil {
			started = rt.Now()
			if onConnected != nil {
				onConnected(tn)
			}
			select {
			case <-tn.Done():
			case <-ctx.Done():
				tn.Stop(ReasonUserStop)
			}
		}
		tn.Wait(10 * time.Second)
		r, err := tn.Result()
		if ctx.Err() != nil {
			return ReasonUserStop, nil
		}
		if !retryable(r) {
			return r, err
		}
		if !started.IsZero() && rt.Now().Sub(started) >= StableAfter {
			attempt = 0 // 稳定运行过一段时间，重新计数
		}
		attempt++
		if attempt > MaxRetries {
			return r, err
		}
		base := rt.Base
		if r == ReasonThrottled {
			base = rt.ThrottleBase
		}
		d := base << (attempt - 1)
		if rt.Max > 0 && d > rt.Max {
			d = rt.Max
		}
		d = rt.Jitter(d)
		if onRetry != nil {
			onRetry(RetryEvent{Attempt: attempt, Delay: d, Reason: r})
		}
		if !rt.Sleep(ctx, d) {
			return ReasonUserStop, nil
		}
	}
}

func (rt Retry) withDefaults() Retry {
	if rt.Sleep == nil {
		rt.Sleep = func(ctx context.Context, d time.Duration) bool {
			t := time.NewTimer(d)
			defer t.Stop()
			select {
			case <-t.C:
				return true
			case <-ctx.Done():
				return false
			}
		}
	}
	if rt.Jitter == nil {
		// 在 [d, 1.5d) 里取随机值，避免多条隧道同时重试撞在一起。
		rt.Jitter = func(d time.Duration) time.Duration { return d + time.Duration(rand.Int64N(max(int64(d)/2, 1))) }
	}
	if rt.Now == nil {
		rt.Now = time.Now
	}
	return rt
}
