package core

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	ssmtypes "github.com/aws/aws-sdk-go-v2/service/ssm/types"
	"github.com/aws/smithy-go"

	"ssm-tunnel/internal/config"
	"ssm-tunnel/internal/msg"
	"ssm-tunnel/internal/tunnel"
)

// startFake plays back an instance going through EC2 states (one per DescribeInstances call, the last one repeats)
// and SSM ping statuses (one per DescribeInstanceInformation call).
type startFake struct {
	mu       sync.Mutex
	states   []string
	pings    []string
	startErr error
	ssmErr   error
	started  int
}

func next(s *[]string) string {
	v := (*s)[0]
	if len(*s) > 1 {
		*s = (*s)[1:]
	}
	return v
}

func (f *startFake) DescribeInstances(_ context.Context, in *ec2.DescribeInstancesInput, _ ...func(*ec2.Options)) (*ec2.DescribeInstancesOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	st := next(&f.states)
	inst := ec2types.Instance{InstanceId: aws.String("i-0123456789abcdef0"), State: &ec2types.InstanceState{Name: ec2types.InstanceStateName(st)}}
	if st == "stopped" && f.started > 0 {
		inst.StateReason = &ec2types.StateReason{Message: aws.String("Server.InsufficientInstanceCapacity")}
	}
	return &ec2.DescribeInstancesOutput{Reservations: []ec2types.Reservation{{Instances: []ec2types.Instance{inst}}}}, nil
}

func (f *startFake) StartInstances(context.Context, *ec2.StartInstancesInput, ...func(*ec2.Options)) (*ec2.StartInstancesOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.startErr != nil {
		return nil, f.startErr
	}
	f.started++
	return &ec2.StartInstancesOutput{}, nil
}

func (f *startFake) DescribeInstanceInformation(context.Context, *ssm.DescribeInstanceInformationInput, ...func(*ssm.Options)) (*ssm.DescribeInstanceInformationOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ssmErr != nil {
		return nil, f.ssmErr
	}
	p := next(&f.pings)
	if p == "" {
		return &ssm.DescribeInstanceInformationOutput{}, nil
	}
	return &ssm.DescribeInstanceInformationOutput{InstanceInformationList: []ssmtypes.InstanceInformation{
		{InstanceId: aws.String("i-0123456789abcdef0"), PingStatus: ssmtypes.PingStatus(p)}}}, nil
}

func (f *startFake) StartSession(context.Context, *ssm.StartSessionInput, ...func(*ssm.Options)) (*ssm.StartSessionOutput, error) {
	panic("not used")
}

func (f *startFake) TerminateSession(context.Context, *ssm.TerminateSessionInput, ...func(*ssm.Options)) (*ssm.TerminateSessionOutput, error) {
	panic("not used")
}

const testID = "i-0123456789abcdef0"

func TestStartAndWait(t *testing.T) {
	denied := &smithy.GenericAPIError{Code: "UnauthorizedOperation", Message: "not authorized"}
	cases := []struct {
		name string
		f    *startFake
		want string // "" for success, else a substring of the error
	}{
		{"comes online", &startFake{states: []string{"pending", "running"}, pings: []string{"ConnectionLost", "Online"}}, ""},
		{"stopped before pending is eventual consistency", &startFake{states: []string{"stopped", "pending", "running"}, pings: []string{"Online"}}, ""},
		{"start fails", &startFake{states: []string{"pending", "stopped"}}, "InsufficientInstanceCapacity"},
		{"no SSM read permission settles for running", &startFake{states: []string{"running"}, ssmErr: denied}, ""},
		{"start denied", &startFake{states: []string{"stopped"}, startErr: denied}, "not authorized"},
		{"never online", &startFake{states: []string{"running"}, pings: []string{"ConnectionLost"}}, errStartTimeout.Error()},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := startAndWait(context.Background(), c.f, c.f, testID, true, time.Millisecond, 200*time.Millisecond)
			if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
				t.Fatalf("err = %v, want %q", err, c.want)
			}
		})
	}
}

func TestEnsureRunning(t *testing.T) {
	noop := func(Level, string, ...any) {}
	var told []msg.M
	tell := func(_ Level, _ bool, m msg.M) { told = append(told, m) }
	var starting []bool
	publish := func(f func(*TunnelStatus)) { var s TunnelStatus; f(&s); starting = append(starting, s.Starting) }

	// Stopped without consent: NeedsStart, nothing started.
	f := &startFake{states: []string{"stopped"}}
	_, r, err := ensureRunning(context.Background(), f, f, testID, false, noop, tell, publish)
	var ns *NeedsStart
	if !errors.As(err, &ns) || r != tunnel.ReasonNone || f.started != 0 {
		t.Fatalf("stopped: r=%v err=%v started=%d", r, err, f.started)
	}

	// Running but offline: nothing to do, the caller's PingStatus hint applies.
	f = &startFake{states: []string{"running"}}
	if started, _, err := ensureRunning(context.Background(), f, f, testID, true, noop, tell, publish); started || err != nil {
		t.Fatalf("running: started=%v err=%v", started, err)
	}

	// Stopping: a clear message instead of NeedsStart.
	f = &startFake{states: []string{"stopping"}}
	if _, _, err := ensureRunning(context.Background(), f, f, testID, true, noop, tell, publish); msg.From(err).Key != "instance.stopping" {
		t.Fatalf("stopping: err=%v", err)
	}

	// Start denied: its own message, and not ReasonAccessDenied (that would mark StartSession as denied).
	f = &startFake{states: []string{"stopped"}, startErr: &smithy.GenericAPIError{Code: "UnauthorizedOperation"}}
	_, r, err = ensureRunning(context.Background(), f, f, testID, true, noop, tell, publish)
	if msg.From(err).Key != "instance.start_denied" || r != tunnel.ReasonStartFailed {
		t.Fatalf("start denied: r=%v err=%v", r, err)
	}
	if len(starting) < 2 || !starting[0] || starting[len(starting)-1] {
		t.Fatalf("Starting must be set while waiting and cleared after: %v", starting)
	}

	// No permission to read the EC2 state: skip the check.
	f = &startFake{states: []string{"stopped"}}
	deniedEC2 := deniedDescribe{f}
	if started, r, err := ensureRunning(context.Background(), deniedEC2, f, testID, true, noop, tell, publish); started || err != nil || r != tunnel.ReasonNone {
		t.Fatalf("describe denied: started=%v r=%v err=%v", started, r, err)
	}
	if len(told) == 0 || told[0].Key != "instance.starting" {
		t.Fatalf("expected an instance.starting message, got %v", told)
	}
}

type deniedDescribe struct{ *startFake }

func (deniedDescribe) DescribeInstances(context.Context, *ec2.DescribeInstancesInput, ...func(*ec2.Options)) (*ec2.DescribeInstancesOutput, error) {
	return nil, &smithy.GenericAPIError{Code: "UnauthorizedOperation"}
}

func (f *startFake) StopInstances(context.Context, *ec2.StopInstancesInput, ...func(*ec2.Options)) (*ec2.StopInstancesOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.startErr != nil {
		return nil, f.startErr
	}
	f.started-- // counts stops as negative starts
	return &ec2.StopInstancesOutput{}, nil
}

func TestPower(t *testing.T) {
	tun := &config.Tunnel{Name: "web", Profile: "dev", Region: "us-east-1", Target: testID, RemotePort: 22}
	power := func(f *startFake) *Power { return &Power{EC2: f, SSM: f, Tunnel: tun, Poll: time.Millisecond} }
	ctx := context.Background()

	f := &startFake{states: []string{"running"}}
	if changed, err := power(f).Start(ctx); changed || err != nil || f.started != 0 {
		t.Fatalf("start a running instance: changed=%v err=%v", changed, err)
	}
	f = &startFake{states: []string{"stopped", "stopped", "pending", "running"}, pings: []string{"Online"}}
	if changed, err := power(f).Start(ctx); !changed || err != nil || f.started != 1 {
		t.Fatalf("start: changed=%v err=%v", changed, err)
	}
	if err := power(f).WaitOnline(ctx); err != nil {
		t.Fatalf("a stale stopped read right after the start must not fail the wait: %v", err)
	}

	f = &startFake{states: []string{"running", "stopping", "stopped"}}
	if changed, err := power(f).Stop(ctx); !changed || err != nil || f.started != -1 {
		t.Fatalf("stop: changed=%v err=%v", changed, err)
	}
	if err := power(f).WaitStopped(ctx); err != nil {
		t.Fatal(err)
	}
	f = &startFake{states: []string{"stopped"}}
	if changed, err := power(f).Stop(ctx); changed || err != nil || f.started != 0 {
		t.Fatalf("stop a stopped instance: changed=%v err=%v", changed, err)
	}
	f = &startFake{states: []string{"running"}, startErr: &smithy.GenericAPIError{Code: "UnauthorizedOperation"}}
	if _, err := power(f).Stop(ctx); msg.From(err).Key != "instance.stop_denied" {
		t.Fatalf("stop denied: %v", err)
	}
	f = &startFake{states: []string{"terminated"}}
	if _, err := power(f).Start(ctx); msg.From(err).Key != "instance.gone" {
		t.Fatalf("start a terminated instance: %v", err)
	}
}

func TestStartErrMessages(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{&smithy.GenericAPIError{Code: "InsufficientInstanceCapacity", Message: "Insufficient capacity."}, "instance.start_no_capacity"},
		{&smithy.GenericAPIError{Code: "VcpuLimitExceeded"}, "instance.start_quota"},
		{&smithy.GenericAPIError{Code: "IncorrectInstanceState"}, "instance.start_wrong_state"},
		{&stoppedAgain{"Server.InsufficientInstanceCapacity Insufficient capacity."}, "instance.start_no_capacity"},
		{&stoppedAgain{"Client.InternalError Client.InternalError: Client error on launch"}, "instance.start_kms"},
		{&smithy.GenericAPIError{Code: "UnauthorizedOperation"}, "instance.start_denied"},
		{errStartTimeout, "instance.start_timeout"},
		{errors.New("something else"), "instance.start_failed"},
	}
	for _, c := range cases {
		m := msg.From(startErr(c.err))
		if m.Key != c.want {
			t.Errorf("%v: key %q, want %q", c.err, m.Key, c.want)
		}
		if c.want != "instance.start_timeout" && m.Args["error"] == nil {
			t.Errorf("%v: the raw error must stay available as detail", c.err)
		}
	}
	// Through the connect flow the end reason is start_failed, not "agent offline".
	f := &startFake{states: []string{"stopped"}, startErr: &smithy.GenericAPIError{Code: "InsufficientInstanceCapacity"}}
	noop := func(Level, string, ...any) {}
	_, r, err := ensureRunning(context.Background(), f, f, testID, true, noop, func(Level, bool, msg.M) {}, func(func(*TunnelStatus)) {})
	if r != tunnel.ReasonStartFailed || msg.From(err).Key != "instance.start_no_capacity" {
		t.Fatalf("r=%v err=%v", r, err)
	}
}
