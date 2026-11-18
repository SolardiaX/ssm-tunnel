package sshkey

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2instanceconnect"
)

const (
	// ReuseWindow：推送过的公钥在实例上有效 60 秒，45 秒内的连接复用同一次推送，
	// 留出 SSH 握手的时间，也避免触发频率限制（4.6）。
	ReuseWindow = 45 * time.Second
	// PushTimeout：推送在连接路径上，必须远小于 60 秒。挂住的推送会同时卡住连接、
	// 让公钥在重试时已经过期、占着连接计数不放（4.6）。
	PushTimeout = 10 * time.Second
)

// API 是推送用到的接口。
type API interface {
	SendSSHPublicKey(ctx context.Context, in *ec2instanceconnect.SendSSHPublicKeyInput, opts ...func(*ec2instanceconnect.Options)) (*ec2instanceconnect.SendSSHPublicKeyOutput, error)
}

// KeySource 取得当前公钥并在推送期间保持它不变（app 管理的密钥用 Store.Use）。
type KeySource func(use func(*Key) error) error

// Pusher 为一条隧道推送公钥。每条 SSH 隧道一个。
type Pusher struct {
	API    API
	Target string
	OSUser string
	Source KeySource
	Now    func() time.Time

	mu       sync.Mutex
	lastAt   time.Time
	lastFP   string
	inflight chan struct{}
	lastErr  error
}

// Ensure 确保公钥在实例上处于有效期内：ReuseWindow 内推送过同一把公钥就直接返回。
// 并发调用合并为一次推送。返回本次（或复用的）公钥指纹。
func (p *Pusher) Ensure(ctx context.Context) (fp string, err error) {
	err = p.Source(func(key *Key) error {
		fp, err = p.ensure(ctx, key)
		return err
	})
	return fp, err
}

func (p *Pusher) ensure(ctx context.Context, key *Key) (string, error) {
	now := time.Now
	if p.Now != nil {
		now = p.Now
	}
	for {
		p.mu.Lock()
		if p.lastFP == key.Fingerprint && now().Sub(p.lastAt) < ReuseWindow {
			p.mu.Unlock()
			return key.Fingerprint, nil
		}
		if wait := p.inflight; wait != nil {
			p.mu.Unlock()
			select {
			case <-wait:
				continue // 另一方的推送结束了，重新判断
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}
		done := make(chan struct{})
		p.inflight = done
		p.mu.Unlock()

		err := p.send(ctx, key)
		p.mu.Lock()
		if err == nil {
			p.lastAt, p.lastFP = now(), key.Fingerprint
		}
		p.lastErr = err
		p.inflight = nil
		close(done)
		p.mu.Unlock()
		if err != nil {
			return "", err
		}
		return key.Fingerprint, nil
	}
}

func (p *Pusher) send(ctx context.Context, key *Key) error {
	ctx, cancel := context.WithTimeout(ctx, PushTimeout)
	defer cancel()
	out, err := p.API.SendSSHPublicKey(ctx, &ec2instanceconnect.SendSSHPublicKeyInput{
		InstanceId:     aws.String(p.Target),
		InstanceOSUser: aws.String(p.OSUser),
		SSHPublicKey:   aws.String(key.Authorized),
	})
	if err != nil {
		return fmt.Errorf("推送公钥到 %s（%s）失败：%w", p.Target, p.OSUser, err)
	}
	if !out.Success {
		return fmt.Errorf("推送公钥到 %s（%s）失败：服务端返回 Success=false", p.Target, p.OSUser)
	}
	return nil
}

// Invalidate 清掉复用记录，下一次连接一定重新推送（比如轮换之后）。
func (p *Pusher) Invalidate() {
	p.mu.Lock()
	p.lastAt, p.lastFP = time.Time{}, ""
	p.mu.Unlock()
}

// LastError 返回最近一次推送的错误（成功则为 nil），菜单的"详情"里显示（4.4）。
func (p *Pusher) LastError() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.lastErr
}
