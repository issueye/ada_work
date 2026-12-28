package ada_plugin

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// writeArtifact 造一个最小可验证产物目录,返回目录与清单。
func writeArtifact(t *testing.T) (string, *Manifest) {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		BundleName: "moebc-bytes\n",
		"logo.png": "png\n",
	}
	var entries []FileEntry
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		raw := []byte(files[name])
		sum := sha256.Sum256(raw)
		entries = append(entries, FileEntry{Name: name, SHA256: hex.EncodeToString(sum[:]), Bytes: len(raw)})
		if err := os.WriteFile(filepath.Join(dir, name), raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	m := &Manifest{
		Format: ArtifactFormat, Compiler: CompilerID, Runtime: RuntimeID, Entry: "Hello",
		Components: []ComponentEntry{{Name: "Hello", Module: "Hello.tsx"}},
		Files:      entries,
	}
	digest, err := m.ComputeDigest()
	if err != nil {
		t.Fatal(err)
	}
	m.Digest = digest
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ArtifactName), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir, m
}

func TestArtifactVerifyOK(t *testing.T) {
	dir, want := writeArtifact(t)
	got, err := Verify(dir)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if got.Digest != want.Digest || len(got.Components) != 1 {
		t.Fatalf("Verify = %+v", got)
	}
	if !IsDigest(got.Digest) {
		t.Fatalf("digest 形状不对: %q", got.Digest)
	}
}

func TestArtifactRejectsTamper(t *testing.T) {
	dir, _ := writeArtifact(t)
	// 改产物文件
	if err := os.WriteFile(filepath.Join(dir, BundleName), []byte("bad\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(dir); err == nil || !strings.Contains(err.Error(), CodeArtifact) {
		t.Fatalf("产物被改应报 %s: %v", CodeArtifact, err)
	}
}

func TestArtifactRejectsManifestDigest(t *testing.T) {
	dir, m := writeArtifact(t)
	m.Digest = "sha256:" + strings.Repeat("0", 64)
	raw, _ := json.Marshal(m)
	if err := os.WriteFile(filepath.Join(dir, ArtifactName), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(dir); err == nil || !strings.Contains(err.Error(), CodeArtifact) {
		t.Fatalf("摘要不符应拒绝: %v", err)
	}
}

func TestArtifactRequiresFormatAndDigest(t *testing.T) {
	dir, m := writeArtifact(t)
	m.Format = 1
	raw, _ := json.Marshal(m)
	_ = os.WriteFile(filepath.Join(dir, ArtifactName), raw, 0o644)
	if _, err := Verify(dir); err == nil || !strings.Contains(err.Error(), CodeArtifact) {
		t.Fatalf("旧格式应拒绝: %v", err)
	}

	dir, m = writeArtifact(t)
	m.Digest = ""
	raw, _ = json.Marshal(m)
	_ = os.WriteFile(filepath.Join(dir, ArtifactName), raw, 0o644)
	if _, err := Verify(dir); err == nil || !strings.Contains(err.Error(), "缺少 digest") {
		t.Fatalf("缺 digest 应拒绝: %v", err)
	}
}

func TestArtifactRejectsUnsafeFile(t *testing.T) {
	dir, m := writeArtifact(t)
	m.Files[0].Name = "../escape"
	digest, _ := m.ComputeDigest()
	m.Digest = digest
	raw, _ := json.Marshal(m)
	_ = os.WriteFile(filepath.Join(dir, ArtifactName), raw, 0o644)
	if _, err := Verify(dir); err == nil || !strings.Contains(err.Error(), CodeArtifact) {
		t.Fatalf("非法文件名应拒绝: %v", err)
	}
}

func TestArtifactDigestStable(t *testing.T) {
	_, m := writeArtifact(t)
	d1, err := m.ComputeDigest()
	if err != nil {
		t.Fatal(err)
	}
	d2, err := m.ComputeDigest()
	if err != nil {
		t.Fatal(err)
	}
	if d1 != d2 {
		t.Fatalf("摘要不稳定: %s != %s", d1, d2)
	}
}

func TestPayloadDigest(t *testing.T) {
	// 三分量统一绑定:任一分量变化摘要都变,且不等于任一分量本身(旧算法已废弃)。
	base := PayloadDigest("sha256:aa", "", "")
	if !IsDigest(base) || base == "sha256:aa" {
		t.Fatalf("组合摘要应为新摘要,得到 %q", base)
	}
	for _, got := range []string{
		PayloadDigest("sha256:bb", "", ""),
		PayloadDigest("sha256:aa", "sha256:bb", ""),
		PayloadDigest("sha256:aa", "", "sha256:bb"),
		PayloadDigest("", "", ""),
	} {
		if got == base || !IsDigest(got) {
			t.Fatalf("分量变化应改变摘要: %q vs %q", got, base)
		}
	}
	if PayloadDigest("sha256:aa", "", "") != base {
		t.Fatal("同分量摘要应确定")
	}
}

func TestEnvelope(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	raw := []byte(`{"id":"x","ui":{"apiVersion":2,"entry":"E"}}`)
	digest := PayloadDigest("sha256:aa", "sha256:bb", "")
	sig := &Signature{Format: SignatureFormat, KeyID: "k1", Algo: "ed25519", Digest: digest,
		Signature: base64.StdEncoding.EncodeToString(Sign(priv, raw, digest))}
	if err := VerifySignature(pub, raw, sig); err != nil {
		t.Fatalf("验签失败: %v", err)
	}
	// 改摘要 → 失败
	bad := *sig
	bad.Digest = PayloadDigest("sha256:cc", "sha256:bb", "")
	if err := VerifySignature(pub, raw, &bad); err == nil {
		t.Fatal("摘要被改后应失败")
	}
	// 缺 digest → 失败
	noDigest := *sig
	noDigest.Digest = ""
	if err := VerifySignature(pub, raw, &noDigest); err == nil {
		t.Fatal("缺 digest 应失败")
	}
	// 错公钥 → 失败
	otherPub, _, _ := ed25519.GenerateKey(rand.Reader)
	if err := VerifySignature(otherPub, raw, sig); err == nil {
		t.Fatal("错误公钥应失败")
	}
}

func TestArtifactFormat2ExplicitlyExpired(t *testing.T) {
	raw := []byte(`{"format":2,"planVersion":1,"entry":"Hello","components":[],"files":[]}`)
	if _, err := ParseManifest(raw); err == nil || !strings.Contains(err.Error(), "已失效") {
		t.Fatalf("format 2 应明示失效: %v", err)
	}
}

func TestArtifactUnknownFieldRejected(t *testing.T) {
	_, m := writeArtifact(t)
	raw, _ := json.Marshal(m)
	var doc map[string]any
	_ = json.Unmarshal(raw, &doc)
	doc["extraPower"] = true
	raw, _ = json.Marshal(doc)
	if _, err := ParseManifest(raw); err == nil || !strings.Contains(err.Error(), "未知字段") {
		t.Fatalf("未知字段应拒绝(不进摘要): %v", err)
	}
}

func TestArtifactCompilerRuntimeBoundInDigest(t *testing.T) {
	_, m := writeArtifact(t)
	base, _ := m.ComputeDigest()
	m2 := *m
	m2.Compiler = "ada_tsx/1.2"
	d2, _ := m2.ComputeDigest()
	m3 := *m
	m3.Runtime = "ada_tsx-runtime/1.1"
	d3, _ := m3.ComputeDigest()
	if d2 == base || d3 == base {
		t.Fatal("compiler/runtime 变化应改变 uiDigest")
	}
	m4 := *m
	m4.Compiler = "ada_tsx/2"
	if err := m4.Validate(); err == nil {
		t.Fatal("compiler 大版本不兼容应拒绝")
	}
}

func TestSignatureFormat2ExpiredAndUnknownField(t *testing.T) {
	if _, err := ParseSignature([]byte(`{"keyId":"k","algo":"ed25519","signature":"AA==","digest":"sha256:x"}`)); err == nil || !strings.Contains(err.Error(), "已失效") {
		t.Fatalf("旧签名应明示失效: %v", err)
	}
	if _, err := ParseSignature([]byte(`{"format":3,"keyId":"k","algo":"ed25519","signature":"AA==","digest":"sha256:x","extra":1}`)); err == nil {
		t.Fatal("签名未知字段应拒绝")
	}
}

func TestLimitsForTrustAndCheckArtifact(t *testing.T) {
	_, m := writeArtifact(t)
	if err := LimitsForTrust("third-party").CheckArtifact(m); err != nil {
		t.Fatal(err)
	}
	if err := (UILimits{MaxFiles: 1}).CheckArtifact(m); err == nil {
		t.Fatal("文件数超限应拒绝")
	}
	if err := (UILimits{MaxArtifactBytes: 1}).CheckArtifact(m); err == nil {
		t.Fatal("字节超限应拒绝")
	}
	if LimitsForTrust("bogus") != LimitsForTrust("third-party") {
		t.Fatal("未知 trust 应按 third-party")
	}
	if !(LimitsForTrust("builtin").MaxNodes > LimitsForTrust("verified").MaxNodes &&
		LimitsForTrust("verified").MaxNodes > LimitsForTrust("third-party").MaxNodes) {
		t.Fatal("限额应 builtin>verified>third-party")
	}
}
