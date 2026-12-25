package install_test

// assets 声明进组合摘要与落点重名检查(D1):签名绑定声明、
// 下载前后摘要不变、包内夹带同名文件拒绝。

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/caps"
	"github.com/issueye/ada_go_v2/platform/install"
)

// writeTSPluginWithAssets 写带一项 assets 声明的 ts 插件,返回目录与清单原文。
func writeTSPluginWithAssets(t *testing.T, assetBody string) (dir string, raw []byte) {
	t.Helper()
	dir = t.TempDir()
	sum := sha256.Sum256([]byte(assetBody))
	manifest := fmt.Sprintf(`{"id":"ts-demo","version":"0.1.0","kind":"ts","entry":"plugin.ts","provide":["ts.demo"],`+
		`"assets":[{"name":"model","url":"https://example.com/m.bin","sha256":%q,"size":%d,"path":"assets/m.bin"}]}`,
		hex.EncodeToString(sum[:]), len(assetBody))
	writeFile(t, dir, "plugin.ts", tsPluginSource)
	writeFile(t, dir, "plugin.json", manifest)
	return dir, []byte(manifest)
}

// 签名覆盖 assets 声明:改 URL 后验签摘要不符;声明本身使组合摘要
// 不同于无 assets 的同一插件。
func TestSignedAssetsDeclarationBound(t *testing.T) {
	dir, raw := writeTSPluginWithAssets(t, "weights")
	preview, err := install.VerifyDir(dir, install.Options{})
	if err != nil {
		t.Fatal(err)
	}
	_, _, plainDigest := writeTSPlugin(t)
	if preview.Digest == plainDigest {
		t.Fatal("assets 声明应改变组合摘要")
	}
	keys, priv := newKeyRing(t, caps.TrustVerified)
	writeSignature(t, dir, "k1", preview.Digest, install.Sign(priv, raw, preview.Digest))
	if _, err := install.VerifyDir(dir, install.Options{Keys: keys, RequireSignature: true}); err != nil {
		t.Fatalf("带 assets 的签名插件应通过: %v", err)
	}

	tampered := strings.Replace(string(raw), "example.com", "evil.example.com", 1)
	writeFile(t, dir, "plugin.json", tampered)
	if _, err := install.VerifyDir(dir, install.Options{Keys: keys}); err == nil {
		t.Fatal("篡改 assets URL 应验签失败")
	}
}

// 资产下载落盘后重验:摘要不变(落点不进附加文件),且与声明一致的
// 已有文件被接受;不一致的夹带文件拒绝覆盖。
func TestAssetsPathExistingFile(t *testing.T) {
	dir, _ := writeTSPluginWithAssets(t, "weights")
	before, err := install.VerifyDir(dir, install.Options{})
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, dir, "assets/m.bin", "weights") // 模拟已下载本体
	after, err := install.VerifyDir(dir, install.Options{})
	if err != nil {
		t.Fatalf("已下载资产重验应通过: %v", err)
	}
	if after.Digest != before.Digest {
		t.Fatalf("下载前后组合摘要应不变: %s != %s", after.Digest, before.Digest)
	}

	writeFile(t, dir, "assets/m.bin", "weightX") // 同大小、哈希不符
	if _, err := install.VerifyDir(dir, install.Options{}); err == nil ||
		!strings.Contains(err.Error(), "拒绝覆盖") {
		t.Fatalf("落点已有不符文件应拒绝: %v", err)
	}
}
