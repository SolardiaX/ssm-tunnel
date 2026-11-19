package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"time"

	"ssm-tunnel/internal/atomicfile"
)

// FileName 是状态文件在状态目录下的名字。
const FileName = "state.json"

// State 是 state.json 的内容。**不能放任何 token、密码或私钥**（4.1）。
type State struct {
	// LoggedInProfiles 是上次登录过的 profile，自动登录时按它静默续期。
	LoggedInProfiles []string `json:"logged_in_profiles,omitempty"`
	AutoLogin        bool     `json:"auto_login,omitempty"`

	// SSHKey 是 app 管理的密钥的指纹和生成时间（4.6）。
	SSHKey *SSHKey `json:"ssh_key,omitempty"`

	// NameSeq 是实例发现自动取名 ssm-<N> 的顺序号水位，保证不复用已删掉的号码（4.3）。
	NameSeq int `json:"name_seq,omitempty"`

	// RDPConfirmed 记录用户确认过的 RDP 凭据下发，键是隧道唯一标识（4.11）。
	// 账号名或组变了就要重新确认。
	RDPConfirmed map[string]RDPConfirmation `json:"rdp_confirmed,omitempty"`

	// AccessDenied 记住各个 API 返回过的 AccessDenied，键由调用方定，比如
	// "start-session/<隧道标识>"、"rdp/<profile>"（第 6 节、4.5）。
	AccessDenied map[string]time.Time `json:"access_denied,omitempty"`

	// Shown 是各种"只提示一次"的标记（4.5）。
	Shown map[string]time.Time `json:"shown,omitempty"`

	// Prefs 是界面偏好（窗口、菜单），core 不解释其内容。
	Prefs map[string]string `json:"prefs,omitempty"`

	// CLIAWSFiles 是命令行里通过 AWS_CONFIG_FILE / AWS_SHARED_CREDENTIALS_FILE 指定的 AWS 配置文件。
	// 从 Finder 或登录项启动的界面版不继承 shell 的环境变量，读的是默认路径；记下来，界面版自检时比对，
	// 不一致就提示——否则两边看到的 profile 不一样。没有设置这两个变量时为 nil。
	CLIAWSFiles *AWSFiles `json:"cli_aws_files,omitempty"`
}

// AWSFiles 是一组 AWS 共享配置文件的路径。
type AWSFiles struct {
	Config      string    `json:"config"`
	Credentials string    `json:"credentials"`
	SeenAt      time.Time `json:"seen_at"`
}

// SSHKey 是 app 管理的密钥的元数据。
type SSHKey struct {
	Fingerprint string    `json:"fingerprint"`
	CreatedAt   time.Time `json:"created_at"`
}

// RDPConfirmation 是一次凭据下发确认的内容。
type RDPConfirmation struct {
	OSUser string   `json:"os_user"`
	Groups []string `json:"groups"`
}

// Load 读取状态文件。文件不存在时返回空状态；文件损坏时**仍返回可用的空状态**和一个错误，
// 调用方记日志后继续——状态丢了只会退化成"再提示一次"，不影响功能。
func Load(dir string) (*State, error) {
	data, err := os.ReadFile(filepath.Join(dir, FileName))
	if errors.Is(err, fs.ErrNotExist) {
		return &State{}, nil
	}
	if err != nil {
		return &State{}, err
	}
	var st State
	if err := json.Unmarshal(data, &st); err != nil {
		return &State{}, fmt.Errorf("状态文件损坏，按空状态处理：%w", err)
	}
	return &st, nil
}

// Save 原子写入状态文件，权限 0600。多个进程并发写时按 last-write-wins（4.9）。
func (st *State) Save(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.Write(filepath.Join(dir, FileName), append(data, '\n'), 0o600)
}

// MarkShown 记下一个"只提示一次"的标记，返回这次是否是第一次。
func (st *State) MarkShown(key string, now time.Time) (first bool) {
	if _, ok := st.Shown[key]; ok {
		return false
	}
	if st.Shown == nil {
		st.Shown = map[string]time.Time{}
	}
	st.Shown[key] = now
	return true
}

// RDPNeedsConfirm 判断这条隧道的凭据下发是否需要（重新）确认。
func (st *State) RDPNeedsConfirm(tunnelID, osUser string, groups []string) bool {
	c, ok := st.RDPConfirmed[tunnelID]
	return !ok || c.OSUser != osUser || !sameSet(c.Groups, groups)
}

// ConfirmRDP 记下用户的确认。
func (st *State) ConfirmRDP(tunnelID, osUser string, groups []string) {
	if st.RDPConfirmed == nil {
		st.RDPConfirmed = map[string]RDPConfirmation{}
	}
	st.RDPConfirmed[tunnelID] = RDPConfirmation{OSUser: osUser, Groups: append([]string(nil), groups...)}
}

func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	x := append([]string(nil), a...)
	y := append([]string(nil), b...)
	sort.Strings(x)
	sort.Strings(y)
	for i := range x {
		if x[i] != y[i] {
			return false
		}
	}
	return true
}
