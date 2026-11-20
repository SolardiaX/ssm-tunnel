package core

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	ssmtypes "github.com/aws/aws-sdk-go-v2/service/ssm/types"

	"ssm-tunnel/internal/discovery"
)

// InstanceInfo 是配置里一台实例的当前状态，菜单据此显示 ⊘ ⚠ ① 等图标（4.4）。
// PingStatus 是 SSM 的缓存值，只用来提前给出提示，不是保证（4.5）。
type InstanceInfo struct {
	Gone         bool      `json:"gone,omitempty"`         // EC2 里已经没有这台实例（或已终止）：配置里保留，只标注
	State        string    `json:"state,omitempty"`        // running、stopped …
	Registered   bool      `json:"registered"`             // 是否注册到了 SSM
	PingStatus   string    `json:"pingStatus,omitempty"`   // Online、ConnectionLost …
	AgentVersion string    `json:"agentVersion,omitempty"` //
	OldAgent     bool      `json:"oldAgent,omitempty"`     // 低于 3.0.222，只支持单条连接
	Platform     string    `json:"platform,omitempty"`
	CheckedAt    time.Time `json:"checkedAt"`
	// Detail 是"详情"窗口用的更多信息。不进快照（快照每次状态变化都推送），由 tunnel.details 单独取。
	Detail *InstanceDetail `json:"-"`
}

// InstanceDetail 来自同样两次调用（DescribeInstances、DescribeInstanceInformation）里的更多字段，
// 不需要新的 IAM 权限。Name 标签只用于显示（4.3）。
type InstanceDetail struct {
	Name            string    `json:"name,omitempty"`
	InstanceType    string    `json:"instanceType,omitempty"`
	Architecture    string    `json:"architecture,omitempty"`
	PlatformDetails string    `json:"platformDetails,omitempty"` // Linux/UNIX、Windows …
	PrivateIP       string    `json:"privateIp,omitempty"`
	PublicIP        string    `json:"publicIp,omitempty"`
	AZ              string    `json:"availabilityZone,omitempty"`
	LaunchTime      time.Time `json:"launchTime,omitzero"`
	IAMRole         string    `json:"iamInstanceProfile,omitempty"` // 实例配置文件名（ARN 的最后一段）
	LastPing        time.Time `json:"lastPing,omitzero"`            // SSM Agent 最后一次心跳
}

// InstanceAPIs 是查询实例状态用到的两个接口。
type InstanceAPIs struct {
	EC2 ec2.DescribeInstancesAPIClient
	SSM ssm.DescribeInstanceInformationAPIClient
}

// FetchInstances 查询一个 region 里指定实例的状态。比完整扫描便宜得多：按 instance-id 过滤，
// 查不到的实例不会让整个调用报错（DescribeInstances 直接给 InstanceIds 时会因 NotFound 整体失败）。
func FetchInstances(ctx context.Context, api InstanceAPIs, targets []string) (map[string]InstanceInfo, error) {
	now := time.Now()
	out := map[string]InstanceInfo{}
	for _, t := range targets {
		out[t] = InstanceInfo{Gone: true, CheckedAt: now}
	}
	for _, chunk := range chunks(targets, 50) {
		pager := ec2.NewDescribeInstancesPaginator(api.EC2, &ec2.DescribeInstancesInput{
			Filters: []ec2types.Filter{{Name: aws.String("instance-id"), Values: chunk}},
		})
		for pager.HasMorePages() {
			page, err := pager.NextPage(ctx)
			if err != nil {
				return nil, err
			}
			for _, r := range page.Reservations {
				for _, in := range r.Instances {
					id := aws.ToString(in.InstanceId)
					info := out[id]
					if in.State != nil {
						info.State = string(in.State.Name)
					}
					d := &InstanceDetail{InstanceType: string(in.InstanceType), Architecture: string(in.Architecture),
						PlatformDetails: aws.ToString(in.PlatformDetails), PrivateIP: aws.ToString(in.PrivateIpAddress),
						PublicIP: aws.ToString(in.PublicIpAddress), LaunchTime: aws.ToTime(in.LaunchTime)}
					if in.Placement != nil {
						d.AZ = aws.ToString(in.Placement.AvailabilityZone)
					}
					if in.IamInstanceProfile != nil {
						arn := aws.ToString(in.IamInstanceProfile.Arn)
						d.IAMRole = arn[strings.LastIndex(arn, "/")+1:]
					}
					for _, tag := range in.Tags {
						if aws.ToString(tag.Key) == "Name" {
							d.Name = aws.ToString(tag.Value)
						}
					}
					info.Detail = d
					info.Gone = info.State == "terminated" || info.State == "shutting-down"
					out[id] = info
				}
			}
		}
		spager := ssm.NewDescribeInstanceInformationPaginator(api.SSM, &ssm.DescribeInstanceInformationInput{
			Filters: []ssmtypes.InstanceInformationStringFilter{{Key: aws.String("InstanceIds"), Values: chunk}},
		})
		for spager.HasMorePages() {
			page, err := spager.NextPage(ctx)
			if err != nil {
				return nil, err
			}
			for _, ii := range page.InstanceInformationList {
				id := aws.ToString(ii.InstanceId)
				info, ok := out[id]
				if !ok {
					continue
				}
				info.Registered = true
				info.PingStatus = string(ii.PingStatus)
				info.AgentVersion = aws.ToString(ii.AgentVersion)
				info.OldAgent = discovery.Instance{AgentVersion: info.AgentVersion}.OldAgent()
				info.Platform = aws.ToString(ii.PlatformName) + " " + aws.ToString(ii.PlatformVersion)
				if info.Detail == nil {
					info.Detail = &InstanceDetail{}
				}
				info.Detail.LastPing = aws.ToTime(ii.LastPingDateTime)
				out[id] = info
			}
		}
	}
	return out, nil
}

func chunks(s []string, n int) [][]string {
	sorted := append([]string(nil), s...)
	sort.Strings(sorted)
	var out [][]string
	for len(sorted) > 0 {
		k := min(n, len(sorted))
		out = append(out, sorted[:k])
		sorted = sorted[k:]
	}
	return out
}
