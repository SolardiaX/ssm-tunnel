package discovery

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
)

// ScanTimeout 是扫描一个 region 的总预算（只读查询，4.9）。
const ScanTimeout = 60 * time.Second

// MinMultiplexAgent 是支持多路复用的最低 SSM Agent 版本（4.3、7.1）。
const MinMultiplexAgent = "3.0.222"

// Instance 是扫描到的一台实例。
type Instance struct {
	ID     string
	Region string
	// Name 是 EC2 的 Name 标签，只用于显示，绝不参与命令拼接或实例匹配。
	Name  string
	State string // running 或 stopped

	Registered   bool   // 是否注册到了 SSM
	PingStatus   string // Online、ConnectionLost 等，是缓存值，不是保证（4.5）
	PlatformType string // Linux、Windows、MacOS
	PlatformName string // 例如 Ubuntu、Amazon Linux
	PlatformVer  string
	AgentVersion string
}

// Windows 判断实例是不是 Windows。
func (i Instance) Windows() bool {
	return strings.EqualFold(i.PlatformType, "Windows")
}

// OldAgent 判断 agent 是否低于 3.0.222（不支持多路复用，一个会话只能承载一条 TCP 连接）。
func (i Instance) OldAgent() bool {
	return i.AgentVersion != "" && versionLess(i.AgentVersion, MinMultiplexAgent)
}

func versionLess(a, b string) bool {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for k := 0; k < max(len(pa), len(pb)); k++ {
		var x, y int
		if k < len(pa) {
			x, _ = strconv.Atoi(pa[k])
		}
		if k < len(pb) {
			y, _ = strconv.Atoi(pb[k])
		}
		if x != y {
			return x < y
		}
	}
	return false
}

// Clients 是扫描用到的两个 API。用接口方便测试。
type Clients struct {
	EC2 ec2.DescribeInstancesAPIClient
	SSM ssm.DescribeInstanceInformationAPIClient
}

// ScanRegion 列出一个 region 里 running 和 stopped 的实例，并补上 SSM 的注册信息。
// 调用方创建 Clients 时必须显式带上这个 region（第 6 节实测踩过的坑）。
func ScanRegion(ctx context.Context, c Clients, region string) ([]Instance, error) {
	ctx, cancel := context.WithTimeout(ctx, ScanTimeout)
	defer cancel()

	byID := map[string]*Instance{}
	pager := ec2.NewDescribeInstancesPaginator(c.EC2, &ec2.DescribeInstancesInput{
		// terminated、shutting-down 的过滤掉，否则列表里会出现已经销毁的实例（4.3）。
		Filters: []ec2types.Filter{{Name: aws.String("instance-state-name"), Values: []string{"running", "stopped"}}},
	})
	for pager.HasMorePages() {
		page, err := pager.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		for _, r := range page.Reservations {
			for _, in := range r.Instances {
				id := aws.ToString(in.InstanceId)
				inst := &Instance{ID: id, Region: region}
				if in.State != nil {
					inst.State = string(in.State.Name)
				}
				for _, tag := range in.Tags {
					if aws.ToString(tag.Key) == "Name" {
						inst.Name = aws.ToString(tag.Value)
					}
				}
				byID[id] = inst
			}
		}
	}

	spager := ssm.NewDescribeInstanceInformationPaginator(c.SSM, &ssm.DescribeInstanceInformationInput{})
	for spager.HasMorePages() {
		page, err := spager.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		for _, info := range page.InstanceInformationList {
			// 只认 EC2 里存在且状态有效的实例；混合激活的 mi-*、已销毁仍被列出的实例都跳过。
			inst, ok := byID[aws.ToString(info.InstanceId)]
			if !ok {
				continue
			}
			inst.Registered = true
			inst.PingStatus = string(info.PingStatus)
			inst.PlatformType = string(info.PlatformType)
			inst.PlatformName = aws.ToString(info.PlatformName)
			inst.PlatformVer = aws.ToString(info.PlatformVersion)
			inst.AgentVersion = aws.ToString(info.AgentVersion)
		}
	}

	out := make([]Instance, 0, len(byID))
	for _, inst := range byID {
		out = append(out, *inst)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}
