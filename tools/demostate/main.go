// Command demostate writes the made-up state that tools/readme-shots.sh feeds the Debug build (SSMT_UI_DEMO) for
// README screenshots: fake profiles, account IDs and instance IDs, no AWS involved.
//
// Usage: go run ./tools/demostate <out.json>
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"time"
)

type obj = map[string]any

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: demostate <out.json>")
		os.Exit(2)
	}
	b, err := json.Marshal(demo(time.Now().UTC()))
	if err == nil {
		err = os.WriteFile(os.Args[1], b, 0o644)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "demostate:", err)
		os.Exit(1)
	}
}

func instance(extra obj) obj {
	o := obj{"gone": false, "state": "running", "registered": true, "pingStatus": "Online",
		"agentVersion": "3.3.4793.0", "oldAgent": false, "platform": "Ubuntu 24.04"}
	for k, v := range extra {
		o[k] = v
	}
	return o
}

type tunnel struct {
	profile, region, instance string
	remote                    int
	name                      string
	local                     int
	state                     string
	active                    int
	extra                     obj
}

var tunnels = []tunnel{
	{"dev", "us-east-1", "i-0123456789abcdef0", 22, "web-1", 23001, "connected", 2, nil},
	{"dev", "us-east-1", "i-0fedcba9876543210", 22, "db-1", 23002, "idle", 0, obj{"reason": "idle"}},
	{"dev", "eu-west-1", "i-0a1b2c3d4e5f60718", 3389, "win-jump", 23003, "connected", 1, obj{"rdpUser": "ssmt-dev", "rdpReady": true}},
	{"dev", "eu-west-1", "i-0b2c3d4e5f6071829", 22, "bastion", 23004, "disconnected", 0, nil},
	{"prod", "us-east-1", "i-0c3d4e5f607182930", 22, "api-1", 23005, "disconnected", 0, nil},
	{"prod", "us-east-1", "i-0d4e5f60718293a41", 22, "batch", 23006, "disconnected", 0, obj{"instance": instance(obj{"pingStatus": "ConnectionLost"})}},
}

func demo(now time.Time) obj {
	at := func(h int) string {
		return now.Add(time.Duration(h)*time.Hour + 20*time.Minute).Format("2006-01-02T15:04:05Z")
	}
	const host = "127.0.0.1"
	var ts []obj
	var groups []obj
	groupIdx := map[string]int{}
	infos := obj{}
	for _, t := range tunnels {
		id := fmt.Sprintf("%s/%s/%s:%d", t.profile, t.region, t.instance, t.remote)
		s := obj{"id": id, "name": t.name, "state": t.state, "active": t.active, "localPort": t.local, "remotePort": t.remote, "instance": instance(nil)}
		for k, v := range t.extra {
			s[k] = v
		}
		ts = append(ts, s)
		g := t.profile + "/" + t.region
		if i, ok := groupIdx[g]; ok {
			groups[i]["tunnels"] = append(groups[i]["tunnels"].([]string), id)
		} else {
			groupIdx[g] = len(groups)
			groups = append(groups, obj{"profile": t.profile, "region": t.region, "tunnels": []string{id}})
		}
		port := fmt.Sprint(t.local)
		var items []obj
		kind := "ssh"
		if t.remote == 22 {
			key := "~/.ssh/ssm-tunnel/id_ed25519"
			opts := fmt.Sprintf("-i %s -o HostKeyAlias=%s -o HashKnownHosts=no", key, t.instance)
			items = []obj{{"key": "host", "value": host}, {"key": "port", "value": port}, {"key": "user", "value": "ec2-user"},
				{"key": "identity_file", "value": key, "note": obj{"key": "info.note.identity_file"}},
				{"key": "ssh_alias", "value": t.name, "note": obj{"key": "info.note.ssh_alias", "args": obj{"include": "Include ~/.ssh/ssm-tunnel/ssh_config"}}},
				{"key": "host_key_alias", "value": t.instance},
				{"key": "ssh_command", "value": fmt.Sprintf("ssh -p %s %s ec2-user@%s", port, opts, host)},
				{"key": "scp_command", "value": fmt.Sprintf("scp -P %s %s <local-file> ec2-user@%s:<remote-path>", port, opts, host)}}
		} else {
			kind = "rdp"
			items = []obj{{"key": "host", "value": host}, {"key": "port", "value": port}, {"key": "address", "value": host + ":" + port},
				{"key": "rdp_user", "value": "ssmt-dev", "note": obj{"key": "info.note.rdp_user"}}}
		}
		infos[id] = obj{"tunnel": t.name, "profile": t.profile, "region": t.region, "target": t.instance, "kind": kind,
			"items": items, "rdpProvision": kind == "rdp"}
	}
	state := obj{
		"accounts": []obj{
			{"profile": "dev", "kind": "sso", "allowed": true, "loggedIn": true, "accountId": "123456789012", "expiresAt": at(7), "inConfig": true},
			{"profile": "prod", "kind": "sso", "allowed": true, "loggedIn": true, "accountId": "210987654321", "expiresAt": at(3), "inConfig": true},
			{"profile": "sandbox", "kind": "process", "allowed": true, "loggedIn": false, "inConfig": false},
			{"profile": "legacy", "kind": "static", "allowed": false, "reason": obj{"key": "profile.reason.static_keys"}, "loggedIn": false, "inConfig": false},
		},
		"tunnels": ts,
		"groups":  groups,
		"sshKey": obj{"path": "~/.ssh/ssm-tunnel/id_ed25519", "fingerprint": "SHA256:Zm9yIGlsbHVzdHJhdGlvbiBvbmx5IDop",
			"publicKey": "ssh-ed25519 AAAA… ssmt@demo"},
		"config":    obj{"path": "~/.config/ssm-tunnel/config.yaml"},
		"autoLogin": true, "plugin": "",
	}
	return obj{"state": state, "selfCheck": obj{"plugin": "", "pluginVersion": "1.2.835.0", "testedVersion": "1.2.835.0"}, "infos": infos}
}
