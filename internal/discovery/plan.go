package discovery

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"ssm-tunnel/internal/config"
	"ssm-tunnel/internal/msg"
)

// Candidate is one instance from a scan plus the tunnel config generated for it.
type Candidate struct {
	Instance Instance
	Tunnel   config.NewTunnel
	// Existing is non-nil when the instance ID is already in the config (any profile); it is not
	// appended again (4.3).
	Existing *config.Tunnel
	// Writable is false when the candidate is not written, e.g. not registered with SSM (no platform
	// info, so the port and user name cannot be decided).
	Writable bool
	// Notes are shown next to the candidate (not registered, Windows, no user name, old agent).
	Notes []msg.M
}

// NoteText is the notes in English, for the CLI.
func (c Candidate) NoteText() string {
	s := make([]string, len(c.Notes))
	for i, n := range c.Notes {
		s[i] = n.String()
	}
	return strings.Join(s, "; ")
}

// Plan is the write plan for one scan.
type Plan struct {
	Profile    string
	Regions    []string
	Candidates []Candidate
	// Gone lists tunnels in the config that belong to this profile, whose region was scanned, but
	// whose instance no longer exists. They are only flagged, not removed from the config;
	// hostkey forget --stale uses this (4.3, 4.6).
	Gone []*config.Tunnel
	// NameSeq is the sequence-number high-water mark after the write; saved back to the state file
	// once the write succeeds.
	NameSeq int
}

// New returns the tunnels to write.
func (p *Plan) New() []config.NewTunnel {
	var out []config.NewTunnel
	for _, c := range p.Candidates {
		if c.Writable && c.Existing == nil {
			out = append(out, c.Tunnel)
		}
	}
	return out
}

// PortFree reports whether a local port is currently free (must check both 127.0.0.1 and ::1).
type PortFree func(port int) bool

// Build generates the write plan from scan results. nameSeq is the sequence-number high-water mark
// from the state file.
func Build(cfg *config.Config, profile string, regions []string, found []Instance, nameSeq int, free PortFree) (*Plan, error) {
	p := &Plan{Profile: profile, Regions: regions}

	byTarget := map[string]*config.Tunnel{}
	names := map[string]bool{}
	ports := map[int]bool{}
	for _, t := range cfg.Tunnels() {
		byTarget[t.Target] = t
		names[t.Name] = true
		ports[t.LocalPort] = true
		if n, ok := seqOf(t.Name); ok && n > nameSeq {
			nameSeq = n // infer the high-water mark from the config even if the state file is lost (4.1)
		}
	}

	next := cfg.Defaults.PortBase
	allocPort := func() (int, error) {
		for ; next <= 65535; next++ {
			if next == 3389 || ports[next] || (free != nil && !free(next)) {
				continue
			}
			ports[next] = true
			return next, nil
		}
		return 0, fmt.Errorf("no free ports left starting from port_base %d", cfg.Defaults.PortBase)
	}

	foundIDs := map[string]bool{}
	for _, inst := range found {
		foundIDs[inst.ID] = true
		c := Candidate{Instance: inst}
		if t, ok := byTarget[inst.ID]; ok {
			c.Existing = t
			c.Notes = append(c.Notes, msg.New("scan.note.existing", "where", t.Profile+" / "+t.Name))
			p.Candidates = append(p.Candidates, c)
			continue
		}
		// A stopped instance has no SSM record to check, so it can't be told apart from an unregistered one; it can
		// still be added, and registration is checked when it starts (4.3, 4.5).
		if !inst.Registered && inst.State != "stopped" {
			c.Notes = append(c.Notes, msg.New("scan.note.not_registered"))
			p.Candidates = append(p.Candidates, c)
			continue
		}
		if !inst.Registered {
			c.Notes = append(c.Notes, msg.New("scan.note.stopped"))
		}

		var name string
		name, nameSeq = pickName(inst.Name, names, nameSeq)
		names[name] = true
		port, err := allocPort()
		if err != nil {
			return nil, err
		}
		c.Tunnel = config.NewTunnel{Name: name, Region: inst.Region, Target: inst.ID, LocalPort: port}
		c.Writable = true
		if inst.Windows() {
			// Windows gets neither block: no public key push is needed, and RDP credential provisioning
			// must be enabled manually by the user (4.3, 4.11).
			c.Tunnel.RemotePort = 3389
			c.Notes = append(c.Notes, msg.New("scan.note.windows"))
		} else {
			c.Tunnel.RemotePort = 22
			c.Tunnel.SSH = true
			c.Tunnel.OSUser = defaultUser(inst.PlatformName)
			if c.Tunnel.OSUser == "" {
				c.Tunnel.OSUser = defaultUser(inst.ImageName) // stopped: guess from the AMI name
			}
			if c.Tunnel.OSUser == "" {
				c.Notes = append(c.Notes, msg.New("scan.note.no_user"))
			}
		}
		if inst.OldAgent() {
			c.Notes = append(c.Notes, msg.New("scan.note.old_agent", "version", MinMultiplexAgent))
		}
		p.Candidates = append(p.Candidates, c)
	}

	scanned := map[string]bool{}
	for _, r := range regions {
		scanned[r] = true
	}
	for _, t := range cfg.Tunnels() {
		if t.Profile == profile && scanned[t.Region] && !foundIDs[t.Target] {
			p.Gone = append(p.Gone, t)
		}
	}
	p.NameSeq = nameSeq
	return p, nil
}

var reSeqName = regexp.MustCompile(`^ssm-([0-9]+)$`)

func seqOf(name string) (int, bool) {
	m := reSeqName.FindStringSubmatch(name)
	if m == nil {
		return 0, false
	}
	n, err := strconv.Atoi(m[1])
	return n, err == nil
}

var (
	reNameDrop = regexp.MustCompile(`[^A-Za-z0-9._-]`)
	reNameDash = regexp.MustCompile(`-{2,}`)
	maxNameLen = 32
)

// sanitizeName applies the naming rules of 4.3 to a Name tag.
func sanitizeName(tag string) string {
	s := strings.ReplaceAll(tag, " ", "-")
	s = reNameDrop.ReplaceAllString(s, "")
	s = reNameDash.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if len(s) > maxNameLen {
		s = strings.TrimRight(s[:maxNameLen], "-")
	}
	return s
}

// pickName returns the tunnel name and the updated sequence-number high-water mark.
func pickName(tag string, taken map[string]bool, seq int) (string, int) {
	base := sanitizeName(tag)
	if base == "" || strings.HasPrefix(base, "i-") {
		// Automatic sequence number: increases across the whole config and never reuses deleted numbers.
		for {
			seq++
			name := fmt.Sprintf("ssm-%d", seq)
			if !taken[name] {
				return name, seq
			}
		}
	}
	if !taken[base] {
		return base, seq
	}
	for k := 2; ; k++ {
		suffix := "-" + strconv.Itoa(k)
		b := base
		if len(b)+len(suffix) > maxNameLen {
			b = strings.TrimRight(b[:maxNameLen-len(suffix)], "-")
		}
		if name := b + suffix; !taken[name] {
			return name, seq
		}
	}
}

// defaultUser infers the default login user name from PlatformName (4.3). Returns "" if it cannot.
func defaultUser(platformName string) string {
	p := strings.ToLower(platformName)
	switch {
	case strings.Contains(p, "ubuntu"):
		return "ubuntu"
	case strings.Contains(p, "debian"):
		return "admin"
	case strings.Contains(p, "amazon linux"), strings.HasPrefix(p, "amzn"), strings.HasPrefix(p, "al2023-"),
		strings.Contains(p, "red hat"), strings.Contains(p, "rhel"),
		strings.Contains(p, "suse"), strings.Contains(p, "sles"):
		return "ec2-user"
	}
	return ""
}
