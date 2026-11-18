package sshconfig

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"ssm-tunnel/internal/atomicfile"
	"ssm-tunnel/internal/config"
	"ssm-tunnel/internal/paths"
)

// Marker 是生成文件的第一行。写入前检查它，没有就拒绝覆盖，避免覆盖用户手写的内容。
const Marker = "# 由 SSM Tunnel 自动生成，请勿手动修改。"

// IncludeLine 是用户要加到 ~/.ssh/config 开头的那一行。
const IncludeLine = "Include " + paths.SSHConfigDisplay

// ErrNotGenerated 表示目标文件存在但不是 app 生成的。
var ErrNotGenerated = errors.New("文件不是由 SSM Tunnel 生成的（第一行没有自动生成标记），拒绝覆盖")

var header = Marker + `
# 使用方法：在 ~/.ssh/config 的开头加一行
#   ` + IncludeLine + `
`

// reSafePath 是允许写进 IdentityFile 的路径字符。不允许空格、引号、换行等任何可能改变解析的字符。
var reSafePath = regexp.MustCompile(`^[A-Za-z0-9._/~:\\-]+$`)

// allowedLines 是生成结果里每一行必须匹配的模式之一（4.10.2）。
// 绝不允许 ProxyCommand、LocalCommand、Match exec 等任何会被执行的指令。
var allowedLines = []*regexp.Regexp{
	regexp.MustCompile(`^$`),
	regexp.MustCompile(`^# `),
	regexp.MustCompile(`^Host [A-Za-z0-9._-]{1,32}( i-[0-9a-f]{8,17})?$`),
	regexp.MustCompile(`^  HostName 127\.0\.0\.1$`),
	regexp.MustCompile(`^  Port [0-9]{4,5}$`),
	regexp.MustCompile(`^  User [a-z_][a-z0-9_-]{0,31}$`),
	regexp.MustCompile(`^  IdentityFile [A-Za-z0-9._/~:\\-]+$`),
	regexp.MustCompile(`^  IdentitiesOnly yes$`),
	regexp.MustCompile(`^  HostKeyAlias i-[0-9a-f]{8,17}$`),
	regexp.MustCompile(`^  HashKnownHosts no$`),
}

// Warning 是生成时跳过某一项的原因，调用方应展示给用户。
type Warning struct {
	Tunnel string
	Msg    string
}

// IdentityFile 返回一条 SSH 隧道应使用的私钥路径。用户配置了自己的公钥时，
// 私钥是去掉 .pub 后缀的同名文件；推断不出来或路径含不安全字符时返回 ok=false。
func IdentityFile(t *config.Tunnel) (path string, ok bool, why string) {
	if t.SSH == nil || t.SSH.PublicKey == "" {
		return paths.ManagedKeyDisplay, true, ""
	}
	priv, found := strings.CutSuffix(t.SSH.PublicKey, ".pub")
	if !found {
		return "", false, fmt.Sprintf("公钥路径 %q 不以 .pub 结尾，推断不出私钥路径", t.SSH.PublicKey)
	}
	if !reSafePath.MatchString(priv) {
		return "", false, fmt.Sprintf("私钥路径 %q 含有不允许的字符（空格、引号等）", priv)
	}
	return priv, true, ""
}

// Generate 根据配置生成 SSH 配置片段。只为 SSH 隧道（有 ssh 块的）生成 Host 块。
func Generate(cfg *config.Config) ([]byte, []Warning, error) {
	var ssh []*config.Tunnel
	targets := map[string]int{}
	for _, t := range cfg.Tunnels() {
		if t.SSH != nil {
			ssh = append(ssh, t)
			targets[t.Target]++
		}
	}

	var b bytes.Buffer
	var warns []Warning
	b.WriteString(header)
	for _, t := range ssh {
		b.WriteString("\n")
		host := t.Name
		// 同一台实例开了多条 SSH 隧道时，实例 ID 这个别名会有歧义，只保留 name。
		if targets[t.Target] == 1 {
			host += " " + t.Target
		} else {
			warns = append(warns, Warning{t.Name, fmt.Sprintf("实例 %s 有多条 SSH 隧道，别名里不加实例 ID", t.Target)})
		}
		fmt.Fprintf(&b, "Host %s\n", host)
		b.WriteString("  HostName 127.0.0.1\n")
		fmt.Fprintf(&b, "  Port %d\n", t.LocalPort)
		if t.SSH.OSUser != "" {
			fmt.Fprintf(&b, "  User %s\n", t.SSH.OSUser)
		} else {
			warns = append(warns, Warning{t.Name, "没有配置 ssh.os_user，Host 块里不写 User"})
		}
		if key, ok, why := IdentityFile(t); ok {
			fmt.Fprintf(&b, "  IdentityFile %s\n", key)
			b.WriteString("  IdentitiesOnly yes\n")
		} else {
			warns = append(warns, Warning{t.Name, why + "，Host 块里不写 IdentityFile"})
		}
		fmt.Fprintf(&b, "  HostKeyAlias %s\n", t.Target)
		b.WriteString("  HashKnownHosts no\n")
	}

	out := b.Bytes()
	if err := check(out); err != nil {
		return nil, warns, err
	}
	return out, warns, nil
}

// check 逐行复检生成结果，任何一行不在白名单里就拒绝。这是防御纵深：
// 上游的配置校验已经保证了每个值的形状，这里防的是生成逻辑自己的 bug。
func check(content []byte) error {
	for i, line := range strings.Split(strings.TrimSuffix(string(content), "\n"), "\n") {
		ok := false
		for _, re := range allowedLines {
			if re.MatchString(line) {
				ok = true
				break
			}
		}
		if !ok {
			return fmt.Errorf("生成的 ssh_config 第 %d 行不在允许的格式内，拒绝写入：%q", i+1, line)
		}
	}
	return nil
}

// Write 把生成的内容写到 path（0600，目录 0700）。内容没变就不写，返回 changed=false。
// 目标文件已存在但第一行不是 Marker 时返回 ErrNotGenerated。
func Write(path string, content []byte) (changed bool, err error) {
	if err := check(content); err != nil {
		return false, err
	}
	old, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return false, err
	default:
		first, _, _ := strings.Cut(string(old), "\n")
		if strings.TrimRight(first, "\r") != Marker {
			return false, fmt.Errorf("%s：%w", path, ErrNotGenerated)
		}
		if bytes.Equal(old, content) {
			return false, nil
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return false, err
	}
	if err := atomicfile.Write(path, content, 0o600); err != nil {
		return false, err
	}
	return true, nil
}
