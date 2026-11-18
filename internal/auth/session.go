package auth

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/retry"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/sts"
)

// 每个外部调用都要有独立 deadline（4.9）。只读查询给短预算；aws sso login 要等用户在浏览器里点，给长预算。
const (
	IdentityTimeout = 30 * time.Second
	SSOLoginTimeout = 5 * time.Minute
)

// ErrEnvCredentials 表示环境变量里有 AWS 密钥。SDK 会优先使用它们而不是指定的 profile，
// 等于绕过了"不允许静态密钥"（4.2），所以直接拒绝。
var ErrEnvCredentials = errors.New("环境变量里设置了 AWS_ACCESS_KEY_ID，ssmt 不使用这类凭证；请 unset AWS_ACCESS_KEY_ID、AWS_SECRET_ACCESS_KEY、AWS_SESSION_TOKEN 后再运行")

// LoadConfig 为 profile 和 region 加载 SDK 配置。
//
// region 必须显式给出：不能依赖 AWS_DEFAULT_REGION 或 profile 的默认 region（第 6 节实测踩过的坑）。
// SDK 自带的 retryer 收紧为最多 2 次尝试，避免和我们自己的重试叠乘放大限流（4.5、4.9）。
func LoadConfig(ctx context.Context, profile, region string) (aws.Config, error) {
	if os.Getenv("AWS_ACCESS_KEY_ID") != "" {
		return aws.Config{}, ErrEnvCredentials
	}
	if region == "" {
		return aws.Config{}, errors.New("必须显式指定 region")
	}
	return config.LoadDefaultConfig(ctx,
		config.WithSharedConfigProfile(profile),
		config.WithRegion(region),
		config.WithRetryer(func() aws.Retryer {
			return retry.NewStandard(func(o *retry.StandardOptions) {
				o.MaxAttempts = 2
				o.MaxBackoff = 2 * time.Second
			})
		}),
	)
}

// Identity 是登录后的调用者身份。
type Identity struct {
	Profile string
	Account string
	Arn     string
	UserID  string
	// SessionName 是 ARN 的最后一段（角色会话名），RDP 账号名按它派生（4.11）。
	SessionName string
	// Expires 是凭证的过期时间；CanExpire 为 false 时无意义。
	Expires   time.Time
	CanExpire bool
}

// staticSources 是 SDK 凭证来源里属于静态密钥的那些。分类阶段已经拦过一次，这里是纵深防御。
func isStaticSource(src string) bool {
	return strings.HasPrefix(src, "SharedConfigCredentials") || src == "EnvConfigCredentials" || src == "StaticCredentials"
}

// CheckIdentity 取得凭证并调用 sts:GetCallerIdentity。凭证无效时返回的错误交给 Classify 判断类别。
func CheckIdentity(ctx context.Context, p Profile) (*Identity, error) {
	if !p.Allowed {
		return nil, fmt.Errorf("profile %q 不可用：%s", p.Name, p.Reason)
	}
	region := p.Region
	if region == "" {
		region = "us-east-1" // STS 是全局服务，profile 没写 region 时用一个固定的
	}
	ctx, cancel := context.WithTimeout(ctx, IdentityTimeout)
	defer cancel()

	cfg, err := LoadConfig(ctx, p.Name, region)
	if err != nil {
		return nil, err
	}
	creds, err := cfg.Credentials.Retrieve(ctx)
	if err != nil {
		return nil, err
	}
	if isStaticSource(creds.Source) {
		return nil, fmt.Errorf("profile %q 最终用到的是静态密钥（%s），不受支持", p.Name, creds.Source)
	}
	out, err := sts.NewFromConfig(cfg).GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
	if err != nil {
		return nil, err
	}
	id := &Identity{
		Profile:   p.Name,
		Account:   aws.ToString(out.Account),
		Arn:       aws.ToString(out.Arn),
		UserID:    aws.ToString(out.UserId),
		Expires:   creds.Expires,
		CanExpire: creds.CanExpire,
	}
	if i := strings.LastIndex(id.Arn, "/"); i >= 0 {
		id.SessionName = id.Arn[i+1:]
	}
	return id, nil
}

// SSOLogin 调用 `aws sso login --profile <name>` 在浏览器里授权（MVP，4.2）。
// 只在用户明确要求登录时调用，绝不在启动或静默续期时自动打开浏览器。参数用数组传，不经过 shell。
// out 接收 aws CLI 的输出：serve 模式下 stdout 是 RPC 通道，必须传 stderr。
func SSOLogin(ctx context.Context, p Profile, out io.Writer) error {
	if p.Kind != KindSSO {
		return fmt.Errorf("profile %q 不是 SSO 类型", p.Name)
	}
	awsPath, err := exec.LookPath("aws")
	if err != nil {
		return errors.New("找不到 aws CLI v2，SSO 登录需要它（以后会改为原生实现）")
	}
	ctx, cancel := context.WithTimeout(ctx, SSOLoginTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, awsPath, "sso", "login", "--profile", p.Name)
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("等待浏览器授权超时（%v）", SSOLoginTimeout)
		}
		return fmt.Errorf("aws sso login 失败：%w", err)
	}
	return nil
}

// ExpiresIn 是菜单和 CLI 里常显的剩余时间，比如"7h 后过期"。不做定时提醒（4.2）。
func (id *Identity) ExpiresIn(now time.Time) string {
	if !id.CanExpire || id.Expires.IsZero() {
		return ""
	}
	d := id.Expires.Sub(now)
	switch {
	case d <= 0:
		return "已过期"
	case d < time.Hour:
		return fmt.Sprintf("%dm 后过期", int(d.Minutes()))
	default:
		return fmt.Sprintf("%dh 后过期", int(d.Hours()))
	}
}
