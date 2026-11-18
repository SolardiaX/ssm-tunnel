package rdp

import (
	"fmt"
	"regexp"
	"strings"
)

// psQuote 把值放进 PowerShell 单引号字符串。单引号字符串里只有 ' 需要转义（写成 ”），
// 不做变量展开、不解释反引号。插入的值事先都过了白名单，这里是纵深防御。
func psQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

var reXMLKey = regexp.MustCompile(`^<RSAKeyValue><Modulus>[A-Za-z0-9+/=]+</Modulus><Exponent>[A-Za-z0-9+/=]+</Exponent></RSAKeyValue>$`)

// ProvisionScript 生成"创建或重置 app 专用账号的密码，并把密码用一次性公钥加密后输出"的脚本（4.11 第 3 步）。
// 模板固定，只插入三个经过白名单校验的值：账号名、组、RSA 公钥。
// 参数和输出里都没有明文密码：参数只有公钥，输出只有密文，进 CloudTrail 和命令历史都是干净的。
func ProvisionScript(user string, groups []string, publicXML string) (string, error) {
	if !ValidUser(user) {
		return "", fmt.Errorf("账号名 %q 不合法：必须是 ssmt- 前缀", user)
	}
	if len(groups) == 0 {
		return "", fmt.Errorf("至少要加入一个组")
	}
	quoted := make([]string, len(groups))
	for i, g := range groups {
		if !reGroup.MatchString(g) {
			return "", fmt.Errorf("组名 %q 不合法", g)
		}
		quoted[i] = psQuote(g)
	}
	if !reXMLKey.MatchString(publicXML) {
		return "", fmt.Errorf("公钥格式不对")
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

// ListMarker 是列账号脚本每一行输出的前缀。
const ListMarker = "SSMT-USER:"

// ListScript 列出实例上所有 ssmt- 前缀的本地账号（rdp forget 执行前先列出来让用户确认）。
func ListScript() string {
	return `$ErrorActionPreference = 'Stop'
Get-LocalUser | Where-Object { $_.Name -like 'ssmt-*' } | ForEach-Object { '` + ListMarker + `' + $_.Name }
`
}

// ParseList 从会话输出里取出账号名，只保留合法的 ssmt- 账号。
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

// DeleteScript 删除指定的 ssmt- 账号。脚本里再检查一遍前缀：只删 ssmt- 前缀的账号（4.11）。
func DeleteScript(users []string) (string, error) {
	if len(users) == 0 {
		return "", fmt.Errorf("没有要删除的账号")
	}
	quoted := make([]string, len(users))
	for i, u := range users {
		if !ValidUser(strings.ToLower(u)) {
			return "", fmt.Errorf("账号名 %q 不合法：只删 ssmt- 前缀的账号", u)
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
