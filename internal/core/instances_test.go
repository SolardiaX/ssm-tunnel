package core

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	ssmtypes "github.com/aws/aws-sdk-go-v2/service/ssm/types"
)

type fakeEC2 struct{ states map[string]string }

func (f fakeEC2) DescribeInstances(_ context.Context, in *ec2.DescribeInstancesInput, _ ...func(*ec2.Options)) (*ec2.DescribeInstancesOutput, error) {
	if len(in.InstanceIds) > 0 || len(in.Filters) != 1 || aws.ToString(in.Filters[0].Name) != "instance-id" {
		panic("must filter by instance-id, not pass InstanceIds directly (a missing one fails the whole call with NotFound)")
	}
	var insts []ec2types.Instance
	for _, id := range in.Filters[0].Values {
		if st, ok := f.states[id]; ok {
			insts = append(insts, ec2types.Instance{InstanceId: aws.String(id), State: &ec2types.InstanceState{Name: ec2types.InstanceStateName(st)}})
		}
	}
	return &ec2.DescribeInstancesOutput{Reservations: []ec2types.Reservation{{Instances: insts}}}, nil
}

type fakeSSM struct {
	info []ssmtypes.InstanceInformation
}

func (f fakeSSM) DescribeInstanceInformation(context.Context, *ssm.DescribeInstanceInformationInput, ...func(*ssm.Options)) (*ssm.DescribeInstanceInformationOutput, error) {
	return &ssm.DescribeInstanceInformationOutput{InstanceInformationList: f.info}, nil
}

func TestFetchInstances(t *testing.T) {
	api := InstanceAPIs{
		EC2: fakeEC2{states: map[string]string{"i-0a": "running", "i-0b": "stopped", "i-0c": "running", "i-0d": "terminated", "i-0f": "running"}},
		SSM: fakeSSM{info: []ssmtypes.InstanceInformation{
			{InstanceId: aws.String("i-0a"), PingStatus: "Online", AgentVersion: aws.String("3.3.0.0"), PlatformName: aws.String("Ubuntu"), PlatformVersion: aws.String("24.04")},
			{InstanceId: aws.String("i-0c"), PingStatus: "ConnectionLost", AgentVersion: aws.String("3.0.161.0")},
		}},
	}
	got, err := FetchInstances(context.Background(), api, []string{"i-0a", "i-0b", "i-0c", "i-0d", "i-0e", "i-0f"})
	if err != nil {
		t.Fatal(err)
	}
	check := func(id string, ok bool, what string) {
		t.Helper()
		if !ok {
			t.Errorf("%s: %s (%+v)", id, what, got[id])
		}
	}
	check("i-0a", got["i-0a"].Registered && got["i-0a"].PingStatus == "Online" && !got["i-0a"].OldAgent && got["i-0a"].Platform == "Ubuntu 24.04", "online")
	check("i-0b", got["i-0b"].State == "stopped" && !got["i-0b"].Registered && !got["i-0b"].Gone, "stopped")
	check("i-0c", got["i-0c"].PingStatus == "ConnectionLost" && got["i-0c"].OldAgent, "offline, old agent")
	check("i-0d", got["i-0d"].Gone, "terminated counts as gone")
	check("i-0e", got["i-0e"].Gone, "missing from EC2 counts as gone")
	check("i-0f", !got["i-0f"].Registered && !got["i-0f"].Gone, "running but not registered with SSM")
}

type fakeEC2Detail struct{}

func (fakeEC2Detail) DescribeInstances(context.Context, *ec2.DescribeInstancesInput, ...func(*ec2.Options)) (*ec2.DescribeInstancesOutput, error) {
	launch := time.Date(2026, 11, 1, 8, 0, 0, 0, time.UTC)
	return &ec2.DescribeInstancesOutput{Reservations: []ec2types.Reservation{{Instances: []ec2types.Instance{{
		InstanceId: aws.String("i-0a"), State: &ec2types.InstanceState{Name: "running"},
		InstanceType: "t4g.small", Architecture: "arm64", PlatformDetails: aws.String("Linux/UNIX"),
		PrivateIpAddress: aws.String("10.0.1.5"), LaunchTime: &launch,
		Placement:          &ec2types.Placement{AvailabilityZone: aws.String("ap-northeast-1a")},
		IamInstanceProfile: &ec2types.IamInstanceProfile{Arn: aws.String("arn:aws:iam::111122223333:instance-profile/path/ssm-role")},
		Tags:               []ec2types.Tag{{Key: aws.String("env"), Value: aws.String("dev")}, {Key: aws.String("Name"), Value: aws.String(`<img onerror=x>`)}},
	}}}}}, nil
}

// The detail fields come from the same two calls; the Name tag is kept verbatim (display only, the UI renders it as text).
func TestFetchInstancesDetail(t *testing.T) {
	ping := time.Date(2026, 11, 20, 1, 2, 3, 0, time.UTC)
	got, err := FetchInstances(context.Background(), InstanceAPIs{EC2: fakeEC2Detail{},
		SSM: fakeSSM{info: []ssmtypes.InstanceInformation{{InstanceId: aws.String("i-0a"), PingStatus: "Online", LastPingDateTime: &ping}}}},
		[]string{"i-0a"})
	if err != nil {
		t.Fatal(err)
	}
	d := got["i-0a"].Detail
	if d == nil || d.InstanceType != "t4g.small" || d.Architecture != "arm64" || d.PrivateIP != "10.0.1.5" || d.AZ != "ap-northeast-1a" ||
		d.IAMRole != "ssm-role" || d.Name != `<img onerror=x>` || d.PlatformDetails != "Linux/UNIX" || !d.LastPing.Equal(ping) || d.LaunchTime.IsZero() {
		t.Fatalf("%+v", d)
	}
	if b, _ := json.Marshal(got["i-0a"]); strings.Contains(string(b), "t4g.small") {
		t.Fatal("details must not go into the snapshot (it is pushed on every state change)")
	}
}
