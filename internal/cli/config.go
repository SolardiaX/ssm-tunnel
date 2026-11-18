package cli

import (
	"errors"
	"fmt"
	"io/fs"

	"ssm-tunnel/internal/config"
	"ssm-tunnel/internal/paths"
)

func cmdConfig(args []string) (int, error) {
	if len(args) != 1 {
		return ExitUsage, errors.New("用法：ssmt config path|check")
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
		// TODO: auth 包完成后传入 ProfileExists，校验 profile 是否存在于 ~/.aws/config。
		cfg, err := config.Load(path, config.Options{})
		if errors.Is(err, fs.ErrNotExist) {
			return ExitUsage, fmt.Errorf("配置文件不存在：%s", path)
		}
		if err != nil {
			return ExitUsage, fmt.Errorf("%s 有错误：\n%w", path, err)
		}
		fmt.Printf("%s：配置合法，%d 个 profile，%d 条隧道\n", path, len(cfg.Profiles), len(cfg.Tunnels()))
		return ExitOK, nil
	case "reload":
		return ExitUsage, errors.New("`ssmt config reload` 尚未实现")
	}
	return ExitUsage, fmt.Errorf("未知的子命令 %q", args[0])
}
