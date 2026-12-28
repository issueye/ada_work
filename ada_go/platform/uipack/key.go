package uipack

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"strings"
)

// parsePEMPrivateKey 解析 PEM PKCS#8 ed25519 私钥。
func parsePEMPrivateKey(text string) (ed25519.PrivateKey, error) {
	block, _ := pem.Decode([]byte(text))
	if block == nil {
		return nil, fmt.Errorf("uipack: 私钥 PEM 无法解析")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("uipack: 私钥不是 PKCS#8: %w", err)
	}
	priv, ok := parsed.(ed25519.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("uipack: 私钥不是 ed25519(得到 %T)", parsed)
	}
	if !strings.Contains(text, "PRIVATE KEY") {
		return nil, fmt.Errorf("uipack: 私钥 PEM 头非法")
	}
	return priv, nil
}
