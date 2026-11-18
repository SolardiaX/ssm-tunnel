package rdp

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
)

// Windows 本地用户名上限 20 字符，ssmt- 占 5 个。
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

// ValidUser 判断账号名是否满足 4.1 的校验：ssmt- 前缀是强制的，所以绝不可能指到
// Administrator、域账号或任何已存在的账号上。
func ValidUser(u string) bool {
	return reOSUser.MatchString(u) && !strings.HasSuffix(u, ".")
}

// DeriveUser 按 AWS 调用者身份派生账号名（4.11）：取角色会话名（ARN 最后一段），
// 转小写、去掉 [a-z0-9._-] 以外的字符，拼成 ssmt-<标识>。
// 一旦需要截断，就改用 ssmt-<前 10 个字符去掉尾部的 . 和 ->-<原始标识的 4 位十六进制哈希>，
// 避免两个长名字派生出同一个账号、互相把对方的密码改掉。
func DeriveUser(sessionName string) (string, error) {
	id := reDrop.ReplaceAllString(strings.ToLower(sessionName), "")
	if id == "" {
		return "", errors.New("角色会话名里没有可用的字符，无法派生账号名；请在配置里写 rdp.os_user")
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
		return "", errors.New("派生出的账号名不合法：" + u)
	}
	return u, nil
}
