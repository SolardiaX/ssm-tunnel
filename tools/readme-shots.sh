#!/bin/bash
# Takes the README screenshots of the menu with made-up demo data (no AWS account involved), in English
# and Simplified Chinese. Needs a Debug build: (cd ui/macos && swift build). Writes docs/images/*.png.
# Only the menu's own window is captured, never the whole screen. SHOT_APPEARANCE=light|dark overrides the system one.
set -euo pipefail
ROOT=$(cd "$(dirname "$0")/.." && pwd)
WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT
mkdir -p "$WORK/home"

python3 -I - "$WORK/demo.json" <<'PY'
import json, sys, datetime
now = datetime.datetime.now(datetime.timezone.utc)
at = lambda h: (now + datetime.timedelta(hours=h, minutes=20)).strftime("%Y-%m-%dT%H:%M:%SZ")
def tid(p, r, i, port): return f"{p}/{r}/{i}:{port}"
def inst(**k): return dict({"gone": False, "state": "running", "registered": True, "pingStatus": "Online",
                            "agentVersion": "3.3.4793.0", "oldAgent": False, "platform": "Ubuntu 24.04"}, **k)
T = [
  # profile, region, instance, remote, name, local, state, active, extra
  ("dev", "us-east-1", "i-0123456789abcdef0", 22, "web-1", 23001, "connected", 2, {}),
  ("dev", "us-east-1", "i-0fedcba9876543210", 22, "db-1", 23002, "idle", 0, {"reason": "idle"}),
  ("dev", "eu-west-1", "i-0a1b2c3d4e5f60718", 3389, "win-jump", 23003, "connected", 1, {"rdpUser": "ssmt-dev", "rdpReady": True}),
  ("dev", "eu-west-1", "i-0b2c3d4e5f6071829", 22, "bastion", 23004, "disconnected", 0, {}),
  ("prod", "us-east-1", "i-0c3d4e5f607182930", 22, "api-1", 23005, "disconnected", 0, {}),
  ("prod", "us-east-1", "i-0d4e5f60718293a41", 22, "batch", 23006, "disconnected", 0, {"instance": inst(pingStatus="ConnectionLost")}),
]
tunnels, groups, infos = [], {}, {}
for p, r, i, rp, name, lp, st, act, extra in T:
    t = {"id": tid(p, r, i, rp), "name": name, "state": st, "active": act, "localPort": lp, "instance": inst()}
    t.update(extra)
    tunnels.append(t)
    groups.setdefault((p, r), []).append(t["id"])
    host = "127.0.0.1"
    if rp == 22:
        items = [{"key": "host", "value": host}, {"key": "port", "value": str(lp)}, {"key": "user", "value": "ec2-user"},
                 {"key": "identity_file", "value": "~/.ssh/ssm-tunnel/id_ed25519", "note": {"key": "info.note.identity_file"}},
                 {"key": "ssh_alias", "value": name, "note": {"key": "info.note.ssh_alias", "args": {"include": "Include ~/.ssh/ssm-tunnel/ssh_config"}}},
                 {"key": "host_key_alias", "value": i},
                 {"key": "ssh_command", "value": f"ssh -p {lp} -i ~/.ssh/ssm-tunnel/id_ed25519 -o HostKeyAlias={i} -o HashKnownHosts=no ec2-user@{host}"},
                 {"key": "scp_command", "value": f"scp -P {lp} -i ~/.ssh/ssm-tunnel/id_ed25519 -o HostKeyAlias={i} -o HashKnownHosts=no <local-file> ec2-user@{host}:<remote-path>"}]
        kind = "ssh"
    else:
        items = [{"key": "host", "value": host}, {"key": "port", "value": str(lp)}, {"key": "address", "value": f"{host}:{lp}"},
                 {"key": "rdp_user", "value": "ssmt-dev", "note": {"key": "info.note.rdp_user"}}]
        kind = "rdp"
    infos[t["id"]] = {"tunnel": name, "profile": p, "region": r, "target": i, "kind": kind, "items": items,
                      "rdpProvision": kind == "rdp"}
state = {
  "accounts": [
    {"profile": "dev", "kind": "sso", "allowed": True, "loggedIn": True, "accountId": "123456789012", "expiresAt": at(7), "inConfig": True},
    {"profile": "prod", "kind": "sso", "allowed": True, "loggedIn": True, "accountId": "210987654321", "expiresAt": at(3), "inConfig": True},
    {"profile": "sandbox", "kind": "process", "allowed": True, "loggedIn": False, "inConfig": False},
    {"profile": "legacy", "kind": "static", "allowed": False, "reason": {"key": "profile.reason.static_keys"}, "loggedIn": False, "inConfig": False},
  ],
  "tunnels": tunnels,
  "groups": [{"profile": p, "region": r, "tunnels": ids} for (p, r), ids in groups.items()],
  "sshKey": {"path": "~/.ssh/ssm-tunnel/id_ed25519", "fingerprint": "SHA256:Zm9yIGlsbHVzdHJhdGlvbiBvbmx5IDop", "publicKey": "ssh-ed25519 AAAA… ssmt@demo"},
  "config": {"path": "~/.config/ssm-tunnel/config.yaml"},
  "autoLogin": True, "plugin": "",
}
json.dump({"state": state, "selfCheck": {"plugin": "", "pluginVersion": "1.2.835.0", "testedVersion": "1.2.835.0"}, "infos": infos},
          open(sys.argv[1], "w"))
PY

BIN="$ROOT/ui/macos/.build/debug/SSMTunnel"
for lang in en zh-Hans; do
  suffix=$([[ $lang == en ]] && echo "" || echo ".zh-CN")
  for shot in "menu:" "connection-info:web-1/$( [[ $lang == en ]] && echo 'Connection Info' || echo '连接信息')"; do
    name=${shot%%:*} sub=${shot#*:}
    HOME="$WORK/home" SSMT_UI_LANG=$lang SSMT_UI_APPEARANCE="${SHOT_APPEARANCE:-}" SSMT_UI_DEMO="$WORK/demo.json" SSMT_UI_SELFTEST=@shot \
      SSMT_UI_SHOT_SUB="$sub" SSMT_UI_SHOT="$ROOT/docs/images/$name$suffix.png" \
      SSMT_PATH="$ROOT/build/SSM Tunnel.app/Contents/Helpers/ssmt" \
      perl -e 'alarm 60; exec @ARGV' "$BIN" >/dev/null
    echo "docs/images/$name$suffix.png"
  done
done
