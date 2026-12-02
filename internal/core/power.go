package core

import (
	"context"
	"errors"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/ssm"

	"ssm-tunnel/internal/auth"
	"ssm-tunnel/internal/config"
	"ssm-tunnel/internal/msg"
	"ssm-tunnel/internal/proc"
	"ssm-tunnel/internal/session"
	"ssm-tunnel/internal/state"
	"ssm-tunnel/internal/tunnel"
)

// Starting and stopping the instance behind a tunnel (`ssmt start` / `ssmt stop`, "Stop Instance…" in the menu; 4.5,
// 5.5). Both change an AWS resource, so callers confirm with the user first (section 7, rule 12). Instances are
// addressed only through tunnels in the config, never by an ID the caller passes (5.4).

// StopTimeout bounds waiting for a stop. Most instances stop within a minute or two.
const StopTimeout = 5 * time.Minute

// PowerAPI is the subset of EC2 used to start and stop instances.
type PowerAPI interface {
	StartAPI
	StopInstances(ctx context.Context, in *ec2.StopInstancesInput, opts ...func(*ec2.Options)) (*ec2.StopInstancesOutput, error)
}

// Instance is what confirmation prompts show about the instance behind a tunnel.
type Instance struct {
	ID      string
	Name    string // Name tag, display only (4.3)
	State   string // EC2 state; "" when the instance no longer exists
	Region  string
	Profile string
	Account string
}

// Power holds the clients for one tunnel's instance.
type Power struct {
	EC2    PowerAPI
	SSM    session.API
	Tunnel *config.Tunnel
	// Poll is the wait interval (5 s when zero).
	Poll time.Duration
}

// NewPower creates the clients for the tunnel's profile and region (the region is always set explicitly, Section 6).
func NewPower(ctx context.Context, t *config.Tunnel) (*Power, error) {
	awsCfg, err := auth.LoadConfig(ctx, t.Profile, t.Region)
	if err != nil {
		return nil, err
	}
	return &Power{EC2: ec2.NewFromConfig(awsCfg), SSM: ssm.NewFromConfig(awsCfg), Tunnel: t}, nil
}

func (p *Power) poll() time.Duration {
	if p.Poll > 0 {
		return p.Poll
	}
	return startPoll
}

// Describe reads the instance's state and Name tag.
func (p *Power) Describe(ctx context.Context) (*Instance, error) {
	ctx, cancel := context.WithTimeout(ctx, session.CallTimeout)
	defer cancel()
	out, err := p.EC2.DescribeInstances(ctx, &ec2.DescribeInstancesInput{
		Filters: []ec2types.Filter{{Name: aws.String("instance-id"), Values: []string{p.Tunnel.Target}}},
	})
	if err != nil {
		return nil, err
	}
	inst := &Instance{ID: p.Tunnel.Target, Region: p.Tunnel.Region, Profile: p.Tunnel.Profile}
	for _, r := range out.Reservations {
		for _, in := range r.Instances {
			if aws.ToString(in.InstanceId) != inst.ID {
				continue
			}
			if in.State != nil {
				inst.State = string(in.State.Name)
			}
			for _, tag := range in.Tags {
				if aws.ToString(tag.Key) == "Name" {
					inst.Name = aws.ToString(tag.Value)
				}
			}
		}
	}
	if inst.State == "terminated" || inst.State == "shutting-down" {
		inst.State = ""
	}
	return inst, nil
}

// Start starts the instance. It reports false when there was nothing to do (already running or pending).
func (p *Power) Start(ctx context.Context) (bool, error) {
	st, _, err := ec2State(ctx, p.EC2, p.Tunnel.Target)
	if err != nil {
		return false, startErr(err)
	}
	switch st {
	case "running", "pending":
		return false, nil
	case "stopping":
		return false, msg.Errorf("instance.stopping")
	case "", "terminated", "shutting-down":
		return false, msg.Errorf("instance.gone", "instance", p.Tunnel.Target)
	}
	cctx, cancel := context.WithTimeout(ctx, session.CallTimeout)
	defer cancel()
	if _, err := p.EC2.StartInstances(cctx, &ec2.StartInstancesInput{InstanceIds: []string{p.Tunnel.Target}}); err != nil {
		return false, startErr(err)
	}
	return true, nil
}

// WaitOnline waits until the instance is running and its SSM Agent is Online (at most StartTimeout).
func (p *Power) WaitOnline(ctx context.Context) error {
	// Safe right after Start: a stale "stopped" read is not taken as a failed start until "pending" was seen.
	return startErr(startAndWait(ctx, p.EC2, p.SSM, p.Tunnel.Target, false, p.poll(), StartTimeout))
}

// Stop stops the instance (a normal stop: no hibernation, no force). It reports false when there was nothing to do
// (already stopped or stopping).
func (p *Power) Stop(ctx context.Context) (bool, error) {
	st, _, err := ec2State(ctx, p.EC2, p.Tunnel.Target)
	if err != nil {
		return false, stopErr(err)
	}
	switch st {
	case "stopped", "stopping":
		return false, nil
	case "", "terminated", "shutting-down":
		return false, msg.Errorf("instance.gone", "instance", p.Tunnel.Target)
	}
	cctx, cancel := context.WithTimeout(ctx, session.CallTimeout)
	defer cancel()
	if _, err := p.EC2.StopInstances(cctx, &ec2.StopInstancesInput{InstanceIds: []string{p.Tunnel.Target}}); err != nil {
		return false, stopErr(err)
	}
	return true, nil
}

// WaitStopped waits until the instance is stopped (at most StopTimeout).
func (p *Power) WaitStopped(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, StopTimeout)
	defer cancel()
	for {
		st, _, err := ec2State(ctx, p.EC2, p.Tunnel.Target)
		if err == nil && st == "stopped" {
			return nil
		}
		if err != nil && tunnel.Classify(err) == tunnel.ReasonAccessDenied {
			return stopErr(err)
		}
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return msg.Errorf("instance.stop_timeout", "min", int(StopTimeout/time.Minute))
			}
			return ctx.Err()
		case <-time.After(p.poll()):
		}
	}
}

func stopErr(err error) error {
	switch tunnel.Classify(err) {
	case tunnel.ReasonCredentials:
		return err
	case tunnel.ReasonAccessDenied:
		return msg.Wrap(err, "instance.stop_denied")
	}
	return msg.Wrap(err, "instance.stop_failed")
}

// TunnelsOnInstance returns the names of the tunnels in the config that point at the same instance as t (same
// profile, region and target), and of those the ones currently running in any ssmt process (from the process
// records whose owner is alive, 4.5). Several tunnels can share one instance (22, 8080, ...).
func TunnelsOnInstance(stateDir string, cfg *config.Config, t *config.Tunnel) (all, running []string) {
	recs, _, _ := state.ReadPIDs(stateDir)
	live := map[string]bool{}
	for _, r := range recs {
		if proc.Alive(r.OwnerPID) {
			live[r.TunnelID] = true
		}
	}
	for _, o := range cfg.Tunnels() {
		if o.Profile != t.Profile || o.Region != t.Region || o.Target != t.Target {
			continue
		}
		all = append(all, o.Name)
		if live[o.ID().String()] {
			running = append(running, o.Name)
		}
	}
	return all, running
}
