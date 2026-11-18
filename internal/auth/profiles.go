package auth

import (
	"bufio"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Kind 是 profile 的凭证类型（4.2）。
type Kind string

const (
	KindSSO        Kind = "sso"
	KindProcess    Kind = "credential_process"
	KindAssumeRole Kind = "assume_role"
	KindStatic     Kind = "static"
	KindUnknown    Kind = "unknown"
)

// Profile 是 ~/.aws/config 里一个 profile 的分类结果。
type Profile struct {
	Name    string
	Kind    Kind
	Allowed bool
	// Reason 是不允许使用时的原因，菜单里灰显并写明（不要直接隐藏，4.2）。
	Reason string
	// SSOSession 是 SSO profile 对应的 sso-session 名；旧式 sso_start_url 写法为空。
	SSOSession string
	// Source 是 AssumeRole 的源 profile。
	Source string
	// Region 是 profile 的默认 region，可能为空。
	Region string
}

var reProfileName = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// Files 是 AWS 共享配置文件的位置。
type Files struct {
	Config      string
	Credentials string
}

// DefaultFiles 返回 AWS CLI / SDK 使用的文件位置，遵守 AWS_CONFIG_FILE 和 AWS_SHARED_CREDENTIALS_FILE。
func DefaultFiles() (Files, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Files{}, err
	}
	f := Files{
		Config:      filepath.Join(home, ".aws", "config"),
		Credentials: filepath.Join(home, ".aws", "credentials"),
	}
	if p := os.Getenv("AWS_CONFIG_FILE"); p != "" {
		f.Config = p
	}
	if p := os.Getenv("AWS_SHARED_CREDENTIALS_FILE"); p != "" {
		f.Credentials = p
	}
	return f, nil
}

// section 是 INI 文件里一节的键值。键统一小写。
type section map[string]string

// parseINI 解析 AWS 共享配置文件。只关心"节名 + 键 = 值"，忽略嵌套的子设置（缩进行）和注释。
func parseINI(path string) (map[string]section, error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]section{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	out := map[string]section{}
	var cur section
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		raw := sc.Text()
		line := strings.TrimSpace(raw)
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		if line[0] == '[' && strings.HasSuffix(line, "]") {
			name := strings.Join(strings.Fields(line[1:len(line)-1]), " ")
			if out[name] == nil {
				out[name] = section{}
			}
			cur = out[name]
			continue
		}
		if cur == nil || raw[0] == ' ' || raw[0] == '\t' {
			continue // 节外的行，或者 s3 = 这类嵌套设置的子项
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		cur[strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(v)
	}
	return out, sc.Err()
}

// LoadProfiles 读取并分类所有 profile，按名字排序。
//
// 只读取键名和少数非敏感的值（sso_session、source_profile、region 等），
// 凭证文件里的密钥值只用来判断"有没有"，不保存、不返回。
func LoadProfiles(files Files) ([]Profile, error) {
	cfg, err := parseINI(files.Config)
	if err != nil {
		return nil, err
	}
	creds, err := parseINI(files.Credentials)
	if err != nil {
		return nil, err
	}

	raw := map[string]section{}
	for name, s := range cfg {
		switch {
		case name == "default":
			raw["default"] = s
		case strings.HasPrefix(name, "profile "):
			raw[strings.TrimPrefix(name, "profile ")] = s
		}
	}
	hasStatic := map[string]bool{}
	for name, s := range creds {
		if s["aws_access_key_id"] != "" {
			hasStatic[name] = true
		}
		if raw[name] == nil {
			raw[name] = section{}
		}
	}
	for name, s := range raw {
		if s["aws_access_key_id"] != "" {
			hasStatic[name] = true
		}
	}

	c := &classifier{raw: raw, static: hasStatic, done: map[string]*Profile{}}
	var out []Profile
	for name := range raw {
		out = append(out, *c.classify(name, map[string]bool{}))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

type classifier struct {
	raw    map[string]section
	static map[string]bool
	done   map[string]*Profile
}

func (c *classifier) classify(name string, visiting map[string]bool) *Profile {
	if p, ok := c.done[name]; ok {
		return p
	}
	s := c.raw[name]
	p := &Profile{Name: name, Region: s["region"]}
	defer func() { c.done[name] = p }()

	if !reProfileName.MatchString(name) {
		p.Kind, p.Reason = KindUnknown, "profile 名只允许 [A-Za-z0-9._-]"
		return p
	}
	switch {
	// 静态密钥优先判断：SDK 遇到 aws_access_key_id 会直接用它，不管同一 profile 里还写了什么。
	case c.static[name]:
		p.Kind, p.Reason = KindStatic, "静态密钥不受支持"
	case s["role_arn"] != "":
		p.Kind = KindAssumeRole
		p.Source = s["source_profile"]
		mfa := s["mfa_serial"] != ""
		switch {
		case s["web_identity_token_file"] != "":
			p.Kind, p.Reason = KindUnknown, "web identity 类型不受支持"
		case p.Source != "":
			if visiting[name] {
				p.Reason = "source_profile 形成了循环"
				return p
			}
			visiting[name] = true
			src := c.classify(p.Source, visiting)
			delete(visiting, name)
			switch {
			case c.raw[p.Source] == nil:
				p.Reason = "源 profile " + p.Source + " 不存在"
			case src.Kind == KindSSO || src.Kind == KindProcess:
				p.Allowed = src.Allowed
				if !p.Allowed {
					p.Reason = "源 profile " + p.Source + " 不可用：" + src.Reason
				}
			case src.Kind == KindAssumeRole && src.Allowed:
				p.Allowed = true
			case mfa:
				p.Allowed = true
			default:
				p.Reason = "源 profile " + p.Source + " 不是 SSO 或 credential_process，且没有配置 mfa_serial"
			}
		case s["credential_source"] != "":
			if mfa {
				p.Allowed = true
			} else {
				p.Reason = "credential_source 的凭证来源不受控，需要配置 mfa_serial"
			}
		default:
			p.Reason = "有 role_arn 但没有 source_profile 或 credential_source"
		}
	case s["sso_session"] != "" || s["sso_start_url"] != "":
		p.Kind, p.Allowed, p.SSOSession = KindSSO, true, s["sso_session"]
	case s["credential_process"] != "":
		p.Kind, p.Allowed = KindProcess, true
	default:
		p.Kind, p.Reason = KindUnknown, "没有可识别的凭证配置"
	}
	return p
}

// Find 返回名为 name 的 profile。
func Find(profiles []Profile, name string) (Profile, bool) {
	for _, p := range profiles {
		if p.Name == name {
			return p, true
		}
	}
	return Profile{}, false
}
