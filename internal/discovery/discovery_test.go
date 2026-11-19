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
		reg("i-0456b78c90d12e3f4", "日本 (东京)", "Linux", "Rocky Linux", "3.3.0.0", "Online"),
		reg("i-0c0c0c0c0c0c0c0c0", "", "Linux", "Debian GNU/Linux", "3.3.0.0", "Online"),
		reg("i-0b7f6e5d4c3b2a190", "web-1", "Linux", "Ubuntu", "3.3.0.0", "Online"),  // 已在配置里
		reg("i-0aaaa1111bbbb2222", "shared", "Linux", "Ubuntu", "3.3.0.0", "Online"), // 在另一个 profile 里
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
		{"i-0123a45b67c89d0e1", "web-1-2", 22, 23004, true, "ec2-user", "只支持单条连接"},
		{"i-0456b78c90d12e3f4", "ssm-1", 22, 23005, true, "", "推断不出登录用户名"},
		{"i-0c0c0c0c0c0c0c0c0", "ssm-2", 22, 23006, true, "admin", ""},
	}
	for _, w := range want {
		c := got[w.id]
		tn := c.Tunnel
		if !c.Writable || c.Existing != nil || tn.Name != w.name || tn.RemotePort != w.remote || tn.LocalPort != w.port ||
			tn.SSH != w.ssh || tn.OSUser != w.user || !strings.Contains(c.Note, w.note) {
			t.Errorf("%s：%+v note=%q，期望 %+v", w.id, tn, c.Note, w)
		}
	}
	if c := got["i-0b7f6e5d4c3b2a190"]; c.Existing == nil || c.Existing.Name != "web-1" {
		t.Errorf("已在配置里的实例不应再追加：%+v", c)
	}
	if c := got["i-0aaaa1111bbbb2222"]; c.Existing == nil || !strings.Contains(c.Note, "global-admin / shared") {
		t.Errorf("在另一个 profile 里的实例也不应追加（按实例 ID 全局去重）：%+v", c)
	}
	if c := got["i-0789c01d23e45f678"]; c.Writable || c.Note != "未注册到 SSM" {
		t.Errorf("未注册到 SSM 的实例只列出、不写入：%+v", c)
	}
	if len(p.New()) != 5 {
		t.Errorf("应写入 5 台，实际 %d", len(p.New()))
	}
	if len(p.Gone) != 1 || p.Gone[0].Name != "gone-box" {
		t.Errorf("只有被扫描 region 里消失的实例才算已不存在：%+v", p.Gone)
	}
	if p.NameSeq != 2 {
		t.Errorf("顺序号水位 %d", p.NameSeq)
	}

	// 生成的隧道能直接追加进配置并通过校验。
	if _, err := config.AppendTunnels([]byte(cfgYAML), "global", p.New()); err != nil {
		t.Fatalf("生成的隧道追加后应能通过校验：%v", err)
	}
}

func TestNameSeqNeverReused(t *testing.T) {
	cfg, _ := config.Parse([]byte("profiles:\n  - profile: p\n    tunnels:\n      - {name: ssm-7, region: us-east-1, target: i-0123456789abcdef0, remote_port: 22, local_port: 23001}\n"), config.Options{})
	inst := []Instance{{ID: "i-0123456789abcdef1", Region: "us-east-1", Registered: true, PlatformType: "Linux"}}
	p, _ := Build(cfg, "p", nil, inst, 3, nil)
	if p.Candidates[0].Tunnel.Name != "ssm-8" {
		t.Fatalf("应从配置推断水位并递增：%s", p.Candidates[0].Tunnel.Name)
	}
	p, _ = Build(cfg, "p", nil, inst, 20, nil)
	if p.Candidates[0].Tunnel.Name != "ssm-21" {
		t.Fatalf("状态文件里的水位更高时用它（不复用已删掉的号码）：%s", p.Candidates[0].Tunnel.Name)
	}
}

func TestSanitizeName(t *testing.T) {
	cases := map[string]string{
		"docker test":                 "docker-test",
		"  web  server  ":             "web-server",
		"日本 (东京)":                     "",
		"a/b:c":                       "abc",
		"--x--":                       "x",
		strings.Repeat("abcdefgh", 5): "abcdefghabcdefghabcdefghabcdefgh",
		"i-0abc":                      "i-0abc",
	}
	for in, want := range cases {
		if got := sanitizeName(in); got != want {
			t.Errorf("sanitizeName(%q) = %q，期望 %q", in, got, want)
		}
	}
	taken := map[string]bool{strings.Repeat("x", 32): true}
	if name, _ := pickName(strings.Repeat("x", 40), taken, 0); name != strings.Repeat("x", 30)+"-2" {
		t.Errorf("加后缀后也不能超过 32 个字符：%s", name)
	}
	if name, _ := pickName("i-0abc", nil, 0); name != "ssm-1" {
		t.Errorf("以 i- 开头的改用顺序号：%s", name)
	}
}

func TestVersionLess(t *testing.T) {
	for _, c := range []struct {
		a, b string
		less bool
	}{{"3.0.161.0", "3.0.222", true}, {"3.0.222.0", "3.0.222", false}, {"3.1.0.0", "3.0.222", false}, {"2.3.1", "3.0.222", true}} {
		if versionLess(c.a, c.b) != c.less {
			t.Errorf("versionLess(%s, %s) 应为 %v", c.a, c.b, c.less)
		}
	}
}

type fakeEC2 struct {
	pages []*ec2.DescribeInstancesOutput
}

func (f *fakeEC2) DescribeInstances(_ context.Context, in *ec2.DescribeInstancesInput, _ ...func(*ec2.Options)) (*ec2.DescribeInstancesOutput, error) {
	if len(in.Filters) != 1 || aws.ToString(in.Filters[0].Name) != "instance-state-name" {
		panic("应按状态过滤")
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
		t.Fatalf("只应有 EC2 里存在的两台：%+v", got)
	}
	a, b := got[0], got[1]
	if a.ID != "i-0a" || a.Name != "docker test" || !a.Registered || a.PlatformName != "Ubuntu" || a.Region != "ap-northeast-1" {
		t.Errorf("i-0a：%+v", a)
	}
	if b.ID != "i-0b" || b.Registered || b.State != "stopped" {
		t.Errorf("i-0b 应标为未注册到 SSM：%+v", b)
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
		t.Fatalf("只要已启用的 region：%v %v", got, err)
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
		t.Fatalf("每个 region 都要报一次进度，成败都算：%v", progressed)
	}
	if strings.Join(res.Scanned, ",") != "ap-northeast-1,us-west-2" || len(res.Found) != 2 || res.Found[0].Region != "ap-northeast-1" {
		t.Fatalf("scanned=%v found=%+v", res.Scanned, res.Found)
	}
	if strings.Join(res.Skipped, ",") != "eu-west-3" {
		t.Fatalf("被 SCP 禁掉的 region 静默跳过：%v", res.Skipped)
	}
	if _, bad := res.Failed["me-south-1"]; !bad || len(res.Failed) != 1 {
		t.Fatalf("其他错误才算失败：%v", res.Failed)
	}
}
