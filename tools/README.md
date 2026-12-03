English | [简体中文](README.zh-CN.md)

# tools

Scripts for development and verification against a real AWS account.

Test environment: a VPC with a private subnet in a test account (with SSM access, no inbound ports open), with one
Ubuntu and one Windows instance, for end-to-end testing. The Windows instance is needed for the one part of 4.11 that
hasn't been verified yet. The environment is passed in via environment variables:

| Variable | Description |
|---|---|
| `SSMT_TEST_PROFILE` | Profile name in `~/.aws/config` |
| `SSMT_TEST_REGION` | Region of the test instance |
| `SSMT_TEST_INSTANCE` | Test instance ID (Linux, with `ec2-instance-connect` installed) |
| `SSMT_TEST_ACCOUNT` | Account ID, needed only by `verify-iam-policy.sh` |

The path of `session-manager-plugin` is still hard-coded as `/usr/local/bin/session-manager-plugin`.

| File | Purpose |
|---|---|
| `fetch-plugin.sh` | Downloads and verifies the session-manager-plugin bundled with the app (pinned version, hashes, Amazon signature); see `third_party/session-manager-plugin/README.md` |
| `test-linux.sh` | Runs the tests in a Linux container (`make test-linux`): the test binaries are cross-compiled on the host, so the container doesn't need Go; runs as a regular user with the repository mounted read-only |
| `gen-icon.swift` | Generates the macOS app icon `ui/macos/Resources/AppIcon.icns` (drawn with CoreGraphics, no SF Symbols): `swift tools/gen-icon.swift ui/macos/Resources/AppIcon.icns` |
| `genmockup/` | Generates the UI mockup `docs/ssm-tunnel-mockup.html` (English) and `docs/ssm-tunnel-mockup.zh-CN.html` (Chinese). Labels come from the app's string tables (`ui/macos/Resources/*.lproj/Localizable.strings`) and the menu is built by a port of the Swift code, so update it when the UI changes, then run: `go run ./tools/genmockup` (optional argument: output directory, default `docs/`). It fails on a missing string key |
| `gennotices/` | `go run ./tools/gennotices [--json]` prints the licenses and NOTICE files of every Go module linked into `ssmt`, for binary distributions; `ui/macos/build-app.sh` writes its output to `Contents/Resources/Licenses/THIRD-PARTY-NOTICES.txt`. `--json` gives the components for the app's license viewer. Fails if a module has no license file or an unrecognized license |
| `demostate/` | Writes the made-up state used by `readme-shots.sh` |
| `readme-shots.sh` | Takes the README screenshots of the menu with made-up demo data (Debug build; captures only the menu window) |
| `verify-plugin.sh` | Verifies `session-manager-plugin`'s direct-launch arguments, `localPortNumber=0`, and `HostKeyAlias` behavior. The conclusions are in 4.5 / 4.6 of the design document |
| `verify-iam-policy.sh` | Creates a temporary IAM role with only the least-privilege policy attached, runs the full flow to check whether the policy is sufficient, and deletes the role automatically afterwards. The conclusions are in Section 6 of the design document |

Both verify scripts create real resources on AWS (IAM roles, SSM sessions, SSH public key pushes); read the scripts carefully before running them.
`verify-iam-policy.sh` currently covers only Linux instances; the `AWS-StartNonInteractiveCommand` in 4.11 needs a Windows instance to verify.
Section numbers in the design document may change between versions; section numbers referenced in script comments follow `docs/ssm-tunnel-design.md`.
