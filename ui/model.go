package main

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"
)

// Data structures matching docs/rpc-protocol.md. The UI only displays these and never
// receives credentials or RDP passwords (5.4). Text meant for people arrives as Msg (key + args) and is translated
// here; free-form fields (names, IDs) are data.

type Snapshot struct {
	Accounts  []Account      `json:"accounts"`
	Tunnels   []TunnelStatus `json:"tunnels"`
	Groups    []Group        `json:"groups"`
	SSHKey    *KeyInfo       `json:"sshKey"`
	Config    ConfigInfo     `json:"config"`
	AutoLogin bool           `json:"autoLogin"`
	Plugin    string         `json:"plugin"`
}

type Account struct {
	Profile   string `json:"profile"`
	Kind      string `json:"kind"`
	Allowed   bool   `json:"allowed"`
	Reason    *Msg   `json:"reason"`
	LoggedIn  bool   `json:"loggedIn"`
	AccountID string `json:"accountId"`
	ExpiresAt string `json:"expiresAt"`
	Expired   bool   `json:"expired"`
	InConfig  bool   `json:"inConfig"`
}

type TunnelStatus struct {
	ID          string        `json:"id"`
	Name        string        `json:"name"`
	State       string        `json:"state"`
	Active      int           `json:"active"`
	LocalPort   int           `json:"localPort"`
	RemotePort  int           `json:"remotePort"`
	Starting    bool          `json:"starting"`
	Reason      string        `json:"reason"`
	LastError   *Msg          `json:"lastError"`
	RDPUser     string        `json:"rdpUser"`
	RDPReady    bool          `json:"rdpReady"`
	Rev         uint64        `json:"rev"`
	LastKeyPush string        `json:"lastKeyPush"`
	Instance    *InstanceInfo `json:"instance"`
}

// Running reports whether the tunnel has a session or is getting one.
func (t TunnelStatus) Running() bool {
	return t.State == "connected" || t.State == "connecting" || t.State == "retrying"
}

type InstanceInfo struct {
	Gone         bool   `json:"gone"`
	State        string `json:"state"`
	Registered   *bool  `json:"registered"`
	PingStatus   string `json:"pingStatus"`
	AgentVersion string `json:"agentVersion"`
	OldAgent     bool   `json:"oldAgent"`
	Platform     string `json:"platform"`
}

type Group struct {
	Profile string   `json:"profile"`
	Region  string   `json:"region"`
	Tunnels []string `json:"tunnels"`
}

type KeyInfo struct {
	Path        string `json:"path"`
	Fingerprint string `json:"fingerprint"`
	PublicKey   string `json:"publicKey"`
}

type ConfigInfo struct {
	Path  string `json:"path"`
	Error *Msg   `json:"error"`
}

type SelfCheck struct {
	Plugin        string `json:"plugin"`
	PluginVersion string `json:"pluginVersion"`
	TestedVersion string `json:"testedVersion"`
	Warnings      []Msg  `json:"warnings"`
}

type StateResult struct {
	State     Snapshot  `json:"state"`
	SelfCheck SelfCheck `json:"selfCheck"`
}

// InfoItem is one copyable connection detail; its label is "info.<key>".
type InfoItem struct {
	Key   string `json:"key"`
	Value string `json:"value"`
	Note  *Msg   `json:"note"`
}

type ConnectInfo struct {
	Tunnel       string     `json:"tunnel"`
	Profile      string     `json:"profile"`
	Region       string     `json:"region"`
	Target       string     `json:"target"`
	Kind         string     `json:"kind"`
	RDPProvision bool       `json:"rdpProvision"`
	Items        []InfoItem `json:"items"`
	Remark       *Msg       `json:"remark"`
}

type NotifyEvent struct {
	Level   string                     `json:"level"`
	Tunnel  string                     `json:"tunnel"`
	Profile string                     `json:"profile"`
	Key     string                     `json:"key"`
	Args    map[string]json.RawMessage `json:"args"`
	Action  string                     `json:"action"`
}

func (e NotifyEvent) Msg() Msg { return Msg{Key: e.Key, Args: e.Args} }

type LoginPrompt struct {
	Profile  string `json:"profile"`
	URL      string `json:"url"`
	UserCode string `json:"userCode"`
}

// Msg is a message from the core: a stable key plus arguments (docs/rpc-protocol.md, "Messages"). The UI translates
// the key; unknown keys fall back to English, then to the key itself.
type Msg struct {
	Key  string                     `json:"key"`
	Args map[string]json.RawMessage `json:"args,omitempty"`
}

// Text is the translated message without the free-form detail.
func (m Msg) Text() string { return format(lookup("msg."+m.Key, m.Key), m.argStrings()) }

// Detail is the untranslated detail (an AWS SDK error...) the template does not already include.
func (m Msg) Detail() string {
	e := argString(m.Args["error"])
	if e == "" || strings.Contains(lookup("msg."+m.Key, m.Key), "{error}") {
		return ""
	}
	return e
}

// Full is text and detail on one line, for tooltips and alerts.
func (m Msg) Full() string {
	if d := m.Detail(); d != "" {
		return m.Text() + L("detail.separator") + d
	}
	return m.Text()
}

func (m Msg) argStrings() map[string]string {
	out := make(map[string]string, len(m.Args))
	for k, v := range m.Args {
		out[k] = argString(v)
	}
	return out
}

// argString renders one argument: a string, a number, a boolean, a list (joined with the language's separator) or a
// nested message (rendered in place).
func argString(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var n float64
	if json.Unmarshal(raw, &n) == nil {
		if n == float64(int64(n)) {
			return strconv.FormatInt(int64(n), 10)
		}
		return strconv.FormatFloat(n, 'f', -1, 64)
	}
	var b bool
	if json.Unmarshal(raw, &b) == nil {
		return strconv.FormatBool(b)
	}
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) == nil {
		parts := make([]string, len(list))
		for i, v := range list {
			parts[i] = argString(v)
		}
		return strings.Join(parts, L("list.separator"))
	}
	var m Msg
	if json.Unmarshal(raw, &m) == nil && m.Key != "" {
		return m.Full()
	}
	return ""
}

type HostKeyEntry struct {
	Line    int    `json:"line"`
	Host    string `json:"host"`
	KeyType string `json:"keyType"`
}

type HostKeyView struct {
	Path    string         `json:"path"`
	Entries []HostKeyEntry `json:"entries"`
	Hashed  int            `json:"hashed"`
	Skipped map[string]Msg `json:"skipped"`
	Backup  string         `json:"backup"`
}

type RemoveResult struct {
	Removed  []string `json:"removed"`
	HostKeys int      `json:"hostKeys"`
}

// DetailsView is the result of tunnel.details (the Details window). No credentials or passwords.
type DetailsView struct {
	Tunnel             TunnelStatus    `json:"tunnel"`
	Kind               string          `json:"kind"`
	Profile            string          `json:"profile"`
	Region             string          `json:"region"`
	AccountID          string          `json:"accountId"`
	Target             string          `json:"target"`
	RemotePort         int             `json:"remotePort"`
	OSUser             string          `json:"osUser"`
	IdleTimeoutSeconds int             `json:"idleTimeoutSeconds"`
	Instance           *InstanceInfo   `json:"instance"`
	Detail             *InstanceDetail `json:"detail"`
	CheckedAt          string          `json:"checkedAt"`
}

type InstanceDetail struct {
	Name               string `json:"name"`
	InstanceType       string `json:"instanceType"`
	Architecture       string `json:"architecture"`
	PlatformDetails    string `json:"platformDetails"`
	PrivateIP          string `json:"privateIp"`
	PublicIP           string `json:"publicIp"`
	AvailabilityZone   string `json:"availabilityZone"`
	LaunchTime         string `json:"launchTime"`
	IAMInstanceProfile string `json:"iamInstanceProfile"`
	LastPing           string `json:"lastPing"`
}

type scanProgress struct {
	Profile string `json:"profile"`
	Stage   string `json:"stage"`
	Done    int    `json:"done"`
	Total   int    `json:"total"`
	Region  string `json:"region"`
}

// ScanView is the result of discovery.scan (4.3).
type ScanView struct {
	ScanID      string         `json:"scanId"`
	Profile     string         `json:"profile"`
	Regions     []string       `json:"regions"`
	AllRegions  bool           `json:"allRegions"`
	Skipped     []string       `json:"skipped"`
	RegionNote  *Msg           `json:"regionNote"`
	NewRegions  []string       `json:"newRegions"`
	Failed      map[string]Msg `json:"failed"`
	Candidates  []Candidate    `json:"candidates"`
	GoneTunnels []GoneTunnel   `json:"goneTunnels"`
}

// GoneTunnel is a tunnel whose instance no longer exists, from a scan; the window offers to remove it.
type GoneTunnel struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Target    string `json:"target"`
	Region    string `json:"region"`
	LocalPort int    `json:"localPort"`
}

type Candidate struct {
	InstanceID string `json:"instanceId"`
	Region     string `json:"region"`
	Label      string `json:"label"`
	Platform   string `json:"platform"`
	PingStatus string `json:"pingStatus"`
	Name       string `json:"name"`
	RemotePort int    `json:"remotePort"`
	OSUser     string `json:"osUser"`
	LocalPort  int    `json:"localPort"`
	Writable   bool   `json:"writable"`
	Existing   string `json:"existing"`
	Notes      []Msg  `json:"notes"`
}

func sortedMsgKeys(m map[string]Msg) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
