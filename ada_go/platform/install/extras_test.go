package install_test

// 附加文件进组合摘要:签名覆盖、篡改检出、旧签名拒绝、超限拒绝。

import (
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/caps"
	"github.com/issueye/ada_go_v2/platform/install"
	"github.com/issueye/ada_go_v2/platform/loader"
	"github.com/issueye/ada_jsrt/compile"
	ap "github.com/issueye/ada_plugin"
)

// 签名覆盖附加文件:改模型文件后验签摘要不符,错误明示需重新安装。
func TestSignedExtrasTamperDetected(t *testing.T) {
	dir, raw, _ := writeTSPlugin(t)
	writeFile(t, dir, "data/model.bin", "weights")
	preview, err := install.VerifyDir(dir, install.Options{})
	if err != nil {
		t.Fatal(err)
	}
	keys, priv := newKeyRing(t, caps.TrustVerified)
	writeSignature(t, dir, "k1", preview.Digest, install.Sign(priv, raw, preview.Digest))
	info, err := install.VerifyDir(dir, install.Options{Keys: keys, RequireSignature: true})
	if err != nil {
		t.Fatalf("带附加文件的签名插件应通过: %v", err)
	}
	if !info.Signed || info.Digest != preview.Digest {
		t.Fatalf("info = %+v", info)
	}

	writeFile(t, dir, "data/model.bin", "tampered")
	if _, err := install.VerifyDir(dir, install.Options{Keys: keys}); err == nil ||
		!strings.Contains(err.Error(), "重新安装") {
		t.Fatalf("附加文件被篡改应拒绝并明示重新安装: %v", err)
	}
}

// 无附加文件与有附加文件的摘要不同;同内容不同创建顺序摘要相同。
func TestExtrasDigestInInfo(t *testing.T) {
	dir1, _, digest1 := writeTSPlugin(t)
	writeFile(t, dir1, "b.txt", "2")
	writeFile(t, dir1, "a/x.txt", "1")
	info1, err := install.VerifyDir(dir1, install.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if info1.Digest == digest1 {
		t.Fatal("附加文件应改变组合摘要")
	}
	dir2, _, _ := writeTSPlugin(t)
	writeFile(t, dir2, "a/x.txt", "1")
	writeFile(t, dir2, "b.txt", "2")
	info2, err := install.VerifyDir(dir2, install.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if info1.Digest != info2.Digest {
		t.Fatalf("排序应确定: %s != %s", info1.Digest, info2.Digest)
	}
}

// 旧算法签名(摘要=后端 Artifact 摘要、无 digest 字段)一律拒绝并明示重新安装。
func TestOldSignatureRejected(t *testing.T) {
	dir, raw, _ := writeTSPlugin(t)
	sources, err := loader.CollectSources(dir)
	if err != nil {
		t.Fatal(err)
	}
	artifact, err := compile.Build("ts-demo", "plugin.ts", sources, compile.Options{})
	if err != nil {
		t.Fatal(err)
	}
	keys, priv := newKeyRing(t, caps.TrustVerified)
	writeSignature(t, dir, "k1", artifact.Digest, install.Sign(priv, raw, artifact.Digest))
	if _, err := install.VerifyDir(dir, install.Options{Keys: keys}); err == nil ||
		!strings.Contains(err.Error(), "重新安装") {
		t.Fatalf("旧算法签名应拒绝并明示重新安装: %v", err)
	}

	writeSignature(t, dir, "k1", "", install.Sign(priv, raw, artifact.Digest))
	if _, err := install.VerifyDir(dir, install.Options{Keys: keys}); err == nil ||
		!strings.Contains(err.Error(), "重新安装") {
		t.Fatalf("缺 digest 的旧签名应拒绝并明示重新安装: %v", err)
	}
}

// UI 目录里清单外的文件同样进摘要;超限附加文件在校验期拒绝。
func TestUIStrayFileAndOversizeExtra(t *testing.T) {
	dir, _, uiDigest := writeUIPlugin(t)
	writeFile(t, dir, "ui/stray.bin", "xx")
	info, err := install.VerifyDir(dir, install.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if info.Digest == ap.PayloadDigest("", uiDigest, "") {
		t.Fatal("ui/ 清单外文件应改变组合摘要")
	}
	if _, err := install.VerifyDir(dir, install.Options{MaxBytes: 1}); err == nil ||
		!strings.Contains(err.Error(), "上限") {
		t.Fatalf("超限附加文件应拒绝: %v", err)
	}
}
