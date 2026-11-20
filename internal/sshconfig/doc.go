// Package sshconfig generates the data-only ~/.ssh/ssm-tunnel/ssh_config snippet (design doc 4.10.2).
//
// Only Host, HostName, Port, User, IdentityFile, IdentitiesOnly, HostKeyAlias, HashKnownHosts and comments
// are allowed; after generation every line is rechecked against a regexp and the write is refused on any
// mismatch. It refuses to overwrite a file whose first line lacks the "generated" marker.
// It never modifies the user's ~/.ssh/config.
package sshconfig
