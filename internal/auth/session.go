package auth

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/retry"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/sts"
)

// Every external call gets its own deadline (4.9). Read-only queries get a short budget;
// aws sso login waits for the user to click through in the browser, so it gets a long one.
const (
	IdentityTimeout = 30 * time.Second
	SSOLoginTimeout = 5 * time.Minute
)

// ErrEnvCredentials means AWS keys are set in the environment. The SDK would prefer them over the
// chosen profile, bypassing the "no static keys" rule (4.2), so they are rejected outright.
var ErrEnvCredentials = errors.New("AWS_ACCESS_KEY_ID is set in the environment and ssmt does not use such credentials; unset AWS_ACCESS_KEY_ID, AWS_SECRET_ACCESS_KEY and AWS_SESSION_TOKEN and try again")

// LoadConfig loads the SDK config for profile and region.
//
// region must be given explicitly: do not rely on AWS_DEFAULT_REGION or the profile's default
// region (a pitfall hit in testing, section 6). The SDK's built-in retryer is limited to 2 attempts
// so it does not multiply with our own retries and amplify throttling (4.5, 4.9).
func LoadConfig(ctx context.Context, profile, region string) (aws.Config, error) {
	cfg, err := loadConfig(ctx, profile, region)
	if err != nil {
		return cfg, err
	}
	credCache.Lock()
	defer credCache.Unlock()
	if c, ok := credCache.m[profile]; ok {
		cfg.Credentials = c
	} else {
		credCache.m[profile] = cfg.Credentials
	}
	return cfg, nil
}

// credCache shares one credentials cache per profile across configs. Each new aws.Config would otherwise fetch
// role credentials again (about a second for SSO), on every connect, scan and refresh. The SDK's cache refreshes
// them before they expire; Forget drops them when they are known to be bad or replaced.
var credCache = struct {
	sync.Mutex
	m map[string]aws.CredentialsProvider
}{m: map[string]aws.CredentialsProvider{}}

// Forget drops the cached credentials of a profile: after sign-in or sign-out, or when AWS rejected them.
func Forget(profile string) {
	credCache.Lock()
	defer credCache.Unlock()
	delete(credCache.m, profile)
}

func loadConfig(ctx context.Context, profile, region string) (aws.Config, error) {
	if os.Getenv("AWS_ACCESS_KEY_ID") != "" {
		return aws.Config{}, ErrEnvCredentials
	}
	if region == "" {
		return aws.Config{}, errors.New("region must be specified explicitly")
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

// Identity is the caller identity after sign-in.
type Identity struct {
	Profile string
	Account string
	Arn     string
	UserID  string
	// SessionName is the last segment of the ARN (the role session name); the RDP
	// account name is derived from it (4.11).
	SessionName string
	// Expires is the credential expiry time; meaningless when CanExpire is false.
	Expires   time.Time
	CanExpire bool
}

// isStaticSource reports whether an SDK credential source is a static key. Classification already
// rejects these; this is defense in depth.
func isStaticSource(src string) bool {
	return strings.HasPrefix(src, "SharedConfigCredentials") || src == "EnvConfigCredentials" || src == "StaticCredentials"
}

// CheckIdentity retrieves credentials and calls sts:GetCallerIdentity. When credentials are invalid,
// the returned error is categorized by Classify.
func CheckIdentity(ctx context.Context, p Profile) (*Identity, error) {
	if !p.Allowed {
		return nil, fmt.Errorf("profile %q is unavailable: %s", p.Name, p.Reason)
	}
	region := p.Region
	if region == "" {
		region = "us-east-1" // STS is global; use a fixed region when the profile has none
	}
	ctx, cancel := context.WithTimeout(ctx, IdentityTimeout)
	defer cancel()

	// Always fresh credentials here: this is the check that the sign-in is still valid. On success they become
	// the cached ones for the profile.
	cfg, err := loadConfig(ctx, p.Name, region)
	if err != nil {
		return nil, err
	}
	creds, err := cfg.Credentials.Retrieve(ctx)
	if err != nil {
		Forget(p.Name)
		return nil, err
	}
	if isStaticSource(creds.Source) {
		return nil, fmt.Errorf("profile %q resolves to static keys (%s), which are not supported", p.Name, creds.Source)
	}
	out, err := sts.NewFromConfig(cfg).GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
	if err != nil {
		Forget(p.Name)
		return nil, err
	}
	credCache.Lock()
	credCache.m[p.Name] = cfg.Credentials
	credCache.Unlock()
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

// SSOLogin runs `aws sso login --profile <name>` to authorize in the browser (MVP, 4.2).
// Call it only when the user explicitly asks to sign in; never open a browser at startup or during a
// silent refresh. Arguments are passed as an array, not through a shell.
// out receives the aws CLI output: in serve mode stdout is the RPC channel, so pass stderr.
func SSOLogin(ctx context.Context, p Profile, out io.Writer) error {
	if p.Kind != KindSSO {
		return fmt.Errorf("profile %q is not an SSO profile", p.Name)
	}
	awsPath, err := exec.LookPath("aws")
	if err != nil {
		return errors.New("aws CLI v2 not found; SSO sign-in requires it (a native implementation is planned)")
	}
	ctx, cancel := context.WithTimeout(ctx, SSOLoginTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, awsPath, "sso", "login", "--profile", p.Name)
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("timed out waiting for browser authorization (%v)", SSOLoginTimeout)
		}
		return fmt.Errorf("aws sso login failed: %w", err)
	}
	return nil
}

// ExpiresIn is the remaining time always shown in the menu and CLI, e.g. "expires in 7h".
// There are no scheduled reminders (4.2).
func (id *Identity) ExpiresIn(now time.Time) string {
	if !id.CanExpire || id.Expires.IsZero() {
		return ""
	}
	d := id.Expires.Sub(now)
	switch {
	case d <= 0:
		return "expired"
	case d < time.Hour:
		return fmt.Sprintf("expires in %dm", int(d.Minutes()))
	default:
		return fmt.Sprintf("expires in %dh", int(d.Hours()))
	}
}
