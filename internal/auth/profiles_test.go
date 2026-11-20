package auth

import (
	"os"
	"path/filepath"
	"testing"
)

const testConfig = `
[default]
region = us-east-1

[profile global]
sso_session = corp
sso_account_id = 123456789012
sso_role_name = Dev
region = ap-northeast-1

[profile legacy-sso]
sso_start_url = https://example.awsapps.com/start
sso_region = us-east-1

[sso-session corp]
sso_start_url = https://example.awsapps.com/start
sso_region = us-east-1

[profile corp-sandbox]
credential_process = /usr/local/bin/corp-creds --account 210987654321
s3 =
  max_concurrent_requests = 10

[profile role-from-sso]
role_arn = arn:aws:iam::111111111111:role/Ops
source_profile = global

[profile role-chain]
role_arn = arn:aws:iam::222222222222:role/Ops
source_profile = role-from-sso

[profile role-from-static]
role_arn = arn:aws:iam::111111111111:role/Ops
source_profile = static-user

[profile role-from-static-mfa]
role_arn = arn:aws:iam::111111111111:role/Ops
source_profile = static-user
mfa_serial = arn:aws:iam::111111111111:mfa/me

[profile role-ec2]
role_arn = arn:aws:iam::111111111111:role/Ops
credential_source = Ec2InstanceMetadata

[profile role-missing]
role_arn = arn:aws:iam::111111111111:role/Ops
source_profile = nope

[profile loop-a]
role_arn = arn:aws:iam::111111111111:role/A
source_profile = loop-b

[profile loop-b]
role_arn = arn:aws:iam::111111111111:role/B
source_profile = loop-a

[profile sso-with-keys]
sso_session = corp
aws_access_key_id = AKIAEXAMPLE

[profile webid]
role_arn = arn:aws:iam::111111111111:role/Ops
web_identity_token_file = /tmp/token

[profile bad name]
region = us-east-1

[profile empty]
region = us-west-2
`

const testCredentials = `
[static-user]
aws_access_key_id = AKIAEXAMPLE
aws_secret_access_key = not-a-real-secret

[default]
aws_access_key_id = AKIAEXAMPLE2
aws_secret_access_key = not-a-real-secret
`

func loadTest(t *testing.T) []Profile {
	t.Helper()
	dir := t.TempDir()
	f := Files{Config: filepath.Join(dir, "config"), Credentials: filepath.Join(dir, "credentials")}
	os.WriteFile(f.Config, []byte(testConfig), 0o600)
	os.WriteFile(f.Credentials, []byte(testCredentials), 0o600)
	ps, err := LoadProfiles(f)
	if err != nil {
		t.Fatal(err)
	}
	return ps
}

func TestLoadProfiles(t *testing.T) {
	ps := loadTest(t)
	cases := []struct {
		name    string
		kind    Kind
		allowed bool
	}{
		{"default", KindStatic, false},
		{"global", KindSSO, true},
		{"legacy-sso", KindSSO, true},
		{"corp-sandbox", KindProcess, true},
		{"role-from-sso", KindAssumeRole, true},
		{"role-chain", KindAssumeRole, true},
		{"role-from-static", KindAssumeRole, false},
		{"role-from-static-mfa", KindAssumeRole, true},
		{"role-ec2", KindAssumeRole, false},
		{"role-missing", KindAssumeRole, false},
		{"loop-a", KindAssumeRole, false},
		{"loop-b", KindAssumeRole, false},
		{"sso-with-keys", KindStatic, false},
		{"static-user", KindStatic, false},
		{"webid", KindUnknown, false},
		{"bad name", KindUnknown, false},
		{"empty", KindUnknown, false},
	}
	if len(ps) != len(cases) {
		t.Errorf("got %d profiles, want %d: %+v", len(ps), len(cases), ps)
	}
	for _, tc := range cases {
		p, ok := Find(ps, tc.name)
		if !ok {
			t.Errorf("missing %s", tc.name)
			continue
		}
		if p.Kind != tc.kind || p.Allowed != tc.allowed {
			t.Errorf("%s: kind=%s allowed=%v reason=%v, want kind=%s allowed=%v", tc.name, p.Kind, p.Allowed, p.Reason, tc.kind, tc.allowed)
		}
		if !p.Allowed && p.Reason.IsZero() {
			t.Errorf("%s: a disallowed profile must have a reason", tc.name)
		}
	}
	if g, _ := Find(ps, "global"); g.SSOSession != "corp" || g.Region != "ap-northeast-1" {
		t.Errorf("global: %+v", g)
	}
	if s, _ := Find(ps, "static-user"); s.Reason.Key != "profile.reason.static_keys" {
		t.Errorf("static key reason: %q", s.Reason)
	}
}

func TestLoadProfilesMissingFiles(t *testing.T) {
	dir := t.TempDir()
	ps, err := LoadProfiles(Files{Config: filepath.Join(dir, "x"), Credentials: filepath.Join(dir, "y")})
	if err != nil || len(ps) != 0 {
		t.Fatalf("missing files should yield an empty list: %v %v", ps, err)
	}
}
