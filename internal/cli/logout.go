package cli

import (
	"errors"
	"fmt"
	"slices"

	"ssm-tunnel/internal/auth"
	"ssm-tunnel/internal/paths"
	"ssm-tunnel/internal/state"
)

// rememberLogin 把 profile 记进状态文件，供自动登录使用（4.2）。
func rememberLogin(profile string, remember bool) {
	stateDir, err := paths.StateDir()
	if err != nil {
		return
	}
	st, _ := state.Load(stateDir)
	has := slices.Contains(st.LoggedInProfiles, profile)
	switch {
	case remember && !has:
		st.LoggedInProfiles = append(st.LoggedInProfiles, profile)
	case !remember && has:
		st.LoggedInProfiles = slices.DeleteFunc(st.LoggedInProfiles, func(p string) bool { return p == profile })
	default:
		return
	}
	st.Save(stateDir)
}

func cmdLogout(args []string) (int, error) {
	if len(args) != 1 {
		return ExitUsage, errors.New("用法：ssmt logout <profile>")
	}
	files, err := auth.DefaultFiles()
	if err != nil {
		return ExitUsage, err
	}
	profiles, err := auth.LoadProfiles(files)
	if err != nil {
		return ExitUsage, err
	}
	p, ok := auth.Find(profiles, args[0])
	if !ok {
		return ExitUsage, fmt.Errorf("%s 里没有 profile %q", files.Config, args[0])
	}
	rememberLogin(p.Name, false)
	fmt.Printf("%s 已从自动登录列表中移除\n", p.Name)
	// app 不保存任何凭证（第 2 节），凭证在 AWS CLI / SDK 自己的缓存里，这里如实说明。
	switch p.Kind {
	case auth.KindSSO:
		fmt.Println("SSO 令牌仍在 AWS CLI 的缓存（~/.aws/sso/cache）里；要彻底注销，运行 aws sso logout（会注销所有 SSO 会话）")
	case auth.KindProcess:
		fmt.Println("凭证由 credential_process 的工具自己管理，按该工具的方式注销即可")
	}
	return ExitOK, nil
}
