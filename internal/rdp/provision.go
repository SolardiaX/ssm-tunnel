package rdp

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ssm"

	"ssm-tunnel/internal/plugin"
	"ssm-tunnel/internal/session"
)

// CommandDocument 是凭据下发用的会话文档。用 ssm:StartSession（隧道本来就要）而不是 Run Command，
// IAM 面积更小，会话的 I/O 也不进命令历史（4.11）。
const CommandDocument = "AWS-StartNonInteractiveCommand"

// CommandTimeout 是一次凭据下发会话的预算。
const CommandTimeout = 90 * time.Second

// Runner 在实例上跑一段 PowerShell 并返回 stdout。
type Runner func(ctx context.Context, script string) (string, error)

// SessionRunner 用 StartSession + plugin 跑命令。**尚未在真实 Windows 实例上验证**（第 10 节）。
func SessionRunner(api session.API, pluginPath, profile, region, target, tunnelName string) Runner {
	return func(ctx context.Context, script string) (string, error) {
		ctx, cancel := context.WithTimeout(ctx, CommandTimeout)
		defer cancel()
		params := map[string][]string{"command": {script}}
		out, err := api.StartSession(ctx, &ssm.StartSessionInput{
			Target:       aws.String(target),
			DocumentName: aws.String(CommandDocument),
			Parameters:   params,
			Reason:       aws.String(session.Reason(tunnelName) + "/rdp"),
		})
		if err != nil {
			return "", err
		}
		id := aws.ToString(out.SessionId)
		defer func() {
			tctx, c := context.WithTimeout(context.Background(), session.CallTimeout)
			defer c()
			session.Terminator(api)(tctx, id)
		}()
		resp, _ := json.Marshal(map[string]string{
			"SessionId": id, "TokenValue": aws.ToString(out.TokenValue), "StreamUrl": aws.ToString(out.StreamUrl),
		})
		req, _ := json.Marshal(map[string]any{"Target": target, "DocumentName": CommandDocument, "Parameters": params})
		return plugin.RunOnce(ctx, plugin.Spec{Path: pluginPath, Response: resp, Region: region, Profile: profile,
			Request: req, Endpoint: session.Endpoint(region)})
	}
}

// Provision 为 user 设置一个新的随机密码，返回明文。明文只在 core 的内存里；私钥用完即弃，不落盘（4.11）。
func Provision(ctx context.Context, run Runner, user string, groups []string) (string, error) {
	kp, err := NewKeyPair()
	if err != nil {
		return "", err
	}
	defer kp.Forget()
	script, err := ProvisionScript(user, groups, kp.PublicXML())
	if err != nil {
		return "", err
	}
	out, err := run(ctx, script)
	if err != nil {
		return "", err
	}
	ct, err := ParseOutput(out)
	if err != nil {
		return "", err
	}
	return kp.Decrypt(ct)
}

// Scramble 把密码改成随机值并丢弃：不解密、直接扔掉返回的密文，让刚显示过的密码立即失效（4.11 第 5 步）。
func Scramble(ctx context.Context, run Runner, user string, groups []string) error {
	kp, err := NewKeyPair()
	if err != nil {
		return err
	}
	xml := kp.PublicXML()
	kp.Forget() // 私钥先扔掉：返回的密文谁也解不开
	script, err := ProvisionScript(user, groups, xml)
	if err != nil {
		return err
	}
	out, err := run(ctx, script)
	if err != nil {
		return err
	}
	if _, err := ParseOutput(out); err != nil {
		return errors.New("实例没有确认密码已更换")
	}
	return nil
}

// List 列出实例上的 ssmt- 账号。
func List(ctx context.Context, run Runner) ([]string, error) {
	out, err := run(ctx, ListScript())
	if err != nil {
		return nil, err
	}
	return ParseList(out), nil
}

// Delete 删除指定的 ssmt- 账号，返回实际删除的。
func Delete(ctx context.Context, run Runner, users []string) ([]string, error) {
	script, err := DeleteScript(users)
	if err != nil {
		return nil, err
	}
	out, err := run(ctx, script)
	if err != nil {
		return nil, err
	}
	return ParseList(out), nil
}
