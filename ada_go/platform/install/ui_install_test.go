package install_test

// UI 插件(kind=ui 与 ts+ui)的安装语义:摘要覆盖后端 + UI、预编译产物校验、
// 签名绑定组合摘要、篡改拒绝。

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/caps"
	"github.com/issueye/ada_go_v2/platform/install"
	"github.com/issueye/ada_go_v2/platform/loader"
	"github.com/issueye/ada_go_v2/platform/plugin"
	"github.com/issueye/ada_jsrt/compile"
	ap "github.com/issueye/ada_plugin"
)

// writeUIArtifacts 造一个最小 UI 产物目录(<dir>/ui),返回产物摘要。
func writeUIArtifacts(t *testing.T, dir string) string {
	t.Helper()
	uiDir := filepath.Join(dir, "ui")
	if err := os.MkdirAll(uiDir, 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"HelloCard.plan.json":  `{"planVersion":1,"component":"HelloCard"}`,
		"HelloCard.module.js":  "export default { name: 'HelloCard' }\n",
		"HelloCard.style.json": `{"hero":{"font-size":20}}`,
		"HelloCard.i18n.json":  `{"zh-CN":{"hi":"你好"}}`,
		"dep_util.js":          "export const x = 1\n",
	}
	var entries []ap.FileEntry
	for name, body := range files {
		raw := []byte(body)
		sum := sha256.Sum256(raw)
		entries = append(entries, ap.FileEntry{Name: name, SHA256: hex.EncodeToString(sum[:]), Bytes: len(raw)})
		if err := os.WriteFile(filepath.Join(uiDir, name), raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	m := &ap.Manifest{
		Format: ap.ArtifactFormat, PlanVersion: ap.PlanVersion, Entry: "HelloCard",
		Components: []ap.ComponentEntry{{
			Name: "HelloCard", Plan: "HelloCard.plan.json", Module: "HelloCard.tsx.js",
			ModuleFile: "HelloCard.module.js", Style: "HelloCard.style.json", I18n: "HelloCard.i18n.json",
		}},
		Modules: []ap.ModuleEntry{{Path: "util.ts", File: "dep_util.js"}},
		Files:   entries,
	}
	digest, err := m.ComputeDigest()
	if err != nil {
		t.Fatal(err)
	}
	m.Digest = digest
	raw, _ := json.MarshalIndent(m, "", "  ")
	if err := os.WriteFile(filepath.Join(uiDir, ap.ArtifactName), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	return digest
}

// writeUIPlugin 写一个 kind=ui 的插件目录,返回目录、清单原文、UI 摘要。
func writeUIPlugin(t *testing.T) (dir string, raw []byte, uiDigest string) {
	t.Helper()
	dir = t.TempDir()
	uiDigest = writeUIArtifacts(t, dir)
	m := plugin.Manifest{
		ID: "ui-demo", Name: "UI demo", Version: "0.1.0", Kind: "ui",
		Caps: []string{"ui"},
		UI: &ap.Spec{
			APIVersion: ap.APIVersion, Dir: "ui", Entry: "HelloCard",
			Slots:        []ap.Slot{{Slot: "sidebar.item", Component: "HelloCard", Order: 10}},
			Capabilities: []string{"host.bots.list"},
			Digest:       uiDigest,
		},
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	b = append(b, '\n')
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir, b, uiDigest
}

func TestVerifyUIUnsigned(t *testing.T) {
	dir, _, uiDigest := writeUIPlugin(t)
	info, err := install.VerifyDir(dir, install.Options{})
	if err != nil {
		t.Fatalf("未签名 UI 插件应可校验: %v", err)
	}
	if info.Kind != "ui" || info.Digest != ap.PayloadDigest("", uiDigest, "") {
		t.Fatalf("info = %+v", info)
	}
	if info.Trust != caps.TrustThirdParty || info.Signed {
		t.Fatalf("未签名插件信任应为 third-party,实际 %s signed=%v", info.Trust, info.Signed)
	}
}

func TestVerifyUIRejectsTamper(t *testing.T) {
	dir, _, _ := writeUIPlugin(t)
	if err := os.WriteFile(filepath.Join(dir, "ui", "HelloCard.module.js"), []byte("bad"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := install.VerifyDir(dir, install.Options{}); err == nil || !strings.Contains(err.Error(), "UI 产物") {
		t.Fatalf("UI 产物被改应拒绝: %v", err)
	}
}

func TestVerifyUISignature(t *testing.T) {
	dir, raw, uiDigest := writeUIPlugin(t)
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	digest := ap.PayloadDigest("", uiDigest, "")
	sig := install.Signature{KeyID: "k1", Algo: "ed25519", Digest: digest,
		Signature: base64.StdEncoding.EncodeToString(ap.Sign(priv, raw, digest))}
	b, _ := json.Marshal(sig)
	if err := os.WriteFile(filepath.Join(dir, install.SignatureFile), b, 0o644); err != nil {
		t.Fatal(err)
	}
	keys := map[string]install.Key{"k1": {Public: pub, Trust: caps.TrustVerified}}
	info, err := install.VerifyDir(dir, install.Options{Keys: keys, RequireSignature: true})
	if err != nil {
		t.Fatalf("签名 UI 插件应通过: %v", err)
	}
	if !info.Signed || info.Trust != caps.TrustVerified || info.Digest != digest {
		t.Fatalf("info = %+v", info)
	}

	// 篡改清单里的 ui.digest 后签名不再成立。
	m, err := plugin.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	m.UI.Digest = "sha256:" + strings.Repeat("0", 64)
	raw2, _ := json.Marshal(m)
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), raw2, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := install.VerifyDir(dir, install.Options{Keys: keys, RequireSignature: true}); err == nil {
		t.Fatal("清单被改后应验签失败")
	}
}

func TestVerifyUIRequiresSignature(t *testing.T) {
	dir, _, _ := writeUIPlugin(t)
	if _, err := install.VerifyDir(dir, install.Options{RequireSignature: true}); err == nil || !strings.Contains(err.Error(), "未签名") {
		t.Fatalf("要求签名时应拒绝未签名 UI 插件: %v", err)
	}
}

func TestVerifyUIRejectsSourceOnly(t *testing.T) {
	dir := t.TempDir()
	m := plugin.Manifest{
		ID: "ui-demo", Version: "0.1.0", Kind: "ui", Caps: []string{"ui"},
		UI: &ap.Spec{APIVersion: 1, Dir: "ui", Entry: "HelloCard"},
	}
	b, _ := json.Marshal(m)
	_ = os.WriteFile(filepath.Join(dir, "plugin.json"), b, 0o644)
	if _, err := install.VerifyDir(dir, install.Options{}); err == nil {
		t.Fatal("没有 ui.manifest.json 应拒绝(远程安装只接受预编译产物)")
	}
}

// 全栈插件:后端 Artifact + UI 产物一起进组合摘要;ui/ 不污染后端源码扫描。
func TestVerifyFullStackCombinedDigest(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "plugin.ts"), []byte(tsPluginSource), 0o644); err != nil {
		t.Fatal(err)
	}
	uiDigest := writeUIArtifacts(t, dir)
	sources, err := loader.CollectSources(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(sources) != 1 {
		t.Fatalf("ui/ 不应进入后端源码集,实际 %v", sources)
	}
	artifact, err := compile.Build("full-demo", "plugin.ts", sources, compile.Options{})
	if err != nil {
		t.Fatal(err)
	}
	m := plugin.Manifest{
		ID: "full-demo", Version: "0.1.0", Kind: "ts", Entry: "plugin.ts", Caps: []string{"ui"},
		UI: &ap.Spec{APIVersion: 1, Dir: "ui", Entry: "HelloCard",
			Slots:  []ap.Slot{{Slot: "sidebar.item", Component: "HelloCard"}},
			Digest: uiDigest},
	}
	raw, _ := json.Marshal(m)
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := install.VerifyDir(dir, install.Options{})
	if err != nil {
		t.Fatalf("全栈插件应可校验: %v", err)
	}
	want := ap.PayloadDigest(artifact.Digest, uiDigest, "")
	if info.Digest != want {
		t.Fatalf("组合摘要 = %s, want %s", info.Digest, want)
	}
}
