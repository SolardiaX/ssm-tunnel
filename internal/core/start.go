package core

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	ssmtypes "github.com/aws/aws-sdk-go-v2/service/ssm/types"
	"github.com/aws/smithy-go"

	"ssm-tunnel/internal/msg"
	"ssm-tunnel/internal/session"
	"ssm-tunnel/internal/tunnel"
)

// Starting a stopped instance before connecting (4.5). Starting an instance changes an AWS resource, so it
// happens only after the user confirmed it (ConnectOptions.StartInstance; section 7, rule 12).
const (
	// StartTimeout bounds "instance running and SSM Agent online". Most instances take 30-90 s.
	StartTimeout = 5 * time.Minute
	startPoll    = 5 * time.Second
)

// StartAPI is the subset of EC2 used to check and start an instance.
type StartAPI interface {
	ec2.DescribeInstancesAPIClient
	StartInstances(ctx context.Context, in *ec2.StartInstancesInput, opts ...func(*ec2.Options)) (*ec2.StartInstancesOutput, error)
}

// NeedsStart reports that the instance is stopped; the caller can retry with StartInstance after the user confirms.
type NeedsStart struct{ Msg msg.M }

func (e *NeedsStart) Error() string  { return e.Msg.String() }
func (e *NeedsStart) Message() msg.M { return e.Msg }

// errStartTimeout is returned when the instance did not come online within StartTimeout.
var errStartTimeout = errors.New("timed out waiting for the instance to come online")

// ec2State returns the instance's EC2 state ("running", "stopped", ...) and, for stopped instances, the state reason
// (e.g. why a start failed). "" means the instance was not found. Filtering by instance-id keeps a missing
// instance from failing the call (4.4).
func ec2State(ctx context.Context, api ec2.DescribeInstancesAPIClient, id string) (state, reason string, err error) {
	ctx, cancel := context.WithTimeout(ctx, session.CallTimeout)
	defer cancel()
	out, err := api.DescribeInstances(ctx, &ec2.DescribeInstancesInput{
		Filters: []ec2types.Filter{{Name: aws.String("instance-id"), Values: []string{id}}},
	})
	if err != nil {
		return "", "", err
	}
	for _, r := range out.Reservations {
		for _, in := range r.Instances {
			if aws.ToString(in.InstanceId) != id {
				continue
			}
			if in.State != nil {
				state = string(in.State.Name)
			}
			if in.StateReason != nil {
				reason = aws.ToString(in.StateReason.Code) // e.g. Server.InsufficientInstanceCapacity
				if m := aws.ToString(in.StateReason.Message); m != "" && m != reason {
					reason = strings.TrimSpace(reason + " " + m)
				}
			}
			return state, reason, nil
		}
	}
	return "", "", nil
}

// startAndWait starts the instance (unless it is already pending) and waits until it is running and its SSM Agent
// reports Online. Without permission to read SSM status it settles for "running": StartSession will tell.
// If the instance drops back to stopped (insufficient capacity, a KMS key it cannot use, ...), it fails with the
// state reason EC2 gives.
func startAndWait(ctx context.Context, ec2api StartAPI, ssmapi session.API, id string, start bool, poll time.Duration, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if start {
		cctx, ccancel := context.WithTimeout(ctx, session.CallTimeout)
		_, err := ec2api.StartInstances(cctx, &ec2.StartInstancesInput{InstanceIds: []string{id}})
		ccancel()
		if err != nil {
			return err
		}
	}
	// "stopped" counts as a failed start only after "pending" was seen: right after StartInstances, reads can still say stopped.
	seenPending := false
	for {
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return errStartTimeout
			}
			return ctx.Err()
		case <-time.After(poll):
		}
		st, why, err := ec2State(ctx, ec2api, id)
		switch {
		case err != nil:
			continue // transient; the deadline bounds the loop
		case st == "pending":
			seenPending = true
			continue
		case st == "stopped" && seenPending:
			// It went pending -> stopped: the start failed, and the state reason says why.
			if why == "" {
				why = "the instance stopped again"
			}
			return &stoppedAgain{why}
		case st != "running":
			continue
		}
		seenPending = true
		ping, err := session.CheckPing(ctx, ssmapi, id)
		if err != nil {
			if tunnel.Classify(err) == tunnel.ReasonAccessDenied {
				return nil // can't read SSM status: running is the best we know
			}
			continue
		}
		if ping.Registered && ping.PingStatus == string(ssmtypes.PingStatusOnline) {
			return nil
		}
	}
}

// ensureRunning is step 2b of Connect (4.5): for an instance that isn't Online, read its EC2 state. A stopped instance
// fails with NeedsStart unless start is set, in which case it is started and waited for; a pending one is waited for.
// started reports that the instance came up, so the caller should check PingStatus again. Without permission to read
// the EC2 state the check is skipped: it only exists to give a better answer than TargetNotConnected.
func ensureRunning(ctx context.Context, ec2api StartAPI, ssmapi session.API, id string, start bool,
	say func(Level, string, ...any), tell func(Level, bool, msg.M), publish func(func(*TunnelStatus))) (started bool, r tunnel.Reason, err error) {
	st, _, err := ec2State(ctx, ec2api, id)
	if err != nil {
		if tunnel.Classify(err) == tunnel.ReasonCredentials {
			return false, tunnel.ReasonCredentials, err
		}
		say(Warn, "cannot read the instance's EC2 state, skipping the stopped-instance check: %v", err)
		return false, tunnel.ReasonNone, nil
	}
	switch st {
	case "stopped":
		if !start {
			// No end reason: nothing failed yet, the user just has to agree to start it (the menu shows "Instance stopped").
			return false, tunnel.ReasonNone, &NeedsStart{msg.New("instance.stopped")}
		}
	case "pending":
		start = false // already starting: just wait for it
	case "stopping":
		return false, tunnel.ReasonStartFailed, msg.Errorf("instance.stopping")
	default:
		return false, tunnel.ReasonNone, nil
	}
	publish(func(s *TunnelStatus) { s.Starting = true })
	defer publish(func(s *TunnelStatus) { s.Starting = false })
	if start {
		tell(Info, false, msg.New("instance.starting"))
	} else {
		say(Info, "The instance is starting; waiting for its SSM Agent")
	}
	err = startAndWait(ctx, ec2api, ssmapi, id, start, startPoll, StartTimeout)
	switch {
	case err == nil:
		say(Info, "The instance is running")
		return true, tunnel.ReasonNone, nil
	case ctx.Err() != nil:
		return false, tunnel.ReasonUserStop, ctx.Err()
	case tunnel.Classify(err) == tunnel.ReasonCredentials:
		return false, tunnel.ReasonCredentials, err
	}
	// Its own reason, not ReasonTargetNotConnected (the agent isn't the problem) and not ReasonAccessDenied even when
	// denied: that would mark the tunnel "No access" for StartSession (4.5), which may well be allowed.
	return false, tunnel.ReasonStartFailed, startErr(err)
}

// stoppedAgain is a start that EC2 accepted but that ended with the instance stopped again; Reason is EC2's state
// reason (code and message).
type stoppedAgain struct{ Reason string }

func (e *stoppedAgain) Error() string { return e.Reason }

// startCause maps the EC2 error code, or the state reason of a start that fell back to stopped, to a message key
// that says what to do. Codes: https://docs.aws.amazon.com/AWSEC2/latest/APIReference/errors-overview.html
func startCause(err error) string {
	code := ""
	var sa *stoppedAgain
	var api smithy.APIError
	switch {
	case errors.As(err, &sa):
		code = sa.Reason
	case errors.As(err, &api):
		code = api.ErrorCode()
	}
	switch {
	case strings.Contains(code, "InsufficientInstanceCapacity"), strings.Contains(code, "InsufficientHostCapacity"),
		strings.Contains(code, "InsufficientCapacity"):
		return "instance.start_no_capacity"
	case strings.Contains(code, "VcpuLimitExceeded"), strings.Contains(code, "InstanceLimitExceeded"):
		return "instance.start_quota"
	case strings.Contains(code, "InvalidKMSKey"), strings.Contains(code, "Client.InternalError"):
		// "Client error on launch" is almost always an EBS volume whose KMS key the instance can't use.
		return "instance.start_kms"
	case strings.Contains(code, "IncorrectInstanceState"), strings.Contains(code, "IncorrectState"):
		return "instance.start_wrong_state"
	}
	return ""
}

// startErr turns a failure to start or bring up an instance into a message.
func startErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, errStartTimeout):
		return msg.Errorf("instance.start_timeout", "min", int(StartTimeout/time.Minute))
	case tunnel.Classify(err) == tunnel.ReasonCredentials:
		return err
	case tunnel.Classify(err) == tunnel.ReasonAccessDenied:
		return msg.Wrap(err, "instance.start_denied")
	}
	if key := startCause(err); key != "" {
		return msg.Wrap(err, key)
	}
	return msg.Wrap(err, "instance.start_failed")
}
