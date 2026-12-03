English | [简体中文](ssm-tunnel-design.zh-CN.md)

# SSM Tunnel Design Document

> Status: Draft v6.7 · Date: 2026-12-02
> Changes in v6.7: operation hints under the menu bar icon answer what the user just did, and replace the system notification for a connect the user just started; background events stay system notifications, with hints as the fallback when notifications are unavailable, on every platform (4.4).
> Changes in v6.6: tunnels whose instance no longer exists can be removed explicitly, from the menu, the scan window or `ssmt config prune`, taking their known_hosts entries with them; scans keep `pending` and `stopping` instances so they are never taken for gone (4.3, 4.4, 4.6, 5.5).
> Changes in v6.5: a failed "Start and Connect" ends with its own reason `start_failed` and a message per cause (no capacity, vCPU quota, KMS key) instead of "agent offline" (4.5); stopped instances can be added from a scan even though SSM has no record of them; the platform comes from EC2 and the login user from the AMI name (`ec2:DescribeImages`, optional) (4.3, Section 6).
> Changes in v6.4: `ssmt up` is renamed `ssmt connect`; new `ssmt start` / `ssmt stop` and a "Stop Instance…" menu item start and stop the instance behind a tunnel, confirmed every time (`ec2:StopInstances`, optional) (4.4, 4.5, 5.5, Section 6).
> Changes in v6.3: connecting to a stopped instance offers "Start and Connect" (`ec2:StartInstances`, confirmed every time) and waits for its SSM Agent (4.4, 4.5); missing permissions get their own messages instead of an empty list or a misleading "No access" (4.3, 4.5, Section 6); Section 6 lists which permission each feature needs and what happens without it.
> Changes in v6.2: when the config has no `regions`, scan every enabled region in the account (requires `ec2:DescribeRegions`), silently skip regions blocked by SCPs, record regions that have instances into `regions` on write, and offer "Scan All Regions" (4.3, Section 6); every usable profile can refresh its instance list, and invalid credentials prompt the user to sign in first (4.4); credentials come only from `~/.aws/` (4.2).
> Changes in v6.1: instance discovery deduplicates by instance ID across the whole config (4.3); clarified the meaning of `hostkey forget --stale` and added `--all`, with no option to wipe every `i-*` entry (4.6, 5.5); no instance-ID alias when one instance has several SSH tunnels (4.10.2); measured dual-stack bind behavior on macOS and Windows' `SO_EXCLUSIVEADDRUSE` (4.5, Section 10).
> Changes in v6: added the "core lifetime follows the UI" principle, and on that basis removed two subsystems: the standalone daemon and the local socket; rewrote session management in 4.5 (orphan ownership criteria, session IDs that change, termination reason enum, error classification); added 4.12 sleep/wake and network changes and 4.13 layered probes; filled in half-close semantics for relay forwarding, errno classification for dual-stack bind, and atomicity of the idle check.
> Changes in v5 (after a review round): `::1` bind failures are handled by cause (`EADDRINUSE` must not fall back); lock granularity split into manager lock / no global lock / shared-state lock, fixing the contradiction between the "single-instance lock" and multiple `ssmt up` processes; documented that `idle_timeout: 0` does not prevent the server-side idle timeout; copied commands now include `HashKnownHosts=no`; forwarding failures set the error state instead of silently closing the connection; ports are bound directly to avoid TOCTOU; `ssmt key forget` renamed to `ssmt hostkey forget`; truncated RDP account names get a collision-avoiding hash; dropped the scheduled credential-expiry reminder.
> Changes in v4: the plugin-related open items in Section 10 were verified by testing (see 4.5); corrected the IAM policy in Section 6 (checked with the IAM policy simulator and AWS documentation); added the CLI command set and a known_hosts cleanup entry point (using the default `~/.ssh/known_hosts`); listen addresses now cover both IPv4 and IPv6; added details on rollback after connection failure, the idle-timer race, and naming rules for instance discovery.
> Changes in v3: the architecture became "a single core (Go, also the `ssmt` CLI) + a native UI per platform", with UI and core communicating over a pipe; `session-manager-plugin` is bundled with the app; added client tool support (connection info, SSH config snippet) and the rollout order.
> Changes in v2: added the user workflow, accounts and credentials, instance discovery, SSH public key push, and config watching; tunnels now listen on local ports in the app itself (relay); technology choice changed to SDK + plugin.

## 1. Background

- Creating or importing a **static key pair** on EC2 is flagged as high risk by security checks, for four reasons: static private keys have no MFA, key files are easily lost or leaked, they cannot be managed centrally, and there is no audit trail.
- The recommended alternative is **SSM Session Manager**: no key pair, no need to open port 22 or 3389, and the instance needs no public IP; authentication goes through IAM, and CloudTrail records an audit log.
- The team is used to traditional SSH tools (Royal TSX, Termius, etc.) and Microsoft Remote Desktop for connecting to EC2, and none of these support SSM natively.
- Once instances have no key pair, SSH login has to use **EC2 Instance Connect** to push a temporary public key (valid for 60 seconds). Doing this by hand is tedious.

**Goal**: build a local tool that maps SSM port forwarding to fixed ports on `127.0.0.1` and pushes the SSH public key automatically when needed, so existing tools work by connecting to a fixed address. It ships as a CLI (`ssmt`, all platforms) plus tray UIs for macOS and Windows (see Sections 5 and 11).

## 2. Design Principles

The app does one thing: **a local SSM tunnel**, plus the minimum of supporting features needed to make the tunnel usable.

- The app is responsible for: **signing in to AWS credentials, discovering instances, maintaining the tunnel list, opening and closing tunnels when the user clicks, and pushing the public key on SSH connections**.
- **Which tool to open, and how, is entirely up to the user.** The user just saves a `127.0.0.1:port` bookmark in their own tool.
- The app does not open tools for the user, does not generate `.rdp` files, and does not run user-defined commands. Those features are where most of the complexity and security risk would come from (see Section 8).
- **All logic lives in a single core; the UI is only a shell.** Each platform builds its tray and windows with its own native technology, and the core is written once (see Section 5).
- **The core's lifetime follows the UI**: when the UI quits, crashes, or is force-killed, the core exits with it and closes all tunnels. **No standalone background daemon, no system service registration, no local socket listener.** To keep tunnels running in the background long-term, run `ssmt connect` in a terminal. This principle removes four whole subsystems: daemonization; service registration and exit-code semantics; local socket permissions and stale-socket cleanup; and "duplicating core decision logic in the client when the CLI is unavailable".
- So that CLIs and IDEs can use tunnels directly, the app generates an SSH config snippet that **contains only data, no executable directives**, and the user decides whether to `Include` it (see 4.10).
- When a session ends, it ends: after an idle disconnect or a server-side disconnect, the app **does not re-establish the session automatically**; clients fail to connect immediately, and the user reconnects from the menu. This matches the behavior of `aws ssm start-session` and `aws sso login`.
- **The only external process the core starts** is `session-manager-plugin` (plus `aws sso login` only when the fallback `SSMT_SSO_LOGIN=aws-cli` is set, and the browser opener `open` / `xdg-open` for `ssmt login`); the only child process the UI starts is the core itself. Processes are always started with an argument array, **never through a shell**.
- **The app does not touch existing identities on the instance**: it does not join a domain, and does not modify `Administrator`, any domain account, or any pre-existing account. The only exception is Windows RDP credential provisioning, which the user enables explicitly, tunnel by tunnel, in the config; it only manages one local account dedicated to the app (see 4.11).
- The app **stores no credentials**. For SSH, the app only generates and manages its own dedicated key and **never reads the user's other private keys**; once generated, it never reads that private key again either — pushes use only the public key.

## 3. User Workflow

| Step | User action | App behavior | Section |
|---|---|---|---|
| 1 | Run the app | Self-check that `session-manager-plugin` exists and its version is recent enough; load the config; acquire the single-instance lock. If automatic sign-in was chosen last time, check whether the credentials are valid | 4.9 |
| 2 | Choose a profile in the menu and sign in | List the allowed profiles in `~/.aws/config` (SSO, `credential_process`, AssumeRole); start sign-in according to type; remember the choice | 4.2 |
| 3 | First sign-in (or click "Refresh Instances") | Scan the profile's instances (every enabled region in the account when the config has no `regions`), assign local ports starting at `port_base` (default 23000), and write them to the config after the user confirms | 4.3 |
| 4 | Click an instance to connect or disconnect | Start an SSM session and listen on `127.0.0.1:port`. Push the public key automatically when an SSH client connects; for a Windows tunnel with credential provisioning enabled, generate and show the RDP password at this point | 4.5, 4.6, 4.11 |
| 5 | Connect to `127.0.0.1:port` in your own tool | Forward traffic and count connections; disconnect automatically after a period with no connections | 4.7 |
| 6 | "Edit Config", edit by hand, and save | Detect the config file change, reload automatically, notify what changed, and update affected tunnels | 4.8 |
| 7 | Quit | Close all tunnels and end all child processes | 4.5 |

## 4. Functional Design

### 4.1 Configuration File

The config file is the single source of configuration; there is no graphical config UI. The app writes to the config only when the user confirms scan results (4.3).

| Platform | Config file | State file | Logs |
|---|---|---|---|
| macOS | `~/.config/ssm-tunnel/config.yaml` | `~/Library/Application Support/ssm-tunnel/state.json` | `~/Library/Logs/ssm-tunnel/` |
| Linux | `$XDG_CONFIG_HOME/ssm-tunnel/config.yaml`, default `~/.config/...` | `~/.local/state/ssm-tunnel/state.json` | `~/.local/state/ssm-tunnel/logs/` |
| Windows | `%APPDATA%\ssm-tunnel\config.yaml` | `%LOCALAPPDATA%\ssm-tunnel\state.json` | `%LOCALAPPDATA%\ssm-tunnel\logs\` |

- The environment variable `SSM_TUNNEL_CONFIG` overrides the config file path.
- Go's `os.UserConfigDir()` returns `~/Library/Application Support` on macOS, so the code must explicitly use `~/.config` for the config file path.
- The **state file** holds only runtime state and **never any token, password, or private key**; file mode 0600. Its contents:
  - which profiles were signed in last time, whether automatic sign-in is on, window and menu preferences;
  - the fingerprint and creation time of the app-managed SSH key (see 4.6);
  - the **sequence high-water mark** used for naming in instance discovery (see 4.3; "never reuse deleted numbers" depends on it);
  - tunnels for which RDP credential provisioning has already been confirmed (see 4.11);
  - remembered `AccessDenied` results for various APIs, e.g. an account not authorized for credential provisioning (see Section 6);
  - various "show only once" flags, e.g. the outdated-agent notice (see 4.5).
  - Losing this file does not break anything; it only degrades to "show the notice once more" and "infer sequence numbers from the config again".

**SSH-related persistent files** all live under `~/.ssh/ssm-tunnel/` (`%USERPROFILE%\.ssh\ssm-tunnel\` on Windows). They go under `~/.ssh` because SSH tools and users expect to find keys there, and backups and permission management stay consistent with other SSH files:

| File | Mode | Description |
|---|---|---|
| The directory itself | 0700 | On Windows, an ACL allows only the current user |
| `id_ed25519` | 0600 | The app-managed private key (see 4.6) |
| `id_ed25519.pub` | 0644 | The matching public key, used for pushes |
| `ssh_config` | 0600 | The SSH config snippet generated by the app, data only (see 4.10) |

Any SSH-related persistent files added later also go in this directory. **Host key records are the exception**: they use the system default `~/.ssh/known_hosts`, not a separate file (see 4.6).

```yaml
defaults:
  port_base: 23000          # starting point for auto-assigned local ports; can be changed
  idle_timeout: 30s         # how long after the last client disconnects to close automatically; 0 means the app never closes it
                            # note: 0 does not prevent the server-side idle timeout (20 minutes by default), see 4.7
  startup_grace: 120s       # grace period after the tunnel is up, waiting for the first connection
  idle_session_window: 60s  # if there were no connections during this window before the session ended, treat it as a server-side idle timeout (see 4.5)
  generate_ssh_config: true # generate ~/.ssh/ssm-tunnel/ssh_config for Include (see 4.10.2)
  notify_on_idle: false     # whether to notify on idle disconnect
  ssh:
    # public_key: ~/.ssh/my_key.pub   # if omitted, use the app-managed key (~/.ssh/ssm-tunnel/id_ed25519.pub);
    #                                 # if set, use your own key; the app does not rotate it
    key_rotation: 0         # how often to rotate the app-managed key automatically, e.g. 30d; 0 means never (default)
  rdp:                      # defaults for RDP credential provisioning (see 4.11); this does not turn the feature on, that switch is per tunnel
    # os_user: ssmt-devuser # if omitted, derived from the AWS caller identity, e.g. ssmt-<SSO user name>
    group: Remote Desktop Users    # local group the new account joins; can be a list for several groups
    scramble_on_disconnect: true   # on disconnect, change the password to a random value and discard it

profiles:
  - profile: global         # profile name in ~/.aws/config; no credentials here
    regions: [ap-northeast-1, us-west-2]      # regions scanned during instance discovery; if omitted, the profile's default region
    tunnels:
      - name: docker-test   # display only; can be changed
        region: ap-northeast-1
        target: i-0a1b2c3d4e5f67890           # instance ID only
        remote_port: 22
        local_port: 23001
        ssh:                # SSH tunnels only; the public key is pushed only when this is set
          os_user: ubuntu
          # public_key: ...  per-tunnel override of defaults.ssh.public_key
      - name: win-jump
        region: ap-northeast-1
        target: i-05c3e9a7b1d2f4e68
        remote_port: 3389
        local_port: 23002
        idle_timeout: 5m    # can be set per tunnel
        rdp:                # without this block the instance is never touched (default)
          provision_account: true     # the only switch: create/reset the dedicated account's password when the tunnel opens (see 4.11)
          # os_user: ssmt-win-jump    # overrides defaults.rdp.os_user
          # group: [Remote Desktop Users, Administrators]
          # scramble_on_disconnect: false
```

**Validation on load:**
- `profile` must exist in `~/.aws/config` and be an allowed type (see 4.2). Names may contain only `[A-Za-z0-9._-]`.
- `target` must match `^i-[0-9a-f]{8,17}$`; `region` must match `^[a-z]{2}(-[a-z]+)+-\d$`.
- `name` may contain only `[A-Za-z0-9._-]` (no spaces), at most 32 characters, and **must be unique across the whole config**, because it becomes a Host alias in the SSH config snippet (see 4.10). It must not start with `i-`, to avoid confusion with instance IDs.
- `local_port` must not repeat anywhere in the config, must be at least 1024, and **must not be 3389** (see 7.1).
- `ssh.os_user` must match `^[a-z_][a-z0-9_-]{0,31}$`; `rdp.os_user` must match `^ssmt-[a-z0-9._-]{1,15}$` and must not end with `.`.
- **The `ssmt-` prefix is mandatory**, and the total length is at most 20 characters (the Windows local user name limit). The mandatory prefix is the guardrail that makes rule 4 of Section 7, "never touch existing accounts", actually hold: no matter how the config is written, it cannot point at `Administrator` or a domain account.
- `defaults.rdp.*` and a tunnel's `rdp.*` use the same key names, and tunnel-level values override the defaults. But **`provision_account` may only appear on a tunnel**; `defaults` does not accept this key — the feature must be enabled explicitly instance by instance, never all at once.
- `rdp.group` may be a string or a list of strings; each item must match `^[A-Za-z][A-Za-z0-9 _-]{0,63}$`. **The group must already exist**; the app does not create groups.
- **The `rdp` block is allowed only on Windows tunnels**: `remote_port` must be 3389, or the `PlatformName` obtained during instance discovery must be Windows. On a Linux tunnel it is a config error, otherwise that PowerShell would just fail mysteriously on Linux.
- **`defaults.ssh.*` and a tunnel's `ssh.*` use the same key names**, and tunnel-level values override the defaults. Currently there are `public_key` (public key path) and `key_rotation` (meaningful only in defaults).
- The port-in-use check **applies only to tunnels that are not connected**, because the ports of connected tunnels are held by the app itself. **The check must cover both `127.0.0.1` and `::1`** (see 4.5). This check only exists to report config errors early; the real decision is the direct bind at connect time (see step 3 in 4.5), which avoids TOCTOU.
- Ports are a system-wide resource, while the single-instance lock is per user. **Several users on the same machine** using the default `port_base` will collide on ports. When a collision is detected, prompt the user to change `port_base`.
- If the config has errors, keep using the last valid config and give the line number of the error in the notification.

**A tunnel's unique identity** is `profile + region + target + remote_port`. Hot reload uses it to decide whether a tunnel was added, changed, or removed.

### 4.2 Accounts and Credentials

**Allowed credential types**

The app reads `~/.aws/config` and `~/.aws/credentials` and determines each profile's type:

| Type | How it is detected | Allowed | Sign-in method |
|---|---|---|---|
| IAM Identity Center (SSO) | Has `sso_session`, or has `sso_start_url` | ✅ Recommended | Signed in natively with the OAuth device authorization flow (SDK `ssooidc`): the core registers a client, the browser opens the AWS verification page and shows a code (the menu shows the same code), the user confirms, and the core writes the token to `~/.aws/sso/cache/<sha1(sso-session name or start URL)>.json` in the AWS CLI's format, so the CLI, SDKs and the app share one sign-in. No local port is opened; only AWS sign-in pages over https are opened. The AWS CLI is no longer needed; `SSMT_SSO_LOGIN=aws-cli` falls back to `aws sso login` for one release (looked up in `PATH`, then the standard install locations, since an app started from Finder gets launchd's minimal `PATH`) |
| `credential_process` (an organization's credential tool) | Has `credential_process` | ✅ | Invoked by the SDK. If the identity behind the credential tool has expired, prompt the user to re-authenticate the way that tool requires |
| AssumeRole | Has `role_arn` + `source_profile` or `credential_source` | ✅ Conditional | The source profile must be one of the two types above, or have `mfa_serial` configured |
| Static keys | The profile or its source profile has `aws_access_key_id` | ❌ Not allowed | **Grayed out in the menu with the reason** ("Static keys are not supported"), not hidden — otherwise a user who only has static-key profiles sees an empty list and has no idea why their profiles are missing |

**Credential source: only `~/.aws/`, no separate store**
- Profile definitions and the SSO token cache use the AWS CLI / SDK shared files (`~/.aws/config`, `~/.aws/credentials`, `~/.aws/sso/cache`), fully interoperable with the `aws` CLI: sign in on either side and the other can use it. This way the app only ever remembers profile names and stores no credentials (Section 2); maintaining our own store would mean storing tokens ourselves, widening the scope of security review, and duplicating the credential_process configuration.
- Cost one: `~/.aws/config` often contains profiles written by other tools. **The account section of the menu shows only the profiles used in `config.yaml`**; the rest go into the "Other Profiles" submenu; when the config has no profiles at all (first use), all are shown.
- Cost two: **the UI app launched from Finder or a login item does not inherit the shell's environment variables.** If the shell sets `AWS_CONFIG_FILE` / `AWS_SHARED_CREDENTIALS_FILE`, the command line and the UI will read different files. The UI app must not run a shell to read the environment (rule 8 in Section 7), so the command line records the actual paths in the state file on every run, the UI app compares them during its self-check, and shows a notice at the top of the menu if they differ; `ssmt doctor` also warns when either variable is set.
- If the team later wants to distribute profiles centrally, use the SDK's multiple config files (`config.WithSharedConfigFiles`) to **layer** a file containing only profile definitions, and no tokens, on top of `~/.aws/config`; the token cache stays shared.

**Sign-in and status**
- **The user chooses a profile, not an sso-session.** Credentials are obtained per profile; once a profile is chosen, the app finds its sso-session and signs in with it.
- Several profiles can be signed in at once; the menu groups by profile.
- After sign-in, call `sts:GetCallerIdentity` and show the account ID. For SSO profiles, the expiry time is read from the SSO cache.
- **Expiry reminders are sent only when they actually matter.** Showing the remaining time in the menu ("Expires in 7h") is enough; a fixed "15 minutes left" reminder would fire every hour for `credential_process` credentials with a 1-hour lifetime, which is pure noise — and established SSM sessions usually keep working after credentials expire (see below), so expiry itself often has no consequence. Therefore:
  - **no scheduled reminders**;
  - notify only **when expired credentials make an operation actually fail**, e.g. a tunnel needs to reconnect, the user clicked Connect, or RDP credential provisioning cannot be sent.
  - This is the same trade-off as rule 12 in Section 7, "don't create click fatigue".

**Automatic sign-in (optional)**
- The state file remembers which profiles were signed in last time. On startup or when credentials expire, first try a silent renewal: the SDK can renew with the sso-session's refresh token, and `credential_process` is invoked again.
- If silent renewal fails, **only send a notification; never open the browser automatically**. Authorization starts only after the user clicks "Sign In" in the notification. A browser authorization page that pops up automatically at startup is indistinguishable, to the user, from a phishing page.
- Established SSM sessions usually keep working after credentials expire; valid credentials are only needed to reconnect.
- **Renewal also happens while running**: check the credentials of signed-in profiles every minute. With automatic sign-in on, renew silently when less than 5 minutes remain (SSO uses the cached refresh token, `credential_process` is run again, **no browser**), and on success update the remaining time in the menu; if renewal fails, or automatic sign-in is off and the credentials have expired, mark the account as not signed in. **No notification** in either case — per the trade-off above, notify only when expired credentials make an operation actually fail. The check uses wall-clock differences, so it stays correct after waking from sleep (4.12).

### 4.3 Instance Discovery

**When it runs**: when a profile is signed in for the first time and the config has no tunnels for it yet; or when the user clicks "Refresh Instances". **Every usable profile can be refreshed**, not only via sign-in: each account's submenu in the menu has "Refresh Instances" (see 4.4), and the CLI is `ssmt scan <profile>`. When credentials are invalid or expired, instead of just reporting an error, it says "Sign in first", offers sign-in, and continues scanning after a successful sign-in.

**Which regions to scan**: **a profile's default region often differs from the region its instances are in** (we hit this in testing: the default region was us-west-2, all instances were in ap-northeast-1, and scanning only the default region found nothing), so:

| Case | Scan scope |
|---|---|
| The config has `regions` for this profile | Only those. Predictable scope, and refreshes are fast |
| No `regions` (first scan), or the user chose "Scan All Regions" | Use `ec2:DescribeRegions` to list **every enabled region** in the account (excluding opt-in regions that are not enabled) and scan them **in parallel**. Measured: 18 regions in about 17 seconds |
| No `ec2:DescribeRegions` permission | Fall back to the profile's default region and suggest "grant this action, or add the instances' regions to `regions` in the config" |

- **Regions blocked by SCPs are skipped silently** (`UnauthorizedOperation`, `AccessDenied`; opt-in regions that are not enabled give something like `AuthFailure`): this does not count as a scan failure, and the confirmation dialog just says "Skipped N regions without access". Only other errors (network, etc.) are listed as failures.
- **But if every region is denied, it's a missing permission, not an SCP**: the IAM policy lacks `ec2:DescribeInstances` or `ssm:DescribeInstanceInformation`, and an empty list would look like "no instances". The scan then fails with "Not authorized to list instances for <profile> in any region" and names the denied actions (Section 6).
- **On write, regions that have tunnels are recorded into this profile's `regions`** (existing order unchanged, new ones appended; regions without instances are not recorded), so later refreshes scan only those. The confirmation dialog states "X will be added to regions on write". The cost is that the app's changes to the config grow from "append tunnels only" to "append tunnels + add regions"; both only ever add, and existing content is never changed.
- **When the config has `regions`, new instances launched in other regions won't be found**, so the confirmation dialog offers "Scan All Regions", and the CLI is `ssmt scan <profile> --all-regions`.
- Results span several regions, so every instance in the confirmation dialog and CLI output is shown with its region.

**Data sources** (for each region scanned):
1. `ssm:DescribeInstanceInformation`: finds instances registered with SSM and gets `PingStatus`, `PlatformName`, `AgentVersion`.
2. `ec2:DescribeInstances`: adds the Name tag and instance state. Instances that exist in EC2 but are **not registered with SSM** are listed too, labeled "Not registered with SSM". **Only instances that exist are kept** (`pending`, `running`, `stopping`, `stopped`); `terminated` and `shutting-down` ones are filtered out, otherwise destroyed instances would appear in the list. Keeping `pending` and `stopping` matters: an instance left out of the scan counts as gone, and gone tunnels can be removed.
3. **Stopped instances have no SSM record** (`DescribeInstanceInformation` doesn't return them), so they can't be told apart from unregistered ones. Rather than marking them "Not registered with SSM" and unaddable, they are **addable**, labeled "Stopped: whether it is registered with SSM is checked when it starts"; connecting offers "Start and Connect" (4.5), and a start that never brings the agent online ends with a timeout. Without SSM's `PlatformName`, the platform comes from EC2's `PlatformDetails` (`Windows` → RDP tunnel), and the login user is guessed from the AMI name via `ec2:DescribeImages` (best effort, filtered by `image-id`; without the permission or for a deleted AMI the user isn't inferred and the row says to set `ssh.os_user`). A **running** instance without an SSM record is still "Not registered with SSM".

**Generated tunnel config**

| Field | Rule |
|---|---|
| `remote_port` | 3389 if the platform is Windows, otherwise 22 |
| `ssh.os_user` | Inferred from `PlatformName`: `ubuntu` for Ubuntu; `ec2-user` for Amazon Linux, RHEL, SUSE; `admin` for Debian. If it cannot be inferred, leave it empty and ask the user to fill it in at connect time |
| `local_port` | Take the first free port in order starting at `port_base`, skipping ports already in the config, ports already in use on the system, and 3389 |
| `name` | See "Naming rules" below |
| Instances without access | **Instance discovery is account-level** — `ec2:DescribeInstances` and `ssm:DescribeInstanceInformation` support no resource-level permissions and can only use `Resource: *`, while `ssm:StartSession` can be restricted to a subset (see Appendix 9.5). So the list **will inevitably include instances the user has no access to**; this is normal, not a bug |
| `AgentVersion` | Record anything below **3.0.222**: such instances do not support multiplexing, and one session can carry only one TCP connection (see 7.1). Mark these instances in the menu and explain why in Details |
| `ssh` / `rdp` blocks | **Neither block is generated** for Windows instances: they don't need a public key push, and `rdp` credential provisioning must be enabled by the user by hand (see 4.11). The scan confirmation dialog should point this out for Windows instances, so users don't assume they can log in as soon as they connect |

**Naming rules** (`name` becomes a Host alias in the SSH config snippet, so it must satisfy the constraints in 4.1)

1. Take the EC2 `Name` tag and process it in order: convert spaces to `-`; remove characters outside `[A-Za-z0-9._-]`; collapse consecutive `-`; strip leading and trailing `-`; truncate to 32 characters.
2. If the result is empty, or starts with `i-`, use an **automatic sequence number** `ssm-<N>` instead.
3. If it duplicates a name already in the config, add a sequence suffix, e.g. if `web-1` already exists, use `web-1-2`.
4. Sequence numbers increase across the whole config, and deleted numbers are never reused, so a new instance never takes an old name.

```
Name tag "docker test"     → docker-test
Name tag "web-1" (exists)  → web-1-2
Name tag "日本 (东京)"      → ssm-1     # empty after filtering
No Name tag                → ssm-2
```

Names from the SSM side are not used: the `Name` field of `DescribeInstanceInformation` is only for hybrid-activated instances and is empty for EC2 instances; `ComputerName` is the internal host name (like `ip-10-20-35-176.ap-northeast-1.compute.internal`), which is not suitable as a display name.

**Write rules**
- After the scan, show a confirmation first listing "Found N instances, M of them new"; write only after the user confirms.
- **Only append new instances.** Never change the `local_port` or any other field of existing tunnels, otherwise bookmarks saved in the user's tools would break.
- **"New instance" is decided by instance ID across the whole config, regardless of profile.** One account often has several profiles (e.g. two permission sets, `dev-readonly` and `dev-admin`); scanning each would write the same instances twice, each taking two local ports, and the instance-ID aliases in `ssh_config` would be ambiguous (see 4.10.2). So if an instance ID already appears in the config (under any profile), it is not appended, and the confirmation dialog labels it "Already in `<profile>` / `<name>`". To use a different profile for the same instance, the user edits that tunnel's `profile` by hand.
- Instances that no longer exist are **never removed from the config automatically**; they are labeled "Instance no longer exists" in the menu, and the user decides. "Gone" means the instance is missing from a region that was scanned successfully; profiles or regions that failed or were skipped never produce gone tunnels.
- **Removing is an explicit action**, confirmed every time: "Remove from Config…" in a gone tunnel's submenu (4.4); in the scan window, a list of the profile's gone tunnels with checkboxes, **never preselected**, removed after their own confirmation (declining still adds the selected instances); and `ssmt config prune [--yes]`, which checks every profile and lists the gone tunnels before asking. The confirmation names the tunnels and says that their local ports and SSH aliases go away.
- Removal edits the file the same way appending does: only the removed list items' lines change, everything else stays byte for byte (including comments next to them), a list left empty becomes `tunnels: []`, and the result is re-parsed and verified before it is written, under the shared state lock. **In the same step, the known_hosts entries of instances that no remaining tunnel uses are removed** (4.6): once the tunnel is gone from the config, "Clean Up known_hosts" can no longer find them. Per-tunnel memory in the state file (RDP confirmation, "No access") goes too.
- **Record regions**: merge the regions that have tunnels under this profile into its `regions` (see "Which regions to scan" above). Like appending tunnels, this only splices text: if the `regions` key doesn't exist, insert `regions: [...]` right after the `profile` line; if it is written as `[a, b]`, replace it in place (keeping the trailing comment); if it is a block list, append new items after it. Re-parse after splicing and confirm that only this profile's `regions` changed. Appended tunnels and recorded regions are spliced together in memory and written atomically **once**.
- **Never re-encode the whole config file.** Testing showed that when `yaml.v3` re-encodes via the Node API, comments are preserved but alignment spaces, blank lines, and the positions of continuation comments all change, so every scan would rewrite the user's own formatting. So the Node API is used only to **locate the insertion point**, and the new tunnels' text is spliced into the original file (aligned with existing list items, preserving the original line endings); everything else stays byte-for-byte identical. Re-parse and validate after splicing: existing tunnels must be completely unchanged and all new tunnels must be present, otherwise the write is refused. Forms that cannot be spliced safely, such as a non-empty flow-style list, prompt the user to add the entries by hand. Writes go to a temporary file first and are then renamed, to keep them atomic.

**Security constraint on tags**: the Name tag is **for display only**, and is always shown together with the instance ID. Tags never take part in building commands or in matching instances. An instance is uniquely identified by the instance ID the user saw when confirming; if someone changes the tag later, the tunnel still cannot end up connecting to a different instance.

### 4.4 Tray Menu

```
⚠ 2 issues ▸ (orange; self-check warnings, config errors; full text in the submenu tooltips and dialogs)
─────────
✓ dev       123456789012   7h left            ▸
    Tokyo · ap-northeast-1
    ● web-1     :23001  2 connections                          ▸
    ● win-jump  :23002  RDP credentials ready · 1 connection   ▸
    ◌ db-1              Disconnected (idle)                    ▸
    ↻ bastion           Connecting…                            ▸
    Oregon · us-west-2
    ○ build-1   :23005  ①                                      ▸
    ⚠ batch-1           Not registered with SSM                ▸
    ⊘ legacy-1          Instance offline                       ▸
─────────
✓ prod      210987654321   45m left           ▸
    ⦸ api-1             No access                              ▸
    ⚠ api-2             Error                                  ▸
    ⦸ old-box           Instance no longer exists   (dimmed)   ▸
─────────
◌ sandbox                  Not signed in      ▸
    No tunnels yet: Refresh Instances
─────────
Disconnect All (shown only while a tunnel is running)
Other Profiles ▸ (other profiles in ~/.aws/config)
SSH ▸ (Key: fingerprint · Copy Public Key · Rotate… · Open Key Folder │ ssh_config: Copy Include Line · Open ssh_config │ known_hosts: Remove Deleted Instances… · Clear All Host Keys…)
Settings ▸ (Sign In to Last Profiles Automatically · Launch at Login · Language ▸ · Show Operation Hints │ Edit Config ⌘E · Reload Config ⌘R)
─────────
About SSM Tunnel (versions, Copy Diagnostics, Open Logs Folder, licenses)
Quit ⌘Q
```

The rendered mockup of this menu, its submenus, the windows and the notifications is [`ssm-tunnel-mockup.html`](ssm-tunnel-mockup.html) (generated by `go run ./tools/genmockup` from the app's string tables).

The menu is grouped by account: the account row shows sign-in status, account ID, and remaining time, and its tunnels are listed directly below. When one account's tunnels span regions, each region gets a small heading ("Tokyo · ap-northeast-1"; place names follow the AWS console, unknown regions show only the code); with a single region there is no heading. Only profiles used in `config.yaml` are shown; the rest go into "Other Profiles", with the same submenus (see 4.2); when the config has no profiles at all (new user), all are shown. A profile that is in the config but has no tunnels yet gets a "No tunnels yet: Refresh Instances" row under it, which starts discovery. The account ID column is dropped when no account has an ID yet. Menu rows carry only the most-used information: name, local port (`:23001`, only for a healthy connected or disconnected tunnel; the full address is in "Connection Info"), and status; the instance ID, the port mapping (`127.0.0.1:23010 → instance port 8080`; several tunnels can share one instance) and full error messages are in the tooltip and "Details…". Long text (self-check warnings, reasons for unavailability) is cut to one line in the menu, with the full text in a tooltip or dialog, so the menu does not get stretched wide.

Visual conventions of the menu: not signed in uses a gray dashed circle (it is the normal state, so not red); expired uses orange; unusable profiles are grayed out with the reason and have no submenu; red and orange are reserved for problems that need attention; the status text of connected tunnels is green and of idle disconnects yellow; ① is appended to the status text in the status color; column widths are computed from actual content, so long names don't push later columns onto the next line; the bottom items Disconnect All, Other Profiles, SSH, Settings, About SSM Tunnel, and Quit have SF Symbols icons (the items inside Settings have none). Holding ⌥ turns tunnel rows into "Connect <name>" / "Disconnect <name>", which take effect with one click (the tunnel row itself has a submenu, and clicking it does nothing); a tunnel whose instance no longer exists has no such alternate.

**Language**: the UI ships English and Simplified Chinese. It follows the system language by default (Settings ▸ Language ▸ System Default); picking a language applies at once, without a relaunch. The core never sends display text: notifications, errors, and other messages are a key plus arguments that the UI translates (see the "Messages" section of `rpc-protocol.md`), so a newly chosen language also applies to state already shown. The CLI, logs, and "Copy Diagnostics" are always English.

Each account's submenu (`▸`): Sign In… / Sign In Again, **Refresh Instances**, then, when signed in, Sign Out after a separator. "Refresh Instances" lives only here (plus the "No tunnels yet" row), not repeated under each group.

**Actions need immediate feedback**: sign-in and scanning both call AWS and take from a few seconds to over ten (measured: identity check 1–2 seconds, scanning 2 regions about 4 seconds, scanning all 18 regions about 13 seconds). After clicking:
- The account row immediately shows "Signing in…" (SSO: "Signing in… (finish in the browser)") / "Scanning…", the tray icon switches to in-progress (its dots move), and both return to normal when done; while in progress, Sign In and Refresh Instances in that account's submenu are disabled (Sign Out stays available).
- "Refresh Instances" immediately opens the scan window showing progress (verifying credentials → listing regions → "Scanning regions: 3/18"), replaced in place by the results when done; closing the window during the scan discards the results.
- "Sign In Again" opens the browser for SSO authorization directly, without checking identity first (while the credentials are still valid, an identity check would just succeed, and the user would click and see nothing happen).
- A profile whose credentials were just verified (the menu shows it as signed in, with plenty of time before expiry) is not re-verified when scanning; if every region fails, it checks once more, and if the credentials are invalid it prompts for sign-in as usual.

Each instance's submenu (`▸`):
- Connect / Disconnect; for an instance that no longer exists, a disabled "Instance no longer exists" row instead, followed by "Remove from Config…" (4.3)
- Connect: the row shows "Connecting…" and the tray icon starts moving the moment it is clicked, before the core answers. Every status the core publishes carries an increasing `rev`, so a state snapshot requested earlier that arrives later can't flip the row back to "Not connected".
- Connection Info ▸: everything needed to configure a tool by hand, each item copies on click (see 4.10). Rows show a copy icon, the label and the value; notes such as "Requires Include …" appear only in the tooltip. After a separator, SSH tunnels get "Copy SSH Command" / "Copy scp Command" (the commands are too long for the menu, so the full command is in the tooltip), and every tunnel gets "Copy All"; after copying, the tray icon briefly turns into a check mark
- Details…: a separate window. The header shows the state icon, name, kind and local address, and the status text. **Tunnel**: Local address, Remote port, Login user (RDP user for RDP tunnels), Idle timeout, Last key push, Ended because, Last error. **Instance**: Instance ID, Name tag (shown only when it differs from the tunnel name, noted as display-only), Instance type (with architecture), EC2 state, Platform, Private IP, Public IP, Availability Zone, Launched, Instance profile, SSM (PingStatus and agent version), Last heartbeat. **Account**: Profile, Region, Account ID. At the bottom: "Instance info checked N min ago" and "Refresh", plus Connect / Disconnect, Copy Info, Forget Host Key (SSH only, see 4.6), and an "AWS Console" link. The instance info comes from more fields of the two calls 4.4 already makes, so **no new IAM permissions are needed**; it is not part of the snapshot and is fetched separately by `tunnel.details` when Details opens. On open, the cached data is shown first and then refreshed once in the background; refreshes of the same tunnel are at least 10 seconds apart. The "AWS Console" link is just a fixed-format link (region and instance ID are format-validated first) and carries no credentials
- RDP tunnels only (see 4.11), after a separator: Copy RDP Password (only while the credentials are ready, i.e. while connected), Delete ssmt-* Accounts on the Instance… (only when `rdp.provision_account` is on; after turning it off, clean up leftover accounts with `ssmt rdp forget`). Without either item there is no separator
- Stop Instance… (only while the EC2 state is `running`), after a separator: confirmed every time; the dialog names the instance, profile and region, the other tunnels on the same instance, and the ones that will be disconnected. The core disconnects its own tunnels on that instance first, calls `ec2:StopInstances` (a normal stop: no hibernation, no force), shows "Instance stopping", and refreshes the status once it has stopped (4.5)

Status icons (SF Symbols; the plain-text sketch above uses the glyph in the first column):

| Icon | SF Symbol | Status |
|---|---|---|
| ● | `circle.fill`, green | Connected (the text says how many connections, or "Connected") |
| ○ | `circle` | Not connected (no status text) |
| ↻ | `arrow.triangle.2.circlepath`, blue | Connecting… / Retrying… |
| ◌ | `circle.dotted`, yellow | Disconnected (idle) / Disconnected (server idle) |
| ⚠ | `exclamationmark.triangle.fill`, orange | Error, or Not registered with SSM (red text) |
| ⦸ | `nosign`, gray | **No access**: `StartSession` has returned `AccessDenied` (see 4.5) |
| ⊘ | `slash.circle`, gray | Instance offline (from SSM's `PingStatus`) or Instance stopped; the row is dimmed |
| ⦸ | `nosign`, dimmed | Instance no longer exists; the row is dimmed |
| ① | (text) | SSM Agent below 3.0.222, supports only a single connection (see 4.3, 7.1); appended to the status text |

- **Where instance-level status (⊘ ⚠ ① and "Instance no longer exists") comes from**: a lightweight query of instances already in the config — grouped by region, one `ec2:DescribeInstances` per region (filtered by `instance-id`; an instance that isn't found doesn't make the whole call fail) and one `ssm:DescribeInstanceInformation`, much cheaper than a full scan. It runs whenever credentials are verified successfully (sign-in, connect, scan) and every 5 minutes, only for signed-in profiles. When a tunnel isn't running, instance-level problems take precedence in this order: no longer exists > stopped > not registered with SSM > offline; the old-agent ① is shown in any state. Clicking "Connect" on a stopped instance asks to confirm "Start and Connect" (4.5); on one shown as offline or not registered, "Connect Anyway" (PingStatus is a cached value, 4.5). Without permission for these two read-only calls the icons can't be shown; the app says so once per profile (Section 6) instead of on every refresh; tunnels marked "Instance no longer exists" offer no Connect, and the user decides whether to remove them from the config (4.3). "Details…" shows the platform, agent version, PingStatus, and the time of the last public key push.
- "RDP credentials ready" is shown only while a Windows tunnel with credential provisioning is connected, in front of the connection count (`RDP credentials ready · 1 connection`); it disappears when the session ends.
- **Actions that modify the instance require confirmation** (see rule 12 in Section 7): RDP credential provisioning, deleting `ssmt-*` accounts, and starting or stopping an instance are in this category. The menu has no environment markers — the profile name and account ID already identify the environment, and a label the user can change themselves would neither stop a deliberate action nor do anything but train people to click OK without thinking. The real environment boundary is drawn by IAM (see Section 6).
- **Two channels, one rule: a hint answers what the user just did; a system notification reports what happened without them.** The rule is the same on every platform the UI runs on (macOS now; Windows and a Linux tray later), and it lives in the UI: the core sends the same events either way (5.4).
  - **Operation hints** ("hints"; deliberately not called toasts, which is what Windows calls its system notifications): a small panel under the menu bar icon that never takes focus and goes away on its own — successes after about 2.5 s, information after 4 s, failures after 8 s, paused while the pointer is over it; a failure has a close button, and clicking it opens Details. One shows at a time; a newer hint about the same tunnel replaces the old one in place ("Starting the instance…" becomes "Connected"). While the menu is open hints wait, and the latest one shows when it closes. VoiceOver reads them out; with Reduce Motion there is no fade.
  - **What becomes a hint**: connecting (including waiting for a stopped instance it started), connected, disconnected, stopping an instance, removing tunnels, adding instances from a scan, signing in. **The failure of a connect the user just started is a hint only, with the suggested action as a button** ("Connect Anyway", "Start and Connect", "Sign In Again"), and no system notification: the user is looking at it. A connect counts as "just started" from the click until it connects or fails (at most 10 minutes).
  - **What stays a system notification**: everything that happens in the background — idle and server-side disconnects, a running tunnel failing to reconnect, expired credentials, key rotation, config reloads, missing read permissions. A hint would be gone before someone who stepped away sees it; a notification waits in Notification Center with its buttons. Copying keeps its own feedback (the icon briefly shows a check mark).
  - **Fallback when system notifications are unavailable**: permission denied or alerts turned off (macOS), notifications turned off for the app or no app identity registered (Windows), no notification service, or one without action buttons for events that carry one (Linux). Then background events show as hints too, but **sticky**: they stay until closed, and further ones queue behind ("1 more"). This also applies when "Show Operation Hints" is off, since otherwise those events would show nowhere; Settings then says so under that item.
  - **Setting**: Settings ▸ Show Operation Hints, on by default (a UI preference, like the language). Off means no feedback hints, and a failed connect goes back to being a system notification.
- System notifications: the title is the translated message followed by " · <tunnel>", the body is the untranslated detail (the AWS error etc.), if any; a suggested action becomes a button: "Sign In Again", "Connect Anyway", "Start and Connect" (which still asks for confirmation before starting anything), or "Edit Config".
- Before the core has sent its first state the menu shows only "Starting…" and Quit; if the state can't be read, "⚠ Couldn't read the state", Open Logs Folder, and Quit; if the core exits or fails to start, "⚠ <reason>", Restart, Open Logs Folder, and Quit. Otherwise "Open Logs Folder" is in the About window, next to "Copy Diagnostics".

### 4.5 Tunnel Management

> In this section, "the app" always means the **core** (see 5.2). The UI takes no part in establishing or forwarding tunnels; it only sends commands over RPC and shows status.

**Architecture: the core listens on the local port itself and relays to the plugin**

```
Client (Termius / ssh / mstsc)
   │ TCP
   ▼
core listens on 127.0.0.1:23001 and [::1]:23001  ← counts connections; pushes the public key first for SSH tunnels
   │ forward
   ▼
session-manager-plugin listens on 127.0.0.1:<random port> (IPv4 only)
   │ WebSocket (SSM data channel)
   ▼
ssmmessages ──▶ SSM Agent on the instance ──▶ port 22 or 3389 on the instance
```

Why the core listens itself:
1. **Timing of the public key push**: only if the core accepts client connections itself can it push the public key as each connection comes in (see 4.6).
2. **Exact connection counts**: idle detection no longer needs lsof polling and process PID lookups (see 4.7).
3. **Control over listen addresses**: bind only loopback addresses, and cover both IPv4 and IPv6 (the plugin only listens on IPv4, see below).

**Connection flow**
1. Check the profile's credentials; if invalid, guide the user to sign in. When the menu verified them moments ago and they are far from expiring, this `sts:GetCallerIdentity` is skipped (it takes one to a few seconds); if they turn out to be invalid anyway, `StartSession` fails and is classified as expired credentials as usual. Role credentials are cached per profile across connects, scans and refreshes, and dropped after sign-in, sign-out, or when AWS rejects them.
2. Check the instance's `PingStatus`. If it isn't Online, show the reason directly and don't call `StartSession`, because for a wrong region or an unregistered instance it only returns the ambiguous `TargetNotConnected`.
   - The first time a connection fails with `AccessDenied`, mark the tunnel "**No access**" in the state file, and from then on show that status in the menu directly instead of failing every time. Like "Not registered with SSM" and "Instance offline", this is a normal state — it appears whenever the organization restricts scope (see Appendix 9.5). One click forces a retry, in case permission was just granted.
   - Note that `PingStatus` is a **cached value** affected by the agent's heartbeat interval: an instance shown as `Online` may already be gone, and one shown as `ConnectionLost` may actually be reachable. So this step only **gives a clearer message earlier; it is not a guarantee**; the message must offer "Connect Anyway" and never leave the user stuck.
   - The check is only a hint, so **without `ssm:DescribeInstanceInformation` it is skipped**, not turned into a failure: a missing read permission must not mark the tunnel "No access" when `StartSession` itself is allowed.
   - **Stopped instances.** When the instance isn't Online, read its EC2 state (`ec2:DescribeInstances`, filtered by `instance-id`). A `stopped` instance gets "The instance is stopped" with a "**Start and Connect**" button instead of "Connect Anyway", which would only fail with `TargetNotConnected`. Starting changes an AWS resource, so it is **confirmed every time** (rule 12 in Section 7; the CLI takes `ssmt connect --start` as the confirmation). After confirmation: `ec2:StartInstances`, then poll every 5 s until the instance is `running` and its agent reports `Online`, for at most 5 minutes; the menu shows "Starting instance…" meanwhile. Failures end with their own reason, `start_failed` ("The instance could not be started"), and a message that says what to do: EC2 errors and the state reason of a start that falls back to `stopped` are mapped — `InsufficientInstanceCapacity` → "no spare capacity in its Availability Zone, try again later or change the instance type", `VcpuLimitExceeded` → "vCPU quota used up", `Client.InvalidKMSKey.*` / `Client.InternalError` → "may not use the KMS key of its EBS volumes", `IncorrectInstanceState` → "changed state, try again"; anything else shows the raw error. A stopped instance the user hasn't agreed to start has no end reason, only "The instance is stopped". Disconnecting while waiting stops the waiting, not the instance. A `pending` instance is just waited for; a `stopping` one gets "wait until it has stopped". **The app never stops an instance on its own** (not on disconnect, idle or exit): it stops one only when the user asks, with "Stop Instance…" or `ssmt stop` (4.4, 5.5).
   - If `ec2:StartInstances` is denied, say so with its own message ("Not authorized to start the instance"), **not** "No access": that state is about `StartSession`, which may well be allowed. Without `ec2:DescribeInstances` the stopped check is skipped and the flow continues as before.
3. **Try to bind the listeners on both stacks directly** (see listen addresses below); don't check for a free port and then bind — there is a race in between. If bind fails, handle it by the rules above.
4. Call `ssm:StartSession` via the SDK with the document `AWS-StartPortForwardingSession` and parameters `portNumber=<remote_port>`, `localPortNumber=0`, letting the plugin pick a random local port. The default of `localPortNumber` is already `0`; the documentation says "An open port is chosen at run-time if not provided", so it can also be omitted.
5. Start `session-manager-plugin` directly and pass it the `StartSession` response, **without going through the `aws` CLI** (argument format below). Read the port it actually listens on from the plugin's stdout; the output format is `Port 62195 opened for sessionId <id>.`.
6. If this tunnel has `rdp.provision_account` enabled, provision RDP credentials (see 4.11). Failure only degrades to a notice and doesn't affect tunnel usability.
   - If the instance's agent is below 3.0.222, **notify once on the first connection**: "This instance's SSM Agent is old and supports only one connection at a time; opening more terminals or reconnecting RDP may fail." Once shown, record it in the state file and don't repeat it. Don't block the connection — the single-connection case works fine.
7. For each accepted client connection, forward to the plugin's port.

**Argument format for starting the plugin directly** (captured from the `aws` CLI's invocation with a PATH shim and reproduced in testing, plugin version 1.2.835.0):

| Position | Content |
|---|---|
| argv[1] | The `StartSession` response JSON: `{"SessionId":..., "TokenValue":..., "StreamUrl":...}` |
| argv[2] | region, e.g. `ap-northeast-1` |
| argv[3] | The fixed string `StartSession` |
| argv[4] | profile name |
| argv[5] | The original request parameters JSON: `{"Target":"i-...","DocumentName":"AWS-StartPortForwardingSession","Parameters":{"portNumber":["22"],"localPortNumber":["0"]}}`. Note that every value in `Parameters` is an **array** |
| argv[6] | endpoint URL, e.g. `https://ssm.ap-northeast-1.amazonaws.com` |

Confirmed in testing: calling `StartSession` via the SDK ourselves and handing the response to a separately started plugin establishes the session normally — the token is not single-use within its validity period. The supported plugin version range must be pinned, and the version checked during the startup self-check.

**Rollback on failure**: if step 4 or 5 fails, close any listeners already opened, end any plugin already started, call `TerminateSession`, and then set the state to "error". **Never leave a port that listens but cannot forward**, otherwise clients will connect and then hang.

**Listen addresses: listen on both IPv4 and IPv6**
- `localhost` resolves to both `127.0.0.1` and `::1` on macOS and Windows, and many clients **try `::1` first**. If only IPv4 is listened on, OpenSSH falls back to IPv4 (costing a few hundred milliseconds), but some clients written in Java or .NET may fail outright.
- **The plugin itself only listens on IPv4** (in testing, `lsof` showed only `TCP 127.0.0.1:62195 (LISTEN)`, and connecting to `::1` directly was refused). So if the plugin listened for clients directly, clients that prefer IPv6 could not connect — another benefit of the relay design.
- The app opens one listener each on `127.0.0.1` and `::1`, sharing the same connection counting and forwarding logic, and forwards both to the plugin's IPv4 port.
- **Listeners must be opened per address family explicitly**: `net.Listen("tcp4", "127.0.0.1:<port>")` and `net.Listen("tcp6", "[::1]:<port>")`, twice. `"tcp"` must not be used — the interaction with v4-mapped addresses mixes up `EADDRINUSE` on `[::1]` with "the v4 listener already covers it", which is exactly the decision point that has to be distinguished by errno below.
- **A `::1` bind failure must be classified by cause, never downgraded across the board** (use `errors.As` to get the `syscall.Errno`):

| Error | Meaning | Handling |
|---|---|---|
| `EAFNOSUPPORT` / `EADDRNOTAVAIL` | The system has no IPv6 | Fall back to IPv4 only; not an error |
| **`EADDRINUSE`** | `[::1]:<port>` **is held by another process** | **Report it as port in use and roll back the IPv4 listener already established**; never fall back. The error message must say "Another process on this machine holds `[::1]:<port>`; refusing to start so traffic can't be intercepted", not just a bare `address already in use` that looks like a config error |

  Why `EADDRINUSE` must not fall back: many clients connect to `::1` first when resolving `localhost`, so traffic would **silently flow to that process**. A local attacker only needs to bind `[::1]:23001` first to intercept the SSH or RDP handshake. Although the address we display is always `127.0.0.1` and we never steer users to `::1`, tools where people type `localhost` by hand, or that resolve `localhost` themselves, still hit it; and the first connection is TOFU, where `HostKeyAlias` can't help.
- **The port-free check must cover both stacks** (see 4.1): checking only IPv4 misses the case where `::1` is taken.
- **On Windows, listeners must set `SO_EXCLUSIVEADDRUSE`**: otherwise other processes of the same user can bind exactly the same address and port with `SO_REUSEADDR` and steal connections **after** the tunnel is up. On Unix, Go doesn't set `SO_REUSEPORT`, so the problem doesn't exist there.
- Displayed addresses (connection info, SSH config snippet) always use **`127.0.0.1`**, not `localhost`, to avoid uncertainty from resolution order.

**Disconnect**: close the app's listeners, end the plugin process, then call `ssm:TerminateSession` via the SDK so the server cleans up the session immediately.

**Key points of the forwarding layer**

- **Bidirectional forwarding must wait for both directions to finish**, not "first to close wins". Code that returns after waiting for one direction and then `Close()`s both ends cuts off the direction still copying, **truncating SSH half-close** — for commands like `ssh host 'cat > f' < bigfile`, the client calls `shutdown(WR)` after sending its data, and the server still has output to write. Waiting for both directions also makes the connection count's lifetime match the real TCP lifetime, which is exactly what the idle check needs. Add a linger cap as a backstop so one side that never sends EOF can't hang forever.
- **Half-close uses an anonymous interface assertion** `interface{ CloseWrite() error }` rather than asserting `*net.TCPConn` — that way wrapped conns also match, and it is skipped when unsupported.
- **The result channel's capacity must equal the number of producers.** With two copy goroutines, use `make(chan struct{}, 2)`: when we return after only the first, the one behind still has to send, and an unbuffered channel would **block it forever** — leaking one goroutine plus one 32KB buffer per connection.
- **The accept loop must not exit on just any error.** Return only on `errors.Is(err, net.ErrClosed)` or ctx cancellation; log any other error and **continue with backoff**. Otherwise a single transient `EMFILE` stops the listener from accepting forever while the process stays alive and the port stays taken — **an external probe shows "someone is listening on the port"**, but it will never accept a connection.
- **The forwarding layer has no timeouts**; it stays a pure byte copier, and time-based decisions belong to the idle timer and liveness probes. The upstream dial timeout must be short (a few seconds), and **on failure close the client connection immediately** — the SSH protocol has no way to send back error text, and hanging is much worse than failing fast.
- `io.Copy`'s default 32KB buffer is enough (loopback to loopback; the real bottleneck is the SSM channel itself), so no tuning and no pool.

**Child process management**
- On macOS and Linux the plugin goes into its own process group (`Setpgid`); on Windows a Job Object with `KILL_ON_JOB_CLOSE`. That way, if the app crashes, the plugin is ended with it.
  - `Setpgid` has a second reason: **without it, a terminal Ctrl-C's SIGINT is broadcast to the whole foreground process group**, so the plugin dies before our cleanup logic runs, breaking the "get the session ID first, then `TerminateSession`" order and producing an orphaned session outright.
- Kill processes with a **SIGTERM → 3 seconds → SIGKILL** ladder.
- **`cmd.Wait()` can have only one owner**: `os/exec` forbids concurrent or repeated calls. A single reaper goroutine calls it, stores the result, and broadcasts with `close(reaped)`; every other waiter (idle timer, signal handling, accept loop, the CLI's stop) only reads that closed channel. We have quite a few concurrent reapers, so anything else is a guaranteed data race.
- **A pitfall when teeing plugin output**: `os/exec` reuses a single copy goroutine only when `cmd.Stdout` and `cmd.Stderr` are **the same interface value**. If you wrap them in any way to tell the sources apart, there will be **two goroutines writing the same writer concurrently**, and updates to the session ID and error classification immediately become a data race — one that `-race` doesn't necessarily catch every time. **Just put a lock in the writer**; don't rely on this special case in the standard library.

**Waiting for the plugin to be ready**

We use `localPortNumber=0`, so **there is no known port to dial**. Scrape the port the plugin prints from its stdout (verified format: `Port 62195 opened for sessionId <id>.`), using the same writer that scrapes the session ID.

The wait loop needs a four-way `select`: ctx cancellation, overall timeout, **`<-reaped`**, and polling dial. The `<-reaped` branch is key — **if the process dies before the port appears, fail immediately with an error classification** instead of waiting out the whole timeout. Readiness must mean "can actually connect", not "the process is still alive".
- Each tunnel has a file in the `pids/` subdirectory of the state directory (see 4.1) containing the plugin's pid, **the pid of the ssmt process that started it (the owner)**, profile, region, start time, tunnel identity, and **the latest session ID** (so the next startup can clean up orphaned sessions on the AWS side, see 4.5).
- **Startup cleanup must not grep process command lines.** The serialization of arguments on the command line is outside our control (spaces, quotes, key order may all change), and substring matching easily fails silently — **the cleanup logic would spin uselessly without anyone noticing**. The implementation uses the pid from the record and then confirms identity by the **full executable name** (`kern.procargs2` on macOS, since `p_comm` is only 16 characters and truncates; `/proc/<pid>/exe` on Linux).
- **Never touch a record whose owner is still alive**: several `ssmt connect` processes can coexist, and another process's plugin is not an orphan.
- **Before SIGTERM, verify that the process really is `session-manager-plugin`**, otherwise you may kill an unrelated program that happened to reuse the pid. After killing, give the kernel a moment to release the port before binding.

**Session IDs change and must be kept up to date**

The `StartSession` response contains a `SessionId`, but it **can only serve as the initial value**. A plugin process rebuilds the SSM session during its lifetime (credential rotation, remote hang-up); every rebuild prints a new `Starting session with SessionId: ...` banner, and **never reports back to the original SDK call**.

Here's the trap: because the ID is returned authoritatively by the API, it is easy to think "store it and you're done". But if you lock in the initial value, the recorded ID ends up pointing at a session AWS no longer lists, and orphan cleanup then judges this tunnel's **currently live** session an orphan and terminates it — showing up as healthy tunnels being killed periodically.

Therefore:
- tee the plugin's stdout **and stderr**, and update the recorded session ID every time a banner appears;
- every "is this session mine" decision must use the **current value**, not the initial one;
- scanning must be **line-buffered**; don't run the regex on the raw chunk of each `Write` — if the pipe splits a banner across two writes, it is missed, with the same consequence as above.

**Termination must be complete: killing the process is not ending the session**

Killing the plugin does **not** end the session on the AWS side. Without explicit termination, every deliberate kill leaves an Active session behind. And our normal path kills frequently (idle disconnect), so leaks pile up much faster than with long-lived tools, easily hitting the account's concurrent session quota.

A fixed order, with every termination path (idle disconnect, user disconnect, UI quit, plugin dying on its own, signals) going through the same function:

1. **Under the lock**, take and clear the recorded session ID (otherwise background cleanup would see a "live" ID pointing at a dead session);
2. kill the plugin's **process group**;
3. wait until the process is actually reaped;
4. call `ssm:TerminateSession` — **in a background goroutine**, so the idle-disconnect decision path doesn't block on an AWS call; failures are only logged and left to the fallback cleanup.

When the process gets SIGKILL or panics, step 4 never runs, so the session ID must be persisted to the state file so the next startup can clean up.

**Ownership criteria for orphaned sessions (don't copy others here)**

`DescribeSessions` **can only filter by `Owner`, and Owner is an identity, not a machine.** So "a session the same person opened on another machine" and "a session I leaked myself" look exactly the same.

A natural-looking criterion is "whether the session's target instance is in the set of instances I use" — but that only holds when the instances are a dedicated fleet. **For us it never holds**: each tunnel targets one of **the user's own EC2 instances**, and the same person connecting to the same instance from a laptop and a jump host at the same time is perfectly normal. With that criterion, the two machines would terminate each other's sessions as orphans, one kills and the other reconnects immediately, **in an endless loop**.

Our criteria:

| Category | Criterion | Handling |
|---|---|---|
| Active | There is a local record, and its owner (the ssmt process) is still alive | Leave it alone |
| Orphan | **There is a record in the local state file**, but its owner is gone | End the leftover plugin and call `TerminateSession` with the recorded session ID |
| Foreign | No local record | **Don't touch it, don't even look it up.** Only terminate sessions with a local record |

**The implementation does not call `ssm:DescribeSessions`**: the least-privilege policy in Section 6 doesn't grant it (denied in testing), and local records are enough to identify orphans. The cost is that "foreign" sessions are invisible, but that category was only ever reported, never acted on. If `TerminateSession` fails (e.g. expired credentials), keep the record and retry at the next startup; if the session no longer exists, delete the record.

Two hardening measures:
- **Pass a custom `Reason` to `StartSession`** (like `ssmt/<hostname>/<tunnel name>`). Cleanup logic doesn't rely on it (see above), but in the console and CloudTrail it shows at a glance which tunnel on which machine a session came from. This hook only exists via the SDK; it isn't available through the `aws` CLI.
- **The grace window must not be 0**: a freshly created session briefly looks like an orphan (AWS already lists it, but we haven't parsed the banner yet). The tolerance must lean toward **letting it go** — also let it go if timestamp parsing fails, because a wrong kill triggers a "reconnect → rebuild → kill again" loop. Periodic cleanup uses the grace window; only a manual `purge` by the user passes 0.

**When a session ends, handle it by cause**

The termination reason must be an **enum, not a boolean flag**. Our normal wind-down is deliberately killing the process (idle disconnect); without distinguishing "I killed it" from "it died on its own", **100% of terminations in the state would show up as a `signal: terminated` error**, burying every real failure.

| End reason | How it's determined | Is it an error | Handling |
|---|---|---|---|
| `reasonIdle` idle disconnect | Initiated by the app | No | Menu shows "Idle disconnected"; no reconnect |
| `reasonUserStop` user disconnect | Initiated by the app | No | No reconnect |
| `reasonShutdown` UI quit | Initiated by the app | No | Disconnect everything and exit |
| `reasonServerIdle` server-side idle timeout | No client connections during the `idle_session_window` (default 60 seconds) before the disconnect | No | Treated as an idle disconnect, **no reconnect**. The menu must **show it distinctly** from a local idle disconnect (see 4.7) |
| `reasonCredentials` expired credentials or no permission | The SDK error type from `StartSession`, or `ExpiredToken` in the plugin output | Yes | Stop retrying and prompt to sign in (when the identity behind `credential_process` has expired, prompt to re-authenticate the way that tool requires) |
| `reasonTargetNotConnected` instance not registered or agent offline | SDK error type `TargetNotConnected` | Yes | **Don't retry.** A retry is a byte-for-byte identical request and will never succeed. Tell the user: the instance's SSM Agent is not online; **if the instance may have been destroyed and recreated, suggest refreshing the instance list** (the instance ID changed) |
| `reasonThrottled` throttling | SDK error type `ThrottlingException` / `Rate exceeded` | Yes | **Go straight to exponential backoff** without burning fast retries — "we are the load". Also **tighten the SDK's built-in retryer**, otherwise the two retry layers multiply and amplify the throttling |
| `reasonAccessDenied` insufficient permissions | SDK error type | Yes | Fail immediately; a retry will never succeed. Suggest checking the permission set per Appendix 9.5 |
| `reasonPluginDied` plugin exited abnormally | None of the above | Yes | Retry at increasing intervals, at most 5 times, **with jitter in the backoff** (a random value in `[d, 1.5d)`). After that, show "error" and notify |
| `reasonStartFailed` the instance could not be started | Set by the connect flow when "Start and Connect" fails (4.5); never derived from a session error | No | Show why: no capacity, vCPU quota, a KMS key the instance may not use, denied, timeout; the raw EC2 error stays as detail. Not "agent offline", which would send the user looking in the wrong place |

- **Only the "error" categories are written to `lastError`**, which is the field the menu shows.
- **Classify first, then remedy; don't use one catch-all action for every failure.** In particular, "expired credentials" must be a **diagnosed category**, never the default explanation for every failure — otherwise on a network blip the user gets a pile of bogus "please sign in again" messages.

### 4.6 SSH Public Key Push

Instances have no key pair; SSH login relies on a public key pushed via EC2 Instance Connect, and **that key is valid for only 60 seconds**. Tunnels are often established long before the user actually connects, so the key is **pushed each time a client connects**, not when the tunnel is established.

```go
func (t *Tunnel) handle(ctx context.Context, client net.Conn) {
    defer client.Close()
    if !t.connOpened() { // the tunnel is already closing; reject right away
        return
    }
    defer t.connClosed()

    if t.SSH != nil {
        // reuse a push from the last 45 seconds, leaving time for the SSH handshake and avoiding rate limits
        if err := t.ensureKeyPushed(ctx); err != nil {
            t.notify("Public key push failed", err) // ec2-instance-connect not installed on the instance, no IAM permission, etc.
            return
        }
    }
    upstream, err := net.Dial("tcp", t.pluginAddr)
    if err != nil {
        // must not fail silently: the plugin may have died or hung while the listener is still up.
        // after consecutive dial failures, set the whole tunnel to "error" and notify, instead of closing client connections one by one.
        t.dialFailed(err)
        return
    }
    defer upstream.Close()
    relay(client, upstream) // bidirectional forwarding until either side closes
}
```

- A push takes about 0.5 seconds. Until it completes, the client connection just waits and the SSH handshake hasn't started, so there is no authentication failure.
- **This call is on the connection path, so it needs its own timeout, well under 60 seconds** (5–10 seconds recommended). A hung `SendSSHPublicKey` does three bad things at once: it stalls this SSH connection, lets the key expire by the time of a retry, and holds on to a connection count.
- **On failure, close the client connection immediately.** The SSH protocol has no way to send error text to the client, so "close quickly + write the reason clearly in the log + make it visible in the status" is the only workable combination — hanging is much worse than failing fast.
- **Don't read any bytes from the client.** The key push is triggered by the "connection arrived" event and doesn't depend on content. Once you read bytes to sniff the protocol (e.g. peeking at the SSH version banner), the bytes left in the buffer must be explicitly forwarded upstream, otherwise the SSH handshake silently loses bytes and fails in strange ways.
- When pushing, the app **reads only the public key file**. The private key is used by the user's SSH client or ssh-agent.
- A key push failure gets its own message with the specific reason, so the user doesn't just see `Permission denied (publickey)` from their SSH client.
- RDP tunnels don't push a public key.
- **Forwarding failures must be visible to the user**: when `net.Dial` to the plugin fails, don't silently close the client. The plugin process exiting is covered by the "session ends" table in 4.5, but when the plugin **hangs or becomes a zombie**, the process is still there and so is the listener — exactly the "listening but unable to forward" case the rollback in 4.5 is meant to avoid. So after consecutive dial failures (e.g. 3), set the tunnel state to "error", notify, and close the listeners.

**The app-managed key**
- The first time SSH is needed, the app generates an ed25519 key under `~/.ssh/ssm-tunnel/` (see 4.1). After generating it, the app never reads the private key again.
- By default the private key has no passphrase and is protected only by file mode 0600. The user can also set a passphrase at generation time, after which the SSH client or ssh-agent takes care of decryption, e.g. on macOS store it in the Keychain with `ssh-add --apple-use-keychain`.
- The user can also specify their own public key in the config (`defaults.ssh.public_key` or a tunnel's `ssh.public_key`); in that case the app only pushes it and doesn't rotate it. If the configured key has a certificate (e.g. one issued by a corporate SSH CA), or is a common default key like `id_*`, suggest switching to a dedicated key.
- **One key per device**; don't sync private keys between devices. If a device is lost, there is nothing to revoke on the instances; only that device's AWS sessions need revoking. Different devices with different public keys can also be told apart in CloudTrail.
- Pushing the same public key every time is fine. Security comes from IAM's control over pushes and the 60-second validity; there's no need to generate an ephemeral key each time.

**Rotation**
- No public key is stored on the instance, so rotation is purely local: after generating a new key, the next push uses the new public key, and the old one becomes invalid within 60 seconds at most. **There is nothing to update or revoke on any instance.** Established SSH connections are unaffected.
- The menu offers "Rotate", for one-click rotation when a leak is suspected. Periodic automatic rotation can also be enabled (`ssh.key_rotation: 30d`), **off by default**.
- File paths stay the same across rotation: write temporary files in the same directory first, then rename them over the private and public keys. The push lock is held during rotation, so no push uses the old public key while the client reads the new private key. The old key is deleted outright, not kept.
- The application log records the fingerprint of the public key used in each push, which can be matched against the `SendSSHPublicKey` records in CloudTrail to see which generation of key was used.
- **Tool compatibility**: tools that read the private key from the file path on every connection (OpenSSH, scp, rsync, VS Code Remote-SSH) need nothing after rotation. Tools that import the private key into their own keystore (e.g. Termius) need to re-import it after rotation, so send a notification as a reminder once rotation completes.
- The purpose of rotation is to shorten the window of "the private key leaked and the attacker later also obtained AWS credentials". It is defense in depth, not a critical measure, because the private key alone cannot log in.

**Host key verification**

The host key (`/etc/ssh/ssh_host_*_key` on the instance) and the user key the app pushes are two different things: the host key proves the server's identity to you, and the user key proves your identity to the server. The app only takes over the latter, so host key verification still has to be considered as usual.

**Record by instance ID, not by address and port.** Every tunnel's address is `127.0.0.1`; only the port differs. If records were keyed by `[127.0.0.1]:23001`, a host key mismatch would be reported as soon as that port was assigned to another instance. So the SSH commands and the SSH config snippet the app provides all include `-o HostKeyAlias=<instance ID>`. `man ssh_config` describes `HostKeyAlias` as "useful for tunneling SSH connections" — exactly this use.

**Records go in the default `~/.ssh/known_hosts`**, not a separate file. Because entries are stored by instance ID (`i-0a1b2c3d4e5f67890 ssh-ed25519 ...`), they can never clash with real host names; and the `Host i-*` ProxyCommand approach in Appendix 9.1 writes the same keys, so with both paths sharing one set of records there is never "the same instance recorded separately in two files and drifting apart later". The cost is that the app modifies a file shared with the user, so the cleanup operations below carry extra constraints.

Measured (connecting to an Ubuntu instance through a tunnel): both the ssh prompt and the `known_hosts` record use the instance ID, independent of the port.

```
Warning: Permanently added 'i-0a1b2c3d4e5f67890' (ED25519) to the list of known hosts.
known_hosts: i-0a1b2c3d4e5f67890 ssh-ed25519 AAAAC3NzaC1lZDI1NTE5...
```

**The first connection is still a trust prompt (TOFU), same as ordinary SSH.** With `HostKeyAlias`, the binding is "instance ID → host key", structurally equivalent to ordinary SSH's "host name → host key": confirm the first time, and afterwards a changed key is reported and refused. The prompt also shows the alias (the instance ID), not `127.0.0.1:23001`, so the user sees the usual context. So nothing extra is done here (see "Pre-populating known_hosts" in Section 8).

**When mismatches happen**, and how to handle them:

| Case | Description |
|---|---|
| Instance OS reinstalled in place | The instance ID stays the same but the host key changes, and ssh reports `REMOTE HOST IDENTIFICATION HAS CHANGED`. This is correct behavior; the old record must be cleared. Destroying and recreating an instance doesn't hit this, because the instance ID changes too |
| Port reassigned to another instance | Doesn't happen with OpenSSH, because records are keyed by instance ID. It does happen with the GUI tools described below, **logically exactly like two EC2 instances using the same EIP one after the other**; handle it the usual way |

**Cleanup entry points provided by the app**
- In the instance's submenu: "Forget Host Key". Use this after reinstalling an instance's OS in place.
- In the "SSH Config" submenu at the bottom of the menu: "Clean Up known_hosts", which removes the records of **instances that no longer exist**. "No longer exist" means **the tunnel is still in the config, but the instance is gone from AWS** (4.3: such tunnels stay in the config, labeled "Instance no longer exists", until the user removes them; removing them clears their entries as well), as determined by instance discovery results. This keeps it consistent with the "only instance IDs in the config" constraint below. Before running, list the entries to be removed for the user to confirm, and report how many were removed afterwards.
- "Clear All Host Keys": the scope is **the instance IDs of every tunnel in the config**, for when many instances were reinstalled in bulk. Again, list the entries first and then confirm. **There is no "clear all `i-*` entries"**: that would delete records written outside the app (the `Host i-*` usage in Appendix 9.1, other SSM tools), and would send every instance back to the first-connection trust prompt at once, which amounts to turning off host key verification in bulk.
- The CLI equivalents are `ssmt hostkey forget <name>`, `ssmt hostkey forget --stale`, and `ssmt hostkey forget --all`. This is deliberately not under `ssmt key` — `key` manages the user's own key (`show`, `rotate`), `hostkey` manages host key records, and mixing them would easily lead users to think `forget` deletes their own key.

**Because it modifies the user's shared `~/.ssh/known_hosts`, cleanup must satisfy these constraints**:

| Constraint | Description |
|---|---|
| Only entries shaped like instance IDs | The first field must fully match `^i-[0-9a-f]{8,17}$`, and the instance ID must appear in the app's own config. No other line is ever touched |
| Keep everything else as is | Comments, blank lines, and line order are unchanged; only the target lines are removed |
| Atomic write | Write a temporary file in the same directory first, then rename it over the original, keeping the original mode and owner |
| Back up before removing | Before each cleanup, copy to `~/.ssh/known_hosts.ssm-tunnel-bak`, keeping only the most recent copy |
| No `ssh-keygen -R` | Read and write the file directly in code, per rule 8 of Section 7, "no arbitrary commands" |
| Hashed entries | Some systems enable `HashKnownHosts`, making the first field `\|1\|<salt>\|<hash>`, which can't be matched by instance ID prefix. So the SSH config snippet the app generates explicitly sets `HashKnownHosts no`, guaranteeing that **entries written via the app are always plaintext**. Instance IDs are already stored in plaintext in the config file, so not hashing them loses nothing. When existing hashed entries are found, the app doesn't guess; it asks the user to handle them by hand |

**GUI tools are not protected by these mechanisms**: Termius, Royal TSX, WinSCP, PuTTY, and Cyberduck don't support `HostKeyAlias`; they have their own host key stores keyed by "host + port" and don't read `~/.ssh/known_hosts`. So they report mismatches when ports are reused, and can only be cleaned up in each tool itself; the app can't help. Certificate warnings in RDP clients (`mstsc`, Windows App) are the same — they are remembered by address. This should go into Appendix 9.4.

**Multiple terminals**: port forwarding itself supports several simultaneous connections (requires agent version ≥ 3.0.222). Every new connection goes through the flow above, and connections within 45 seconds reuse the same push. SSH client `ControlMaster` connection sharing is configured by the user; the app doesn't need to handle it.

### 4.7 Automatic Idle Disconnect

The app accepts all connections, so connection counts are tracked directly in-process, **with no polling**.

```go
// returns false if the tunnel is already closing; the caller must close this client connection right away
func (t *Tunnel) connOpened() bool {
    t.mu.Lock()
    defer t.mu.Unlock()
    if t.state != stateConnected {
        return false
    }
    t.active++
    t.idleTimer.Stop() // it's fine if Stop returns false (the timer already fired):
                       // the timer callback takes the same lock and changes state first
    return true
}

func (t *Tunnel) connClosed() {
    t.mu.Lock()
    defer t.mu.Unlock()
    t.active--
    t.lastActive = time.Now() // used by 4.5 to detect the server-side idle timeout
    if t.state != stateConnected {
        return // the tunnel is already closing; don't re-arm the timer
    }
    if t.active == 0 && t.idleTimeout > 0 {
        t.idleTimer.Reset(t.idleTimeout) // calls t.Stop(reasonIdle) when it fires
    }
}

// Stop must be idempotent: the idle timer, plugin exit, user actions, and UI disconnect can all trigger it.
// The first call changes state and records the end reason; later calls return immediately.

// When the tunnel is established: t.idleTimer = time.AfterFunc(t.startupGrace, func() { t.Stop(reasonIdle) })
```

| Rule | Description |
|---|---|
| Startup grace period | If there is no connection within `startup_grace` after the tunnel is established, disconnect automatically |
| Idle timeout | Timing starts when the last connection closes; default 30 seconds. RDP resolution changes or brief reconnects fall within this window |
| After an idle disconnect | **No automatic reconnect**; the menu shows "Idle disconnected". **Close the local listeners immediately**, so a client that connects again gets `Connection refused` right away instead of hanging until a timeout. `notify_on_idle` can be enabled to notify on disconnect; off by default |
| If you don't want automatic disconnects | Increase `idle_timeout`, or set it to 0 for a single tunnel. Whether to stay connected is the user's explicit decision; the app never rebuilds a session automatically after a disconnect |
| **The decision must be atomic** | The **check** `active connections == 0 && idle time >= idle_timeout` and the **state transition** must happen in the same critical section. Otherwise: the timer decides "0 connections, timed out" → unlock → a new connection is accepted right then → the timer goes on tearing down the tunnel → **the connection the user just made gets cut**. After switching to `stateDraining`, the accept path sees that state and rejects new connections |
| The criterion is connections, not traffic | An SSH session can stay silent for minutes while the user is still using it, and RDP may also go without packets for a long time. **Only the number of active connections on the local listeners matters**; timing starts only when the count drops from >0 to 0, and is reset as soon as a new connection is accepted |
| **`idle_timeout: 0` does not mean the tunnel never closes** | It only turns off the idle disconnect **on the app's side**. **The Session Manager service has its own idle timeout** (20 minutes by default, based on session traffic) and will still cut the session when no client is connected, and under the rules in 4.5 that is judged a "server-side idle timeout → no reconnect". The result: the user has explicitly turned off idle disconnect, yet the tunnel still dies quietly after 20 minutes. So: the config comments must say this; the menu and notifications must **distinguish "local idle disconnect" from "server idle disconnect"**, and the latter should add "you can raise the server-side idle timeout in the account's Session Manager preferences". These correspond to the two enum values `reasonIdle` and `reasonServerIdle` in 4.5 |
| A client stays connected but inactive | It is not disconnected; this is expected. An optional `max_duration` limit can be added later |
| Server-side timeouts | Session Manager itself has an idle timeout (20 minutes by default) and a maximum session duration, both in effect at once. Handle them separately per the rules in 4.5 |

### 4.8 Config Watching and Hot Reload

- Use fsnotify to watch **the directory containing the config file**, not just the file itself. Many editors save by writing a temporary file and renaming it, so watching only the file loses events. Debounce events by 500ms.
- After reading the new content, compute a hash first. If it matches what the app itself last wrote (scan results), don't notify.
- Validation passes: compare old and new configs by tunnel identity and notify "Config reloaded: N added / M changed / K removed".
  - Removed tunnels: disconnect if connected.
  - Changed tunnels: if connection parameters like `local_port` or `ssh` changed and the tunnel is connected, disconnect it first and don't reconnect automatically with the new config; changes to only `name` or `idle_timeout` take effect directly. When `name` changes, remind the user that **the SSH alias changes with it**, and targets saved in VS Code, scripts, or tools will break.
  - `rdp` block changed: connected tunnels are **not re-provisioned**; the change takes effect on the next connection. If `os_user` or `group` changed, require confirmation again per 4.11.
  - Any change that affects the SSH config snippet (tunnels added or removed, `name`, `local_port`, or `ssh` changed) regenerates `ssh_config` (see 4.10).
- Validation fails: keep using the last valid config, and give the error line number in the notification.
- The menu keeps "Reload", for triggering manually on network file systems where fsnotify is unreliable.

### 4.9 Startup, Self-Check, and Miscellaneous

- **Lock granularity** (corrects the earlier statement that "only one core can run per user", which contradicted 5.5 allowing multiple `ssmt connect`):

| Lock | Who takes it | Purpose |
|---|---|---|
| Uniqueness guaranteed by the UI layer | The platform's native single-instance mechanism | The core is a child process of the UI, so a unique UI means a unique manager. **No separate manager lock is needed** — one of the things "lifetime follows the UI" (see Section 2) eliminates |
| No global lock | Neither `ssmt connect` nor `ssmt serve` takes a global lock | Multiple `ssmt connect` processes can coexist; mutual exclusion comes naturally from port binding (see step 3 in 4.5). This is how several tunnels can be open at once |
| **Shared-state lock** | Held briefly by any operation that writes shared files | See below |

- **Shared-state lock**: `config.yaml`, `~/.ssh/known_hosts`, and the app-managed key can be touched by `serve` and the CLI at the same time. Any write operation (`scan --apply`, `key rotate`, `hostkey forget`, and the scan write in 4.3) first takes a file-based advisory lock and releases it after writing; `serve` re-reads the affected files after the lock is released (the config file via hot reload in 4.8; the key and known_hosts are re-read the next time they are used). Without this lock, the CLI's `key rotate` and a public key push in progress in `serve` would tear each other apart — the "push lock held during rotation" in 4.6 only works within one process; across processes a file lock is required.

  **The lock must be taken on a separate sidecar file** (`.../ssmt/state.lock`), **never on the protected file itself**. Because `flock` binds to **the inode, not the path**, and `config.yaml`, `known_hosts`, and the key are exactly the files we ourselves require to be replaced atomically via "write temporary file + rename" — once one is replaced, the old lock stays on the unlinked inode, and a second process gets the lock on the new inode anyway, so **mutual exclusion silently stops working**. The failure is silent — the second process reports no error, and both sides believe they hold the lock. A sidecar lock and "replace protected files by rename" don't conflict; they complement each other. The implementation needs a dedicated test that mutual exclusion still holds after the lock file is replaced or deleted.
- **`state.json` is not covered by this lock**; it uses **last-write-wins**. `serve` and multiple `ssmt connect` processes all write it (`pids/`, "show only once" flags, `AccessDenied` memory), and concurrent writes may overwrite each other, but it contains nothing that can't be rebuilt — the worst case is a notice shown once more or sequence numbers re-inferred from the config (see 4.1). Every write still goes through "temporary file + rename", so the file itself is never corrupted. Under `pids/` each tunnel has its own file, so there are no conflicts by construction.
- **Startup self-check**: check that `session-manager-plugin` exists and its version meets the minimum. If there are SSO profiles, also check that `aws` CLI v2 is available (the MVP uses it only for SSO sign-in). If anything is missing, show installation guidance at the top of the menu.
- **Sleep/wake and network changes**: after waking, check each tunnel's plugin process. Processes that have exited are retried as "other abnormal"; for expired credentials, prompt to sign in.
- **Launch at login (optional)**: `SMAppService` or a LaunchAgent on macOS, the registry Run key on Windows, XDG autostart on Linux.
- **Every external call needs its own deadline**, all derived from one root ctx. Without per-call deadlines, one hung call (stalled network, corporate identity prompt, paused VPN) **blocks the goroutine that issued it forever**, and that goroutine may be the one running credential refresh, session cleanup, or startup — after which only a restart recovers. Give operations that may be interactive a longer budget (`aws sso login` waits for the user to click in the browser; **without a timeout it hangs forever**), and read-only queries a short one.
  - Also **tighten the AWS SDK's built-in retryer**: by default it retries for a long time, and multiplied with our own retries it amplifies throttling.
- **About**: a small separate window. It shows the version (the tag when built on a tag, the commit for development builds; `CFBundleVersion` uses the commit count), whether the core is the same version as the app, whether the plugin version is verified and whether it is bundled with the app or installed locally, and the macOS version and architecture; "Copy Diagnostics" is for issues, with the user directory in paths replaced by `~` and no account IDs, instance IDs, or credentials; "Third-Party Licenses" selects the plugin's NOTICE and LICENSE in Finder (Apache-2.0 requires including them when distributing); the project homepage link is determined by `REPO_URL` at packaging time and hidden when empty. The copyright reads "© ssm-tunnel contributors", with no personal names.

### 4.10 Client Tool Support

Once the tunnel is up, what really needs to be delivered is: **any tool can connect using one fixed address**. Different kinds of tools hook in differently:

| Tool type | Examples | How to use |
|---|---|---|
| OpenSSH command line | ssh, scp, sftp, rsync | Through the SSH config snippet, connect by alias: `ssh docker-test`, `scp f docker-test:/tmp/` |
| IDE | VS Code Remote-SSH, JetBrains Gateway | Through the SSH config snippet; `docker-test` appears directly in the list |
| GUI SSH clients | Termius, Royal TSX, SecureCRT, PuTTY, MobaXterm | Create bookmarks by hand from "Connection Info". Some tools claim to import hosts from `~/.ssh/config`, but **whether they follow snippets pulled in by `Include` is not yet confirmed** (see 9.4 and Section 10) |
| GUI file transfer | Cyberduck, FileZilla, Transmit, WinSCP | Configure by hand from "Connection Info", with SFTP as the protocol |
| RDP clients | Windows App, mstsc | Enter `127.0.0.1:port` from "Connection Info"; the tool stores the user name and password itself |

Every method requires **the tunnel to be connected**. When the tunnel is down, connections fail immediately (see 4.7).

#### 4.10.1 Connection Info

Every tunnel's submenu has "Connection Info", and each item copies on click. The last item, "Copy All", copies a block of text that is easy to paste into documents or tickets.

SSH tunnels:

```
Host            127.0.0.1
Port            23001
User name       ubuntu
Private key     ~/.ssh/ssm-tunnel/id_ed25519
SSH alias       docker-test (requires Include, see 4.10.2)
HostKeyAlias    i-0a1b2c3d4e5f67890
SSH command     ssh -p 23001 -i ~/.ssh/ssm-tunnel/id_ed25519 -o HostKeyAlias=i-0a1b2c3d4e5f67890 -o HashKnownHosts=no ubuntu@127.0.0.1
scp command     scp -P 23001 -i ~/.ssh/ssm-tunnel/id_ed25519 -o HostKeyAlias=i-0a1b2c3d4e5f67890 -o HashKnownHosts=no <local file> ubuntu@127.0.0.1:<remote path>
```

RDP tunnels have only host and port, e.g. `127.0.0.1:23002`, plus two more items:
- A one-line note: "The user name and password come from the instance's own account system; the app is not involved (see Appendix 9.1.1)".
- "Copy Fleet Manager Link": a console deep link built only from the validated region and instance ID, **copied to the clipboard only, never opened in the browser**. Fleet Manager can connect without a password when you sign in to the console with IAM Identity Center, but it has its own limitations (see 9.1.1).
- When `rdp.provision_account` is enabled, "RDP User Name" (shown in plaintext) and "Copy RDP Password" (shown masked; the core writes the clipboard, see 4.11) are added.

Other tunnels (plain TCP, e.g. an HTTP service on port 8080) have host, port and address, plus "Remote port": the port on the instance, which unlike SSH (22) and RDP (3389) the kind doesn't imply.

The app **does not infer which kind of credentials to use from the profile type**: domain membership is only visible through SSM Inventory, and Inventory needs collection configured separately; whether Fleet Manager can go passwordless depends on how the user signs in to the console, which the app can't see. So it only states facts and makes no recommendation.

- Every value in the connection info comes from the config validated in 4.1, and is **only copied to the clipboard, never executed**.
- Copied commands **must include `-o HashKnownHosts=no`**: the `known_hosts` cleanup in 4.6 depends on "entries written via the app are always plaintext", and these commands don't go through the SSH config snippet, so on systems like Debian and Ubuntu that default to `HashKnownHosts yes` they would write hashed entries that the app could then never clean up.
- Next to the private key item, note that tools like Termius that import the private key into their own keystore need to re-import it after key rotation (see 4.6).
- Instructions for common tools (e.g. where to fill things in Termius, which protocol to choose in WinSCP) go in Appendix 9.4, not in the app.
- Once there is a CLI, provide `ssmt info <name>` and `ssmt info <name> --json` with the same content, for scripts.

#### 4.10.2 SSH Config Snippet (Include)

The app generates `~/.ssh/ssm-tunnel/ssh_config` from the config, writing one Host block per SSH tunnel that **points directly at the local tunnel and contains no `ProxyCommand` or any other directive that would be executed**:

```
# Generated automatically by SSM Tunnel. Do not edit by hand.
# Usage: add this line at the top of ~/.ssh/config
#   Include ~/.ssh/ssm-tunnel/ssh_config

Host docker-test i-0a1b2c3d4e5f67890
  HostName 127.0.0.1
  Port 23001
  User ubuntu
  IdentityFile ~/.ssh/ssm-tunnel/id_ed25519
  IdentitiesOnly yes
  HostKeyAlias i-0a1b2c3d4e5f67890
  HashKnownHosts no
```

- You can connect by either name or instance ID. **When one instance has several SSH tunnels** (e.g. the instance runs two sshd on 22 and 2222), those Host blocks get only the name, no instance ID: ssh uses only the first matching block for a given alias, so adding it would make `ssh <instance ID>` always go to whichever comes first. A notice is shown at generation time. Profile and region don't appear in the SSH config; the app handles them when establishing the tunnel, so no environment variables are needed and no per-account or per-region config either.
- The `Include` line must go at the **top** of `~/.ssh/config`, i.e. before the first `Host` block, otherwise it gets swallowed by the preceding `Host` block. The app **does not modify** the user's `~/.ssh/config`; it only offers "Copy Include Line" in the menu, and the user adds it themselves.
- **When it is generated**: checked once when the core starts (written only if the content differs), after `ssmt scan --apply`, after `config reload`, and every time `ssmt connect` starts. This way pure CLI users get the latest snippet without running `ssmt serve`. It is regenerated when the config changes (see 4.8). Writes go to a temporary file first and are then renamed. The first line of the file is the "generated automatically" marker; before writing, check for this marker, and if it is missing refuse to overwrite and tell the user, so hand-written content is never overwritten.
- Generation can be turned off with the config option `generate_ssh_config: false`; on by default. Without `Include`, the file has no effect at all.
- **Security constraints**: every value in the snippet comes from the config validated against the allowlist in 4.1. `name` allows only `[A-Za-z0-9._-]`, instance IDs and user names match regexes, ports are numbers, paths are fixed paths managed by the app, and **tag values never take part**. After generation, check again with a regex: every line must be one of the allowed keywords (`Host`, `HostName`, `Port`, `User`, `IdentityFile`, `IdentitiesOnly`, `HostKeyAlias`, `HashKnownHosts`) or a comment; otherwise the write is refused.

### 4.11 Windows RDP Credential Provisioning (Optional, Off by Default)

**Why it's needed**: if the instance was created **without specifying a key pair** (exactly this project's premise), the Administrator password can never be retrieved (see 9.1.1). If the instance is then neither domain-joined nor has a local account you know, the only option is to open an SSM shell by hand and run `net user` — the same kind of drudgery as pushing public keys by hand.

**Three hard constraints**

| Constraint | Description |
|---|---|
| **Off by default, enabled explicitly per tunnel** | You must write `rdp.provision_account: true` for the tunnel in the config. The app can't tell whether an instance is a domain member (that needs SSM Inventory, which is usually not enabled), so the user enables it instance by instance for suitable ones. Note that this **only guards against slips; it is not a security control** — the user can edit the config, and the real switch is the document ARN in IAM (see Section 6) |
| **Manages only the app's dedicated account** | The account name must have the `ssmt-` prefix (see validation in 4.1), so it **can never point at `Administrator`, a domain account, or any pre-existing account** |
| **The password never enters any log** | See the encrypted round trip below. The plaintext password exists only in the core's memory and the user's clipboard |

**How the account name is chosen**: three-level resolution: the tunnel's `rdp.os_user` → `defaults.rdp.os_user` → derived from the AWS caller identity.

The derivation takes the last segment of the ARN returned by `sts:GetCallerIdentity` (i.e. the role session name: the SSO user name for SSO; for `credential_process`-style tools, usually something like `<user name>-<role or suffix>`), lowercases it, removes characters outside `[a-z0-9._-]`, and forms `ssmt-<identifier>`.

**Truncation must add a short hash to avoid collisions**: Windows local user names are limited to 20 characters, `ssmt-` takes 5, leaving only 15 for the identifier. Plain truncation would make long names like `zhangsan1-devrole` and `zhangsan1-devroleadmin` derive the same account name, landing squarely in the "change each other's password" cell of the table below.

So **whenever truncation happens, use `ssmt-<prefix>-<4-hex-digit hash of the original identifier>`** instead (the first 2 bytes of SHA-256): the prefix is the identifier's first 10 characters, **with trailing `.` and `-` removed** (otherwise you'd get things like `ssmt-zhangsan1--1876`, and ending with `.` also violates the validation rule in 4.1). The total length is at most 20.

```
alice                  → ssmt-alice              # not too long, used as is
zhangsan1-devrole      → ssmt-zhangsan1-1876     # first 10 characters are "zhangsan1-"; removing the trailing "-" gives "zhangsan1"
zhangsan1-devroleadmin → ssmt-zhangsan1-4e63     # same prefix, different hash
li.wei.devrole-admin   → ssmt-li.wei.dev-aea7    # first 10 characters don't end in . or -, kept as is
```

The trade-off between the two defaults; teams can decide for themselves in `defaults.rdp.os_user`:

| | Fixed name (e.g. `ssmt-devuser`) | Derived from identity (the default when not configured) |
|---|---|---|
| Several people using one instance | They share one account, each connection rotates the password, and **they change each other's password** | Everyone has their own account; no interference |
| Auditing | The Windows event log shows only the same name; you can't tell who it was | The account name maps directly to a person |
| Predictability | Good: it's in the config, visible at a glance | Depends on the credential type; check the name shown in the menu on first use |
| Leftover accounts | At most one per instance | One per person who has used it |

**When to confirm**: the first time it is enabled for a tunnel, show a confirmation once stating the profile, instance ID, the account name to be created or reset, and the groups it joins; after the user confirms, record it in the state file. After that, connections **no longer show a dialog**, only a notification ("Set a new password for `ssmt-x`"), so users aren't trained to click OK without thinking. If `os_user` or `group` changes later, confirm again. Deleting accounts is destructive and **requires confirmation every time**, listing the account names to be deleted.

**Which group to join**: `rdp.group` is configurable, **defaulting to `Remote Desktop Users`** for least privilege.

| Value | What it allows | Cost |
|---|---|---|
| `Remote Desktop Users` (default) | RDP login, no administrative operations | Needs a config change when admin rights are required |
| `Administrators` | Admin rights immediately after login | Not needed in most cases; if the password leaks, what leaks is an administrator |
| `[Remote Desktop Users, Administrators]` | Both | Same as above |

Note: members of `Administrators` can RDP by default, so there's no need to also add `Remote Desktop Users`. AWS's own equivalent mechanism (Fleet Manager's Identity Center authentication) adds directly to `Administrators` — which is exactly why AWS warns "do not use on domain-joined instances".

**Flow** (runs at step 6 of the connection flow in 4.5)

1. The core generates a one-time RSA key pair (2048-bit) in memory, **never written to disk**.
2. Start an `AWS-StartNonInteractiveCommand` session via the SDK. The `command` parameter is PowerShell **from a fixed template**, with only two allowlist-validated values inserted: the account name and the RSA public key.
3. Instance-side script: if the account doesn't exist, create it and add it to each group listed in `group` → generate a strong random password with `RNGCryptoServiceProvider` (base64 of 18 random bytes, followed by a fixed `Aa1!` to guarantee Windows' default complexity requirements) → set it with `Set-LocalUser` → encrypt the password with the supplied public key (`RSACryptoServiceProvider.Encrypt($bytes, $true)`, i.e. OAEP-SHA1) → print the ciphertext as base64 to stdout. The script checks the `ssmt-` prefix of the account name again. All three inserted values (account name, group, public key XML) pass the allowlist first and are then placed into PowerShell single-quoted strings.
4. The core reads the ciphertext, decrypts it with the in-memory private key, and shows it in the tray. Neither the private key nor the plaintext is written to disk.
5. When the tunnel disconnects (`scramble_on_disconnect`, on by default), run the same script again but **don't decrypt; discard** the returned ciphertext, so the password just shown becomes invalid immediately (implemented with a public key whose private key is thrown away right after generation, so nobody can decrypt the ciphertext). **This also runs on idle disconnect (see 4.7).** When automatically reconnecting after the plugin exits abnormally, **credentials are not re-provisioned**; the password stays valid.

**Why the encrypted round trip is required**: testing showed that `ssm:ListCommands` **echoes Run Command `Parameters` verbatim**, and command output is stored too; `StartSession` request parameters also go into CloudTrail, and session logging (if the account has it enabled) records the whole session stream. So whether you use Run Command or a session, a password that appears in plaintext in parameters or output is effectively written into the audit log. Conversely, with only the public key (not sensitive) in the parameters and only ciphertext (undecryptable without the private key) in the output, both sides are clean.

In essence, this redoes EC2's scheme of encrypting the Administrator password with the key pair, except the key is one-time and exists only in memory.

**Why a session rather than Run Command**: users already have `ssm:StartSession` (tunnels need it), so only one more document ARN needs to be authorized, with no new `ssm:SendCommand` action — a smaller IAM surface. Session I/O also doesn't go into command history. The output is separated using the document's `separateOutputStream` parameter.

**The plaintext password never passes through the UI: the core writes the clipboard directly**

5.4 requires that RPC messages contain no credentials. The RDP password must follow this rule, so:

- The menu shows only a **masked placeholder** (e.g. `•••••••• ready`) and a "Copy RDP Password" action. The UI **never sees the plaintext**, and there is no "click to reveal" interaction.
- When the user clicks "Copy", the UI only sends a `tunnel.copySecret` command, and **the core writes it itself via the system clipboard API**. Throughout, the plaintext exists only in the core's memory and the system clipboard.
- The core clears the clipboard after 60 seconds, and before clearing it **first checks that the clipboard still holds that password**; otherwise it leaves it alone — so it doesn't wipe something else the user copied in the meantime.
- When the tunnel disconnects, the core immediately clears the password from memory, the placeholder in the menu disappears, and no history is kept.
- **The core must use the native system clipboard API** (`NSPasteboard` on macOS, `SetClipboardData` on Windows), not external commands like `pbcopy`, otherwise it violates rule 8 in Section 7.
- **The Linux CLI stage doesn't use the clipboard**: `ssmt connect` prints the password directly to the terminal. Taking clipboard ownership without a GUI requires connecting to X11/Wayland and running an event loop, which isn't worth the extra dependency.

The **RDP user name** is not a secret; it is passed over RPC as usual and shown directly.

**Failures and cases where it doesn't apply**
- If the script fails (the instance's password policy rejects the generated password, `group` doesn't exist, PowerShell is too old), **degrade rather than block**: the tunnel is still usable, and the notification includes the raw error returned by the instance.
- **Don't enable this on domain-joined instances.** AWS also explicitly advises against using its own equivalent mechanism (Fleet Manager's Identity Center authentication) on domain member instances, because granting local admin rights may override stricter settings from the domain; never use it on domain controllers. The documentation must say so, and a notice is shown once the first time it's enabled for a tunnel.
- Logs only record "set a password for account X at time T", **never the password itself**.
- **The scramble doesn't always run.** In the cases below it is skipped, leaving a just-shown, still-valid password on the instance:
  - the app crashes or is force-killed;
  - `ssmt connect` gets Ctrl-C twice or is force-killed — **a graceful exit waits for the scramble to finish** (with a timeout of a few seconds); a forced exit doesn't guarantee it;
  - the credentials have already expired, so that session can't be started. In this case it is only logged, with no error dialog.
  The impact is limited: the next connection rotates it. But nobody should be led to believe the password is guaranteed to be invalidated; the documentation must say so.

**Cleanup entry point**: once created, `ssmt-*` accounts stay on the instance. The instance's submenu offers "Delete `ssmt-*` accounts on this instance", and the CLI equivalent is `ssmt rdp forget <name>`. Before running, list the account names to be deleted for the user to confirm; **only accounts with the `ssmt-` prefix are deleted**, the same guardrail as the validation in 4.1. Automatic cleanup is listed among the hardening items in Section 8.

### 4.12 Sleep/Wake and Network Changes

Closing the laptop lid, switching WiFi, or toggling a VPN silently invalidates established sessions.

**Don't use "raw network changes" as the trigger.** macOS tears down network interfaces **before** suspending, so an ordinary sleep looks exactly like "the network changed". If tunnels are rebuilt as soon as an interface change is seen, the result is: **every healthy tunnel is killed at a moment when there is no network at all**, and each rebuild fails to reach SSM until it times out; everything was fine before sleep, and after waking not a single tunnel is connected.

**State machine** (three variables: last address set, whether pending, consecutive stable count):

1. Every 2 seconds, read the address set of all `UP` interfaces (compared after sorting)
2. Address set **changed** → record the new set, set `pending`, reset the stable count, **don't report** (restart the debounce window)
3. Unchanged and not `pending` → do nothing (a steady state is not a change)
4. Unchanged, `pending`, but **no routable address** → reset the stable count, **never report** (all interfaces down; stay pending until addresses come back)
5. Unchanged, `pending`, with a routable address → increment the stable count; only at **3** clear `pending` and report one change

"Routable" excludes loopback, link-local (`169.254.*`, `fe80::`), and unspecified addresses — **these are exactly what's left after the machine suspends, and treating them as a network is what causes the incident above**.

This "stay pending until addresses come back" mechanism is **all there is to sleep/wake handling**: no sleep events are watched; instead, "interfaces torn down before sleep" and "addresses back after wake" naturally merge into a single check that fires only after waking. The debounce window in step 5 also absorbs the multiple address-set flaps during a WiFi association or VPN handshake.

**One more case pure polling can't cover: wall-clock jumps**

After a short sleep, back on the same WiFi, DHCP renews the same lease → the address set is completely unchanged → the state machine above never fires, while the SSM session may already be dead. So add a fixed-interval timer that compares the actual increment of `time.Now()` with the expected interval each time; if the increment far exceeds the interval (e.g. by more than 30 seconds), conclude the machine just woke up and trigger a liveness check.

**When the wall-clock jump happens, the network may not be back yet**: on the first tick after waking the interfaces often aren't up, and checking immediately at that point is exactly the "tear down healthy tunnels while there is no network" incident above. So on a jump, if there is **no routable address, or the address set is changing**, don't report immediately; merge it into `pending` and report **once** after the stability condition in step 5 is met; only "address set unchanged and routable" (same lease after a short sleep) reports immediately.

**Every time-based decision uses wall-clock differences, never counts of timer fires** — `time.Ticker` stalls while the machine sleeps, and on a laptop closed every day, real elapsed time far exceeds the number of fires. This comes up several times in this document (idle check, wall-clock jumps, credential validity), and should be a project-wide convention.

**Both signals merge into the same entry point, which must be single-flight**: a network change and a wall-clock jump can fire almost simultaneously, and without single-flight protection tunnels would be rebuilt twice.

**Testability**: the polling interval, the stable-count threshold, and the "read the address set" function must all be injectable fields. With these three seams, problems that "can only be reproduced by actually sleeping a real machine" become millisecond-level unit tests — feed address sets tick by tick from a script, covering sequences like sleep teardown, WiFi flaps, and wake.

### 4.13 Three Layers of Liveness Probes

Three things that can break independently need three probes of different strength:

| Layer | What it probes | How |
|---|---|---|
| The core's local listener | Whether anyone is listening on the port | Bare TCP connect |
| The plugin's random port | Whether the plugin process is still serving | Bare TCP connect |
| End to end | Whether bytes actually get through to the instance | One real round trip through the tunnel |

**The easiest thing to get backwards**: **the core itself listens on `127.0.0.1:<port>`, so "can connect to the local port" is always true**, even if the SSM tunnel behind it is dead. Tunnel liveness must probe the plugin's random port or end to end, never the core's own listening port. This kind of bug is insidious: the probe connects to ourselves, so it always says "healthy".

**Slow is not dead.** On a high-latency link, a round trip that is **merely slow** and a session that is **already dead** look exactly the same to a probe. And each misjudgment costs a full `StartSession` plus waiting for readiness (and we push the SSH public key again) — so **the tunnel being unavailable is caused by the check itself**, and it sustains itself. Therefore:

- **End-to-end probe slow or failed**: record a miss, act only after 3 in a row, and **reset immediately** on success;
- **Connection to the plugin's random port refused**: this is conclusive (nobody is listening; the plugin is dead), no need to wait.

Note that our policy is the opposite of the reference design's: there, the probe decides whether to **restart**; for us it decides whether to **end** — if the plugin dies, end the tunnel and `TerminateSession`, with no automatic reconnect (see Section 2). For us, "end" is more honest than "restart".

Probes must be **injectable function fields**, and **return a human-readable reason even on success**; the menu and logs use that string directly.

## 5. Technology Choices

### 5.1 How Sessions Are Implemented

An SSM tunnel has two layers:
- **Control plane**: API calls like `StartSession`, implemented with the SDK.
- **Data plane**: a WebSocket to `ssmmessages` running SSM's binary protocol, including message framing, handshake, acknowledgment and retransmission, and smux multiplexing. This isn't in the SDK; it is implemented only in `session-manager-plugin`. The protocol has no public documentation.

| Option | Approach | Conclusion |
|---|---|---|
| ① CLI + plugin | Start an `aws ssm start-session` child process | Not adopted. Depends on two external programs, and errors can only be parsed from stderr |
| ② SDK + plugin + relay | The SDK handles the control plane, the plugin is started directly, and the app listens on the local port itself | **Adopted for the MVP.** AWS is responsible for protocol compatibility, the security review scope is small, and the relay solves idle detection and the timing of public key pushes |
| ③ SDK + embedded data channel | Compile the official plugin's data channel code in as a library, or implement the protocol ourselves | Consider later. Benefits: a single binary and no token on the command line; cost: tracking an undocumented protocol long-term |

The one drawback of option ② that can't be eliminated: **the token returned by `StartSession` appears in the plugin's command-line arguments** (see 7.1).

### 5.2 Overall Architecture: Core + Native UIs

```
┌──────── macOS ────────┐  ┌─────── Windows ───────┐  ┌──── Linux ────┐
│ Swift                 │  │ C#                    │  │ CLI only, for │
│ AppKit / SwiftUI      │  │ WPF                   │  │ now           │
│ menu, windows, notif. │  │ tray, windows, Toasts │  │               │
└───────────┬───────────┘  └───────────┬───────────┘  └───────┬───────┘
            │ stdin/stdout pipe (JSON-RPC, see 5.4) │          │
            ▼                          ▼                      ▼
     ┌──────────────── core (Go) · the same binary is also the CLI `ssmt` ───────┐
     │ credentials & sign-in · instance discovery · tunnels & relay · key push    │
     │ idle disconnect · config read/write & watch · SSH key management           │
     │ SSH config snippet generation · logging                                    │
     └──────────────────────────────────┬────────────────────────────────────────┘
                                        ▼
                          session-manager-plugin (bundled with the app)
```

**Why split it this way**: this app's UI is small (a menu, one or two dialogs, notifications), and the logic is all underneath. Splitting it means:
- Every platform gets the most native experience: colored menu text and SF Symbols icons, notifications with buttons, native windows, launch at login, Keychain. Cross-platform tray libraries (`fyne.io/systray`, Tauri, etc.) all fall short in these areas.
- The logic is written once, and behavior is consistent across platforms. The core is also the CLI and can be tested on its own.
- No need for Qt (heavy LGPL compliance burden, and conflicts with macOS signing's library validation) or any other cross-platform GUI framework.

**Core: Go**
- AWS SDK for Go v2 is mature, with native support for SSO, `credential_process`, and AssumeRole.
- The Node API of `gopkg.in/yaml.v3` preserves comments when modifying the config; `fsnotify` watches for file changes.
- `golang.org/x/crypto/ssh` generates ed25519 keys; network forwarding and child process management (process groups, Job Objects) are all straightforward.
- Compiled into a single binary per platform and architecture: macOS arm64/x64, Windows x64/arm64, Linux x64/arm64.

**Platform UIs**

| Platform | Technology | Notes |
|---|---|---|
| macOS | Swift, AppKit (`NSStatusItem` + `NSMenu`) + SwiftUI windows | Menus support colored text and SF Symbols; `UNUserNotificationCenter` supports notifications with buttons; `SMAppService` for launch at login; the app is `LSUIElement`, not shown in the Dock |
| Windows | C#, WPF + tray icon (`NotifyIcon` or H.NotifyIcon) | WinUI 3 has no tray control of its own, hence WPF; Toast notifications support buttons, but an app not packaged as MSIX must register an app identity (AUMID) to post them; without them, hints are the fallback (4.4); launch at login via the registry Run key or an MSIX startup task |
| Linux | Phase one provides only the `ssmt` CLI | Later, if needed, a simple tray with Go's systray or GTK; notifications through `org.freedesktop.Notifications`, checking the server's `actions` capability, with hints as the fallback (4.4) |

The UI layer is only responsible for: showing menus and windows, turning user actions into RPC calls, and showing the state and notifications the core pushes. **The UI does not read or write config files, does not call AWS, and does not handle any credentials or keys** — it can't even get the RDP password; copying the password is done by having the core write the clipboard itself (see 4.11).

**Packaging**
- macOS: the UI program goes under `SSM Tunnel.app/Contents/MacOS/`, `ssmt` and `session-manager-plugin` under `Contents/Helpers/` (executable code only; plain files there would break the signature's sealing), and the plugin's NOTICE, LICENSE, THIRD-PARTY under `Contents/Resources/session-manager-plugin/`. Every binary must be signed and the whole app notarized.
- **Pinned plugin version**: `third_party/session-manager-plugin/VERSION` (currently 1.2.835.0, the version whose argument format was tested in 4.5). `tools/fetch-plugin.sh` downloads the arm64 and x86_64 packages from AWS by version number and verifies three things — the downloaded packages' SHA-256 matches the committed `SHA256SUMS`, the binaries are signed with Amazon's Developer ID (Team ID `94KV3E626L`) and pass strict `codesign` verification, and the version number in the package matches — then merges them into a universal binary with `lipo` (each architecture keeps its own original signature; no re-signing). When upgrading, change `VERSION` and `plugin.TestedVersion` in the code together (a test checks this), and re-verify the argument format.
- Windows: MSIX or MSI installer, with all three programs Authenticode-signed.
- When the CLI is distributed on its own (e.g. via Homebrew or an organization's internal software distribution channel), `ssmt` and `session-manager-plugin` are distributed together.
- `session-manager-plugin` is under the Apache 2.0 license; keep the NOTICE file. The bundled pinned version is used by default; the config can switch to the version installed on the system.

### 5.3 Naming

| Where | Name |
|---|---|
| Project, repository, docs | `ssm-tunnel` |
| Tray app | `SSM Tunnel.app` on macOS, `ssm-tunnel.exe` on Windows (display name SSM Tunnel). The tray app is not on PATH, so it doesn't clash with the `ssm-tunnel` command from aws-ssm-tools |
| Core / CLI | `ssmt` (core and CLI are the same binary, see 5.2) |
| Config directory, environment variable | `ssm-tunnel` (see 4.1), `SSM_TUNNEL_CONFIG` |
| Bundle ID | `org.ssm-tunnel.app` (no personal account name; can be overridden with `BUNDLE_ID` at packaging time). After changing the bundle ID, the system treats it as a different app: login items and notification permissions must be granted again |

Before settling on the name, make sure `ssmt` isn't already taken: search Homebrew, PyPI, npm, and GitHub.

### 5.4 Communication Between UI and Core

**Transport**
- When the UI starts, it runs `ssmt serve --stdio` as a child process and exchanges JSON-RPC 2.0 messages over **stdin/stdout pipes**, one per line. stderr is used only for the core's own logs.
- Only the parent and child processes can access the pipes, and **no socket or port is listened on** — the safest form of IPC.
- Lifetime: when the UI quits, the pipe closes, and the core closes all tunnels and exits. If the core exits unexpectedly, the UI shows an error and offers "Restart".
- On startup they handshake first, exchanging protocol versions. If the versions differ, the core refuses to work and the UI suggests reinstalling. Core and UI are packaged together, so normally the versions always match.

**Requests (UI → core)**

| Method | Purpose |
|---|---|
| `hello` | Handshake, exchanging protocol version and core version |
| `state.get` | Get a full state snapshot: accounts, tunnels, SSH key, self-check results |
| `profile.login` / `profile.logout` | Sign in to or out of a profile |
| `discovery.scan` / `discovery.apply` | Scan instances; after the user confirms, write the selected instances to the config |
| `tunnel.connect` / `tunnel.disconnect` / `tunnel.disconnectAll` | Connect and disconnect tunnels |
| `tunnel.info` | Get connection info (see 4.10.1); the UI copies it to the clipboard. **The result does not include the RDP password** |
| `tunnel.copySecret` | Have the core write this tunnel's RDP password directly to the system clipboard (see 4.11). The UI only sends the command and never gets the plaintext |
| `sshkey.generate` / `sshkey.rotate` | Generate or rotate the app-managed key |
| `config.reload` / `config.path` | Reload the config; get the config file path, which the UI opens in the system editor |
| `settings.set` | Change preferences in the state file, e.g. whether to sign in automatically |

**Events (core → UI)**

| Event | Purpose |
|---|---|
| `state.changed` | Pushes incremental changes when state changes; the UI refreshes the menu accordingly |
| `notify` | Events the user should be notified of: credentials about to expire, public key push failed, config reloaded, idle disconnect, etc. Carries suggested action buttons, e.g. "Sign In Again", "Edit Config" |
| `confirm.request` | Operations that need user confirmation, e.g. RDP credential provisioning. This is a **request** from the core to the UI, and the UI replies `{ok}` |
| `log` | Events that don't need a notification but can be shown in a log view |

The full protocol (message format, each method's parameters and results, events, error codes, versioning rules) is in [`rpc-protocol.md`](rpc-protocol.md).

**Security constraints**
- The core validates every parameter again and **trusts no value from the UI**. For example, `tunnel.connect` only accepts IDs of tunnels already in the config.
- RPC messages contain no tokens, credentials, or private key material, and **the RDP password is no exception**: the UI can only send `tunnel.copySecret`, and the core writes the clipboard itself (see 4.11).
- Only when the CLI is later allowed to control a running core (see Section 8) will a local socket be opened, following the permission requirements described there.

### 5.5 CLI (`ssmt`)

The core and the CLI are the same binary. Phase one has only the CLI, so this command set is phase one's deliverable interface.

| Command | Purpose |
|---|---|
| `ssmt login [<profile> [--force]]` / `ssmt logout <profile>` | Sign in, sign out (see 4.2); `--force` signs an SSO profile in again even while the current sign-in is valid |
| `ssmt ls [--json]` | List all tunnels and their status |
| `ssmt scan <profile> [--all-regions] [--apply]` | Scan instances. By default only prints what would be written; with `--apply` it writes the config and records the regions that have instances into this profile's `regions`. When the config has no `regions`, scans every enabled region; when it does, scans only those, and `--all-regions` forces scanning all (see 4.3) |
| `ssmt connect <name> [--start]` | Establish the tunnel and forward in the **foreground**; Ctrl-C to exit. `--start` first starts a stopped instance (4.5); passing it is the confirmation |
| `ssmt start <name>` / `ssmt stop <name>` `[--yes] [--no-wait]` | Start or stop the instance behind a tunnel. Prints the instance, its Name tag, profile, account, region and state, and for `stop` the tunnels on that instance and those running in any ssmt process (from the process records, 4.5), then asks; `--yes` skips the question. Waits until the agent is online / the instance has stopped unless `--no-wait`; Ctrl-C stops waiting, not the instance. Instances are addressed only through tunnels in the config |
| `ssmt info <name> [--json]` | Print connection info (see 4.10.1). **No RDP password** — `--json` is often redirected to a file, so the password appears only once in the foreground output of `ssmt connect` |
| `ssmt key show` / `ssmt key rotate` | Show the fingerprint, rotate the key (see 4.6) |
| `ssmt hostkey forget <name>` / `--stale` / `--all` | Clear one instance's host key records; or clear records of instances that are in the config but no longer exist in AWS; or clear the records of every instance in the config. The latter two list the entries and ask for confirmation first (see 4.6). **Separate from `ssmt key`**: `key` manages the user's own key, `hostkey` manages host key records in `known_hosts`; they are completely different things |
| `ssmt rdp forget <name>` | Delete the `ssmt-*` accounts the app created on this instance (see 4.11) |
| `ssmt config path` / `reload` / `check` | Config file path, reload, validate only without running |
| `ssmt config prune [--yes]` | Remove the tunnels whose instance no longer exists, with their known_hosts entries (4.3). Checks every profile that has tunnels, lists what will be removed and asks; profiles that can't be checked are named and left alone |
| `ssmt doctor` | Startup self-check (see 4.9): plugin version, `aws` CLI availability, config validity, port usage, and known `AccessDenied` results (e.g. the account isn't authorized for RDP credential provisioning, see Section 6) |
| `ssmt version` | Version (the git tag it was built from), commit, UI ↔ core protocol version, Go version and platform; `--json` for scripts; `ssmt --version` is the same |
| `ssmt serve --stdio` | JSON-RPC service for the UI (see 5.4), not for users |

- **On idle timeout or server-side disconnect, `ssmt connect` prints the reason and exits** with a non-zero exit code. This is consistent with "when a session ends, it ends" (see Section 2), and leaves no idle process behind. To avoid being disconnected, use `--no-idle-timeout`, equivalent to `idle_timeout: 0`.
- There is **no `ssmt disconnect`**: `ssmt connect` is a foreground process, and Ctrl-C is the disconnect; leftover plugin processes are cleaned up automatically when the core starts (see 4.5). Disconnecting a tunnel owned by another process would need the CLI to control a running core, which Section 8 decided against; a version that only kills `ssmt connect` processes by pid would leave the menu's tunnels out and so be misleading.
- `ssmt connect` **does not take a manager lock**, so running one tunnel per terminal in several terminals is supported; commands that write shared files take the shared-state lock (both in 4.9).
- `ssmt connect` carries only one tunnel at a time. To open several at once, use several terminals or shell background jobs; managing many tunnels together is the UI app's job.
- Exit codes (tentative): 0 ended by the user, 1 config or argument error, 2 credential problem, 3 instance unreachable, 4 session ended abnormally.

## 6. Prerequisites

**Instance side**
- SSM Agent installed. Amazon Linux, recent Ubuntu, and Windows AMIs include it by default. Multiplexing requires Agent version ≥ 3.0.222.
- The instance role has the `AmazonSSMManagedInstanceCore` policy attached.
- The instance can reach the SSM service: through NAT, or VPC endpoints (the three of `ssm`, `ssmmessages`, `ec2messages`). The instance needs no public IP and no open inbound ports.
- SSH tunnels: the instance needs the `ec2-instance-connect` package, which official Ubuntu and Amazon Linux AMIs include by default. SSH allows key-based login only.
- Windows instances enforce NLA (Network Level Authentication).
- **RDP login credentials must be provided by the instance itself**; the app is not involved (see Section 2). The instance needs an account you can use: a domain account, an existing local account, whatever is available.
  - Note: **without a key pair you can't get the Administrator password.** The AWS documentation states that the default password is randomly generated by EC2Launch v2 / EC2Launch / EC2Config at first boot and encrypted with the key pair's public key, which you decrypt with the private key; with no key pair there is no public key to encrypt it, and `GetPasswordData` always returns empty. The official `AWSSupport-ResetAccess` also depends on a key pair, and requires stopping the instance and creating a temporary VPC.
  - For the available credential sources, and the Fleet Manager path that needs no password at all, see Appendix 9.1.1.
  - If the instance is neither domain-joined nor has a local account you know, you can enable **RDP credential provisioning** (see 4.11), in which the app manages a dedicated local account. It is off by default, must be enabled explicitly per tunnel, and **should not be used on domain-joined instances**.

**Local**
- `session-manager-plugin`: bundled with the app; users don't need to install it separately (see 5.2).
- Usable profiles in `~/.aws/config`, of the types in 4.2.

**Which actions the app needs**

These are **hard requirements of the app**: whatever is used must be authorized, and if one is missing the corresponding feature doesn't work.

| Action | Which feature uses it | If not authorized |
|---|---|---|
| `ssm:StartSession` (instance + `AWS-StartPortForwardingSession` document) | Establishing tunnels | The whole tool is unusable |
| `ssmmessages:OpenDataChannel` | Data channel | Tunnels come up but can't forward data |
| `ssm:TerminateSession` | Letting the server clean up the session immediately on disconnect | Sessions can only wait for the server-side timeout |
| `ssm:DescribeInstanceInformation`, `ec2:DescribeInstances` | Instance discovery (see 4.3); instance status in the menu (4.4); the connect preflight (4.5) | Scanning reports "Not authorized to list instances" and names the denied action; the menu can't show stopped or offline instances (notified once per profile); the connect preflight is skipped |
| `ec2:DescribeRegions` | Listing the account's enabled regions when the config has no `regions` (see 4.3) | Falls back to scanning only the profile's default region |
| `ec2:DescribeImages` (optional) | Guessing the login user of a stopped instance from its AMI name when scanning (see 4.3) | Stopped Linux instances are added without a login user; set `ssh.os_user` by hand |
| `ec2-instance-connect:SendSSHPublicKey` | SSH public key push (see 4.6) | SSH tunnels can't log in (unless the instance already has a usable public key); the notification names the action and the `ec2:osuser` condition |
| `ec2:StartInstances` (optional) | "Start and Connect" and `ssmt start` (see 4.5, 5.5) | Only starting is unavailable ("Not authorized to start the instance"); everything else works. Instances whose EBS volumes use a customer managed KMS key may also need `kms:CreateGrant` on that key |
| `ec2:StopInstances` (optional) | "Stop Instance…" and `ssmt stop` (see 4.4, 5.5) | Only stopping is unavailable ("Not authorized to stop the instance") |
| `ssm:StartSession` (`AWS-StartNonInteractiveCommand` document) | Windows RDP credential provisioning (see 4.11) | Only this feature is unavailable; everything else works |

**How scope is restricted (account, region, tags, ABAC) is the organization's decision when granting access; the app doesn't read it, judge it, or depend on it**, and works the same however it's drawn. For the choices when writing a permission set, see Appendix 9.5.

The policy below is a ready-to-use template, verified with the IAM policy simulator and tested end to end; the instance scope uses the simplest "account + region".

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Sid": "StartSessionOnInstances",
      "Effect": "Allow",
      "Action": "ssm:StartSession",
      "Resource": "arn:aws:ec2:<region>:<account>:instance/*"
    },
    {
      "Sid": "AllowedSessionDocuments",
      "Effect": "Allow",
      "Action": "ssm:StartSession",
      "Resource": [
        "arn:aws:ssm:*::document/AWS-StartPortForwardingSession",
        "arn:aws:ssm:*::document/AWS-StartNonInteractiveCommand"
      ]
    },
    {
      "Sid": "OwnSessionsOnly",
      "Effect": "Allow",
      "Action": ["ssm:TerminateSession", "ssm:ResumeSession", "ssmmessages:OpenDataChannel"],
      "Resource": "arn:aws:ssm:*:*:session/*",
      "Condition": {
        "StringEquals": { "ssm:resourceTag/aws:ssmmessages:session-id": "${aws:userid}" }
      }
    },
    {
      "Sid": "Discovery",
      "Effect": "Allow",
      "Action": ["ssm:DescribeInstanceInformation", "ec2:DescribeInstances", "ec2:DescribeRegions", "ec2:DescribeImages"],
      "Resource": "*"
    },
    {
      "Sid": "PushSshKey",
      "Effect": "Allow",
      "Action": "ec2-instance-connect:SendSSHPublicKey",
      "Resource": "arn:aws:ec2:*:<account>:instance/*",
      "Condition": { "StringEquals": { "ec2:osuser": ["ubuntu", "ec2-user"] } }
    },
    {
      "Sid": "StartStopInstances",
      "Effect": "Allow",
      "Action": ["ec2:StartInstances", "ec2:StopInstances"],
      "Resource": "arn:aws:ec2:<region>:<account>:instance/*"
    }
  ]
}
```

**Confirmed by testing** (running the full flow with a temporary IAM role that had only this policy attached, deleted afterwards):

| Item | Result |
|---|---|
| Discovering instances, pushing keys, establishing tunnels, and **actually forwarding data** | All passed, **no missing actions**. `ssmmessages:OpenDataChannel`, the biggest worry, is sufficient |
| `sts:GetCallerIdentity` | Needs no grant in the policy; any principal can call it |
| The session-id condition on `TerminateSession` | **Holds for assumed roles.** Note that the session ID (like `<role session name>-<random suffix>`) and `${aws:userid}` (like `AROA…:<role session name>`) are **literally completely different, yet the condition passes**, which shows the value of that implicit tag is the userid — so don't write `session/${aws:userid}-*` to guess the prefix |
| Whether the restrictions really take effect | Unauthorized documents, `osuser=root`, `ssm:DescribeSessions`, and `ec2:StopInstances` were all `AccessDenied` |
| Not verified | `AWS-StartNonInteractiveCommand`, used by 4.11 — the account had no Windows instance. Also, the instance restriction used in testing was an **explicit ARN**, not the tag condition below. `ec2:DescribeRegions` was added in v6.2 and `ec2:StartInstances` / `ec2:StopInstances` in v6.3 / v6.4; none has yet been run with a role that has only this policy (they work in testing with Admin credentials) |

Testing also turned up a pitfall that matters for the implementation: **every SDK call must pass the region explicitly**; don't rely on `AWS_DEFAULT_REGION` or the profile's default region — the first test failed because of this, with `DescribeInstances` reporting `InvalidInstanceID.NotFound` and `DescribeInstanceInformation` returning empty, the same pitfall hit earlier while investigating `TargetNotConnected`.

Some easy mistakes when writing this policy:

| Point | Description |
|---|---|
| **Instances and documents must be in two separate statements** | `StartSession` performs authorization checks on the instance and the document **separately**. If the document ARN and instance ARN are in the same statement with a tag condition, the condition fails when the document is checked and the whole request is denied. Tested in the IAM simulator: the decision for the document ARN is `implicitDeny` |
| **The condition key is `ssm:resourceTag/`** | This is a key specific to Session Manager, not the global `aws:ResourceTag/` |
| **Don't leave out `ssmmessages:OpenDataChannel`** | The data channel needs it, and every user-side AWS example includes it |
| **"Only your own sessions" matches `ssm:resourceTag/aws:ssmmessages:session-id` against `${aws:userid}`** | Don't guess the session ID format with `session/<prefix>-*`. Also, `${aws:username}` works only for long-term IAM users and **can't be used with SSO or AssumeRole**; you must use `${aws:userid}` |
| `ssm:ResumeSession` isn't actually needed | This design never resumes sessions; AWS's examples include it because the Session Manager console uses it. It can be removed for least privilege; keeping it just lets users take over sessions in the console |
| `StartStopInstances` is optional | Needed only for "Start and Connect", "Stop Instance…", `ssmt start` and `ssmt stop` (see 4.5, 5.5). These are the only EC2 writes in the policy; drop the statement, or one of its two actions, if users shouldn't start or stop instances. Use the same instance scope as `StartSessionOnInstances`, so whoever can start an instance can also connect to it |
| `AWS-StartNonInteractiveCommand` | Needed only if Windows RDP credential provisioning is enabled (see 4.11). Remove this ARN if you don't use the feature. Note that it amounts to "run arbitrary commands on the instance" — but `ssm:StartSession` already amounts to admin rights (see Section 7), so this isn't privilege escalation; it only widens the app's own impact from forwarding bytes to running commands |
| **Instance scope defaults to account + region, not tags** | See Appendix 9.5 for the reasons and other options |

If the organization requires custom session documents, a document name per profile can be specified in the config later.

## 7. Security Baseline (Mandatory Even for the MVP)

1. **Listen only on local loopback addresses**: the app listens on `127.0.0.1` and `::1`, and the plugin's random port is also loopback only. No external addresses are ever listened on.
2. **Store no AWS credentials or passwords.** Config and state files contain only profile names, no tokens; RDP and SSH login credentials are managed by the user's own tools. For the SSH key the app manages itself, see the next item.
3. **Manage only the app's dedicated key**: the key lives in `~/.ssh/ssm-tunnel/`, directory 0700, private key 0600; the user's other private keys are never read; once generated, this private key is never read again, and pushes use only the public key.
4. **Don't touch existing identities on the instance**: no domain join, no changes to `Administrator`, domain accounts, or any pre-existing account. RDP credential provisioning is off by default, and when enabled it manages only the app's dedicated `ssmt-*` accounts; **the password is never written to disk, never logged, and never reaches CloudTrail** (see 4.11).
5. **Strictly limit scope when modifying files shared with the user**: only entries in `~/.ssh/known_hosts` that are shaped like instance IDs and are in the app's own config are ever removed, with a backup first and an atomic write (see 4.6); `~/.ssh/config` is **never modified** — the app only provides the `Include` line for the user to add (see 4.10.2).
6. **Static-key profiles are not offered**; only SSO, `credential_process`, and AssumeRole with those as the source are allowed.
7. **The config identifies instances only by instance ID.** Tags are for display only and must be character-filtered; tags never take part in building commands or in matching instances.
8. **Never run arbitrary commands.** The only external processes are `session-manager-plugin` and, for `ssmt login`, the browser opener (plus `aws sso login` with the fallback `SSMT_SSO_LOGIN=aws-cli`), started with argument arrays, never through a shell; all arguments are validated by the rules in 4.1. The generated SSH config snippet contains only data, with no `ProxyCommand`, `LocalCommand`, `Match exec`, or any other directive that would be executed (see 4.10.2).
9. **Never map local port 3389** (see 7.1).
10. **Never log tokens or the `StartSession` response**; logs must be rotated.
11. **Automatic idle disconnect**, to shorten the window during which tunnels are exposed.
12. **Actions that modify the instance must be confirmed first**, and the confirmation dialog must say what is changed on which instance. Currently there are four: RDP credential provisioning (see 4.11), deleting `ssmt-*` accounts, and starting or stopping an instance (see 4.5). Pushing the SSH public key doesn't count — it is only injected into IMDS for 60 seconds, never written to disk, and is by nature part of authentication itself.
13. **`ssm:StartSession` effectively equals root**: `ssm-user` has passwordless sudo, and users who SSH in through a tunnel usually have sudo too. So authorization must be scoped per instance in IAM (see Section 6).
14. **Client-side config options only guard against slips, not deliberate actions.** The config file is in the user's hands, and any "switch" can be changed. The only real boundary is IAM: if an instance or a session document isn't authorized, the feature is completely unavailable (see "Per-environment permissions" in Section 6). So never design any config option as a security control.

### 7.1 Known Pitfalls

| Problem | Description |
|---|---|
| RDP to local port 3389 on Windows | Rejected by `mstsc`, so the local port can't be 3389 |
| No UDP | SSM port forwarding supports only TCP; RDP falls back to TCP automatically |
| Old Agents don't support multiplexing | One session can carry only one TCP connection |
| Limited bandwidth | Transferring large files over SSM is slow |
| `TargetNotConnected` is ambiguous | A wrong region, an instance not registered with SSM, and an offline instance all produce this error. So check `PingStatus` before connecting (see 4.5) |
| Session token appears in command-line arguments | The plugin's launch arguments include the `StartSession` response, visible to other users on the same machine via `ps`. The token is short-lived, which is acceptable on a single-user machine; option ③ would eliminate this |
| Loopback ports have no authentication | While a tunnel is open, any process on the machine can connect to the app's port and the plugin's random port, but still has to pass the remote host's SSH or RDP authentication. Idle disconnect shortens the exposure |
| Public key valid for only 60 seconds | Hence pushed as each connection comes in, not when the tunnel is established (see 4.6) |
| Host key verification | Tunnel addresses are all loopback, so `HostKeyAlias` must be used to record by instance ID in `~/.ssh/known_hosts`, otherwise port reuse causes false alarms (see 4.6). The first connection is still a trust prompt, same as ordinary SSH. **GUI tools and RDP clients don't support this mechanism**; they remember host keys or certificates by address, and can only be cleaned up in each tool itself |
| SSH over SSM doesn't record session content | SSM only sees encrypted SSH data, and CloudTrail records only session start and end. When command-level auditing is needed, use an SSM shell (`aws ssm start-session`), which can record the full session content to S3 or CloudWatch Logs |

## 8. Discussed but Not Implemented for Now

| Feature | Why not / what to watch for if done later |
|---|---|
| On-demand sessions (call `StartSession` only when a connection comes in) | The port would stay listening permanently, which is only safe with process identification and first-connection confirmation. Also, each session takes 1–2 seconds to establish, which hurts RDP reconnects |
| Standby state (keep the local listener after an idle disconnect and rebuild the session automatically when a connection comes in) | **Decided against.** When a session ends, it ends, consistent with `aws ssm start-session` and `aws sso login`; ports listen only while the user is actively connected. The alternative is to raise `idle_timeout`, or set it to 0 |
| Password on the local listener | Pure TCP forwarding can't carry a password, and SSH and RDP clients don't support one; the real protection is the remote host's authentication |
| Process identification + first-connection confirmation | Only needed for on-demand sessions. If done, remember authorizations by **code-signing identity**; generic tools like `ssh`, `nc`, `curl`, `powershell` can only be "allowed once" |
| Matching instances by tag | Tags are untrusted: anyone with tagging permission can tag an instance they control with the target name. Current instance discovery uses tags only as display names, and instances are identified by instance ID |
| SSH config with directives, `.rdp` files, opening tools | Writing tag values into directives like `ProxyCommand` in SSH config leads to **local command execution**; writing them into `.rdp` leads to drive redirection or a changed target address. Currently only a data-only SSH config snippet is generated (see 4.10.2) |
| Opening SSH / SFTP / SSM Shell in a terminal | **Decided against.** With the SSH config snippet and connection info, command-line users can just run `ssh docker-test` or `aws ssm start-session` themselves; launching the system terminal requires passing a command string, which on macOS must go through a shell, with injection risk |
| `ssmt proxy` as a `ProxyCommand` | Worth considering once there is a CLI: no tunnel needs to be set up in advance, and each ssh establishes a session on demand via `AWS-StartSSHSession`. The ProxyCommand contains only `ssmt proxy` and a validated alias |
| "Upload File…" | Choose a local file with the system file picker, upload only to a fixed directory, run scp in the background. Downloads would need the user to type a remote path, with injection risk, so not done |
| URL scheme, custom command templates | Any web page could trigger them; command injection risk |
| ~~Native SSO sign-in~~ | **Done** (v0.3): device authorization with `ssooidc`, token in the CLI-compatible `~/.aws/sso/cache` (see 4.2). The browser-callback (PKCE) flow, which needs a local loopback port, is not implemented |
| Embedded data channel (option ③) | See 5.1 |
| Pre-populating `known_hosts` (reading the instance's host public key via SSM to skip the first trust prompt) | **Decided against.** With `HostKeyAlias`, the "instance ID → host key" binding is structurally equivalent to ordinary SSH's "host name → host key", and a first-use trust prompt is standard SSH practice. Nor does it lower the bar for attacks: a program able to grab the local port is already running as the current user and can read the 0600 private key and the SSO cache anyway. And the mechanism doesn't help GUI tools (they don't read `known_hosts`). If done later, use an `AWS-StartNonInteractiveCommand` session running a hard-coded `cat /etc/ssh/ssh_host_*_key.pub`; IAM needs to authorize that document ARN as well, and Windows instances must be skipped |
| Hardening Windows RDP credential provisioning | Worth considering later: disable the account on disconnect (`/active:no`) instead of only changing the password; automatically delete `ssmt-*` accounts that are no longer used; make provisioning a separate permission, distinct from tunnel permission |
| Local ports only ever grow (retired ports not reused) | **Decided against.** Port reuse causing GUI tools to report host key mismatches is logically the same as two EC2 instances using the same EIP one after the other, a routine situation in the cloud; the user just clears the record in the tool. Introducing a port high-water mark and extra state for this isn't worth it |
| The app acting as ssh-agent | The private key never touches disk and lives in the system keychain; on macOS it can go into the Secure Enclave, where it can't be exported. The app provides an agent socket (`SSH_AUTH_SOCK` on macOS and Linux, a named pipe on Windows), and rotation is transparent to every tool that supports agents. Costs: complex to implement; any process on the machine that can run as the current user can borrow the agent to sign; not all GUI tools support agents; the Secure Enclave supports only ECDSA P-256, and whether EC2 Instance Connect accepts such keys must be confirmed first |
| CLI controlling a running core (local socket) | **Decided against.** Per "the core's lifetime follows the UI" in Section 2, there is no resident process to control. This saves not only the socket itself but the whole chain it drags in: socket permissions and peer verification, auth tokens, liveness probing and cleanup of stale socket files (unconditional deletion combined with a failed single-instance guard produces a split state where two cores both believe they're "healthy"), the 104-byte path limit of macOS `sockaddr_un`, and the fallback path forced by "the socket might fail to bind" — that fallback path would force the client to **duplicate the core's decision logic**, and two copies of logic inevitably diverge. For `ssmt status` to see tunnels running in the UI, use the read-only approach below |
| `ssmt status` reading the state of the UI's core | Can be done later, **without IPC**: the core writes a state snapshot atomically to the state file (temporary file + rename), and `ssmt status` reads the file directly. Read-only, no socket, no permission issues; the cost is a few seconds of latency and no ability to send commands, which is enough for "taking a look". To send commands, click in the menu |
| Standalone background daemon / system service registration | **Decided against** (see Section 2). This also saves: daemonization (Go can't `fork` cleanly; it can only re-exec + `Setsid`, and the parent must wait for the child's readiness signal before reporting success), service manager restart policies, and **encoding "was it stopped by the user" in the exit code** — under policies like launchd's `KeepAlive{SuccessfulExit: false}`, a user-initiated stop and a SIGTERM from the system are the same signal and can't be told apart, so an extra "stop marker file" is required, otherwise after being killed by the system it **silently stays dead and is never started again** |
| Cross-platform GUI frameworks (Qt, wxWidgets, Tauri, `fyne.io/systray`, Avalonia, etc.) | **Decided against**; native UIs per platform instead (see 5.2). Qt is LGPLv3, requiring dynamic linking and providing source code, and it conflicts with macOS signing's library validation; the other frameworks each fall short on colored menus, notifications with buttons, or window capabilities. The UI layer is thin, so the cost of writing it separately per platform is acceptable |
| Team-shared config | If done, the shared file may contain only data, never commands, and must be protected against tampering |
| Starting stopped instances | This is a write operation; not in the MVP |

## 9. Appendix

### 9.1 Using SSM Directly, Without This App

```bash
# interactive shell (logs in as ssm-user, with passwordless sudo)
aws ssm start-session --profile <profile> --region <region> --target i-xxx

# port forwarding
aws ssm start-session --profile <profile> --region <region> --target i-xxx \
  --document-name AWS-StartPortForwardingSession \
  --parameters portNumber=22,localPortNumber=22001

# reach private resources through the instance as a jump host (e.g. RDS)
aws ssm start-session --target i-xxx \
  --document-name AWS-StartPortForwardingSessionToRemoteHost \
  --parameters host=mydb.xxx.rds.amazonaws.com,portNumber=5432,localPortNumber=15432
```

**SSH over SSM**: no tunnel needed; suits tools that read SSH config, like VS Code and scp. First generate a dedicated key with `ssh-keygen -t ed25519 -f ~/.ssh/ssm_ed25519`, then add to the end of `~/.ssh/config`:

```
# macOS / Linux
Host i-*
  User ubuntu                    # ec2-user for Amazon Linux
  IdentityFile ~/.ssh/ssm_ed25519
  IdentitiesOnly yes
  ControlMaster auto             # several terminals share one connection (not supported on Windows)
  ControlPath ~/.ssh/cm-%C
  ControlPersist 10m
  ProxyCommand sh -c "aws ec2-instance-connect send-ssh-public-key --instance-id %h --instance-os-user %r --ssh-public-key file://$HOME/.ssh/ssm_ed25519.pub >/dev/null && aws ssm start-session --target %h --document-name AWS-StartSSHSession --parameters portNumber=%p"
```

Specify the profile and region with environment variables when connecting, e.g. in fish: `env AWS_PROFILE=global AWS_REGION=ap-northeast-1 ssh i-xxx`.

Windows has no `sh`, so `ProxyCommand` has to run via `powershell.exe -Command "...; ..."` instead. This approach requires: the `ec2-instance-connect` package on the instance; IAM permissions including `ec2-instance-connect:SendSSHPublicKey`, with the user name restricted by an `ec2:osuser` condition.

`ControlMaster` connection sharing is implemented with a socket file on the local machine: any process on the machine that can run as your user can borrow it to log in to the instance, without the private key. Enable it only on a personal computer.

#### 9.1.1 RDP Login Credentials for Windows Instances

**The problem**: RDP authentication goes through Windows' own account system (NTLM/Kerberos, via CredSSP/NLA); the protocol has **no concept of public key authentication**, Windows logon has no hook like sshd's `AuthorizedKeysCommand`, and **EC2 Instance Connect only supports Linux**. So SSH's "push a temporary public key" approach can't be carried over.

And the default Administrator password is randomly generated by EC2Launch v2 / EC2Launch / EC2Config at first boot and encrypted with **the key pair's public key**; with no key pair there is no public key to encrypt it, and `GetPasswordData` always returns empty. The official `AWSSupport-ResetAccess` also still depends on a key pair, and it stops the instance, creates a temporary VPC, and leaves two AMIs behind.

The sources below are **listed as peers; use whatever is available**. The app does not create, modify, or provision any account or password (see Section 2).

| Source | What it needs | Through the tunnel? | Notes |
|---|---|---|---|
| Domain account | The instance is joined to AD or AWS Managed Microsoft AD | ✅ | Independent of the profile type. **The app does not join instances to a domain**; that is an infrastructure-level decision |
| Existing local account | You already know the account and password | ✅ | The most direct |
| Create a new local account | A one-time operation; see the steps below | ✅ | The fallback, usable in every case. **The app can do this automatically**, see 4.11 |
| Fleet Manager Remote Desktop | Console sign-in via **IAM Identity Center** | ❌ Amazon DCV in the browser | **Needs no password at all**, but has a string of limitations, see below |

**Create a new local account** (an SSM shell needs neither a tunnel nor credentials; on Windows, sessions run as `ssm-user` by default, which is in the Administrators group):

```powershell
# local: open an SSM shell
aws ssm start-session --profile <p> --region <r> --target i-xxx

# inside the session:
net user devadmin "<temporary strong password>" /add
net localgroup Administrators devadmin /add
```

⚠️ **If the account has Session Manager session logging enabled** (to S3 or CloudWatch Logs), the password you type in the session is recorded in full. So set a temporary password and change it right after the first RDP login, or use `Set-LocalUser` with a SecureString read interactively.

**Fleet Manager Remote Desktop**: three authentication methods — type Windows credentials by hand, upload the key pair's `.pem`, or **IAM Identity Center**. The third needs no credentials at all; in the documentation's words, "you can connect to your instances without providing additional credentials".

How it works is worth knowing: **when authenticating with Identity Center, Fleet Manager creates a local account on the instance named after the SSO user name and adds it to the Administrators group, and this account remains after the connection ends** (under the hood it uses `ssm:SendCommand` to run the `AWSSSO-CreateSSOUser` document).

| Aspect | Fleet Manager (Identity Center authentication) | This app's RDP tunnel |
|---|---|---|
| Credentials | Not needed | Provided by the instance's account system |
| Client | Browser (Chrome / Edge can paste text both ways; Firefox can only copy from the instance to local) | Local `mstsc` / Windows App |
| Session length | **At most 60 minutes**, disconnects after 10 minutes idle, can be extended manually | No such limit |
| Concurrency | **5** per account per region by default (can be raised to 50 on request) | Limited by Windows' own license of two administrative sessions |
| Multiple monitors, local drive and printer redirection | Not supported | Supported |
| Input methods | **English input only** | Normal |
| Applicability | Only when the account's console sign-in goes through Identity Center. Not usable with `credential_process`-style tools | Any profile type |
| Other limitations | Agent must be ≥ 3.0.222; Identity Center must be in the same region as the instance; SSO user names ≤ 16 characters, only letters, digits, and `.` `-` `_` (`+` `=` `,` cause failure, and `@` and everything after it is truncated); **not allowed on domain controllers**, and AWS also **advises against using it on domain-joined instances**, because the admin rights it grants may override stricter settings from the domain | — |

So the two paths are not substitutes for each other: if the instance is already domain-joined, use a domain account, and don't bypass it with Fleet Manager's SSO authentication; when you need a local client, multiple monitors, non-English input (e.g. Chinese), or long sessions, use this app's tunnel.

**This project's conclusion**: the team's Windows users need a local client, so both the RDP tunnel and the credential provisioning in 4.11 are in scope; Fleet Manager is documented here only as a reference path.

### 9.2 Open-Source Tools for Reference

| Tool | Description |
|---|---|
| gossm | Written in Go; interactive TUI with shell, ssh, scp, and port forwarding |
| aws-gate | Written in Python; connects by name, with a built-in ssh-proxy |
| aws-ssm-tools | Written in Python; provides commands like `ssm-session`, `ec2-ssh`, `ssm-tunnel` |
| ssm-session-client | An SSM data channel implementation in Go; a reference for option ③ |
| basti | Specifically for connecting to RDS or ElastiCache through SSM |
| Leapp | A desktop app that manages multi-account credentials and can start SSM sessions directly |
| AWS Toolkit for VS Code | Official extension that can open SSM terminals directly |

Before using any third-party tool within an organization, make sure it complies with that organization's third-party software policy.

### 9.3 Checklist Before Rollout

- Name an owner for the tool and complete a security review (the tool handles credentials, opens local listening ports, and pushes SSH public keys).
- `session-manager-plugin` is bundled with the app: comply with the Apache 2.0 license and keep the NOTICE file; on macOS the embedded binary must also be signed and notarized.
- Decide on distribution channels: the CLI can be distributed via Homebrew or GitHub Releases; the macOS and Windows apps can go through the organization's software distribution system (MDM, etc.).
- First make sure there isn't an existing tool that can be used or extended directly. For Windows instances, also evaluate whether Fleet Manager's browser RDP meets the need.
- No telemetry is collected by default.
- Prepare uninstall instructions: after the app is removed, the `~/.ssh/ssm-tunnel/` directory and the `Include` line in `~/.ssh/config` remain. When `Include` points at a nonexistent file, OpenSSH **silently ignores it** (verified), so no error occurs, but the documentation should still give cleanup steps.

### 9.4 Configuration Notes for Common Tools

Below are the generic values for manual configuration; every value can be copied from "Connection Info" (see 4.10.1). The exact locations in each tool's UI are to be confirmed one by one in actual use and filled in later.

| Tool | Protocol / type | Host | Port | User name | Authentication | Notes |
|---|---|---|---|---|---|---|
| Termius | SSH | 127.0.0.1 | Tunnel port | The instance's login user | Import `~/.ssh/ssm-tunnel/id_ed25519` | The private key is imported into Termius and must be re-imported after rotation. Whether it supports importing hosts from `~/.ssh/config` is to be confirmed |
| Royal TSX | SSH (Terminal) | 127.0.0.1 | Tunnel port | Same as above | Private key file | Whether it reads the private key file path or imports the key is to be confirmed |
| PuTTY | SSH | 127.0.0.1 | Tunnel port | Same as above | The private key must first be converted to `.ppk` with PuTTYgen | Must be converted again after rotation |
| WinSCP | SFTP | 127.0.0.1 | Tunnel port | Same as above | Private key file (can read OpenSSH format directly; offers to convert) | |
| Cyberduck / Transmit / FileZilla | SFTP | 127.0.0.1 | Tunnel port | Same as above | Private key file | |
| VS Code Remote-SSH | — | `docker-test` (SSH alias) | — | — | — | Requires `Include` of the config snippet first (see 4.10.2) |
| Windows App / mstsc | RDP | 127.0.0.1 | Tunnel port | Windows account; `ssmt-*` when credential provisioning is on (see 4.11) | Password, saved by the tool; with credential provisioning the password changes on every connection, so don't let the tool remember it | The local port can't be 3389 (see 7.1) |

**About host keys and certificates**: none of the GUI tools above support `HostKeyAlias`; they store host keys (certificates for RDP) in their own stores keyed by "host + port", and don't read `~/.ssh/known_hosts`. So after a port is reassigned to another instance, these tools report an identity mismatch — the same situation as two EC2 instances using the same EIP one after the other. **The old records can only be deleted in each tool itself**; the app's "Clean Up known_hosts" only acts on `~/.ssh/known_hosts` and can't help them.

### 9.5 Choices When Writing a Permission Set (the App Doesn't Depend on Them)

This section is for **whoever writes the permission set**. **The app depends on none of the choices here**: it only requires the actions in Section 6 to be allowed, and works the same however the scope is drawn.

**How to restrict instance scope**

Only three things can restrict `ssm:StartSession`, each with its own use:

| Approach | Strength | When to use |
|---|---|---|
| **Account + region** (default) | **A real boundary**; users can't change the account ID or region | Sufficient when one account is one trust domain. This is also the natural outcome of AWS's recommended model of one account per environment |
| Explicit instance ARNs | Strongest, with no indirection | Few, stable instances; unmaintainable once there are many |
| `ssm:resourceTag/<key>` condition | **Only as strong as `ec2:CreateTags`** | Needed only when one account mixes several access levels |

**Why tags aren't the default.** A tag condition is self-referential: whoever can tag instances can bring their own instances into the authorized scope. Many teams grant `ec2:CreateTags` to developers, in which case the tag condition looks like a lock while everyone has the key — exactly the "writing something that can't stop anything as a boundary" that rule 14 of Section 7 warns against. To use tags, you must also tighten `ec2:CreateTags`, and understand that its strength **never exceeds** that permission.

**Why you can't rely on "operate on whatever you can list".** `ec2:DescribeInstances`, `ssm:DescribeInstanceInformation`, `ec2:DescribeRegions`, and `ec2:DescribeImages` **don't support resource-level permissions**; `Resource` can only be `*` (which is why the Discovery statement above is written that way). So "instances you can list" is always everything in the account and region; it isn't a meaningful subset and can't serve as a boundary.

**For hard isolation, split accounts.** Put production and non-production in different accounts, and the permission sets separate naturally — more reliable than any condition key.

**Per-environment permissions**: client-side config options can't stop deliberate actions (see rule 14 in Section 7); the real boundary is in this policy. Two switches you can trim:

| What you want to forbid | What to remove from the policy |
|---|---|
| An account can't use this tool at all | The `AWS-StartPortForwardingSession` document ARN, or the whole `StartSessionOnInstances` statement |
| An account can't use RDP credential provisioning (see 4.11) | The `AWS-StartNonInteractiveCommand` document ARN |
| Users can't start or stop instances (see 4.5) | The `StartStopInstances` statement (or one of its actions) |

So a requirement like "accounts on production instances must not be modified" is implemented by **not granting `AWS-StartNonInteractiveCommand` in the production account's permission set**, not by relying on some marker in the config file. Likewise, "this tool must not be used in production at all" is implemented by not granting `ssm:StartSession` in that account's permission set. After getting `AccessDenied`, the app must remember the result and from then on show "This account is not authorized for RDP credential provisioning" in the menu, instead of failing every time.


**What this policy protects against.** It's easy to misread it as "the app's security model", but it isn't — the app runs as the user with the user's credentials, and whatever the policy allows, the user could do just as well by typing `aws ssm start-session`. Broken down by threat source:

| Threat | Who can stop it | Relation to the app |
|---|---|---|
| The user acting deliberately | Only IAM, which the organization grants | **None**; the user could do the same without installing the app |
| User slips (clicking the wrong instance, copy-pasting config) | The app's confirmation flow and config options (see rule 12 in Section 7) | This is the only thing the app can contribute |
| Stolen credentials, compromised computer | The IAM scope directly determines the damage | **This is the main reason to write least privilege** |
| A bug in the app itself, or a tampered app | The IAM scope is the backstop | The app can never exceed the permissions the user already has |

So the real value of the policy in Section 6 is: **people using this tool don't need Admin.** Testing shows it is sufficient; replacing `AdministratorAccess` with it shrinks the blast radius of stolen credentials from the whole account to root on a few instances plus a few read-only APIs.

**How to deliver it to specific people.** What is controlled is not "people" but **principals**, and the mapping from people to principals lives in the identity system:

- **Identity Center**: make this policy a permission set (e.g. `SSMTunnelUser`) and assign it per **(user or group) × account**. So "someone can use it in account A but not in account B" is directly expressible. The role session name is the SSO user name, so CloudTrail can trace to a person, and 4.11's derived `ssmt-<identifier>` uses it too.
- **Distinguishing instance scope per person within one account**: ABAC is much cleaner than hard-coded tag values —

  ```json
  "Condition": { "StringEquals": { "ssm:resourceTag/Team": "${aws:PrincipalTag/Team}" } }
  ```

  One permission set for everyone, and each person can only connect to instances whose `Team` tag matches their own `Team` attribute. `aws:PrincipalTag` comes from Identity Center user attributes, which **users can't change themselves**, avoiding the self-reference of something like `ssm-tunnel=allowed`. The only weakness left is on the resource side: whoever can change an instance's `Team` tag can move the instance into their own scope, so `ec2:CreateTags` still needs tightening.
- **Corporate credential tools of the `credential_process` kind**: the granularity is usually person × account × role. Whether custom narrow roles can be defined like permission sets is to be confirmed (see Section 10) — if not, these accounts can only keep using the pre-provisioned Admin role.

## 10. Open Questions and Pending Decisions

"When needed" refers to the phases in Section 11. The two items marked **blocking** need answers before work starts: one decides whether least privilege is sufficient, the other whether to build RDP tunnels.

| Item | When needed | Description |
|---|---|---|
| Rate limits on `SendSSHPublicKey` | Phase 1 | Confirm the actual limits, then tune the 45-second reuse window |
| Recognizing errors from expired credentials | Phase 1 | Collect the actual error types and messages for SSO, `credential_process` (with the identity behind it expired), and AssumeRole |
| Default of `idle_session_window` | Phase 1 | Tentatively 60 seconds; adjust based on actual server-side idle timeout behavior |
| Mapping from `PlatformName` to default login user | Phase 1 | Fill in RHEL, SUSE, Debian, Rocky, and other distributions |
| Technical validation of each platform's UI | Phase 0 | macOS: `NSMenu` colored text and submenus, notifications with buttons, `LSUIElement`; Windows: WPF tray icon and multi-level menus, Toast notifications with buttons (unpackaged apps must register an AUMID). Build a minimal prototype for each |
| ~~Details of the JSON-RPC protocol~~ | **Done** | See `docs/rpc-protocol.md` (protocol version 1) |
| Distribution channels | Phase 0 | How the CLI (Homebrew / GitHub Releases) and the app (the organization's software distribution system) are onboarded, and the requirements for signing, notarization, and auto-update |
| ~~End-to-end test of the Section 6 policy~~ | **Done** | Passed with a temporary role that had only this policy, no missing actions (see "Confirmed by testing" in Section 6). `AWS-StartNonInteractiveCommand`, used by 4.11, is not yet verified — the account had no Windows instance |
| Actual behavior of the `::1` listener | Phase 1 | The plugin listening only on IPv4 is confirmed (see 4.5). Still need to confirm how each client (Termius, Windows App, WinSCP) behaves with the app's dual-stack listening |
| PowerShell compatibility of 4.11 | Phase 1 | Windows PowerShell 5.1 (.NET Framework) has no `ImportSubjectPublicKeyInfo`; importing an RSA public key requires `RSACryptoServiceProvider.FromXmlString`, so the public key may have to be passed in .NET XML format. Verify the script separately on Server 2016/2019/2022 |
| Whether the core can write the clipboard | Implemented on macOS; Windows pending Phase 3 | **macOS**: a windowless command-line process can write `NSPasteboard` via cgo (verified in tests with a private named pasteboard); writes include `org.nspasteboard.ConcealedType`. Before clearing after 60 seconds, `changeCount` tells whether anyone else has written the clipboard, with no need to read the content back for comparison. **Windows**: whether `SetClipboardData` needs a message loop is still to be verified |
| RSA padding in 4.11 | Phase 1 | Both ends must agree. PS 5.1's `RSACryptoServiceProvider.Encrypt($bytes, $true)` is **OAEP-SHA1**, while Go's `rsa.DecryptOAEP` is commonly used with SHA-256. Decide which to use, or switch to `RSACng` on the instance side to support SHA-256 |
| Reading the output in 4.11 | Phase 1 | Confirm that `AWS-StartNonInteractiveCommand` with `separateOutputStream` reliably returns the base64 ciphertext, and what the timeout should be |
| Whether `credential_process`-style corporate credential tools allow custom narrow roles | Phase 0 | If not, these accounts can only keep using the pre-provisioned Admin role, and the least-privilege policy can only be applied in Identity Center accounts (see Appendix 9.5) |
| ~~Whether the server-side idle timeout cuts port forwarding sessions with "no client connections"~~ | **Tested: it does.** With no Session Manager preferences configured on the account (default 20 minutes), `startup_grace` and `idle_timeout` both set to 0, and no clients connected, the session was terminated by the server after 20 minutes 24 seconds. The plugin's own keepalives don't count as session activity, so what 4.7 says holds. `ssmt` correctly classified it as a server-side idle timeout (no retry, exit code 4) | Done |
| Whether `StartSession` parameters go into CloudTrail | Later | This design already assumes they do, so the encrypted round trip is used regardless. But it's worth confirming by test so the documentation can give an accurate conclusion |
| ~~Whether Fleet Manager meets the Windows needs~~ | **Decided** | **Windows users need a local client**, so both the RDP tunnel and the credential provisioning in 4.11 will be built. Fleet Manager is kept as a reference path in 9.1.1 (passwordless, but browser-only, 60-minute limit, no multiple monitors or drive redirection, English input only) |
| Whether the server really splits banners | 4.5 requires line-buffered scanning of plugin output. Construct a case where a banner is split across two writes by the pipe, and verify that line buffering really doesn't miss it | Phase 1 |
| ~~The `Reason` field of `StartSession`~~ | **Tested**: `ssmt/<hostname>/<tunnel name>` is accepted, and `DescribeSessions` returns it verbatim | Done |
| ~~`ssmt connect` end to end~~ | **Tested on macOS** (Ubuntu 24.04 instance): SSO sign-in, instance discovery, establishing tunnels, a key push on each connection, IPv4 and `::1`, two concurrent connections, SSH half-close (server writes back after a 2 MB upload), `HostKeyAlias` recording by instance ID, idle disconnect (exit code 4), graceful Ctrl-C disconnect (exit code 0), immediate `Connection refused` after disconnect, `TerminateSession` taking effect at the moment of disconnect, no leftover processes or process records | Done; RDP, Linux, Windows still to be tested |
| ~~errno testing of dual-stack bind~~ | **Done on macOS** (`internal/tunnel/listen_test.go`): with IPv6 working, both stacks can be connected to; when `[::1]:port` is taken, `PortInUseError` is reported and IPv4 is rolled back, with `EADDRINUSE` preserved in the error chain; `127.0.0.1:port` being taken is reported the same way. "IPv6 disabled on the system" is hard to reproduce on real hardware, so it is covered by injecting `EAFNOSUPPORT` / `EADDRNOTAVAIL`; unknown errnos are treated as failure (fail closed). Side finding: when another process holds the **wildcard address** (`[::]`, `0.0.0.0`), on macOS our bind to the specific loopback address still succeeds, and all connections land on our side, so nothing is intercepted. **Not yet verified**: Linux (wildcard occupation is expected to report `EADDRINUSE` directly) and Windows (the error codes are Winsock's 10047/10048/10049, mapped separately; listeners set `SO_EXCLUSIVEADDRUSE` to stop processes of the same user from binding exactly the same address with `SO_REUSEADDR` to steal connections) | Phase 1 (Linux, Windows to be verified) |
| Whether GUI tools follow `Include` | Phase 2 | Termius, Royal TSX, etc. claim to import hosts from `~/.ssh/config`; test whether they read snippets pulled in by `Include` (see 4.10, 9.4) |
| Actual distribution of `HashKnownHosts` | Phase 1 | Confirm the defaults on common Linux distributions and macOS (macOS tested locally is `no`), and the wording of the message when the user already has hashed entries |
| Compatible plugin version range | Phase 1 | The format of the 6 positional arguments is verified on 1.2.835.0. Confirm whether lower and higher versions match, and settle the minimum version for the self-check |
| ~~Redistributing the session-manager-plugin binary~~ | **Done** | The app bundles AWS's prebuilt plugin. Its LICENSE is Apache-2.0, and its NOTICE says the binary "constitutes AWS Content as defined in the AWS Customer Agreement" and is licensed under that agreement. Release builds bundle only the pinned copy whose hash and Amazon signature `tools/fetch-plugin.sh` verifies, with its LICENSE, NOTICE and THIRD-PARTY files. The CLI archives for Linux and Windows don't bundle it and use the one on `PATH`. Releases are built by `.github/workflows/release.yml` when a version tag is pushed |

## 11. Rollout Order

| Phase | Content | Outcome |
|---|---|---|
| 0. Preparation | ~~Look for existing similar tools~~ (done); get an initial architecture review from the security team | Both blockers cleared: **the least-privilege policy is sufficient in testing** (see Section 6), and **the scope is settled** (Windows needs a local client; the RDP tunnel and 4.11 are in scope). Both plugin-related verifications are also done, see 4.5 |
| 1. Core + CLI | Implement all the logic of Section 4 in Go and get it working end to end on the command line with `ssmt`: sign-in, instance discovery, connecting tunnels, key push, idle disconnect, SSH config snippet generation. The core side of 4.11's RDP credential provisioning is also finished in this phase (`ssmt connect` prints the password directly to the terminal); the masked display and copy in the UI are done with each platform's UI. The JSON-RPC protocol of 5.4 is settled at the same time | Developers can start with the CLI plus Include. Distributed for trial via GitHub Releases |
| 2. macOS UI | Implement the tray menu, scan confirmation window, and notifications in Swift | macOS users can use GUI tools like Termius, Royal TSX, and RDP |
| 3. Windows UI | Implement the same features in C# / WPF | Usable by Windows users |
| 4. As needed | Linux tray, CLI controlling a running core, the app acting as ssh-agent, native SSO sign-in, etc. (see Section 8) | — |

Test environment: prepare a VPC with a private subnet in a test account (with SSM access, no inbound ports open), with one Ubuntu and one Windows instance, for end-to-end testing. The Windows instance is required for the one part of 4.11 that hasn't been verified yet.
