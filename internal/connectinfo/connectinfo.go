package connectinfo

import (
	"fmt"
	"strconv"
	"strings"

	"ssm-tunnel/internal/config"
	"ssm-tunnel/internal/msg"
	"ssm-tunnel/internal/sshconfig"
)

// Host is the address shown to users. Always 127.0.0.1, never localhost, to avoid resolution-order ambiguity (4.5).
const Host = "127.0.0.1"

// Item is one entry of the connection info; in the UI each entry is copied on click.
type Item struct {
	Key   string `json:"key"` // stable machine-readable key for --json and the UI (which labels it as "info.<key>")
	Label string `json:"-"`   // English label for the CLI
	Value string `json:"value"`
	Note  *msg.M `json:"note,omitempty"` // extra note, not copied
}

// Info is the connection info of a tunnel (4.10.1). **It never contains the RDP password.**
type Info struct {
	Tunnel  string `json:"tunnel"`
	Profile string `json:"profile"`
	Region  string `json:"region"`
	Target  string `json:"target"`
	Kind    string `json:"kind"` // "ssh", "rdp" or "tcp"
	// RDPProvision means the app manages a dedicated account on the instance (rdp.provision_account, 4.11), so the
	// UI offers deleting the ssmt-* accounts it created.
	RDPProvision bool    `json:"rdpProvision,omitempty"`
	Items        []Item  `json:"items"`
	Remark       *msg.M  `json:"remark,omitempty"`
	Warnings     []msg.M `json:"warnings,omitempty"`
}

const userPlaceholder = "<username>"

// Build builds the connection info of a tunnel. rdpUser is the account name actually used for account
// provisioning (the caller resolves identity-derived names first); pass "" when provisioning is off.
func Build(t *config.Tunnel, rdpUser string) *Info {
	info := &Info{Tunnel: t.Name, Profile: t.Profile, Region: t.Region, Target: t.Target}
	port := strconv.Itoa(t.LocalPort)
	switch {
	case t.SSH != nil:
		info.Kind = "ssh"
		buildSSH(info, t, port)
	case t.RemotePort == 3389 || t.RDP != nil:
		info.Kind = "rdp"
		info.RDPProvision = t.RDP != nil && t.RDP.ProvisionAccount
		info.Items = []Item{
			{Key: "host", Label: "Host", Value: Host},
			{Key: "port", Label: "Port", Value: port},
			{Key: "address", Label: "Address", Value: Host + ":" + port},
		}
		if t.RDP != nil && rdpUser != "" {
			info.Items = append(info.Items, Item{Key: "rdp_user", Label: "RDP user", Value: rdpUser,
				Note: msg.New("info.note.rdp_user").Ptr()})
		} else {
			info.Remark = msg.New("info.remark.own_accounts").Ptr()
		}
	default:
		info.Kind = "tcp"
		info.Items = []Item{
			{Key: "host", Label: "Host", Value: Host},
			{Key: "port", Label: "Port", Value: port},
			{Key: "address", Label: "Address", Value: Host + ":" + port},
			// The instance-side port: for a plain TCP tunnel it is not implied by the kind, unlike SSH (22) or RDP (3389).
			{Key: "remote_port", Label: "Remote port", Value: strconv.Itoa(t.RemotePort)},
		}
	}
	return info
}

func buildSSH(info *Info, t *config.Tunnel, port string) {
	user := t.SSH.OSUser
	if user == "" {
		user = userPlaceholder
		info.Warnings = append(info.Warnings, msg.New("info.no_os_user"))
	}
	key, keyOK, why := sshconfig.IdentityFile(t)

	opts := []string{}
	if keyOK {
		opts = append(opts, "-i", key)
	} else {
		info.Warnings = append(info.Warnings, msg.New(msg.KeyError, "error", why))
	}
	// HashKnownHosts=no is required: known_hosts cleanup relies on "entries written via the app are always plaintext" (4.6).
	opts = append(opts, "-o", "HostKeyAlias="+t.Target, "-o", "HashKnownHosts=no")
	o := strings.Join(opts, " ")
	dest := user + "@" + Host

	info.Items = []Item{
		{Key: "host", Label: "Host", Value: Host},
		{Key: "port", Label: "Port", Value: port},
		{Key: "user", Label: "User", Value: user},
	}
	if keyOK {
		info.Items = append(info.Items, Item{Key: "identity_file", Label: "Private key", Value: key,
			Note: msg.New("info.note.identity_file").Ptr()})
	}
	info.Items = append(info.Items,
		Item{Key: "ssh_alias", Label: "SSH alias", Value: t.Name, Note: msg.New("info.note.ssh_alias", "include", sshconfig.IncludeLine).Ptr()},
		Item{Key: "host_key_alias", Label: "HostKeyAlias", Value: t.Target},
		Item{Key: "ssh_command", Label: "SSH command", Value: fmt.Sprintf("ssh -p %s %s %s", port, o, dest)},
		Item{Key: "scp_command", Label: "scp command", Value: fmt.Sprintf("scp -P %s %s <local-file> %s:<remote-path>", port, o, dest)},
	)
}

// Text is the content of "Copy All".
func (info *Info) Text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s (%s · %s · %s)\n", info.Tunnel, info.Profile, info.Region, info.Target)
	width := 0
	for _, it := range info.Items {
		width = max(width, displayWidth(it.Label))
	}
	for _, it := range info.Items {
		fmt.Fprintf(&b, "%s%s  %s\n", it.Label, strings.Repeat(" ", width-displayWidth(it.Label)), it.Value)
	}
	if info.Remark != nil {
		b.WriteString(info.Remark.String() + "\n")
	}
	return b.String()
}

// displayWidth returns the terminal display width: CJK characters take two columns.
func displayWidth(s string) int {
	w := 0
	for _, r := range s {
		if r >= 0x1100 && (r <= 0x115f || (r >= 0x2e80 && r <= 0xa4cf) || (r >= 0xac00 && r <= 0xd7a3) ||
			(r >= 0xf900 && r <= 0xfaff) || (r >= 0xfe30 && r <= 0xfe4f) || (r >= 0xff00 && r <= 0xff60) ||
			(r >= 0xffe0 && r <= 0xffe6)) {
			w += 2
		} else {
			w++
		}
	}
	return w
}
