package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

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

	ctx := context.Background()
	id, err := auth.CheckIdentity(ctx, p)
	if err != nil && p.Kind == auth.KindSSO && !errors.Is(err, auth.ErrEnvCredentials) {
		fmt.Printf("%s 的 SSO 会话无效，打开浏览器授权……\n", p.Name)
		if lerr := auth.SSOLogin(ctx, p, os.Stdout); lerr != nil {
			return ExitCredentials, lerr
		}
		id, err = auth.CheckIdentity(ctx, p)
	}
	if err != nil {
		hint := ""
		if p.Kind == auth.KindProcess {
			hint = "\n（credential_process 失败：请按该凭证工具的方式重新认证后再试）"
		}
		return ExitCredentials, fmt.Errorf("%s 登录失败：%w%s", p.Name, err, hint)
	}
	rememberLogin(p.Name, true)
	line := fmt.Sprintf("✓ %s (%s) 已登录", p.Name, id.Account)
	if s := id.ExpiresIn(time.Now()); s != "" {
		line += " · " + s
	}
	fmt.Println(line)
	return ExitOK, nil
}
