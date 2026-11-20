English | [简体中文](README.zh-CN.md)

# tools

Scripts used during the design phase. The test environment is passed in via environment variables:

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
| `gen-mockup.py` | Generates `ssm-tunnel-mockup.html`. To change the UI mockup, edit this script and then run: `python3 tools/gen-mockup.py docs/ssm-tunnel-mockup.html` |
| `verify-plugin.sh` | Verifies `session-manager-plugin`'s direct-launch arguments, `localPortNumber=0`, and `HostKeyAlias` behavior. The conclusions are in 4.5 / 4.6 of the design document |
| `verify-iam-policy.sh` | Creates a temporary IAM role with only the least-privilege policy attached, runs the full flow to check whether the policy is sufficient, and deletes the role automatically afterwards. The conclusions are in Section 6 of the design document |

Both verify scripts create real resources on AWS (IAM roles, SSM sessions, SSH public key pushes); read the scripts carefully before running them.
`verify-iam-policy.sh` currently covers only Linux instances; the `AWS-StartNonInteractiveCommand` in 4.11 needs a Windows instance to verify.
Section numbers in the design document may change between versions; section numbers referenced in script comments follow `docs/ssm-tunnel-design.md`.
