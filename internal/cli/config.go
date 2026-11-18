package cli

import (
	"errors"
	"fmt"
	"io/fs"

	"ssm-tunnel/internal/paths"
)

func cmdConfig(args []string) (int, error) {
	if len(args) != 1 {
		return ExitUsage, errors.New("用法：ssmt config path|check|reload")
	}
	path, err := paths.ConfigFile()
	if err != nil {
		return ExitUsage, err
	}
	switch args[0] {
	case "path":
		fmt.Println(path)
		return ExitOK, nil
	case "check":
		cfg, err := loadConfig()
		if errors.Is(err, fs.ErrNotExist) {
			return ExitUsage, fmt.Errorf("配置文件不存在：%s", path)
		}
		if err != nil {
			return ExitUsage, err
		}
		fmt.Printf("%s：配置合法，%d 个 profile，%d 条隧道\n", path, len(cfg.Profiles), len(cfg.Tunnels()))
		return ExitOK, nil
	case "reload":
		// 没有常驻的 core 可以通知（第 2 节）：界面版会自动热加载，ssmt up 每次启动都会重新读配置。
		if _, err := loadConfig(); err != nil {
			return ExitUsage, err
		}
		fmt.Println("配置合法。界面版会自动重新加载；已经在运行的 ssmt up 不会热加载，重新运行即可。")
		return ExitOK, nil
	}
	return ExitUsage, fmt.Errorf("未知的子命令 %q", args[0])
}
