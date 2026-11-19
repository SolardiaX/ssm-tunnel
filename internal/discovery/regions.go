package discovery

import (
	"context"
	"errors"
	"sort"
	"sync"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/smithy-go"
)

// ScanConcurrency 是同时扫描的 region 数。全量扫描通常有 17 个左右已启用的 region，
// 每个 region 两个 API；并行之后几秒到十几秒。
const ScanConcurrency = 6

// RegionsAPI 是列出 region 用到的接口（DescribeRegions 不分页，SDK 没有生成对应的 APIClient 接口）。
type RegionsAPI interface {
	DescribeRegions(ctx context.Context, in *ec2.DescribeRegionsInput, opts ...func(*ec2.Options)) (*ec2.DescribeRegionsOutput, error)
}

// ListRegions 返回账号里已启用的 region（不含没开通的 opt-in region）。需要 ec2:DescribeRegions。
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

// RegionDenied 判断一个 region 的失败是不是"这里不让访问"：组织的 SCP 禁掉了这个 region（AccessDenied、
// UnauthorizedOperation），或者是没开通的 opt-in region（AuthFailure、UnrecognizedClient）。
// 这类 region 静默跳过，不算扫描失败。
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

// RegionResult 是多 region 扫描的汇总。
type RegionResult struct {
	Found   []Instance
	Scanned []string          // 扫描成功的 region
	Skipped []string          // 无权访问、静默跳过的 region
	Failed  map[string]string // 真正失败的 region 及原因
}

// ScanRegions 并行扫描多个 region。clients 为每个 region 创建客户端（必须显式带上这个 region）。
// done 不为 nil 时每扫完一个 region（不管成败）调用一次，供界面显示进度；调用时持有内部锁，不要阻塞。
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
	sort.Slice(res.Found, func(i, j int) bool {
		if res.Found[i].Region != res.Found[j].Region {
			return res.Found[i].Region < res.Found[j].Region
		}
		return res.Found[i].ID < res.Found[j].ID
	})
	return res
}
