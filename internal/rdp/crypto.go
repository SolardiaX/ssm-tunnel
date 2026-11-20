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

// KeyPair is a one-time RSA key: memory only, never written to disk (4.11).
type KeyPair struct {
	priv *rsa.PrivateKey
}

// NewKeyPair generates a one-time 2048-bit key pair.
func NewKeyPair() (*KeyPair, error) {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	return &KeyPair{priv: k}, nil
}

// PublicXML returns the .NET RSAKeyValue XML. Windows PowerShell 5.1 (.NET Framework) lacks
// ImportSubjectPublicKeyInfo, so the key can only be imported with RSACryptoServiceProvider.FromXmlString
// (section 10). The content is base64 characters only, so it is safe inside a single-quoted string.
func (k *KeyPair) PublicXML() string {
	pub := k.priv.PublicKey
	e := big.NewInt(int64(pub.E)).Bytes()
	return "<RSAKeyValue><Modulus>" + base64.StdEncoding.EncodeToString(pub.N.Bytes()) +
		"</Modulus><Exponent>" + base64.StdEncoding.EncodeToString(e) + "</Exponent></RSAKeyValue>"
}

// Decrypt decrypts the ciphertext returned by the instance. The padding is OAEP-SHA1, which is what
// RSACryptoServiceProvider.Encrypt($bytes, $true) uses in PS 5.1 (section 10, "RSA padding").
func (k *KeyPair) Decrypt(b64 string) (string, error) {
	ct, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil {
		return "", fmt.Errorf("ciphertext is not valid base64: %w", err)
	}
	pt, err := rsa.DecryptOAEP(sha1.New(), nil, k.priv, ct, nil)
	if err != nil {
		return "", fmt.Errorf("decrypt: %w", err)
	}
	return string(pt), nil
}

// Forget discards the private key. Call it right after use.
func (k *KeyPair) Forget() { k.priv = nil }

// Marker prefixes the line on which the script prints the ciphertext.
const Marker = "SSMT-CIPHERTEXT:"

// ParseOutput finds the ciphertext line in the session output. The plugin mixes in lines such as "Starting session ...".
func ParseOutput(out string) (string, error) {
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, Marker) {
			return strings.TrimPrefix(line, Marker), nil
		}
	}
	return "", errors.New("instance returned no ciphertext")
}
