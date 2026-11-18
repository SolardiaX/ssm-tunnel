package cli

import (
	"errors"
	"fmt"

	"ssm-tunnel/internal/auth"
)

var kindLabel = map[auth.Kind]string{
	auth.KindSSO:        "SSO",
	auth.KindProcess:    "credential_process",
	auth.KindAssumeRole: "AssumeRole",
	auth.KindStatic:     "静态密钥",
	auth.KindUnknown:    "未知",
}

func cmdLogin(args []string) (int, error) {
	if len(args) > 1 {
		return ExitUsage, errors.New("用法：ssmt login [<profile>]")
	}
	files, err := auth.DefaultFiles()
	if err != nil {
		return ExitUsage, err
	}
	profiles, err := auth.LoadProfiles(files)
	if err != nil {
		return ExitUsage, fmt.Errorf("读取 %s：%w", files.Config, err)
	}
	if len(args) == 0 {
		if len(profiles) == 0 {
			fmt.Printf("%s 里没有 profile\n", files.Config)
			return ExitOK, nil
		}
		// 不可用的也列出来并写明原因，不要隐藏（4.2）。
		for _, p := range profiles {
			mark, note := "✓", kindLabel[p.Kind]
			if !p.Allowed {
				mark, note = "✗", note+"：不可用，"+p.Reason
			}
			fmt.Printf("  %s %-24s %s\n", mark, p.Name, note)
		}
		return ExitOK, nil
	}
	p, ok := auth.Find(profiles, args[0])
	if !ok {
		return ExitUsage, fmt.Errorf("%s 里没有 profile %q", files.Config, args[0])
	}
	if !p.Allowed {
		return ExitCredentials, fmt.Errorf("profile %q 不可用：%s", p.Name, p.Reason)
	}
	return ExitUsage, errors.New("登录尚未实现")
}
