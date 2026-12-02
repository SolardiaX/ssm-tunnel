package core

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ssm"

	"ssm-tunnel/internal/atomicfile"
	"ssm-tunnel/internal/auth"
	"ssm-tunnel/internal/config"
	"ssm-tunnel/internal/discovery"
	"ssm-tunnel/internal/msg"
	"ssm-tunnel/internal/state"
	"ssm-tunnel/internal/tunnel"
)

// ScanResult is the result of one instance discovery.
type ScanResult struct {
	Profile    string
	Regions    []string          // regions actually scanned successfully
	Skipped    []string          // regions silently skipped for lack of access (blocked by SCP, opt-in not enabled)
	Failed     map[string]string // regions that really failed, with reasons
	AllRegions bool              // this scan covered all enabled regions of the account
	RegionNote msg.M             // a note for the user, e.g. fell back to the default region without ec2:DescribeRegions permission
	Found      []discovery.Instance
	Plan       *discovery.Plan
}

// ScanOptions are the scan options.
type ScanOptions struct {
	// AllRegions scans all enabled regions even if the config lists regions (for new instances launched in other regions).
	AllRegions bool
	// Progress, when non-nil, reports progress so the UI can show "Scanning 3/18 regions" (4.3).
	Progress func(ScanProgress)
	// Verified means the caller just verified this profile's credentials (the Manager has an unexpired identity), so the identity check before scanning is skipped, saving 1-2 s.
	Verified bool
}

// ScanProgress is the scan progress. Stage: auth (verify credentials), regions (list regions), scan (scan region by region).
type ScanProgress struct {
	Stage  string `json:"stage"`
	Done   int    `json:"done"`
	Total  int    `json:"total"`
	Region string `json:"region,omitempty"`
}

func (o ScanOptions) report(p ScanProgress) {
	if o.Progress != nil {
		o.Progress(p)
	}
}

// CredentialsError reports that a profile's credentials are invalid or expired. The UI uses it to prompt "Sign in first" and offer a sign-in button.
type CredentialsError struct {
	Profile string
	Err     error
}

func (e *CredentialsError) Error() string { return e.Message().String() }

// Message implements msg.Messager.
func (e *CredentialsError) Message() msg.M {
	return msg.New("profile.credentials_invalid", "profile", e.Profile, "error", e.Err.Error())
}

func (e *CredentialsError) Unwrap() error { return e.Err }

func configuredRegions(cfg *config.Config, profile string) []string {
	for _, cp := range cfg.Profiles {
		if cp.Name == profile {
			return cp.Regions
		}
	}
	return nil
}

// regionsToScan decides which regions to scan (4.3): the regions in the config if listed; otherwise, or when asked to scan all,
// all enabled regions of the account via ec2:DescribeRegions; without that permission it falls back to the profile's default region.
func regionsToScan(ctx context.Context, cfg *config.Config, p auth.Profile, opts ScanOptions) (regions []string, all bool, note msg.M, err error) {
	configured := configuredRegions(cfg, p.Name)
	if len(configured) > 0 && !opts.AllRegions {
		return configured, false, msg.M{}, nil
	}
	home := p.Region
	if home == "" && len(configured) > 0 {
		home = configured[0]
	}
	if home == "" {
		home = "us-east-1" // only used to call DescribeRegions; any enabled region works
	}
	awsCfg, err := auth.LoadConfig(ctx, p.Name, home)
	if err != nil {
		return nil, false, msg.M{}, err
	}
	list, lerr := discovery.ListRegions(ctx, ec2.NewFromConfig(awsCfg))
	if lerr == nil && len(list) > 0 {
		return list, true, msg.M{}, nil
	}
	fallback := configured
	if len(fallback) == 0 && p.Region != "" {
		fallback = []string{p.Region}
	}
	if len(fallback) == 0 {
		return nil, false, msg.M{}, &UsageError{msg.Wrap(lerr, "scan.no_regions", "profile", p.Name)}
	}
	return fallback, false, msg.New("scan.region_fallback", "regions", fallback), nil
}

// Scan scans the profile's instances and builds a write plan (read-only, writes no files).
func Scan(ctx context.Context, env *Env, cfg *config.Config, profile string, opts ScanOptions) (*ScanResult, error) {
	prof, ok := auth.Find(env.Profiles, profile)
	if !ok {
		return nil, &UsageError{msg.Errorf("profile.not_found", "profile", profile)}
	}
	if !prof.Allowed {
		return nil, &UsageError{msg.Errorf("profile.unavailable", "profile", profile, "reason", prof.Reason)}
	}
	if !opts.Verified {
		opts.report(ScanProgress{Stage: "auth"})
		if _, err := auth.CheckIdentity(ctx, prof); err != nil {
			return nil, &CredentialsError{Profile: profile, Err: err}
		}
	}
	opts.report(ScanProgress{Stage: "regions"})
	regions, all, note, err := regionsToScan(ctx, cfg, prof, opts)
	if err != nil {
		return nil, err
	}
	done := 0
	opts.report(ScanProgress{Stage: "scan", Total: len(regions)})
	rr := discovery.ScanRegions(ctx, regions, func(r string) (discovery.Clients, error) {
		awsCfg, err := auth.LoadConfig(ctx, profile, r)
		if err != nil {
			return discovery.Clients{}, err
		}
		ec2c := ec2.NewFromConfig(awsCfg)
		return discovery.Clients{EC2: ec2c, SSM: ssm.NewFromConfig(awsCfg), Images: ec2c}, nil
	}, func(r string) {
		done++ // ScanRegions is called with the lock held; no extra locking needed
		opts.report(ScanProgress{Stage: "scan", Done: done, Total: len(regions), Region: r})
	})
	if opts.Verified && len(rr.Scanned) == 0 && len(rr.Failed) > 0 {
		// Identity check was skipped and everything failed: the credentials most likely just expired. Check once more so the UI prompts sign-in instead of a pile of region errors.
		if _, err := auth.CheckIdentity(ctx, prof); err != nil {
			return nil, &CredentialsError{Profile: profile, Err: err}
		}
	}
	if len(rr.Scanned) == 0 && len(rr.Failed) == 0 && len(rr.Denied) > 0 {
		// Every region was denied by the discovery APIs themselves: this is a missing permission, not an SCP on a few
		// regions, so name the actions instead of showing an empty list (Section 6).
		if opts.Verified {
			if _, err := auth.CheckIdentity(ctx, prof); err != nil {
				return nil, &CredentialsError{Profile: profile, Err: err}
			}
		}
		return nil, &UsageError{msg.Errorf("scan.denied", "profile", profile, "actions", strings.Join(rr.Denied, ", "))}
	}
	res := &ScanResult{Profile: profile, Regions: rr.Scanned, Skipped: rr.Skipped, Failed: rr.Failed,
		AllRegions: all, RegionNote: note, Found: rr.Found}
	st, _ := state.Load(env.StateDir)
	plan, err := discovery.Build(cfg, profile, res.Regions, res.Found, st.NameSeq, tunnel.PortFree)
	if err != nil {
		return nil, err
	}
	res.Plan = plan
	return res, nil
}

// Apply writes the scan result to the config. With selected nil it writes all new instances, otherwise only the selected instance IDs.
// It also records the regions of this profile that have tunnels in its regions, so later refreshes scan only those (4.3).
// It re-reads the config and rebuilds the plan under the shared state lock, since the config may have changed during the scan (4.9). Returns what was written and the new config.
func Apply(env *Env, cfgPath string, res *ScanResult, selected map[string]bool, opts config.Options) ([]byte, *config.Config, int, error) {
	var out []byte
	var newCfg *config.Config
	var n int
	err := WithStateLock(env.StateDir, func() error {
		data, err := os.ReadFile(cfgPath)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		cfg, err := config.Parse(data, opts)
		if err != nil {
			return err
		}
		st, _ := state.Load(env.StateDir)
		plan, err := discovery.Build(cfg, res.Profile, res.Regions, res.Found, st.NameSeq, tunnel.PortFree)
		if err != nil {
			return err
		}
		var add []config.NewTunnel
		for _, t := range plan.New() {
			if selected == nil || selected[t.Target] {
				add = append(add, t)
			}
		}
		if len(add) == 0 {
			return nil
		}
		// New tunnels and regions are assembled in memory together and written atomically in one go.
		next, err := config.AppendTunnels(data, res.Profile, add)
		if err != nil {
			return err
		}
		parsed, err := config.Parse(next, config.Options{})
		if err != nil {
			return err
		}
		var used []string
		for _, t := range parsed.Tunnels() {
			if t.Profile == res.Profile {
				used = append(used, t.Region)
			}
		}
		if next, _, err = config.MergeRegions(next, res.Profile, used); err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(cfgPath), 0o700); err != nil {
			return err
		}
		if err := atomicfile.WritePreserving(cfgPath, next, 0o600); err != nil {
			return err
		}
		out, n = next, len(add)
		if plan.NameSeq > st.NameSeq {
			st.NameSeq = plan.NameSeq
			st.Save(env.StateDir)
		}
		newCfg, err = config.Parse(out, opts)
		return err
	})
	return out, newCfg, n, err
}
