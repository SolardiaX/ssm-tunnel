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

// PortForwardDocument is the session document used for port forwarding.
const PortForwardDocument = "AWS-StartPortForwardingSession"

// CallTimeout is the budget for a single control-plane call (4.9).
const CallTimeout = 20 * time.Second

// API is the subset of the SSM API that is used.
type API interface {
	StartSession(ctx context.Context, in *ssm.StartSessionInput, opts ...func(*ssm.Options)) (*ssm.StartSessionOutput, error)
	TerminateSession(ctx context.Context, in *ssm.TerminateSessionInput, opts ...func(*ssm.Options)) (*ssm.TerminateSessionOutput, error)
	DescribeInstanceInformation(ctx context.Context, in *ssm.DescribeInstanceInformationInput, opts ...func(*ssm.Options)) (*ssm.DescribeInstanceInformationOutput, error)
}

var reReasonChar = regexp.MustCompile(`[^A-Za-z0-9._-]`)

// Reason is the custom StartSession Reason, of the form ssmt/<hostname>/<tunnel name>, so that
// DescribeSessions can tell which machine owns a session (4.5).
func Reason(tunnelName string) string {
	host, _ := os.Hostname()
	host = reReasonChar.ReplaceAllString(strings.SplitN(host, ".", 2)[0], "")
	if host == "" {
		host = "unknown"
	}
	return "ssmt/" + host + "/" + tunnelName
}

// Endpoint returns the SSM endpoint for region (the plugin's 6th argument).
func Endpoint(region string) string {
	if strings.HasPrefix(region, "cn-") {
		return "https://ssm." + region + ".amazonaws.com.cn"
	}
	return "https://ssm." + region + ".amazonaws.com"
}

// Starter calls StartSession for a tunnel and returns the arguments for the plugin.
func Starter(api API, region, target string, remotePort int, tunnelName string) func(ctx context.Context) (*tunnel.Session, error) {
	return func(ctx context.Context) (*tunnel.Session, error) {
		params := map[string][]string{
			"portNumber": {strconv.Itoa(remotePort)},
			// 0 lets the plugin pick a random local port (4.5, step 4).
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

// Terminator returns an implementation of TerminateSession.
func Terminator(api API) func(ctx context.Context, id string) error {
	return func(ctx context.Context, id string) error {
		_, err := api.TerminateSession(ctx, &ssm.TerminateSessionInput{SessionId: aws.String(id)})
		return err
	}
}

// Ping is the result of the pre-connect instance status check. PingStatus is a cached value: it only
// serves to give a clearer hint early and is not a guarantee (4.5).
type Ping struct {
	Registered   bool
	PingStatus   string
	AgentVersion string
	PlatformType string
}

// CheckPing queries the instance's registration status in SSM.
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

// Explain turns the check result into a one-line message for the user; it returns "" when Online.
func (p *Ping) Explain(region string) string {
	switch {
	case !p.Registered:
		return fmt.Sprintf("the instance is not registered with SSM (checked only in %s; a wrong region, an instance role without AmazonSSMManagedInstanceCore, or an instance that cannot reach the SSM endpoints all cause this)", region)
	case p.PingStatus != string(ssmtypes.PingStatusOnline):
		return "the instance's SSM Agent status is " + p.PingStatus + " (a cached value; the instance may actually be reachable)"
	}
	return ""
}
