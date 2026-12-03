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

// ScanTimeout is the total budget for scanning one region (read-only queries, 4.9).
const ScanTimeout = 60 * time.Second

// MinMultiplexAgent is the minimum SSM Agent version that supports multiplexing (4.3, 7.1).
const MinMultiplexAgent = "3.0.222"

// Instance is one scanned instance.
type Instance struct {
	ID     string
	Region string
	// Name is the EC2 Name tag, for display only; never used to build commands or match instances.
	Name  string
	State string // pending, running, stopping or stopped

	Registered   bool   // whether registered with SSM
	PingStatus   string // Online, ConnectionLost, etc.; a cached value, not a guarantee (4.5)
	PlatformType string // Linux, Windows, MacOS
	PlatformName string // e.g. Ubuntu, Amazon Linux
	PlatformVer  string
	AgentVersion string

	// From EC2, so known even when SSM has no record (a stopped instance): used for the platform and login user.
	PlatformDetails string // Linux/UNIX, Windows, Red Hat Enterprise Linux, ...
	ImageID         string
	ImageName       string // AMI name, best effort (ec2:DescribeImages); "" without permission or for a deleted AMI
}

// Windows reports whether the instance runs Windows.
func (i Instance) Windows() bool {
	if i.PlatformType != "" {
		return strings.EqualFold(i.PlatformType, "Windows")
	}
	return strings.Contains(strings.ToLower(i.PlatformDetails), "windows")
}

// OldAgent reports whether the agent is older than 3.0.222 (no multiplexing; one session
// carries only one TCP connection).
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

// ActionError names the API action that failed, so a denial can tell the user which permission is missing (Section 6).
type ActionError struct {
	Action string
	Err    error
}

func (e *ActionError) Error() string { return e.Action + ": " + e.Err.Error() }
func (e *ActionError) Unwrap() error { return e.Err }

// Clients holds the two APIs used by a scan. Interfaces make testing easier.
type Clients struct {
	EC2 ec2.DescribeInstancesAPIClient
	SSM ssm.DescribeInstanceInformationAPIClient
	// Images, when set, looks up AMI names of instances SSM knows nothing about (stopped ones), to infer the login
	// user. Optional and best effort: without ec2:DescribeImages the user is just not inferred.
	Images ec2.DescribeImagesAPIClient
}

// ScanRegion lists the instances that exist (not terminated or shutting down) in a region and fills in SSM registration info.
// The caller must create Clients with this region set explicitly (a pitfall hit in testing, section 6).
func ScanRegion(ctx context.Context, c Clients, region string) ([]Instance, error) {
	ctx, cancel := context.WithTimeout(ctx, ScanTimeout)
	defer cancel()

	byID := map[string]*Instance{}
	pager := ec2.NewDescribeInstancesPaginator(c.EC2, &ec2.DescribeInstancesInput{
		// Filter out terminated and shutting-down, otherwise destroyed instances show up in the list (4.3). Keep
		// pending and stopping: leaving them out would report their tunnels as gone, and gone tunnels can be removed.
		Filters: []ec2types.Filter{{Name: aws.String("instance-state-name"), Values: []string{"pending", "running", "stopping", "stopped"}}},
	})
	for pager.HasMorePages() {
		page, err := pager.NextPage(ctx)
		if err != nil {
			return nil, &ActionError{Action: "ec2:DescribeInstances", Err: err}
		}
		for _, r := range page.Reservations {
			for _, in := range r.Instances {
				id := aws.ToString(in.InstanceId)
				inst := &Instance{ID: id, Region: region}
				if in.State != nil {
					inst.State = string(in.State.Name)
				}
				inst.PlatformDetails, inst.ImageID = aws.ToString(in.PlatformDetails), aws.ToString(in.ImageId)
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
			return nil, &ActionError{Action: "ssm:DescribeInstanceInformation", Err: err}
		}
		for _, info := range page.InstanceInformationList {
			// Only accept instances that exist in EC2 with a valid state; skip hybrid-activated mi-* and
			// destroyed instances that are still listed.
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

	if c.Images != nil {
		imageNames(ctx, c.Images, byID)
	}

	out := make([]Instance, 0, len(byID))
	for _, inst := range byID {
		out = append(out, *inst)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// imageNames fills in the AMI names of instances without an SSM record. Errors are ignored: this only improves the
// login-user guess. Filtering by image-id keeps a deleted AMI from failing the call.
func imageNames(ctx context.Context, api ec2.DescribeImagesAPIClient, byID map[string]*Instance) {
	want := map[string][]*Instance{}
	for _, inst := range byID {
		if !inst.Registered && inst.ImageID != "" {
			want[inst.ImageID] = append(want[inst.ImageID], inst)
		}
	}
	ids := make([]string, 0, len(want))
	for id := range want {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for len(ids) > 0 {
		chunk := ids[:min(100, len(ids))]
		ids = ids[len(chunk):]
		out, err := api.DescribeImages(ctx, &ec2.DescribeImagesInput{
			Filters: []ec2types.Filter{{Name: aws.String("image-id"), Values: chunk}},
		})
		if err != nil {
			return
		}
		for _, img := range out.Images {
			for _, inst := range want[aws.ToString(img.ImageId)] {
				inst.ImageName = aws.ToString(img.Name)
			}
		}
	}
}
