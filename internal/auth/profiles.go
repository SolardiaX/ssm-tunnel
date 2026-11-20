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

// Kind is the credential type of a profile (4.2).
type Kind string

const (
	KindSSO        Kind = "sso"
	KindProcess    Kind = "credential_process"
	KindAssumeRole Kind = "assume_role"
	KindStatic     Kind = "static"
	KindUnknown    Kind = "unknown"
)

// Profile is the classification result for one profile in ~/.aws/config.
type Profile struct {
	Name    string
	Kind    Kind
	Allowed bool
	// Reason explains why the profile is not allowed; the menu shows it disabled with
	// this reason (do not just hide it, 4.2).
	Reason string
	// SSOSession is the sso-session name of an SSO profile; empty for the legacy sso_start_url form.
	SSOSession string
	// Source is the source profile of an AssumeRole profile.
	Source string
	// Region is the profile's default region; may be empty.
	Region string
}

var reProfileName = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// Files holds the locations of the AWS shared config files.
type Files struct {
	Config      string
	Credentials string
}

// DefaultFiles returns the file locations used by the AWS CLI / SDK, honoring
// AWS_CONFIG_FILE and AWS_SHARED_CREDENTIALS_FILE.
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

// section holds the key/value pairs of one INI section. Keys are lowercased.
type section map[string]string

// parseINI parses an AWS shared config file. It only cares about "section name + key = value"
// and ignores nested sub-settings (indented lines) and comments.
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
			continue // line outside a section, or a sub-item of a nested setting like s3 =
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		cur[strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(v)
	}
	return out, sc.Err()
}

// LoadProfiles reads and classifies all profiles, sorted by name.
//
// It reads only key names and a few non-sensitive values (sso_session, source_profile, region, etc.).
// Secret values in the credentials file are only checked for presence; they are never stored or returned.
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
		p.Kind, p.Reason = KindUnknown, "profile names may only contain [A-Za-z0-9._-]"
		return p
	}
	switch {
	// Check static keys first: the SDK uses aws_access_key_id directly, regardless of what else the profile contains.
	case c.static[name]:
		p.Kind, p.Reason = KindStatic, "static keys are not supported"
	case s["role_arn"] != "":
		p.Kind = KindAssumeRole
		p.Source = s["source_profile"]
		mfa := s["mfa_serial"] != ""
		switch {
		case s["web_identity_token_file"] != "":
			p.Kind, p.Reason = KindUnknown, "web identity profiles are not supported"
		case p.Source != "":
			if visiting[name] {
				p.Reason = "source_profile forms a cycle"
				return p
			}
			visiting[name] = true
			src := c.classify(p.Source, visiting)
			delete(visiting, name)
			switch {
			case c.raw[p.Source] == nil:
				p.Reason = "source profile " + p.Source + " does not exist"
			case src.Kind == KindSSO || src.Kind == KindProcess:
				p.Allowed = src.Allowed
				if !p.Allowed {
					p.Reason = "source profile " + p.Source + " is unavailable: " + src.Reason
				}
			case src.Kind == KindAssumeRole && src.Allowed:
				p.Allowed = true
			case mfa:
				p.Allowed = true
			default:
				p.Reason = "source profile " + p.Source + " is not SSO or credential_process, and no mfa_serial is configured"
			}
		case s["credential_source"] != "":
			if mfa {
				p.Allowed = true
			} else {
				p.Reason = "credential_source is an uncontrolled credential source; mfa_serial is required"
			}
		default:
			p.Reason = "role_arn is set but there is no source_profile or credential_source"
		}
	case s["sso_session"] != "" || s["sso_start_url"] != "":
		p.Kind, p.Allowed, p.SSOSession = KindSSO, true, s["sso_session"]
	case s["credential_process"] != "":
		p.Kind, p.Allowed = KindProcess, true
	default:
		p.Kind, p.Reason = KindUnknown, "no recognizable credential configuration"
	}
	return p
}

// Find returns the profile named name.
func Find(profiles []Profile, name string) (Profile, bool) {
	for _, p := range profiles {
		if p.Name == name {
			return p, true
		}
	}
	return Profile{}, false
}
