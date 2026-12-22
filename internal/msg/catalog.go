package msg

// English holds the English template of every key the core sends. The UI catalogs
// (ui/Resources/*.lproj/Localizable.strings, as "msg.<key>") must contain the same keys with the
// same placeholders; TestUICatalogs checks this.
//
// Confirmation messages (sent with confirm.request) have three entries: the key itself is the title,
// "<key>.body" the body and "<key>.ok" the confirm button.
var English = map[string]string{
	KeyError: "{error}",

	// Why a tunnel session ended (TunnelStatus.reason holds the code, notifications use "reason.<code>").
	"reason.idle":                 "Disconnected after being idle",
	"reason.user_stop":            "Disconnected",
	"reason.shutdown":             "Exited",
	"reason.server_idle":          "Disconnected by the server-side idle timeout (you can raise it in the account's Session Manager preferences)",
	"reason.credentials":          "Credentials expired or invalid; sign in again",
	"reason.target_not_connected": "The instance's SSM Agent is offline; if the instance may have been replaced, refresh the instance list",
	"reason.throttled":            "Request throttled",
	"reason.access_denied":        "Not authorized to connect to this instance",
	"reason.port_in_use":          "Local port is in use",
	"reason.plugin_died":          "session-manager-plugin exited unexpectedly",
	"reason.start_failed":         "The instance could not be started",

	// Tunnels.
	"tunnel.no_os_user":          "Tunnel {tunnel} has no ssh.os_user, which is required to push the public key; set it in config.yaml",
	"tunnel.not_found":           "No tunnel with ID {id} in the config",
	"tunnel.key_push_failed":     "Public key push failed; the connection was closed",
	"tunnel.key_push_denied":     "Not authorized to push the SSH public key: the policy must allow ec2-instance-connect:SendSSHPublicKey on this instance for this login user (ec2:osuser)",
	"tunnel.old_agent":           "This instance runs an old SSM Agent that supports only one connection at a time; multiple terminals or RDP reconnects may fail",
	"tunnel.renamed":             "{old} was renamed to {new}: its SSH alias changes too, so targets saved in VS Code, scripts or tools stop working",
	"tunnel.bad_remote_port":     "The remote port must be between 1 and 65535",
	"tunnel.mapping_exists":      "{name} already forwards port {port} of this instance",
	"tunnel.port_taken":          "Local port {port} is in use by another program",
	"tunnel.no_free_port":        "No free local port left from {base}; change the first local port in Settings",
	"instance.not_registered":    "The instance is not registered with SSM (checked only in {region}; a wrong region, an instance role without AmazonSSMManagedInstanceCore, or no route to the SSM endpoints all cause this)",
	"instance.ping_status":       "The instance's SSM Agent status is {status} (a cached value; the instance may be reachable anyway)",
	"instance.query_failed":      "Failed to query the instance status",
	"instance.stopped":           "The instance is stopped",
	"instance.stopping":          "The instance is stopping; wait until it has stopped, then connect again to start it",
	"instance.starting":          "Starting the instance and waiting for its SSM Agent to come online",
	"instance.start_timeout":     "The instance did not come online within {min} minutes; it may still be starting, so try connecting again shortly",
	"instance.start_denied":      "Not authorized to start the instance (needs ec2:StartInstances; instances with encrypted volumes may also need kms:CreateGrant on the volume key)",
	"instance.start_failed":      "Failed to start the instance",
	"instance.start_no_capacity": "AWS has no spare capacity for this instance type in its Availability Zone right now; try again in a few minutes, or change the instance type",
	"instance.start_quota":       "The account's vCPU quota for this instance type is used up; stop other instances or request a quota increase (Service Quotas)",
	"instance.start_kms":         "The instance stopped again right after starting, usually because it may not use the KMS key of its EBS volumes (kms:CreateGrant, kms:Decrypt)",
	"instance.start_wrong_state": "The instance changed state while starting; refresh and try again",
	"instance.status_denied":     "Not authorized to read instance status for {profile} (needs ec2:DescribeInstances and ssm:DescribeInstanceInformation); the menu can't show stopped or offline instances",
	"instance.gone":              "Instance {instance} no longer exists",
	"instance.stop_denied":       "Not authorized to stop the instance (needs ec2:StopInstances)",
	"instance.stop_failed":       "Failed to stop the instance",
	"instance.stop_timeout":      "The instance did not stop within {min} minutes; check it in the EC2 console",

	// Profiles and sign-in.
	"profile.not_found":                 "Profile {profile} is not in ~/.aws/config",
	"profile.unavailable":               "Profile {profile} is unavailable: {reason}",
	"profile.credentials_invalid":       "The credentials for {profile} are invalid; sign in again",
	"profile.in_config":                 "Profile {profile} is already in the config",
	"profile.not_in_config":             "Profile {profile} is not in the config",
	"regions.list_failed":               "Cannot list the regions of {profile}'s account (needs ec2:DescribeRegions)",
	"auth.aws_cli_missing":              "AWS CLI v2 not found; SSO sign-in needs it. Install it from aws.amazon.com/cli (a built-in sign-in is planned)",
	"auth.sso_timeout":                  "Sign-in was not confirmed in the browser in time; try again",
	"auth.sso_denied":                   "Sign-in was denied in the browser",
	"profile.sign_in_needed":            "{profile} needs to sign in again",
	"profile.reason.bad_name":           "Profile names may only contain [A-Za-z0-9._-]",
	"profile.reason.static_keys":        "Static keys are not supported",
	"profile.reason.web_identity":       "Web identity profiles are not supported",
	"profile.reason.source_cycle":       "source_profile forms a cycle",
	"profile.reason.source_missing":     "Source profile {source} does not exist",
	"profile.reason.source_unavailable": "Source profile {source} is unavailable: {reason}",
	"profile.reason.source_no_mfa":      "Source profile {source} is not SSO or credential_process, and no mfa_serial is configured",
	"profile.reason.credential_source":  "credential_source is an uncontrolled credential source; mfa_serial is required",
	"profile.reason.role_no_source":     "role_arn is set but there is no source_profile or credential_source",
	"profile.reason.unrecognized":       "No recognizable credential configuration",

	// Config.
	"config.invalid":          "The config has errors; still using the previous config",
	"config.reloaded":         "Config reloaded: {added} added / {changed} changed / {removed} removed",
	"config.unchanged":        "Config reloaded: nothing changed",
	"config.fix_first":        "The config has errors; fix them in config.yaml before changing settings here",
	"config.changed_outside":  "The config file was changed elsewhere; the settings were read again, review your changes and save once more",
	"config.edit_invalid":     "This change would make the config invalid; nothing was saved",
	"config.edit_unsupported": "This part of config.yaml is written in a layout the app can't change safely; edit it in the file",

	// SSH key.
	"key.auto_rotated": "The key was {days} days old and has been rotated (new fingerprint {fingerprint}); tools that imported the private key, such as Termius, need to import it again",

	// RDP credential provisioning (4.11).
	"rdp.confirm":          "RDP credential provisioning will modify an account on the instance",
	"rdp.confirm.body":     "Profile: {profile} ({account})\nInstance: {instance} ({region})\nAccount: {user} (created if missing, password reset if present)\nGroups: {groups}\n\nDon't enable this on domain-joined instances: the local rights granted may override stricter domain settings. Never use it on a domain controller.",
	"rdp.confirm.ok":       "Provision",
	"rdp.provision_failed": "RDP credential provisioning failed; the tunnel is still usable",
	"rdp.password_set":     "Set a new password for {user}",
	"rdp.no_password":      "This tunnel has no RDP password to copy",
	"rdp.not_windows":      "{tunnel} is not a Windows tunnel",

	// Discovery (4.3).
	"scan.no_regions":          "Cannot list the account's regions and profile {profile} has no default region; set regions for it in config.yaml",
	"scan.expired":             "The scan result has expired; scan again",
	"scan.region_fallback":     "No ec2:DescribeRegions permission, so only {regions} was scanned; grant that action or list the instance's region under regions in the config",
	"scan.denied":              "Not authorized to list instances for {profile} in any region (denied: {actions})",
	"scan.note.existing":       "Already in {where}",
	"scan.note.not_registered": "Not registered with SSM",
	"scan.note.stopped":        "Stopped: whether it is registered with SSM is checked when it starts",
	"scan.note.windows":        "Windows: RDP credentials come from the instance's own accounts, or enable rdp.provision_account",
	"scan.note.no_user":        "Could not infer the login user name; set ssh.os_user in the config before connecting",
	"scan.note.old_agent":      "SSM Agent is older than {version}; only one connection at a time",

	// Connection info (4.10.1).
	"info.note.rdp_user":       "The password changes on every connection, so don't let your client save it; copy it with \"Copy RDP Password\" in the menu",
	"info.note.identity_file":  "Tools that import the private key, such as Termius, need to import it again after a key rotation",
	"info.note.ssh_alias":      "Requires {include}",
	"info.remark.own_accounts": "User name and password come from the instance's own accounts; the app is not involved",
	"info.no_os_user":          "ssh.os_user is not set; set it for this tunnel in config.yaml",

	// Core and UI.
	"core.protocol_mismatch": "Protocol version mismatch (UI {ui}, core {core}); reinstall the app",

	// Self-check (4.9).
	"check.aws_files_mismatch": "The command line uses AWS config {cli} but the app reads {app} (the app doesn't inherit shell variables such as AWS_CONFIG_FILE); they may see different profiles",
}
