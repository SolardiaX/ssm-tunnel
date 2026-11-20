package auth

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/ssooidc"
	"github.com/aws/aws-sdk-go-v2/service/ssooidc/types"

	"ssm-tunnel/internal/atomicfile"
	"ssm-tunnel/internal/msg"
)

// SSOPrompt is what the user needs while authorizing in the browser: the page to open and the code it shows.
type SSOPrompt struct {
	URL      string    `json:"url"`      // verification page with the code filled in
	UserCode string    `json:"userCode"` // the code the browser shows; the user checks that they match
	Expires  time.Time `json:"expiresAt"`
}

// ssoSettings are the parts of a profile's SSO configuration sign-in needs.
type ssoSettings struct {
	startURL, region string
	cacheKey         string   // sso-session name, or the start URL for the legacy form (how the SDK and CLI key the cache)
	scopes           []string // registration scopes; none for the legacy form
}

func loadSSOSettings(ctx context.Context, p Profile) (ssoSettings, error) {
	sc, err := config.LoadSharedConfigProfile(ctx, p.Name)
	if err != nil {
		return ssoSettings{}, err
	}
	var s ssoSettings
	if sc.SSOSession != nil {
		s = ssoSettings{startURL: sc.SSOSession.SSOStartURL, region: sc.SSOSession.SSORegion,
			cacheKey: sc.SSOSession.Name, scopes: []string{"sso:account:access"}}
	} else {
		s = ssoSettings{startURL: sc.SSOStartURL, region: sc.SSORegion, cacheKey: sc.SSOStartURL}
	}
	if s.startURL == "" || s.region == "" || s.cacheKey == "" {
		return ssoSettings{}, fmt.Errorf("profile %q has no complete SSO configuration (sso_start_url, sso_region)", p.Name)
	}
	return s, nil
}

// cachedToken is the token file the AWS CLI and SDKs share in ~/.aws/sso/cache (same field names and formats).
type cachedToken struct {
	StartURL              string `json:"startUrl"`
	Region                string `json:"region"`
	AccessToken           string `json:"accessToken"`
	ExpiresAt             string `json:"expiresAt"`
	ClientID              string `json:"clientId"`
	ClientSecret          string `json:"clientSecret"`
	RegistrationExpiresAt string `json:"registrationExpiresAt,omitempty"`
	RefreshToken          string `json:"refreshToken,omitempty"`
}

// tokenCachePath is ~/.aws/sso/cache/<sha1(key)>.json, as in the SDK's ssocreds.StandardCachedTokenFilepath.
func tokenCachePath(key string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	sum := sha1.Sum([]byte(key))
	return filepath.Join(home, ".aws", "sso", "cache", hex.EncodeToString(sum[:])+".json"), nil
}

// oidcAPI is the part of the SSO OIDC client sign-in uses (an interface so tests can fake it).
type oidcAPI interface {
	RegisterClient(context.Context, *ssooidc.RegisterClientInput, ...func(*ssooidc.Options)) (*ssooidc.RegisterClientOutput, error)
	StartDeviceAuthorization(context.Context, *ssooidc.StartDeviceAuthorizationInput, ...func(*ssooidc.Options)) (*ssooidc.StartDeviceAuthorizationOutput, error)
	CreateToken(context.Context, *ssooidc.CreateTokenInput, ...func(*ssooidc.Options)) (*ssooidc.CreateTokenOutput, error)
}

// defaultPoll is the polling interval when the service doesn't give one (RFC 8628 suggests 5 s); tests shorten it.
var defaultPoll = 5 * time.Second

// newOIDC is replaced in tests.
var newOIDC = func(region string) oidcAPI {
	return ssooidc.NewFromConfig(aws.Config{Region: region})
}

// NativeSSOLogin signs an SSO profile in with the OAuth device authorization flow (IAM Identity Center), without
// the AWS CLI: it registers a client, asks the user to confirm a code in the browser (prompt gets the page and the
// code; the caller opens it), waits for the confirmation, and writes the token to the cache the SDK and the AWS CLI
// read, so either can use the sign-in. Call it only when the user asks to sign in (4.2). No local port is opened.
func NativeSSOLogin(ctx context.Context, p Profile, prompt func(SSOPrompt)) error {
	if p.Kind != KindSSO {
		return fmt.Errorf("profile %q is not an SSO profile", p.Name)
	}
	s, err := loadSSOSettings(ctx, p)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, SSOLoginTimeout)
	defer cancel()
	return deviceLogin(ctx, newOIDC(s.region), s, prompt, time.Now)
}

func deviceLogin(ctx context.Context, api oidcAPI, s ssoSettings, prompt func(SSOPrompt), now func() time.Time) error {
	path, err := tokenCachePath(s.cacheKey)
	if err != nil {
		return err
	}
	// Reuse the client registration from the cached token while it is valid for at least another day.
	var old cachedToken
	if b, err := os.ReadFile(path); err == nil {
		json.Unmarshal(b, &old)
	}
	clientID, clientSecret, regExpires := old.ClientID, old.ClientSecret, old.RegistrationExpiresAt
	if t, err := time.Parse(time.RFC3339, regExpires); clientID == "" || err != nil || t.Before(now().Add(24*time.Hour)) {
		reg, err := api.RegisterClient(ctx, &ssooidc.RegisterClientInput{
			ClientName: aws.String("ssm-tunnel"), ClientType: aws.String("public"), Scopes: s.scopes})
		if err != nil {
			return fmt.Errorf("register SSO client: %w", err)
		}
		clientID, clientSecret = aws.ToString(reg.ClientId), aws.ToString(reg.ClientSecret)
		regExpires = time.Unix(reg.ClientSecretExpiresAt, 0).UTC().Format(time.RFC3339)
	}

	auth, err := api.StartDeviceAuthorization(ctx, &ssooidc.StartDeviceAuthorizationInput{
		ClientId: aws.String(clientID), ClientSecret: aws.String(clientSecret), StartUrl: aws.String(s.startURL)})
	if err != nil {
		return fmt.Errorf("start SSO device authorization: %w", err)
	}
	page := aws.ToString(auth.VerificationUriComplete)
	if page == "" {
		page = aws.ToString(auth.VerificationUri)
	}
	if !TrustedSSOPage(page) {
		return fmt.Errorf("unexpected SSO verification page %q", page)
	}
	if prompt != nil {
		prompt(SSOPrompt{URL: page, UserCode: aws.ToString(auth.UserCode),
			Expires: now().Add(time.Duration(auth.ExpiresIn) * time.Second)})
	}

	interval := time.Duration(auth.Interval) * time.Second
	if interval <= 0 {
		interval = defaultPoll
	}
	for {
		select {
		case <-ctx.Done():
			return msg.Errorf("auth.sso_timeout")
		case <-time.After(interval):
		}
		tok, err := api.CreateToken(ctx, &ssooidc.CreateTokenInput{
			ClientId: aws.String(clientID), ClientSecret: aws.String(clientSecret),
			DeviceCode: auth.DeviceCode, GrantType: aws.String("urn:ietf:params:oauth:grant-type:device_code")})
		var pending *types.AuthorizationPendingException
		var slow *types.SlowDownException
		var expired *types.ExpiredTokenException
		var denied *types.AccessDeniedException
		switch {
		case errors.As(err, &pending):
			continue
		case errors.As(err, &slow):
			interval += 5 * time.Second
			continue
		case errors.As(err, &expired):
			return msg.Errorf("auth.sso_timeout")
		case errors.As(err, &denied):
			return msg.Errorf("auth.sso_denied")
		case err != nil:
			if ctx.Err() != nil {
				return msg.Errorf("auth.sso_timeout")
			}
			return fmt.Errorf("get SSO token: %w", err)
		}
		t := cachedToken{StartURL: s.startURL, Region: s.region, AccessToken: aws.ToString(tok.AccessToken),
			ExpiresAt: now().Add(time.Duration(tok.ExpiresIn) * time.Second).UTC().Format(time.RFC3339),
			ClientID:  clientID, ClientSecret: clientSecret, RegistrationExpiresAt: regExpires,
			RefreshToken: aws.ToString(tok.RefreshToken)}
		b, _ := json.Marshal(t)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return err
		}
		// 0600: the token grants access to every account and role the user has.
		return atomicfile.Write(path, b, 0o600)
	}
}

// TrustedSSOPage reports whether a verification page is an AWS sign-in page we may open in the browser: https on
// an AWS sign-in domain. The UI checks it again before opening anything the core sends.
func TrustedSSOPage(page string) bool {
	u, err := url.Parse(page)
	if err != nil || u.Scheme != "https" || u.User != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	for _, d := range []string{".amazonaws.com", ".amazonaws.com.cn", ".awsapps.com", ".awsapps.cn", ".amazonaws-us-gov.com", ".signin.aws"} {
		if strings.HasSuffix(host, d) {
			return true
		}
	}
	return false
}
