package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"ssm-tunnel/internal/auth"
	"ssm-tunnel/internal/config"
	"ssm-tunnel/internal/connectinfo"
	"ssm-tunnel/internal/paths"
)

// configOptions 返回配置校验用的外部信息：profile 是否存在于 ~/.aws/config 且可用。
func configOptions() config.Options {
	opts := config.Options{}
	if files, err := auth.DefaultFiles(); err == nil {
		if profiles, err := auth.LoadProfiles(files); err == nil {
			opts.ProfileExists = func(name string) bool {
				p, ok := auth.Find(profiles, name)
				return ok && p.Allowed
			}
		}
	}
	return opts
}

func loadConfig() (*config.Config, error) {
	path, err := paths.ConfigFile()
	if err != nil {
		return nil, err
	}
	cfg, err := config.Load(path, configOptions())
	if err != nil {
		return nil, fmt.Errorf("%s：\n%w", path, err)
	}
	return cfg, nil
}

func cmdInfo(args []string) (int, error) {
	var name string
	asJSON := false
	for _, a := range args {
		switch {
		case a == "--json":
			asJSON = true
		case name == "" && len(a) > 0 && a[0] != '-':
			name = a
		default:
			return ExitUsage, fmt.Errorf("无法识别的参数 %q", a)
		}
	}
	if name == "" {
		return ExitUsage, errors.New("用法：ssmt info <name> [--json]")
	}
	cfg, err := loadConfig()
	if err != nil {
		return ExitUsage, err
	}
	t, ok := cfg.TunnelByName(name)
	if !ok {
		return ExitUsage, fmt.Errorf("配置里没有名为 %q 的隧道", name)
	}

	rdpUser := ""
	if t.RDP != nil {
		rdpUser = t.RDP.OSUser
		if rdpUser == "" {
			// TODO: auth 包完成后按 sts:GetCallerIdentity 派生（4.11）。
			rdpUser = "<连接时按 AWS 身份派生>"
		}
	}
	info := connectinfo.Build(t, rdpUser)
	for _, w := range info.Warnings {
		fmt.Fprintln(os.Stderr, "注意：", w)
	}
	if asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(false)
		return ExitOK, enc.Encode(info)
	}
	fmt.Print(info.Text())
	return ExitOK, nil
}
