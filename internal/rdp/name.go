package rdp

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
)

// Windows local user names are limited to 20 characters; ssmt- takes 5.
const (
	Prefix      = "ssmt-"
	maxIdent    = 15
	truncPrefix = 10
)

var (
	reDrop   = regexp.MustCompile(`[^a-z0-9._-]`)
	reOSUser = regexp.MustCompile(`^ssmt-[a-z0-9._-]{1,15}$`)
	reGroup  = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9 _-]{0,63}$`)
)

// ValidUser reports whether an account name passes the 4.1 validation. The ssmt- prefix is mandatory, so it
// can never point at Administrator, a domain account or any other existing account.
func ValidUser(u string) bool {
	return reOSUser.MatchString(u) && !strings.HasSuffix(u, ".")
}

// DeriveUser derives the account name from the AWS caller identity (4.11): take the role session name (the
// last ARN segment), lowercase it, drop characters outside [a-z0-9._-] and form ssmt-<ident>.
// If truncation is needed it uses ssmt-<first 10 chars minus trailing . and ->-<4-hex hash of the original
// ident> instead, so two long names never derive the same account and reset each other's password.
func DeriveUser(sessionName string) (string, error) {
	id := reDrop.ReplaceAllString(strings.ToLower(sessionName), "")
	if id == "" {
		return "", errors.New("role session name has no usable characters to derive an account name; set rdp.os_user in the config")
	}
	if len(id) <= maxIdent {
		u := Prefix + strings.TrimRight(id, ".")
		if ValidUser(u) {
			return u, nil
		}
	}
	sum := sha256.Sum256([]byte(id))
	head := strings.TrimRight(id[:min(truncPrefix, len(id))], ".-")
	u := Prefix + hex.EncodeToString(sum[:2])
	if head != "" {
		u = Prefix + head + "-" + hex.EncodeToString(sum[:2])
	}
	if !ValidUser(u) {
		return "", errors.New("derived account name is invalid: " + u)
	}
	return u, nil
}
