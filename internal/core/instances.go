package core

import (
	"context"
	"sort"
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
