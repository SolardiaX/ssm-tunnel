<div align="center">

<img src="docs/images/icon.png" width="96" alt="SSM Tunnel icon">

# SSM Tunnel

**Fixed local ports for AWS Systems Manager port forwarding, from your menu bar.**

Connect `ssh`, VS Code, Termius, Royal TSX or `mstsc` to `127.0.0.1:<port>` and reach EC2 instances with no
key pairs, public IPs or inbound ports.

English | [简体中文](README.zh-CN.md)

[![CI](https://img.shields.io/badge/CI-GitHub_Actions-2088FF?logo=githubactions&logoColor=white)](.github/workflows/ci.yml)
![Go](https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white)
![macOS](https://img.shields.io/badge/macOS-13%2B-000000?logo=apple&logoColor=white)
![Languages](https://img.shields.io/badge/UI-English%20%7C%20%E7%AE%80%E4%BD%93%E4%B8%AD%E6%96%87-555)

<img src="docs/images/menu.png" width="500" alt="The SSM Tunnel menu">

</div>

## Why

SSM Session Manager can forward a port without opening the instance to the network, but the stock workflow is a
long `aws ssm start-session` command per instance, a different random port each time, and a separate step to get a
key onto the box. SSM Tunnel keeps a tunnel per instance on a port that never changes, pushes your SSH public key
through EC2 Instance Connect on each connection, and closes idle tunnels by itself.

## Features

- **Stable addresses.** Each tunnel listens on `127.0.0.1` and `[::1]` at a fixed port, so saved connections in
  your tools keep working. Tunnels start on demand from the menu or the CLI.
- **No key management on instances.** For SSH tunnels the app pushes a public key with EC2 Instance Connect just
  before each connection; nothing is stored on the instance.
- **Instance discovery.** Scan an account (all enabled regions or the ones you list), pick instances, and the app
  appends tunnels to `config.yaml` without touching existing entries.
- **Grouped by account.** The menu shows each AWS profile with its sign-in state and time left, and its tunnels
  with live status: connections, idle disconnect, offline or missing instances, missing permissions.
- **Sign-in built on your AWS CLI setup.** Profiles come from `~/.aws/config` (SSO, `credential_process`, assume
  role with MFA). The app stores no credentials.
- **Copy-ready connection info.** Host, port, user, key path, a generated `ssh_config` snippet for `ssh <alias>`,
  and full `ssh` / `scp` commands.
- **Windows RDP, optionally.** Opt-in per tunnel: the app creates a dedicated local account with a fresh password for
  each connection and scrambles it on disconnect.
- **Resilient.** Retries with backoff, recovers after sleep and network changes, and cleans up sessions left behind
  by a crash.
- **English and Simplified Chinese.** Follows the system language; switch any time in Settings.

<details>
<summary>Connection info submenu</summary>

<img src="docs/images/connection-info.png" width="380" alt="Connection info submenu">

</details>

## How it works

```
 ssh / VS Code / RDP client
          │  127.0.0.1:23001
          ▼
 ┌──────────────────────┐   JSON-RPC over stdio   ┌───────────────────────┐
 │ ssmt (core, Go)      │◀───────────────────────▶│ SSM Tunnel.app (Swift)│
 │ listener · relay     │                         │ menu bar UI           │
 └──────────┬───────────┘                         └───────────────────────┘
            │ session-manager-plugin
            ▼
   AWS Systems Manager ──▶ EC2 instance (SSM Agent)
```

The core (`ssmt`) does all the work and is also a complete CLI. The menu bar app is a thin native client: it starts
the core as a child process and talks to it over a pipe; it opens no sockets and never sees credentials. See the
[design document](docs/ssm-tunnel-design.md) and the [protocol](docs/rpc-protocol.md).

## Requirements

- macOS 13 or later for the app. The CLI also builds for Linux and Windows.
- AWS CLI v2, for SSO sign-in.
- Instances with SSM Agent and the `AmazonSSMManagedInstanceCore` policy, reachable from SSM (NAT or VPC endpoints).
  SSH tunnels also need `ec2-instance-connect` on the instance (preinstalled on Amazon Linux and Ubuntu AMIs).
- IAM permissions for `ssm:StartSession`, `ssm:TerminateSession`, `ec2-instance-connect:SendSSHPublicKey`, and for
  discovery `ec2:DescribeInstances`, `ssm:DescribeInstanceInformation`, `ec2:DescribeRegions`. A ready-to-use policy
  is in [section 6 of the design document](docs/ssm-tunnel-design.md#6-prerequisites).

`session-manager-plugin` is bundled with the app; the CLI uses the one on your `PATH`.

## Install

There are no binary releases yet. Build from source (needs Go and Xcode):

```sh
git clone <repository URL> ssm-tunnel && cd ssm-tunnel
make macos-app            # build/SSM Tunnel.app
open "build/SSM Tunnel.app"
```

`make build` builds just the CLI into `build/ssmt`.

## Quick start

1. Make sure `aws sts get-caller-identity --profile <profile>` works.
2. Open SSM Tunnel, choose your profile in the menu, then **Sign In…** and **Refresh Instances**.
3. Select instances in the discovery window and click **Add**. Tunnels appear under the profile.
4. Click a tunnel ▸ **Connect** (or hold ⌥ and click the row), then point your tool at the address in
   **Connection Info**.
5. For `ssh <alias>`, add `Include ~/.ssh/ssm-tunnel/ssh_config` at the top of `~/.ssh/config`
   (SSH ▸ Copy Include Line).

From the command line:

```sh
ssmt login dev
ssmt scan dev --apply          # discover instances and write the config
ssmt up web-1                  # run a tunnel in the foreground; Ctrl-C to stop
ssh -p 23001 ec2-user@127.0.0.1
```

## Configuration

`~/.config/ssm-tunnel/config.yaml` (created by discovery; edit it by hand any time, it reloads automatically):

```yaml
defaults:
  port_base: 23000     # first port for new tunnels
  idle_timeout: 30s    # disconnect after this long without a client; 0 = never
profiles:
  - profile: dev       # a profile in ~/.aws/config; no credentials here
    regions: [us-east-1, eu-west-1]
    tunnels:
      - name: web-1
        region: us-east-1
        target: i-0123456789abcdef0
        remote_port: 22
        local_port: 23001
        ssh:
          os_user: ec2-user
```

All options are described in [section 4.1 of the design document](docs/ssm-tunnel-design.md#41-configuration-file).

## CLI

```
ssmt login [<profile>] / logout <profile>     sign in or out; without arguments, list profiles
ssmt ls [--json]                              list tunnels and their state
ssmt scan <profile> [--apply]                 discover instances; --apply writes the config
ssmt up <name> [--no-idle-timeout] [--force]  run a tunnel in the foreground
ssmt info <name> [--json]                     connection info (never includes RDP passwords)
ssmt key show|rotate                          the app-managed SSH key
ssmt hostkey forget <name>|--all|--stale      remove host keys from known_hosts
ssmt rdp forget <name>                        delete ssmt-* accounts the app created on an instance
ssmt config path|check|reload                 the config file
ssmt doctor                                   read-only self-check
ssmt version [--json]                         version, commit and protocol (also --version)
ssmt serve --stdio                            JSON-RPC service used by the app
```

## Security

- No credentials are stored or sent over the UI pipe; RDP passwords stay in the core's memory and go straight to the
  clipboard, which is cleared after 60 seconds.
- Listeners bind to loopback only, and a port already taken by another process is refused rather than shared.
- Anything that changes an instance (RDP account provisioning or deletion) asks for confirmation.
- Logs stay on your Mac and are redacted. **Copy Diagnostics** in About gives versions and paths without account or
  instance IDs.

See [section 7 of the design document](docs/ssm-tunnel-design.md#7-security-baseline-mandatory-even-for-the-mvp).

## Development

```sh
make build lint test     # gofmt + go vet, go test -race ./...
make test-linux          # tests in a Linux container (needs Docker)
make macos-app           # the app bundle
```

Repository layout: `cmd/ssmt` and `internal/` (core and CLI), `ui/macos` (Swift app), `ui/windows` (planned),
`docs` (design, protocol, [UI mockup](docs/ssm-tunnel-mockup.html)), `tools` (verification scripts).
Contributor conventions, including how to add UI strings, are in [CLAUDE.md](CLAUDE.md) and
[ui/macos/README.md](ui/macos/README.md).

## Status

macOS and the CLI are tested end to end against real AWS accounts over SSH. Linux runs the full unit test suite;
Windows is cross-compiled and vetted, with a native UI planned. RDP credential provisioning still needs testing on a
real Windows instance. Open items are tracked in [section 10 of the design document](docs/ssm-tunnel-design.md#10-open-questions-and-pending-decisions).

## License

[Apache License 2.0](LICENSE). See [NOTICE](NOTICE).

All Go dependencies use permissive licenses (Apache-2.0, BSD-3-Clause, MIT); none is copyleft. The app bundles
`session-manager-plugin` from AWS as a separate program, under its own terms (its LICENSE and NOTICE). All license
texts ship inside the app (About ▸ Third-Party Licenses); `tools/gennotices` generates the list for the Go modules.
