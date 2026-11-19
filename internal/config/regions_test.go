package config

import (
	"errors"
	"testing"
)

func TestMergeRegions(t *testing.T) {
	tunnel := "      - {name: a, region: us-east-1, target: i-0123456789abcdef0, remote_port: 22, local_port: 23001}\n"
	cases := []struct{ name, in, want string }{
		{"没有 regions 键", "profiles:\n  - profile: p   # 说明\n    tunnels:\n" + tunnel,
			"profiles:\n  - profile: p   # 说明\n    regions: [ap-northeast-1, us-west-2]\n    tunnels:\n" + tunnel},
		{"flow 写法带注释", "profiles:\n  - profile: p\n    regions: [ap-northeast-1]   # 常用\n    tunnels:\n" + tunnel,
			"profiles:\n  - profile: p\n    regions: [ap-northeast-1, us-west-2]   # 常用\n    tunnels:\n" + tunnel},
		{"块列表", "profiles:\n  - profile: p\n    regions:\n      - ap-northeast-1\n    tunnels:\n" + tunnel,
			"profiles:\n  - profile: p\n    regions:\n      - ap-northeast-1\n      - us-west-2\n    tunnels:\n" + tunnel},
		{"空列表", "profiles:\n  - profile: p\n    regions: []\n    tunnels:\n" + tunnel,
			"profiles:\n  - profile: p\n    regions: [ap-northeast-1, us-west-2]\n    tunnels:\n" + tunnel},
		{"空值", "profiles:\n  - profile: p\n    regions:\n    tunnels:\n" + tunnel,
			"profiles:\n  - profile: p\n    regions: [ap-northeast-1, us-west-2]\n    tunnels:\n" + tunnel},
		{"单个字符串", "profiles:\n  - profile: p\n    regions: ap-northeast-1\n    tunnels:\n" + tunnel,
			"profiles:\n  - profile: p\n    regions: [ap-northeast-1, us-west-2]\n    tunnels:\n" + tunnel},
		{"只改目标 profile", "profiles:\n  - profile: q\n    regions: [eu-west-1]\n  - profile: p\n    tunnels:\n" + tunnel,
			"profiles:\n  - profile: q\n    regions: [eu-west-1]\n  - profile: p\n    regions: [ap-northeast-1, us-west-2]\n    tunnels:\n" + tunnel},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// 已有的 region 顺序不变，新的按 add 的顺序接在后面。
			out, changed, err := MergeRegions([]byte(tc.in), "p", []string{"ap-northeast-1", "us-west-2"})
			if err != nil || !changed {
				t.Fatalf("changed=%v err=%v", changed, err)
			}
			if string(out) != tc.want {
				t.Fatalf("结果不对：\n%s\n--- 期望 ---\n%s", out, tc.want)
			}
		})
	}
}

func TestMergeRegionsNoChange(t *testing.T) {
	in := "profiles:\n  - profile: p\n    regions: [ap-northeast-1]\n"
	out, changed, err := MergeRegions([]byte(in), "p", []string{"ap-northeast-1"})
	if err != nil || changed || string(out) != in {
		t.Fatalf("没有新 region 时不应改动：%v %v", changed, err)
	}
	if _, _, err := MergeRegions([]byte(in), "nope", []string{"us-west-2"}); err == nil {
		t.Fatal("profile 不存在应报错")
	}
	_, _, err = MergeRegions([]byte("profiles: [{profile: p}]\n"), "p", []string{"us-west-2"})
	if !errors.Is(err, ErrUnsupportedLayout) {
		t.Fatalf("flow 写法的 profile 应拒绝：%v", err)
	}
}
