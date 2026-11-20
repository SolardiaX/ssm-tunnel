package rdp

import (
	"fmt"
	"regexp"
	"strings"
)

// psQuote puts a value into a PowerShell single-quoted string. In single-quoted strings only ' needs escaping
// (by doubling it); there is no variable expansion and backticks are not interpreted. Inserted values have
// already passed an allowlist; this is defense in depth.
func psQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

var reXMLKey = regexp.MustCompile(`^<RSAKeyValue><Modulus>[A-Za-z0-9+/=]+</Modulus><Exponent>[A-Za-z0-9+/=]+</Exponent></RSAKeyValue>$`)

// ProvisionScript builds the script that creates the app-specific account or resets its password, and prints
// the password encrypted with the one-time public key (4.11 step 3).
// The template is fixed and only three allowlist-validated values are inserted: account name, groups, RSA
// public key. Neither parameters nor output contain the plaintext password: parameters carry only the public
// key and output only the ciphertext, so CloudTrail and command history stay clean.
func ProvisionScript(user string, groups []string, publicXML string) (string, error) {
	if !ValidUser(user) {
		return "", fmt.Errorf("invalid account name %q: must have the ssmt- prefix", user)
	}
	if len(groups) == 0 {
		return "", fmt.Errorf("at least one group is required")
	}
	quoted := make([]string, len(groups))
	for i, g := range groups {
		if !reGroup.MatchString(g) {
			return "", fmt.Errorf("invalid group name %q", g)
		}
		quoted[i] = psQuote(g)
	}
	if !reXMLKey.MatchString(publicXML) {
		return "", fmt.Errorf("malformed public key")
	}
	return `$ErrorActionPreference = 'Stop'
$user = ` + psQuote(user) + `
$groups = @(` + strings.Join(quoted, ", ") + `)
if (-not $user.StartsWith('ssmt-')) { throw 'refusing to touch a non-ssmt account' }
$rng = New-Object System.Security.Cryptography.RNGCryptoServiceProvider
$bytes = New-Object byte[] 18
$rng.GetBytes($bytes)
$pw = [Convert]::ToBase64String($bytes) + 'Aa1!'
$sec = ConvertTo-SecureString $pw -AsPlainText -Force
if (Get-LocalUser -Name $user -ErrorAction SilentlyContinue) {
  Set-LocalUser -Name $user -Password $sec
} else {
  New-LocalUser -Name $user -Password $sec -PasswordNeverExpires -AccountNeverExpires -Description 'Managed by ssm-tunnel' | Out-Null
}
foreach ($g in $groups) {
  if (-not (Get-LocalGroupMember -Group $g -ErrorAction Stop | Where-Object { $_.Name -like ('*\' + $user) })) {
    Add-LocalGroupMember -Group $g -Member $user
  }
}
$rsa = New-Object System.Security.Cryptography.RSACryptoServiceProvider
$rsa.FromXmlString(` + psQuote(publicXML) + `)
$enc = $rsa.Encrypt([Text.Encoding]::UTF8.GetBytes($pw), $true)
'` + Marker + `' + [Convert]::ToBase64String($enc)
`, nil
}

// ListMarker prefixes each output line of the account listing script.
const ListMarker = "SSMT-USER:"

// ListScript lists all ssmt- prefixed local accounts on the instance (rdp forget lists them for the user to
// confirm first).
func ListScript() string {
	return `$ErrorActionPreference = 'Stop'
Get-LocalUser | Where-Object { $_.Name -like 'ssmt-*' } | ForEach-Object { '` + ListMarker + `' + $_.Name }
`
}

// ParseList extracts account names from the session output, keeping only valid ssmt- accounts.
func ParseList(out string) []string {
	var names []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if name, ok := strings.CutPrefix(line, ListMarker); ok && ValidUser(strings.ToLower(name)) {
			names = append(names, name)
		}
	}
	return names
}

// DeleteScript deletes the given ssmt- accounts. The script checks the prefix again: only ssmt- prefixed
// accounts are deleted (4.11).
func DeleteScript(users []string) (string, error) {
	if len(users) == 0 {
		return "", fmt.Errorf("no accounts to delete")
	}
	quoted := make([]string, len(users))
	for i, u := range users {
		if !ValidUser(strings.ToLower(u)) {
			return "", fmt.Errorf("invalid account name %q: only ssmt- prefixed accounts are deleted", u)
		}
		quoted[i] = psQuote(u)
	}
	return `$ErrorActionPreference = 'Stop'
foreach ($u in @(` + strings.Join(quoted, ", ") + `)) {
  if (-not $u.ToLower().StartsWith('ssmt-')) { throw 'refusing to delete a non-ssmt account' }
  Remove-LocalUser -Name $u
  '` + ListMarker + `' + $u
}
`, nil
}
