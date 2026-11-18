package rdp

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"math/big"
	"regexp"
	"strings"
	"testing"
)

func TestDeriveUser(t *testing.T) {
	cases := map[string]string{
		"alice":           "ssmt-alice",
		"Alice@Example":   "ssmt-aliceexample",
		"li.wei":          "ssmt-li.wei",
		"abcdefghijklmno": "ssmt-abcdefghijklmno", // 正好 15 个字符，不截断
		"trailing.":       "ssmt-trailing",
	}
	for in, want := range cases {
		if got, err := DeriveUser(in); err != nil || got != want {
			t.Errorf("DeriveUser(%q) = %q, %v；期望 %q", in, got, err, want)
		}
	}
	// 截断时加哈希防碰撞，并去掉前缀尾部的 . 和 -。
	a, _ := DeriveUser("zhangsan1-devrole")
	b, _ := DeriveUser("zhangsan1-devroleadmin")
	c, _ := DeriveUser("li.wei.devrole-admin")
	re := regexp.MustCompile(`^ssmt-zhangsan1-[0-9a-f]{4}$`)
	if !re.MatchString(a) || !re.MatchString(b) || a == b {
		t.Errorf("同前缀的长名字应派生出不同的账号：%q %q", a, b)
	}
	if !regexp.MustCompile(`^ssmt-li\.wei\.dev-[0-9a-f]{4}$`).MatchString(c) {
		t.Errorf("前 10 字符尾部不是 . 或 - 时原样保留：%q", c)
	}
	for _, u := range []string{a, b, c} {
		if len(u) > 20 || !ValidUser(u) {
			t.Errorf("%q 超长或不合法", u)
		}
	}
	if _, err := DeriveUser("日本"); err == nil {
		t.Error("没有可用字符时应报错")
	}
}

func TestRoundTrip(t *testing.T) {
	k, err := NewKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	// 模拟实例侧：从 XML 里取出公钥，用 OAEP-SHA1 加密。
	xml := k.PublicXML()
	m := regexp.MustCompile(`<Modulus>(.+)</Modulus><Exponent>(.+)</Exponent>`).FindStringSubmatch(xml)
	n, _ := base64.StdEncoding.DecodeString(m[1])
	e, _ := base64.StdEncoding.DecodeString(m[2])
	pub := &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
	ct, err := rsa.EncryptOAEP(sha1.New(), rand.Reader, pub, []byte("s3cret+/=Aa1!"), nil)
	if err != nil {
		t.Fatal(err)
	}
	out := "Starting session with SessionId: x\n" + Marker + base64.StdEncoding.EncodeToString(ct) + "\r\nExiting session\n"
	got, err := ParseOutput(out)
	if err != nil {
		t.Fatal(err)
	}
	pw, err := k.Decrypt(got)
	if err != nil || pw != "s3cret+/=Aa1!" {
		t.Fatalf("%q %v", pw, err)
	}
	if _, err := ParseOutput("nothing here"); err == nil {
		t.Fatal("没有密文应报错")
	}
}

func TestProvisionScript(t *testing.T) {
	k, _ := NewKeyPair()
	s, err := ProvisionScript("ssmt-alice", []string{"Remote Desktop Users"}, k.PublicXML())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"$user = 'ssmt-alice'", "@('Remote Desktop Users')", "RNGCryptoServiceProvider", "Encrypt([Text.Encoding]::UTF8.GetBytes($pw), $true)", Marker} {
		if !strings.Contains(s, want) {
			t.Errorf("脚本缺少 %q", want)
		}
	}
	if strings.Contains(s, "Write-Output $pw") || strings.Count(s, "$pw") != 3 {
		t.Error("明文密码绝不能出现在输出里")
	}
	bad := []struct {
		user   string
		groups []string
		xml    string
	}{
		{"Administrator", []string{"Administrators"}, k.PublicXML()},
		{"ssmt-a'; Remove-Item C:\\ -Recurse; '", []string{"Administrators"}, k.PublicXML()},
		{"ssmt-alice", []string{"Admins'; whoami; '"}, k.PublicXML()},
		{"ssmt-alice", nil, k.PublicXML()},
		{"ssmt-alice", []string{"Administrators"}, "<RSAKeyValue>'$(whoami)'</RSAKeyValue>"},
	}
	for _, b := range bad {
		if _, err := ProvisionScript(b.user, b.groups, b.xml); err == nil {
			t.Errorf("应拒绝 %+v", b)
		}
	}
}

func TestListAndDelete(t *testing.T) {
	names := ParseList("noise\n" + ListMarker + "ssmt-alice\r\n" + ListMarker + "Administrator\n" + ListMarker + "ssmt-bob\n")
	if len(names) != 2 || names[0] != "ssmt-alice" || names[1] != "ssmt-bob" {
		t.Fatalf("只保留 ssmt- 账号：%v", names)
	}
	s, err := DeleteScript(names)
	if err != nil || !strings.Contains(s, "@('ssmt-alice', 'ssmt-bob')") || !strings.Contains(s, "refusing to delete") {
		t.Fatalf("%v\n%s", err, s)
	}
	if _, err := DeleteScript([]string{"Administrator"}); err == nil {
		t.Fatal("只删 ssmt- 前缀的账号")
	}
}

func TestPSQuote(t *testing.T) {
	if psQuote("a'b") != "'a''b'" {
		t.Fatal(psQuote("a'b"))
	}
}

// fakeInstance 模拟实例侧的脚本：取出公钥，用 OAEP-SHA1 加密一个固定的密码。
func fakeInstance(password string, calls *[]string) Runner {
	return func(_ context.Context, script string) (string, error) {
		*calls = append(*calls, script)
		m := regexp.MustCompile(`<Modulus>([^<]+)</Modulus><Exponent>([^<]+)</Exponent>`).FindStringSubmatch(script)
		if m == nil {
			return "", errors.New("脚本里没有公钥")
		}
		n, _ := base64.StdEncoding.DecodeString(m[1])
		e, _ := base64.StdEncoding.DecodeString(m[2])
		pub := &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
		ct, _ := rsa.EncryptOAEP(sha1.New(), rand.Reader, pub, []byte(password), nil)
		return "Starting session\n" + Marker + base64.StdEncoding.EncodeToString(ct) + "\n", nil
	}
}

func TestProvisionAndScramble(t *testing.T) {
	var calls []string
	run := fakeInstance("Zm9vYmFy+/Aa1!", &calls)
	pw, err := Provision(context.Background(), run, "ssmt-alice", []string{"Remote Desktop Users"})
	if err != nil || pw != "Zm9vYmFy+/Aa1!" {
		t.Fatalf("%q %v", pw, err)
	}
	if strings.Contains(calls[0], pw) {
		t.Fatal("脚本参数里绝不能有明文密码")
	}
	if err := Scramble(context.Background(), run, "ssmt-alice", []string{"Remote Desktop Users"}); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 {
		t.Fatal(len(calls))
	}
}
