package core

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/service/ssm"

	"ssm-tunnel/internal/auth"
	"ssm-tunnel/internal/config"
	"ssm-tunnel/internal/rdp"
)

// RDPRunner 为一条 Windows 隧道准备在实例上跑脚本的 Runner（4.11）。
func RDPRunner(ctx context.Context, env *Env, t *config.Tunnel) (rdp.Runner, error) {
	if t.RemotePort != 3389 && t.RDP == nil {
		return nil, &UsageError{fmt.Errorf("%s 不是 Windows 隧道", t.Name)}
	}
	awsCfg, err := auth.LoadConfig(ctx, t.Profile, t.Region)
	if err != nil {
		return nil, err
	}
	return rdp.SessionRunner(ssm.NewFromConfig(awsCfg), env.PluginPath, t.Profile, t.Region, t.Target, t.Name), nil
}
