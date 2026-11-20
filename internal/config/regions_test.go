package config

import (
	"errors"
	"testing"
)

func TestMergeRegions(t *testing.T) {
	tunnel := "      - {name: a, region: us-east-1, target: i-0123456789abcdef0, remote_port: 22, local_port: 23001}\n"
	cases := []struct{ name, in, want string }{
		{"no regions key", "profiles:\n  - profile: p   # note\n    tunnels:\n" + tunnel,
			"profiles:\n  - profile: p   # note\n    regions: [ap-northeast-1, us-west-2]\n    tunnels:\n" + tunnel},
		{"flow style with comment", "profiles:\n  - profile: p\n    regions: [ap-northeast-1]   # common\n    tunnels:\n" + tunnel,
			"profiles:\n  - profile: p\n    regions: [ap-northeast-1, us-west-2]   # common\n    tunnels:\n" + tunnel},
		{"block list", "profiles:\n  - profile: p\n    regions:\n      - ap-northeast-1\n    tunnels:\n" + tunnel,
			"profiles:\n  - profile: p\n    regions:\n      - ap-northeast-1\n      - us-west-2\n    tunnels:\n" + tunnel},
		{"empty list", "profiles:\n  - profile: p\n    regions: []\n    tunnels:\n" + tunnel,
			"profiles:\n  - profile: p\n    regions: [ap-northeast-1, us-west-2]\n    tunnels:\n" + tunnel},
		{"empty value", "profiles:\n  - profile: p\n    regions:\n    tunnels:\n" + tunnel,
			"profiles:\n  - profile: p\n    regions: [ap-northeast-1, us-west-2]\n    tunnels:\n" + tunnel},
		{"single string", "profiles:\n  - profile: p\n    regions: ap-northeast-1\n    tunnels:\n" + tunnel,
			"profiles:\n  - profile: p\n    regions: [ap-northeast-1, us-west-2]\n    tunnels:\n" + tunnel},
		{"only the target profile changes", "profiles:\n  - profile: q\n    regions: [eu-west-1]\n  - profile: p\n    tunnels:\n" + tunnel,
			"profiles:\n  - profile: q\n    regions: [eu-west-1]\n  - profile: p\n    regions: [ap-northeast-1, us-west-2]\n    tunnels:\n" + tunnel},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Existing regions keep their order; new ones are appended in add order.
			out, changed, err := MergeRegions([]byte(tc.in), "p", []string{"ap-northeast-1", "us-west-2"})
			if err != nil || !changed {
				t.Fatalf("changed=%v err=%v", changed, err)
			}
			if string(out) != tc.want {
				t.Fatalf("wrong result:\n%s\n--- want ---\n%s", out, tc.want)
			}
		})
	}
}

func TestMergeRegionsNoChange(t *testing.T) {
	in := "profiles:\n  - profile: p\n    regions: [ap-northeast-1]\n"
	out, changed, err := MergeRegions([]byte(in), "p", []string{"ap-northeast-1"})
	if err != nil || changed || string(out) != in {
		t.Fatalf("nothing should change without new regions: %v %v", changed, err)
	}
	if _, _, err := MergeRegions([]byte(in), "nope", []string{"us-west-2"}); err == nil {
		t.Fatal("a missing profile should fail")
	}
	_, _, err = MergeRegions([]byte("profiles: [{profile: p}]\n"), "p", []string{"us-west-2"})
	if !errors.Is(err, ErrUnsupportedLayout) {
		t.Fatalf("a flow-style profile should be rejected: %v", err)
	}
}
