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

// InstanceInfo is the current state of an instance in the config; the menu shows icons such as ⊘ ⚠ ① based on it (4.4).
// PingStatus is SSM's cached value, used only to give an early hint, not a guarantee (4.5).
type InstanceInfo struct {
	Gone         bool      `json:"gone,omitempty"`         // the instance no longer exists in EC2 (or is terminated): kept in the config, only flagged
	State        string    `json:"state,omitempty"`        // running, stopped, ...
	Registered   bool      `json:"registered"`             // whether it is registered with SSM
	PingStatus   string    `json:"pingStatus,omitempty"`   // Online, ConnectionLost, ...
	AgentVersion string    `json:"agentVersion,omitempty"` //
	OldAgent     bool      `json:"oldAgent,omitempty"`     // below 3.0.222, supports only one connection
	Platform     string    `json:"platform,omitempty"`
	CheckedAt    time.Time `json:"checkedAt"`
	// Detail is extra information for the Details window. It is not in the snapshot (which is pushed on every state change); fetch it via tunnel.details.
	Detail *InstanceDetail `json:"-"`
}

// InstanceDetail holds more fields from the same two calls (DescribeInstances, DescribeInstanceInformation),
// so no new IAM permissions are needed. The Name tag is for display only (4.3).
type InstanceDetail struct {
	Name            string    `json:"name,omitempty"`
	InstanceType    string    `json:"instanceType,omitempty"`
	Architecture    string    `json:"architecture,omitempty"`
	PlatformDetails string    `json:"platformDetails,omitempty"` // Linux/UNIX, Windows, ...
	PrivateIP       string    `json:"privateIp,omitempty"`
	PublicIP        string    `json:"publicIp,omitempty"`
	AZ              string    `json:"availabilityZone,omitempty"`
	LaunchTime      time.Time `json:"launchTime,omitzero"`
	IAMRole         string    `json:"iamInstanceProfile,omitempty"` // instance profile name (last segment of the ARN)
	LastPing        time.Time `json:"lastPing,omitzero"`            // last SSM Agent heartbeat
}

// InstanceAPIs are the two APIs used to query instance state.
type InstanceAPIs struct {
	EC2 ec2.DescribeInstancesAPIClient
	SSM ssm.DescribeInstanceInformationAPIClient
}

// FetchInstances queries the state of the given instances in one region. Much cheaper than a full scan: it filters by instance-id,
// so a missing instance does not fail the whole call (passing InstanceIds to DescribeInstances fails entirely with NotFound).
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
