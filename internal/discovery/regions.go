package discovery

import (
	"context"
	"errors"
	"slices"
	"sort"
	"sync"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/smithy-go"
)

// ScanConcurrency is the number of regions scanned at once. A full scan usually covers about 17
// enabled regions with two APIs each; in parallel it takes a few seconds to a dozen or so.
const ScanConcurrency = 6

// RegionsAPI is the interface used to list regions (DescribeRegions is not paginated, so the SDK
// generates no APIClient interface for it).
type RegionsAPI interface {
	DescribeRegions(ctx context.Context, in *ec2.DescribeRegionsInput, opts ...func(*ec2.Options)) (*ec2.DescribeRegionsOutput, error)
}

// ListRegions returns the regions enabled in the account (excluding opt-in regions not enabled).
// Requires ec2:DescribeRegions.
func ListRegions(ctx context.Context, api RegionsAPI) ([]string, error) {
	out, err := api.DescribeRegions(ctx, &ec2.DescribeRegionsInput{AllRegions: aws.Bool(false)})
	if err != nil {
		return nil, err
	}
	var regions []string
	for _, r := range out.Regions {
		switch aws.ToString(r.OptInStatus) {
		case "", "opt-in-not-required", "opted-in":
			regions = append(regions, aws.ToString(r.RegionName))
		}
	}
	sort.Strings(regions)
	return regions, nil
}

// RegionDenied reports whether a region failure means "access not allowed here": an organization SCP
// blocks the region (AccessDenied, UnauthorizedOperation), or it is an opt-in region that is not
// enabled (AuthFailure, UnrecognizedClient). Such regions are skipped silently and do not count as
// scan failures.
func RegionDenied(err error) bool {
	var api smithy.APIError
	if !errors.As(err, &api) {
		return false
	}
	switch api.ErrorCode() {
	case "UnauthorizedOperation", "AccessDenied", "AccessDeniedException",
		"AuthFailure", "UnrecognizedClientException", "InvalidClientTokenId", "OptInRequired":
		return true
	}
	return false
}

// RegionResult summarizes a multi-region scan.
type RegionResult struct {
	Found   []Instance
	Scanned []string          // regions scanned successfully
	Skipped []string          // regions without access, skipped silently
	Failed  map[string]string // regions that actually failed, with the reason
	Denied  []string          // API actions that were denied in some skipped region (e.g. ec2:DescribeInstances)
}

// ScanRegions scans several regions in parallel. clients creates the clients for each region (the
// region must be set explicitly). If done is non-nil it is called once per finished region (success or
// not) so the UI can show progress; it is called with an internal lock held, so it must not block.
func ScanRegions(ctx context.Context, regions []string, clients func(region string) (Clients, error), done func(region string)) *RegionResult {
	res := &RegionResult{Failed: map[string]string{}}
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, ScanConcurrency)
	for _, r := range regions {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			c, err := clients(r)
			var insts []Instance
			if err == nil {
				insts, err = ScanRegion(ctx, c, r)
			}
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				res.Found = append(res.Found, insts...)
				res.Scanned = append(res.Scanned, r)
			case RegionDenied(err):
				res.Skipped = append(res.Skipped, r)
				var ae *ActionError
				if errors.As(err, &ae) && !slices.Contains(res.Denied, ae.Action) {
					res.Denied = append(res.Denied, ae.Action)
				}
			default:
				res.Failed[r] = err.Error()
			}
			if done != nil {
				done(r)
			}
		}()
	}
	wg.Wait()
	sort.Strings(res.Scanned)
	sort.Strings(res.Skipped)
	sort.Strings(res.Denied)
	sort.Slice(res.Found, func(i, j int) bool {
		if res.Found[i].Region != res.Found[j].Region {
			return res.Found[i].Region < res.Found[j].Region
		}
		return res.Found[i].ID < res.Found[j].ID
	})
	return res
}
