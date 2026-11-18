package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"time"

	"ssm-tunnel/internal/core"
	"ssm-tunnel/internal/paths"
)

func cmdKey(args []string) (int, error) {
	if len(args) != 1 {
		return ExitUsage, errors.New("用法：ssmt key show|rotate")
	}
	store, err := core.KeyStore()
	if err != nil {
		return ExitUsage, err
	}
	switch args[0] {
	case "show":
		k, err := store.Load()
		if errors.Is(err, fs.ErrNotExist) {
			fmt.Println("还没有 app 管理的密钥；第一次 ssmt up 一条 SSH 隧道时会自动生成")
			return ExitOK, nil
		}
		if err != nil {
			return ExitUsage, err
		}
		fmt.Printf("私钥      %s\n", paths.ManagedKeyDisplay)
		fmt.Printf("公钥      %s.pub\n", paths.ManagedKeyDisplay)
		fmt.Printf("指纹      %s\n", k.Fingerprint)
		if age, err := store.Age(time.Now()); err == nil {
			fmt.Printf("生成于    %d 天前\n", int(age.Hours()/24))
		}
		fmt.Printf("公钥内容  %s\n", k.Authorized)
		return ExitOK, nil
	case "rotate":
		stateDir, err := paths.StateDir()
		if err != nil {
			return ExitUsage, err
		}
		k, err := core.RotateKey(stateDir)
		if err != nil {
			return ExitUsage, err
		}
		fmt.Printf("已轮换，新指纹 %s\n", k.Fingerprint)
		fmt.Println("实例上不保存公钥，不需要去实例上做任何事；已建立的 SSH 连接不受影响。")
		fmt.Println("注意：Termius 这类把私钥导入自己密钥库的工具，需要重新导入 " + paths.ManagedKeyDisplay)
		return ExitOK, nil
	}
	return ExitUsage, fmt.Errorf("未知的子命令 %q", args[0])
}
