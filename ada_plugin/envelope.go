// Package ada_plugin 的签名信封:摘要组合、签名原文、ed25519 校验。
//
// 消息格式与 ada_go install 完全一致("ada-plugin-v2\n" + 清单原文 + "\n" + digest);
// 桌面端只验签、不重算后端产物,所以信封里单独记录组合摘要(sig.Digest)。
package ada_plugin

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
)

// SignatureFile 是插件目录里的签名文件名。
const SignatureFile = "plugin.sig.json"

// SignatureMessagePrefix 是签名原文前缀。
const SignatureMessagePrefix = "ada-plugin-v2\n"

// Signature 是 plugin.sig.json 的内容。
//
// Digest 是组合摘要(sigDigest):发布端写、安装端校验;桌面端用它验签,
// 因为桌面不编译后端,无法自己重算 backendDigest。
type Signature struct {
	KeyID     string `json:"keyId"`
	Algo      string `json:"algo"`
	Signature string `json:"signature"` // base64
	Digest    string `json:"digest,omitempty"`
}

// PayloadDigest 返回签名覆盖的组合摘要:后端 Artifact、UI 产物、附加文件
// 三分量统一绑定,缺失分量传 ""。旧算法(v1/无 UI 时等于后端摘要)已废弃,
// 旧签名与旧索引摘要一律不符,需重新签名/重新安装。
func PayloadDigest(backendDigest, uiDigest, extrasDigest string) string {
	sum := sha256.Sum256([]byte("ada-plugin-payload-v2\n" + backendDigest + "\n" + uiDigest + "\n" + extrasDigest))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// Message 构造签名原文。
func Message(manifestJSON []byte, digest string) []byte {
	return []byte(SignatureMessagePrefix + string(manifestJSON) + "\n" + digest)
}

// Sign 用私钥签名。
func Sign(priv ed25519.PrivateKey, manifestJSON []byte, digest string) []byte {
	return ed25519.Sign(priv, Message(manifestJSON, digest))
}

// VerifySignature 校验一个 plugin.sig.json:算法、base64、digest 与公钥。
func VerifySignature(pub ed25519.PublicKey, manifestJSON []byte, sig *Signature) error {
	if sig == nil {
		return fmt.Errorf("plugin: 没有签名")
	}
	if sig.Algo != "" && sig.Algo != "ed25519" {
		return fmt.Errorf("plugin: 不支持的签名算法 %q", sig.Algo)
	}
	if sig.Digest == "" {
		return fmt.Errorf("plugin: 签名缺少 digest")
	}
	if len(pub) != ed25519.PublicKeySize {
		return fmt.Errorf("plugin: 公钥长度非法")
	}
	raw, err := base64.StdEncoding.DecodeString(sig.Signature)
	if err != nil {
		return fmt.Errorf("plugin: 签名不是合法 base64: %w", err)
	}
	if !ed25519.Verify(pub, Message(manifestJSON, sig.Digest), raw) {
		return fmt.Errorf("plugin: 签名校验失败")
	}
	return nil
}

// ParseSignature 解析 plugin.sig.json 的内容。
func ParseSignature(data []byte) (*Signature, error) {
	var s Signature
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("plugin: 签名文件损坏: %w", err)
	}
	return &s, nil
}
