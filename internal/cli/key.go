package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"ssm-tunnel/internal/filelock"
	"ssm-tunnel/internal/paths"
	"ssm-tunnel/internal/sshkey"
	"ssm-tunnel/internal/state"
)

func keyComment() string {
	host, _ := os.Hostname()
	return "ssmt@" + strings.SplitN(host, ".", 2)[0]
}

func keyStore() (*sshkey.Store, error) {
	dir, err := paths.SSHDir()
	if err != nil {
		return nil, err
	}
	return &sshkey.Store{Dir: dir}, nil
}

// withStateLock 在共享状态锁内执行 f（4.9）。
func withStateLock(f func(stateDir string) error) error {
	stateDir, err := paths.StateDir()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	lock, err := filelock.Acquire(ctx, filepath.Join(stateDir, filelock.FileName))
	if err != nil {
		return err
	}
	defer lock.Release()
	return f(stateDir)
}

func recordKey(stateDir string, k *sshkey.Key) {
	st, _ := state.Load(stateDir)
	st.SSHKey = &state.SSHKey{Fingerprint: k.Fingerprint, CreatedAt: time.Now().UTC()}
	if err := st.Save(stateDir); err != nil {
		fmt.Fprintln(os.Stderr, "注意：保存状态文件失败：", err)
	}
}

func cmdKey(args []string) (int, error) {
	if len(args) != 1 {
		return ExitUsage, errors.New("用法：ssmt key show|rotate")
	}
	store, err := keyStore()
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
		var k *sshkey.Key
		err := withStateLock(func(stateDir string) error {
			var err error
			k, err = store.Rotate(keyComment())
			if err == nil {
				recordKey(stateDir, k)
			}
			return err
		})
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

// maybeAutoRotate 在 key_rotation 到期时自动轮换（默认关闭，4.6）。按墙钟差值判断（4.12）。
func maybeAutoRotate(store *sshkey.Store, every time.Duration) {
	if every <= 0 {
		return
	}
	age, err := store.Age(time.Now())
	if err != nil || age < every {
		return
	}
	err = withStateLock(func(stateDir string) error {
		// 锁内再判断一次：别的进程可能刚轮换过。
		if age, err := store.Age(time.Now()); err != nil || age < every {
			return err
		}
		k, err := store.Rotate(keyComment())
		if err == nil {
			recordKey(stateDir, k)
			fmt.Printf("密钥已满 %d 天，已自动轮换（新指纹 %s）；导入过私钥的工具（如 Termius）需要重新导入\n", int(every.Hours()/24), k.Fingerprint)
		}
		return err
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "注意：自动轮换密钥失败：", err)
	}
}
