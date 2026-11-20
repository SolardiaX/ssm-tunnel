package config

import (
	"errors"
	"os"
	"strings"
	"testing"
)

var addDB = []NewTunnel{
	{Name: "db-1", Region: "ap-northeast-1", Target: "i-0123a45b67c89d0e1", RemotePort: 22, LocalPort: 23004, SSH: true, OSUser: "ec2-user"},
	{Name: "ssm-1", Region: "ap-northeast-1", Target: "i-0789c01d23e45f678", RemotePort: 22, LocalPort: 23005, SSH: true},
	{Name: "win-2", Region: "ap-northeast-1", Target: "i-0456b78c90d12e3f4", RemotePort: 3389, LocalPort: 23006},
}

const addedText = `      - name: db-1
        region: ap-northeast-1
        target: i-0123a45b67c89d0e1
        remote_port: 22
        local_port: 23004
        ssh:
          os_user: ec2-user
      - name: ssm-1
        region: ap-northeast-1
        target: i-0789c01d23e45f678
        remote_port: 22
        local_port: 23005
        ssh: {}
      - name: win-2
        region: ap-northeast-1
        target: i-0456b78c90d12e3f4
        remote_port: 3389
        local_port: 23006
`

// The design doc 4.1 example: comments, alignment and blank lines are all preserved, and the new tunnels follow the last tunnel.
func TestAppend_DesignExamplePreservesEverything(t *testing.T) {
	data, _ := os.ReadFile("testdata/design-4.1.yaml")
	out, err := AppendTunnels(data, "global", addDB)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(out), string(data)) {
		t.Fatalf("existing content must be preserved byte-for-byte:\n%s", out)
	}
	if got := string(out[len(data):]); got != addedText {
		t.Fatalf("wrong appended text:\n%s", got)
	}
}

func TestAppend_Layouts(t *testing.T) {
	one := []NewTunnel{{Name: "a", Region: "us-east-1", Target: "i-0123456789abcdef0", RemotePort: 22, LocalPort: 23001, SSH: true, OSUser: "ubuntu"}}
	cases := []struct {
		name, in, profile, want string
	}{
		{
			name:    "tunnels: [] with comment",
			profile: "corp-sandbox",
			in: `profiles:
  - profile: corp-sandbox   # corporate credential tool
    regions: [us-east-1]
    tunnels: []   # no tunnels yet
`,
			want: `profiles:
  - profile: corp-sandbox   # corporate credential tool
    regions: [us-east-1]
    tunnels: # no tunnels yet
      - name: a
        region: us-east-1
        target: i-0123456789abcdef0
        remote_port: 22
        local_port: 23001
        ssh:
          os_user: ubuntu
`,
		},
		{
			name:    "no tunnels key, followed by another profile and its comment",
			profile: "p1",
			in: `profiles:
  - profile: p1
    regions: [us-east-1]

  # second account
  - profile: p2
`,
			want: `profiles:
  - profile: p1
    regions: [us-east-1]
    tunnels:
      - name: a
        region: us-east-1
        target: i-0123456789abcdef0
        remote_port: 22
        local_port: 23001
        ssh:
          os_user: ubuntu

  # second account
  - profile: p2
`,
		},
		{
			name:    "new profile appended to end of list",
			profile: "p2",
			in: `profiles:
- profile: p1
  tunnels: []
# trailing comment
`,
			want: `profiles:
- profile: p1
  tunnels: []
- profile: p2
  tunnels:
    - name: a
      region: us-east-1
      target: i-0123456789abcdef0
      remote_port: 22
      local_port: 23001
      ssh:
        os_user: ubuntu
# trailing comment
`,
		},
		{
			name:    "no profiles",
			profile: "p",
			in:      "defaults:\n  port_base: 23000\n",
			want: `defaults:
  port_base: 23000
profiles:
  - profile: p
    tunnels:
      - name: a
        region: us-east-1
        target: i-0123456789abcdef0
        remote_port: 22
        local_port: 23001
        ssh:
          os_user: ubuntu
`,
		},
		{
			name:    "empty file",
			profile: "p",
			in:      "",
			want: `profiles:
  - profile: p
    tunnels:
      - name: a
        region: us-east-1
        target: i-0123456789abcdef0
        remote_port: 22
        local_port: 23001
        ssh:
          os_user: ubuntu
`,
		},
		{
			name:    "profiles: empty value",
			profile: "p",
			in:      "profiles:\n",
			want: `profiles:
  - profile: p
    tunnels:
      - name: a
        region: us-east-1
        target: i-0123456789abcdef0
        remote_port: 22
        local_port: 23001
        ssh:
          os_user: ubuntu
`,
		},
		{
			name:    "existing tunnels followed by next profile",
			profile: "p1",
			in: `profiles:
  - profile: p1
    tunnels:
      - name: x
        region: us-east-1
        target: i-0123456789abcdef9
        remote_port: 22
        local_port: 23009
        # note for x
  - profile: p2
`,
			want: `profiles:
  - profile: p1
    tunnels:
      - name: x
        region: us-east-1
        target: i-0123456789abcdef9
        remote_port: 22
        local_port: 23009
        # note for x
      - name: a
        region: us-east-1
        target: i-0123456789abcdef0
        remote_port: 22
        local_port: 23001
        ssh:
          os_user: ubuntu
  - profile: p2
`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, err := AppendTunnels([]byte(tc.in), tc.profile, one)
			if err != nil {
				t.Fatal(err)
			}
			if string(out) != tc.want {
				t.Fatalf("wrong result:\n%s\n--- want ---\n%s", out, tc.want)
			}
		})
	}
}

func TestAppend_CRLF(t *testing.T) {
	in := "profiles:\r\n  - profile: p\r\n    tunnels: []\r\n"
	out, err := AppendTunnels([]byte(in), "p", []NewTunnel{{Name: "a", Region: "us-east-1", Target: "i-0123456789abcdef0", RemotePort: 3389, LocalPort: 23001}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(out), "\n") != strings.Count(string(out), "\r\n") {
		t.Fatalf("CRLF line endings should be kept: %q", out)
	}
}

func TestAppend_Rejects(t *testing.T) {
	base := "profiles:\n  - profile: p\n    tunnels:\n      - {name: x, region: us-east-1, target: i-0123456789abcdef9, remote_port: 22, local_port: 23001}\n"
	dupPort := []NewTunnel{{Name: "a", Region: "us-east-1", Target: "i-0123456789abcdef0", RemotePort: 22, LocalPort: 23001}}
	if _, err := AppendTunnels([]byte(base), "p", dupPort); err == nil || !strings.Contains(err.Error(), "validation failed") {
		t.Fatalf("port conflict should be caught by post-append validation: %v", err)
	}

	flow := "profiles: [{profile: p, tunnels: []}]\n"
	ok := []NewTunnel{{Name: "a", Region: "us-east-1", Target: "i-0123456789abcdef0", RemotePort: 22, LocalPort: 23002}}
	if _, err := AppendTunnels([]byte(flow), "p", ok); !errors.Is(err, ErrUnsupportedLayout) {
		t.Fatalf("flow layout should be rejected: %v", err)
	}

	bad := "profiles:\n  - profile: p\n    tunnels:\n      - {name: i-x}\n"
	if _, err := AppendTunnels([]byte(bad), "p", ok); err == nil || !strings.Contains(err.Error(), "fix them before appending") {
		t.Fatalf("append should be rejected when the existing config has errors: %v", err)
	}
}

func TestAppend_NullTunnels(t *testing.T) {
	one := []NewTunnel{{Name: "a", Region: "us-east-1", Target: "i-0123456789abcdef0", RemotePort: 3389, LocalPort: 23001}}
	want := "profiles:\n  - profile: p\n    tunnels:\n      - name: a\n        region: us-east-1\n        target: i-0123456789abcdef0\n        remote_port: 3389\n        local_port: 23001\n    regions: [us-east-1]\n"
	for _, in := range []string{
		"profiles:\n  - profile: p\n    tunnels:\n    regions: [us-east-1]\n",
		"profiles:\n  - profile: p\n    tunnels: ~\n    regions: [us-east-1]\n",
		"profiles:\n  - profile: p\n    tunnels: null\n    regions: [us-east-1]\n",
	} {
		out, err := AppendTunnels([]byte(in), "p", one)
		if err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		if string(out) != want {
			t.Fatalf("wrong result for %q:\n%s", in, out)
		}
	}
}
