package auth

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ssooidc"
	"github.com/aws/aws-sdk-go-v2/service/ssooidc/types"

	"ssm-tunnel/internal/msg"

	"ssm-tunnel/internal/testenv"
)

type fakeOIDC struct {
	registered int
	tokens     []error // errors returned by successive CreateToken calls before success
	page       string
}

func (f *fakeOIDC) RegisterClient(context.Context, *ssooidc.RegisterClientInput, ...func(*ssooidc.Options)) (*ssooidc.RegisterClientOutput, error) {
	f.registered++
	return &ssooidc.RegisterClientOutput{ClientId: aws.String("cid"), ClientSecret: aws.String("csecret"),
		ClientSecretExpiresAt: time.Now().Add(90 * 24 * time.Hour).Unix()}, nil
}

func (f *fakeOIDC) StartDeviceAuthorization(context.Context, *ssooidc.StartDeviceAuthorizationInput, ...func(*ssooidc.Options)) (*ssooidc.StartDeviceAuthorizationOutput, error) {
	return &ssooidc.StartDeviceAuthorizationOutput{DeviceCode: aws.String("dev"), UserCode: aws.String("ABCD-EFGH"),
		VerificationUriComplete: aws.String(f.page), Interval: 0, ExpiresIn: 600}, nil
}

func (f *fakeOIDC) CreateToken(context.Context, *ssooidc.CreateTokenInput, ...func(*ssooidc.Options)) (*ssooidc.CreateTokenOutput, error) {
	if len(f.tokens) > 0 {
		err := f.tokens[0]
		f.tokens = f.tokens[1:]
		return nil, err
	}
	return &ssooidc.CreateTokenOutput{AccessToken: aws.String("at"), RefreshToken: aws.String("rt"), ExpiresIn: 3600}, nil
}

func init() { defaultPoll = time.Millisecond }

func TestDeviceLogin(t *testing.T) {
	home := t.TempDir()
	testenv.Home(t, home)
	s := ssoSettings{startURL: "https://example.awsapps.com/start", region: "us-east-1", cacheKey: "my-sso",
		scopes: []string{"sso:account:access"}}
	f := &fakeOIDC{page: "https://device.sso.us-east-1.amazonaws.com/?user_code=ABCD-EFGH",
		tokens: []error{&types.AuthorizationPendingException{}, &types.AuthorizationPendingException{}}}
	var got SSOPrompt
	if err := deviceLogin(context.Background(), f, s, func(p SSOPrompt) { got = p }, time.Now); err != nil {
		t.Fatal(err)
	}
	if got.UserCode != "ABCD-EFGH" || got.URL != f.page {
		t.Fatalf("prompt %+v", got)
	}
	// The file name and fields are what the SDK and the AWS CLI read.
	sum := sha1.Sum([]byte("my-sso"))
	path := filepath.Join(home, ".aws", "sso", "cache", hex.EncodeToString(sum[:])+".json")
	fi, err := os.Stat(path)
	// Windows has no Unix permission bits: Go reports 0666 for any writable file.
	if err != nil || runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Fatalf("token file: %v %v", fi, err)
	}
	var tok map[string]string
	b, _ := os.ReadFile(path)
	json.Unmarshal(b, &tok)
	for _, k := range []string{"startUrl", "region", "accessToken", "expiresAt", "clientId", "clientSecret", "registrationExpiresAt", "refreshToken"} {
		if tok[k] == "" {
			t.Errorf("token file lacks %s: %s", k, b)
		}
	}
	if _, err := time.Parse(time.RFC3339, tok["expiresAt"]); err != nil {
		t.Error(err)
	}
	// A second sign-in reuses the still valid client registration.
	if err := deviceLogin(context.Background(), f, s, nil, time.Now); err != nil || f.registered != 1 {
		t.Fatalf("registered %d times, err %v", f.registered, err)
	}
}

func TestDeviceLoginFailures(t *testing.T) {
	testenv.Home(t, t.TempDir())
	s := ssoSettings{startURL: "https://example.awsapps.com/start", region: "us-east-1", cacheKey: "k"}
	denied := &fakeOIDC{page: "https://device.sso.us-east-1.amazonaws.com/", tokens: []error{&types.AccessDeniedException{}}}
	if err := deviceLogin(context.Background(), denied, s, nil, time.Now); msg.From(err).Key != "auth.sso_denied" {
		t.Fatalf("denied: %v", err)
	}
	expired := &fakeOIDC{page: "https://device.sso.us-east-1.amazonaws.com/", tokens: []error{&types.ExpiredTokenException{}}}
	if err := deviceLogin(context.Background(), expired, s, nil, time.Now); msg.From(err).Key != "auth.sso_timeout" {
		t.Fatalf("expired: %v", err)
	}
	evil := &fakeOIDC{page: "https://evil.example.com/device"}
	if err := deviceLogin(context.Background(), evil, s, func(SSOPrompt) { t.Fatal("must not prompt for a foreign page") }, time.Now); err == nil {
		t.Fatal("a non-AWS verification page must be refused")
	}
}

func TestTrustedSSOPage(t *testing.T) {
	for page, want := range map[string]bool{
		"https://device.sso.us-east-1.amazonaws.com/?user_code=X": true,
		"https://d-1234567890.awsapps.com/start/#/device":         true,
		"https://device.sso.cn-north-1.amazonaws.com.cn/":         true,
		"http://device.sso.us-east-1.amazonaws.com/":              false,
		"https://amazonaws.com.evil.example/":                     false,
		"https://user@device.sso.us-east-1.amazonaws.com/":        false,
		"file:///etc/passwd":                                      false,
	} {
		if TrustedSSOPage(page) != want {
			t.Errorf("TrustedSSOPage(%q) != %v", page, want)
		}
	}
}
