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
	// ReuseWindow: a pushed key is valid on the instance for 60 seconds; connections within 45 seconds
	// reuse the same push, leaving time for the SSH handshake and avoiding rate limits (4.6).
	ReuseWindow = 45 * time.Second
	// PushTimeout: the push is on the connection path and must be well under 60 seconds. A hung push
	// stalls the connection, lets the key expire before a retry, and holds the connection count (4.6).
	PushTimeout = 10 * time.Second
)

// API is the interface used for pushing.
type API interface {
	SendSSHPublicKey(ctx context.Context, in *ec2instanceconnect.SendSSHPublicKeyInput, opts ...func(*ec2instanceconnect.Options)) (*ec2instanceconnect.SendSSHPublicKeyOutput, error)
}

// KeySource obtains the current public key and keeps it unchanged during the push (Store.Use for the
// app-managed key).
type KeySource func(use func(*Key) error) error

// Pusher pushes the public key for a tunnel. There is one per SSH tunnel.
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

// Ensure makes sure the public key is valid on the instance: if the same key was pushed within ReuseWindow
// it returns immediately. Concurrent calls are coalesced into one push. It returns the fingerprint of the key
// pushed (or reused).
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
				continue // the other push finished; re-check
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
		return fmt.Errorf("push public key to %s (%s): %w", p.Target, p.OSUser, err)
	}
	if !out.Success {
		return fmt.Errorf("push public key to %s (%s): service returned Success=false", p.Target, p.OSUser)
	}
	return nil
}

// Invalidate clears the reuse record so the next connection always pushes again (e.g. after rotation).
func (p *Pusher) Invalidate() {
	p.mu.Lock()
	p.lastAt, p.lastFP = time.Time{}, ""
	p.mu.Unlock()
}

// LastError returns the error of the most recent push (nil on success), shown in the menu's "Details" (4.4).
func (p *Pusher) LastError() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.lastErr
}
