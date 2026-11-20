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

// FileName is the name of the state file in the state directory.
const FileName = "state.json"

// State is the content of state.json. **It must never hold tokens, passwords or private keys** (4.1).
type State struct {
	// LoggedInProfiles are the profiles signed in last time; auto sign-in silently renews them.
	LoggedInProfiles []string `json:"logged_in_profiles,omitempty"`
	AutoLogin        bool     `json:"auto_login,omitempty"`

	// SSHKey is the fingerprint and creation time of the app-managed key (4.6).
	SSHKey *SSHKey `json:"ssh_key,omitempty"`

	// NameSeq is the high-water mark for auto-generated ssm-<N> names from instance discovery, so
	// deleted numbers are never reused (4.3).
	NameSeq int `json:"name_seq,omitempty"`

	// RDPConfirmed records RDP credential provisioning the user has confirmed, keyed by tunnel ID (4.11).
	// A change in account name or groups requires reconfirmation.
	RDPConfirmed map[string]RDPConfirmation `json:"rdp_confirmed,omitempty"`

	// AccessDenied remembers AccessDenied responses from each API. Keys are chosen by the caller, e.g.
	// "start-session/<tunnel-id>", "rdp/<profile>" (section 6, 4.5).
	AccessDenied map[string]time.Time `json:"access_denied,omitempty"`

	// Shown holds the various "show only once" flags (4.5).
	Shown map[string]time.Time `json:"shown,omitempty"`

	// Prefs are UI preferences (windows, menus); the core does not interpret them.
	Prefs map[string]string `json:"prefs,omitempty"`

	// CLIAWSFiles are the AWS config files given on the command line via AWS_CONFIG_FILE /
	// AWS_SHARED_CREDENTIALS_FILE.
	// The UI launched from Finder or a login item does not inherit the shell environment and reads the
	// default paths; recording them lets the UI self-check compare and warn on mismatch, since otherwise
	// the two sides would see different profiles. Nil when neither variable is set.
	CLIAWSFiles *AWSFiles `json:"cli_aws_files,omitempty"`
}

// AWSFiles is a set of AWS shared config file paths.
type AWSFiles struct {
	Config      string    `json:"config"`
	Credentials string    `json:"credentials"`
	SeenAt      time.Time `json:"seen_at"`
}

// SSHKey is metadata for the app-managed key.
type SSHKey struct {
	Fingerprint string    `json:"fingerprint"`
	CreatedAt   time.Time `json:"created_at"`
}

// RDPConfirmation is the content of one credential provisioning confirmation.
type RDPConfirmation struct {
	OSUser string   `json:"os_user"`
	Groups []string `json:"groups"`
}

// Load reads the state file. A missing file yields an empty state; a corrupt file **still yields a
// usable empty state** plus an error, which the caller logs before continuing: lost state only
// degrades to "show it again" and never breaks functionality.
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
		return &State{}, fmt.Errorf("state file corrupt, treating as empty: %w", err)
	}
	return &st, nil
}

// Save atomically writes the state file with mode 0600. Concurrent writers are last-write-wins (4.9).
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

// MarkShown records a "show only once" flag and reports whether this is the first time.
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

// RDPNeedsConfirm reports whether credential provisioning for this tunnel needs (re)confirmation.
func (st *State) RDPNeedsConfirm(tunnelID, osUser string, groups []string) bool {
	c, ok := st.RDPConfirmed[tunnelID]
	return !ok || c.OSUser != osUser || !sameSet(c.Groups, groups)
}

// ConfirmRDP records the user's confirmation.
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
