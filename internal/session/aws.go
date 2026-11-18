package session

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	ssmtypes "github.com/aws/aws-sdk-go-v2/service/ssm/types"

	"ssm-tunnel/internal/tunnel"
)

// PortForwardDocument 是端口转发用的会话文档。
const PortForwardDocument = "AWS-StartPortForwardingSession"

// CallTimeout 是单个控制面调用的预算（4.9）。
const CallTimeout = 20 * time.Second

// API 是用到的 SSM 接口。
type API interface {
	StartSession(ctx context.Context, in *ssm.StartSessionInput, opts ...func(*ssm.Options)) (*ssm.StartSessionOutput, error)
	TerminateSession(ctx context.Context, in *ssm.TerminateSessionInput, opts ...func(*ssm.Options)) (*ssm.TerminateSessionOutput, error)
	DescribeInstanceInformation(ctx context.Context, in *ssm.DescribeInstanceInformationInput, opts ...func(*ssm.Options)) (*ssm.DescribeInstanceInformationOutput, error)
}

var reReasonChar = regexp.MustCompile(`[^A-Za-z0-9._-]`)

// Reason 是 StartSession 的自定义 Reason，形如 ssmt/<主机名>/<隧道名>，
// 让 DescribeSessions 能按机器区分会话归属（4.5）。
func Reason(tunnelName string) string {
	host, _ := os.Hostname()
	host = reReasonChar.ReplaceAllString(strings.SplitN(host, ".", 2)[0], "")
	if host == "" {
		host = "unknown"
	}
	return "ssmt/" + host + "/" + tunnelName
}

// Endpoint 返回 region 的 SSM endpoint（作为 plugin 的第 6 个参数）。
func Endpoint(region string) string {
	if strings.HasPrefix(region, "cn-") {
		return "https://ssm." + region + ".amazonaws.com.cn"
	}
	return "https://ssm." + region + ".amazonaws.com"
}

// Starter 为一条隧道调用 StartSession，返回交给 plugin 的参数。
func Starter(api API, region, target string, remotePort int, tunnelName string) func(ctx context.Context) (*tunnel.Session, error) {
	return func(ctx context.Context) (*tunnel.Session, error) {
		params := map[string][]string{
			"portNumber": {strconv.Itoa(remotePort)},
			// 0 让 plugin 随机选一个本地端口（4.5 第 4 步）。
			"localPortNumber": {"0"},
		}
		ctx, cancel := context.WithTimeout(ctx, CallTimeout)
		defer cancel()
		out, err := api.StartSession(ctx, &ssm.StartSessionInput{
			Target:       aws.String(target),
			DocumentName: aws.String(PortForwardDocument),
			Parameters:   params,
			Reason:       aws.String(Reason(tunnelName)),
		})
		if err != nil {
			return nil, err
		}
		resp, err := json.Marshal(map[string]string{
			"SessionId":  aws.ToString(out.SessionId),
			"TokenValue": aws.ToString(out.TokenValue),
			"StreamUrl":  aws.ToString(out.StreamUrl),
		})
		if err != nil {
			return nil, err
		}
		req, err := json.Marshal(map[string]any{
			"Target":       target,
			"DocumentName": PortForwardDocument,
			"Parameters":   params,
		})
		if err != nil {
			return nil, err
		}
		return &tunnel.Session{ID: aws.ToString(out.SessionId), Response: resp, Request: req, Endpoint: Endpoint(region)}, nil
	}
}

// Terminator 返回 TerminateSession 的实现。
func Terminator(api API) func(ctx context.Context, id string) error {
	return func(ctx context.Context, id string) error {
		_, err := api.TerminateSession(ctx, &ssm.TerminateSessionInput{SessionId: aws.String(id)})
		return err
	}
}

// Ping 是连接前对实例状态的预检结果。PingStatus 是缓存值：只用来提前给出更清楚的提示，不是保证（4.5）。
type Ping struct {
	Registered   bool
	PingStatus   string
	AgentVersion string
	PlatformType string
}

// CheckPing 查询实例在 SSM 里的注册状态。
func CheckPing(ctx context.Context, api API, target string) (*Ping, error) {
	ctx, cancel := context.WithTimeout(ctx, CallTimeout)
	defer cancel()
	out, err := api.DescribeInstanceInformation(ctx, &ssm.DescribeInstanceInformationInput{
		Filters: []ssmtypes.InstanceInformationStringFilter{{Key: aws.String("InstanceIds"), Values: []string{target}}},
	})
	if err != nil {
		return nil, err
	}
	for _, info := range out.InstanceInformationList {
		if aws.ToString(info.InstanceId) == target {
			return &Ping{Registered: true, PingStatus: string(info.PingStatus),
				AgentVersion: aws.ToString(info.AgentVersion), PlatformType: string(info.PlatformType)}, nil
		}
	}
	return &Ping{}, nil
}

// Explain 把预检结果转成给用户看的一句话；Online 时返回空串。
func (p *Ping) Explain(region string) string {
	switch {
	case !p.Registered:
		return fmt.Sprintf("实例没有注册到 SSM（只在 %s 里查过；region 写错、实例角色没有 AmazonSSMManagedInstanceCore、或者实例连不上 SSM 端点都会这样）", region)
	case p.PingStatus != string(ssmtypes.PingStatusOnline):
		return "实例的 SSM Agent 状态是 " + p.PingStatus + "（这是缓存值，实例可能其实能连）"
	}
	return ""
}
