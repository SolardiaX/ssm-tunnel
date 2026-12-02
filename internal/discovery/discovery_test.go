package discovery

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	ssmtypes "github.com/aws/aws-sdk-go-v2/service/ssm/types"
	"github.com/aws/smithy-go"

	"ssm-tunnel/internal/config"
)

const cfgYAML = `
profiles:
  - profile: global
    regions: [ap-northeast-1]
    tunnels:
      - {name: web-1, region: ap-northeast-1, target: i-0b7f6e5d4c3b2a190, remote_port: 22, local_port: 23003, ssh: {os_user: ubuntu}}
      - {name: gone-box, region: ap-northeast-1, target: i-0dead00000000beef, remote_port: 22, local_port: 23010, ssh: {os_user: ubuntu}}
      - {name: other-region, region: us-west-2, target: i-0dead00000000cafe, remote_port: 22, local_port: 23011}
  - profile: global-admin
    tunnels:
      - {name: shared, region: ap-northeast-1, target: i-0aaaa1111bbbb2222, remote_port: 22, local_port: 23012}
`

func found() []Instance {
	reg := func(id, name, typ, plat, agent, ping string) Instance {
		return Instance{ID: id, Region: "ap-northeast-1", Name: name, State: "running", Registered: true,
			PlatformType: typ, PlatformName: plat, AgentVersion: agent, PingStatus: ping}
	}
	return []Instance{
		reg("i-0a1b2c3d4e5f67890", "docker test", "Linux", "Ubuntu", "3.3.0.0", "Online"),
		reg("i-05c3e9a7b1d2f4e68", "win-jump", "Windows", "Microsoft Windows Server 2022 Datacenter", "3.3.0.0", "Online"),
		reg("i-0123a45b67c89d0e1", "web-1", "Linux", "Amazon Linux", "3.0.161.0", "ConnectionLost"),
		// Non-ASCII Name tag: sanitizes to "" and falls back to a sequence name.
		reg("i-0456b78c90d12e3f4", "日本 (东京)", "Linux", "Rocky Linux", "3.3.0.0", "Online"),
		reg("i-0c0c0c0c0c0c0c0c0", "", "Linux", "Debian GNU/Linux", "3.3.0.0", "Online"),
		reg("i-0b7f6e5d4c3b2a190", "web-1", "Linux", "Ubuntu", "3.3.0.0", "Online"),  // already in config
		reg("i-0aaaa1111bbbb2222", "shared", "Linux", "Ubuntu", "3.3.0.0", "Online"), // in another profile
		{ID: "i-0789c01d23e45f678", Region: "ap-northeast-1", Name: "new-box", State: "running"},
	}
}

func TestBuild(t *testing.T) {
	cfg, err := config.Parse([]byte(cfgYAML), config.Options{})
	if err != nil {
		t.Fatal(err)
	}
	busy := map[int]bool{23000: true}
	p, err := Build(cfg, "global", []string{"ap-northeast-1"}, found(), 0, func(port int) bool { return !busy[port] })
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Candidate{}
	for _, c := range p.Candidates {
		got[c.Instance.ID] = c
	}
	want := []struct {
		id, name   string
		remote     int
		port       int
		ssh        bool
		user, note string
	}{
		{"i-0a1b2c3d4e5f67890", "docker-test", 22, 23001, true, "ubuntu", ""},
		{"i-05c3e9a7b1d2f4e68", "win-jump", 3389, 23002, false, "", "Windows"},
		{"i-0123a45b67c89d0e1", "web-1-2", 22, 23004, true, "ec2-user", "only one connection at a time"},
		{"i-0456b78c90d12e3f4", "ssm-1", 22, 23005, true, "", "Could not infer the login user name"},
		{"i-0c0c0c0c0c0c0c0c0", "ssm-2", 22, 23006, true, "admin", ""},
	}
	for _, w := range want {
		c := got[w.id]
		tn := c.Tunnel
		if !c.Writable || c.Existing != nil || tn.Name != w.name || tn.RemotePort != w.remote || tn.LocalPort != w.port ||
			tn.SSH != w.ssh || tn.OSUser != w.user || !strings.Contains(c.NoteText(), w.note) {
			t.Errorf("%s: %+v note=%q, want %+v", w.id, tn, c.NoteText(), w)
		}
	}
	if c := got["i-0b7f6e5d4c3b2a190"]; c.Existing == nil || c.Existing.Name != "web-1" {
		t.Errorf("an instance already in the config must not be appended again: %+v", c)
	}
	if c := got["i-0aaaa1111bbbb2222"]; c.Existing == nil || !strings.Contains(c.NoteText(), "global-admin / shared") {
		t.Errorf("an instance in another profile must not be appended either (global dedup by instance ID): %+v", c)
	}
	if c := got["i-0789c01d23e45f678"]; c.Writable || c.NoteText() != "Not registered with SSM" {
		t.Errorf("an instance not registered with SSM is listed but not written: %+v", c)
	}
	if len(p.New()) != 5 {
		t.Errorf("want 5 written, got %d", len(p.New()))
	}
	if len(p.Gone) != 1 || p.Gone[0].Name != "gone-box" {
		t.Errorf("only instances missing from scanned regions count as gone: %+v", p.Gone)
	}
	if p.NameSeq != 2 {
		t.Errorf("sequence high-water mark %d", p.NameSeq)
	}

	// Generated tunnels can be appended to the config directly and pass validation.
	if _, err := config.AppendTunnels([]byte(cfgYAML), "global", p.New()); err != nil {
		t.Fatalf("generated tunnels should pass validation after append: %v", err)
	}
}

func TestNameSeqNeverReused(t *testing.T) {
	cfg, _ := config.Parse([]byte("profiles:\n  - profile: p\n    tunnels:\n      - {name: ssm-7, region: us-east-1, target: i-0123456789abcdef0, remote_port: 22, local_port: 23001}\n"), config.Options{})
	inst := []Instance{{ID: "i-0123456789abcdef1", Region: "us-east-1", Registered: true, PlatformType: "Linux"}}
	p, _ := Build(cfg, "p", nil, inst, 3, nil)
	if p.Candidates[0].Tunnel.Name != "ssm-8" {
		t.Fatalf("should infer the high-water mark from the config and increment: %s", p.Candidates[0].Tunnel.Name)
	}
	p, _ = Build(cfg, "p", nil, inst, 20, nil)
	if p.Candidates[0].Tunnel.Name != "ssm-21" {
		t.Fatalf("use the state file mark when higher (never reuse deleted numbers): %s", p.Candidates[0].Tunnel.Name)
	}
}

func TestSanitizeName(t *testing.T) {
	cases := map[string]string{
		"docker test":                 "docker-test",
		"  web  server  ":             "web-server",
		"日本 (东京)":                     "", // non-ASCII characters are dropped
		"a/b:c":                       "abc",
		"--x--":                       "x",
		strings.Repeat("abcdefgh", 5): "abcdefghabcdefghabcdefghabcdefgh",
		"i-0abc":                      "i-0abc",
	}
	for in, want := range cases {
		if got := sanitizeName(in); got != want {
			t.Errorf("sanitizeName(%q) = %q, want %q", in, got, want)
		}
	}
	taken := map[string]bool{strings.Repeat("x", 32): true}
	if name, _ := pickName(strings.Repeat("x", 40), taken, 0); name != strings.Repeat("x", 30)+"-2" {
		t.Errorf("must not exceed 32 characters even with a suffix: %s", name)
	}
	if name, _ := pickName("i-0abc", nil, 0); name != "ssm-1" {
		t.Errorf("names starting with i- use a sequence number instead: %s", name)
	}
}

func TestVersionLess(t *testing.T) {
	for _, c := range []struct {
		a, b string
		less bool
	}{{"3.0.161.0", "3.0.222", true}, {"3.0.222.0", "3.0.222", false}, {"3.1.0.0", "3.0.222", false}, {"2.3.1", "3.0.222", true}} {
		if versionLess(c.a, c.b) != c.less {
			t.Errorf("versionLess(%s, %s) should be %v", c.a, c.b, c.less)
		}
	}
}

type fakeEC2 struct {
	pages []*ec2.DescribeInstancesOutput
}

func (f *fakeEC2) DescribeInstances(_ context.Context, in *ec2.DescribeInstancesInput, _ ...func(*ec2.Options)) (*ec2.DescribeInstancesOutput, error) {
	if len(in.Filters) != 1 || aws.ToString(in.Filters[0].Name) != "instance-state-name" {
		panic("should filter by state")
	}
	i := 0
	if in.NextToken != nil {
		i = int(aws.ToString(in.NextToken)[0] - '0')
	}
	return f.pages[i], nil
}

type fakeSSM struct {
	out *ssm.DescribeInstanceInformationOutput
}

func (f *fakeSSM) DescribeInstanceInformation(context.Context, *ssm.DescribeInstanceInformationInput, ...func(*ssm.Options)) (*ssm.DescribeInstanceInformationOutput, error) {
	return f.out, nil
}

func TestScanRegion(t *testing.T) {
	ec2c := &fakeEC2{pages: []*ec2.DescribeInstancesOutput{
		{NextToken: aws.String("1"), Reservations: []ec2types.Reservation{{Instances: []ec2types.Instance{
			{InstanceId: aws.String("i-0a"), State: &ec2types.InstanceState{Name: "running"},
				Tags: []ec2types.Tag{{Key: aws.String("Name"), Value: aws.String("docker test")}}},
		}}}},
		{Reservations: []ec2types.Reservation{{Instances: []ec2types.Instance{
			{InstanceId: aws.String("i-0b"), State: &ec2types.InstanceState{Name: "stopped"}},
		}}}},
	}}
	ssmc := &fakeSSM{out: &ssm.DescribeInstanceInformationOutput{InstanceInformationList: []ssmtypes.InstanceInformation{
		{InstanceId: aws.String("i-0a"), PingStatus: "Online", PlatformType: "Linux", PlatformName: aws.String("Ubuntu"), AgentVersion: aws.String("3.3.0.0")},
		{InstanceId: aws.String("mi-0hybrid"), PingStatus: "Online"},
		{InstanceId: aws.String("i-0terminated"), PingStatus: "ConnectionLost"},
	}}}
	got, err := ScanRegion(context.Background(), Clients{EC2: ec2c, SSM: ssmc}, "ap-northeast-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("want only the two instances that exist in EC2: %+v", got)
	}
	a, b := got[0], got[1]
	if a.ID != "i-0a" || a.Name != "docker test" || !a.Registered || a.PlatformName != "Ubuntu" || a.Region != "ap-northeast-1" {
		t.Errorf("i-0a: %+v", a)
	}
	if b.ID != "i-0b" || b.Registered || b.State != "stopped" {
		t.Errorf("i-0b should be marked not registered with SSM: %+v", b)
	}
}

type fakeRegions struct{ err error }

func (f fakeRegions) DescribeRegions(context.Context, *ec2.DescribeRegionsInput, ...func(*ec2.Options)) (*ec2.DescribeRegionsOutput, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &ec2.DescribeRegionsOutput{Regions: []ec2types.Region{
		{RegionName: aws.String("us-west-2"), OptInStatus: aws.String("opt-in-not-required")},
		{RegionName: aws.String("ap-northeast-1"), OptInStatus: aws.String("opt-in-not-required")},
		{RegionName: aws.String("ap-east-1"), OptInStatus: aws.String("opted-in")},
		{RegionName: aws.String("me-central-1"), OptInStatus: aws.String("not-opted-in")},
	}}, nil
}

func TestListRegions(t *testing.T) {
	got, err := ListRegions(context.Background(), fakeRegions{})
	if err != nil || strings.Join(got, ",") != "ap-east-1,ap-northeast-1,us-west-2" {
		t.Fatalf("want only enabled regions: %v %v", got, err)
	}
}

func TestScanRegionsClassifiesFailures(t *testing.T) {
	ok := Clients{EC2: &fakeEC2{pages: []*ec2.DescribeInstancesOutput{{Reservations: []ec2types.Reservation{{Instances: []ec2types.Instance{
		{InstanceId: aws.String("i-0a"), State: &ec2types.InstanceState{Name: "running"}}}}}}}},
		SSM: &fakeSSM{out: &ssm.DescribeInstanceInformationOutput{}}}
	var progressed []string
	res := ScanRegions(context.Background(), []string{"ap-northeast-1", "eu-west-3", "me-south-1", "us-west-2"}, func(r string) (Clients, error) {
		switch r {
		case "eu-west-3":
			return Clients{}, &smithy.GenericAPIError{Code: "UnauthorizedOperation", Message: "explicit deny in a service control policy"}
		case "me-south-1":
			return Clients{}, errors.New("dial tcp: i/o timeout")
		}
		return ok, nil
	}, func(r string) { progressed = append(progressed, r) })
	if len(progressed) != 4 {
		t.Fatalf("every region must report progress once, success or failure: %v", progressed)
	}
	if strings.Join(res.Scanned, ",") != "ap-northeast-1,us-west-2" || len(res.Found) != 2 || res.Found[0].Region != "ap-northeast-1" {
		t.Fatalf("scanned=%v found=%+v", res.Scanned, res.Found)
	}
	if strings.Join(res.Skipped, ",") != "eu-west-3" {
		t.Fatalf("regions blocked by SCP are skipped silently: %v", res.Skipped)
	}
	if _, bad := res.Failed["me-south-1"]; !bad || len(res.Failed) != 1 {
		t.Fatalf("only other errors count as failures: %v", res.Failed)
	}
}

type deniedSSM struct{}

func (deniedSSM) DescribeInstanceInformation(context.Context, *ssm.DescribeInstanceInformationInput, ...func(*ssm.Options)) (*ssm.DescribeInstanceInformationOutput, error) {
	return nil, &smithy.GenericAPIError{Code: "AccessDeniedException", Message: "not authorized"}
}

func TestScanRegionsNamesDeniedActions(t *testing.T) {
	c := Clients{EC2: &fakeEC2{pages: []*ec2.DescribeInstancesOutput{{}}}, SSM: deniedSSM{}}
	res := ScanRegions(context.Background(), []string{"eu-west-1", "us-east-1"}, func(string) (Clients, error) { return c, nil }, nil)
	if len(res.Scanned) != 0 || len(res.Skipped) != 2 {
		t.Fatalf("scanned=%v skipped=%v", res.Scanned, res.Skipped)
	}
	if strings.Join(res.Denied, ",") != "ssm:DescribeInstanceInformation" {
		t.Fatalf("the denied action must be named once: %v", res.Denied)
	}
}

// A stopped instance has no SSM record. It must still be addable, with the platform from EC2 and the login user
// guessed from the AMI name.
func TestBuildStoppedInstance(t *testing.T) {
	cfg, err := config.Parse([]byte(cfgYAML), config.Options{})
	if err != nil {
		t.Fatal(err)
	}
	found := []Instance{
		{ID: "i-0d0d0d0d0d0d0d0d1", Region: "ap-northeast-1", Name: "nightly", State: "stopped",
			PlatformDetails: "Linux/UNIX", ImageName: "ubuntu/images/hvm-ssd-gp3/ubuntu-noble-24.04-amd64-server-20250101"},
		{ID: "i-0d0d0d0d0d0d0d0d2", Region: "ap-northeast-1", Name: "win-off", State: "stopped", PlatformDetails: "Windows"},
		{ID: "i-0d0d0d0d0d0d0d0d3", Region: "ap-northeast-1", Name: "al-off", State: "stopped",
			PlatformDetails: "Linux/UNIX", ImageName: "al2023-ami-2023.6.20250101.0-kernel-6.1-x86_64"},
		{ID: "i-0d0d0d0d0d0d0d0d4", Region: "ap-northeast-1", Name: "lost", State: "running"},
	}
	p, err := Build(cfg, "global", []string{"ap-northeast-1"}, found, 0, func(int) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Candidate{}
	for _, c := range p.Candidates {
		got[c.Instance.ID] = c
	}
	if c := got["i-0d0d0d0d0d0d0d0d1"]; !c.Writable || c.Tunnel.OSUser != "ubuntu" || !strings.Contains(c.NoteText(), "Stopped") {
		t.Errorf("stopped Linux: %+v note=%q", c.Tunnel, c.NoteText())
	}
	if c := got["i-0d0d0d0d0d0d0d0d2"]; !c.Writable || c.Tunnel.RemotePort != 3389 || c.Tunnel.SSH {
		t.Errorf("stopped Windows must become an RDP tunnel from EC2's platform: %+v", c.Tunnel)
	}
	if c := got["i-0d0d0d0d0d0d0d0d3"]; c.Tunnel.OSUser != "ec2-user" {
		t.Errorf("AL2023 AMI: user %q", c.Tunnel.OSUser)
	}
	if c := got["i-0d0d0d0d0d0d0d0d4"]; c.Writable {
		t.Errorf("a running instance without an SSM record is still not registered: %+v", c)
	}
}
