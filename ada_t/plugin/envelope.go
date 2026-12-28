package plugin

// 签名信封的桌面验签(包层,批4 自 ada_t/plugin_host.go 迁入并改
// format 3 产物形状):plugin.sig.json + keyring + 组合摘要重算。
// 安装索引在场时桌面采信安装期结论,不走这里(见宿主 trustOf)。

import (
	"crypto/ed25519"
	"fmt"
	"os"
	"path/filepath"

	ap "github.com/issueye/ada_plugin"
)

// VerifyEnvelope 校验 plugin.sig.json:清单原文 + 组合摘要 + keyring。
// artifact 是 format 3 产物清单(已由 ada_plugin.Verify 校验摘要)。
func VerifyEnvelope(m *Manifest, artifact *ap.Manifest, keys map[string]ed25519.PublicKey) error {
	if m == nil || artifact == nil {
		return fmt.Errorf("plugin: 清单与产物都不能为空,无法验签")
	}
	if m.Dir == "" {
		return fmt.Errorf("plugin %s: 缺少来源目录,无法验签", m.ID)
	}
	b, err := os.ReadFile(filepath.Join(m.Dir, ap.SignatureFile))
	if err != nil {
		return fmt.Errorf("插件 %s 缺少 %s: %w", m.ID, ap.SignatureFile, err)
	}
	sig, err := ap.ParseSignature(b)
	if err != nil {
		return err
	}
	if sig.KeyID == "" {
		return fmt.Errorf("插件 %s 的签名缺少 keyId", m.ID)
	}
	pub, ok := keys[sig.KeyID]
	if !ok {
		return fmt.Errorf("插件 %s 的签名密钥 %q 不在 keyring 里", m.ID, sig.KeyID)
	}
	if err := ap.VerifySignature(pub, m.Raw, sig); err != nil {
		return fmt.Errorf("插件 %s: %w", m.ID, err)
	}
	// 纯 UI 插件能独立重算组合摘要(UI 产物 + 附加文件);
	// 全栈插件的 backendDigest 只有安装端知道,桌面只信签名里的组合摘要。
	if m.IsUIOnly() {
		covered := ap.UICoveredPaths(m.UIDir(), artifact)
		for name := range m.AssetCoveredPaths() {
			covered[name] = true
		}
		extras, err := ap.ExtrasDigest(m.Dir, covered, 0, 0)
		if err != nil {
			return fmt.Errorf("插件 %s 的附加文件无效: %w", m.ID, err)
		}
		if sig.Digest != ap.PayloadDigestWithAssets("", artifact.Digest, extras, ap.AssetsDigest(m.Assets)) {
			return fmt.Errorf("插件 %s 的签名摘要与产物不符:文件被篡改,或为旧版 digest 算法签名,需重新打包并重新签名", m.ID)
		}
	}
	return nil
}
