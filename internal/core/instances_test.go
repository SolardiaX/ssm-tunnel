package core

import (
	"context"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	ssmtypes "github.com/aws/aws-sdk-go-v2/service/ssm/types"
)

type fakeEC2 struct{ states map[string]string }

func (f fakeEC2) DescribeInstances(_ context.Context, in *ec2.DescribeInstancesInput, _ ...func(*ec2.Options)) (*ec2.DescribeInstancesOutput, error) {
	if len(in.InstanceIds) > 0 || len(in.Filters) != 1 || aws.ToString(in.Filters[0].Name) != "instance-id" {
		panic("必须用 instance-id 过滤，不能直接给 InstanceIds（查不到时整体报 NotFound）")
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
			t.Errorf("%s：%s（%+v）", id, what, got[id])
		}
	}
	check("i-0a", got["i-0a"].Registered && got["i-0a"].PingStatus == "Online" && !got["i-0a"].OldAgent && got["i-0a"].Platform == "Ubuntu 24.04", "在线")
	check("i-0b", got["i-0b"].State == "stopped" && !got["i-0b"].Registered && !got["i-0b"].Gone, "已停止")
	check("i-0c", got["i-0c"].PingStatus == "ConnectionLost" && got["i-0c"].OldAgent, "离线、旧版 agent")
	check("i-0d", got["i-0d"].Gone, "已终止算已不存在")
	check("i-0e", got["i-0e"].Gone, "EC2 里查不到算已不存在")
	check("i-0f", !got["i-0f"].Registered && !got["i-0f"].Gone, "运行中但未注册到 SSM")
}
