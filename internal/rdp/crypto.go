package rdp

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
	"strings"
)

// KeyPair 是一次性的 RSA 密钥：只在内存里，不落盘（4.11）。
type KeyPair struct {
	priv *rsa.PrivateKey
}

// NewKeyPair 生成一对 2048 位的一次性密钥。
func NewKeyPair() (*KeyPair, error) {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	return &KeyPair{priv: k}, nil
}

// PublicXML 返回 .NET 的 RSAKeyValue XML。Windows PowerShell 5.1（.NET Framework）没有
// ImportSubjectPublicKeyInfo，只能用 RSACryptoServiceProvider.FromXmlString 导入（第 10 节）。
// 内容只有 base64 字符，可以安全地放进单引号字符串。
func (k *KeyPair) PublicXML() string {
	pub := k.priv.PublicKey
	e := big.NewInt(int64(pub.E)).Bytes()
	return "<RSAKeyValue><Modulus>" + base64.StdEncoding.EncodeToString(pub.N.Bytes()) +
		"</Modulus><Exponent>" + base64.StdEncoding.EncodeToString(e) + "</Exponent></RSAKeyValue>"
}

// Decrypt 解开实例返回的密文。填充是 OAEP-SHA1：PS 5.1 的 RSACryptoServiceProvider.Encrypt($bytes, $true)
// 用的就是它（第 10 节"RSA 填充方式"）。
func (k *KeyPair) Decrypt(b64 string) (string, error) {
	ct, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil {
		return "", fmt.Errorf("密文不是合法的 base64：%w", err)
	}
	pt, err := rsa.DecryptOAEP(sha1.New(), nil, k.priv, ct, nil)
	if err != nil {
		return "", fmt.Errorf("解密失败：%w", err)
	}
	return string(pt), nil
}

// Forget 丢弃私钥。用完立即调用。
func (k *KeyPair) Forget() { k.priv = nil }

// Marker 是脚本输出密文那一行的前缀。
const Marker = "SSMT-CIPHERTEXT:"

// ParseOutput 从会话输出里找出密文那一行。plugin 会混入 "Starting session ..." 之类的行。
func ParseOutput(out string) (string, error) {
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, Marker) {
			return strings.TrimPrefix(line, Marker), nil
		}
	}
	return "", errors.New("实例没有返回密文")
}
