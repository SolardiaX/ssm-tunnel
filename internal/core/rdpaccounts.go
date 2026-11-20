package core

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/service/ssm"

	"ssm-tunnel/internal/auth"
	"ssm-tunnel/internal/config"
	"ssm-tunnel/internal/rdp"

	"ssm-tunnel/internal/msg"
)

// RDPRunner prepares a Runner that runs scripts on the instance for a Windows tunnel (4.11).
func RDPRunner(ctx context.Context, env *Env, t *config.Tunnel) (rdp.Runner, error) {
	if t.RemotePort != 3389 && t.RDP == nil {
		return nil, &UsageError{msg.Errorf("rdp.not_windows", "tunnel", t.Name)}
	}
	awsCfg, err := auth.LoadConfig(ctx, t.Profile, t.Region)
	if err != nil {
		return nil, err
	}
	return rdp.SessionRunner(ssm.NewFromConfig(awsCfg), env.PluginPath, t.Profile, t.Region, t.Target, t.Name), nil
}
