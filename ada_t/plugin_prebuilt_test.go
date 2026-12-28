package adat_test

// 新清单(kind=ui + ui 段)的预编译装载与信任策略:
//   - 源码目录 → 编译出 style/i18n/模块;
//   - Build 产物 → ParseBuilt 复原,不再读 .tsx;
//   - RequirePrebuilt / RequireSignature / ui.digest 的拒绝与通过路径。

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	ap "github.com/issueye/ada_plugin"
	"github.com/issueye/ada_t"
	"github.com/issueye/ada_t/backend/embed"
	"github.com/issueye/ada_t/plugin"
)

const preCardTSX = `import { reactive } from 'ada:surface'
import { tag } from './util'
export default {
  name: 'PreCard',
  setup() {
    const state = reactive({ msg: tag() })
    return { state }
  },
}

export const template = (
<Column gap="4">
    <Text class="hero">{state.msg}</Text>
  </Column>
)

export const style = ".hero { font-size: 20; color: #2f6fed; }"

export const i18n = { "zh-CN": { "hello": "你好" } }
`

const preUtilTS = `export function tag(): string { return 'pre-util' }`

// writePrebuiltPlugin 写一个 kind=ui 的新清单插件目录(源码在 ui/ 子目录)。
func writePrebuiltPlugin(t *testing.T, root string) {
	t.Helper()
	dir := filepath.Join(root, "ui")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{
  "id": "prebuilt",
  "name": "预编译插件",
  "version": "0.1.0",
  "kind": "ui",
  "caps": ["ui"],
  "ui": {
    "apiVersion": 2,
    "dir": "ui",
    "entry": "PreCard",
    "slots": [{"slot": "sidebar.item", "component": "PreCard"}],
    "capabilities": ["host.greet"]
  }
}`
	for name, body := range map[string]string{
		"plugin.json": manifest,
		"PreCard.tsx": preCardTSX,
		"util.ts":     preUtilTS,
	} {
		target := filepath.Join(root, name)
		if name != "plugin.json" {
			target = filepath.Join(dir, name)
		}
		if err := os.WriteFile(target, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCompileUIPluginSource(t *testing.T) {
	root := t.TempDir()
	writePrebuiltPlugin(t, root)
	pkg, m, err := adat.CompilePlugin(root)
	if err != nil {
		t.Fatalf("CompilePlugin: %v", err)
	}
	if pkg.Artifact != nil {
		t.Fatal("源码目录不应带预编译产物")
	}
	if m.UIEntry() != "PreCard" || len(m.UISlots()) != 1 {
		t.Fatalf("清单解析不对: %+v", m)
	}
	if len(pkg.Components) != 1 || pkg.Components[0].Style == nil || pkg.Components[0].I18n == nil {
		t.Fatalf("源码编译应带 style/i18n: %+v", pkg.Components[0])
	}
	if len(pkg.Modules) != 2 { // PreCard.tsx.js + util.ts
		t.Fatalf("模块数 = %d", len(pkg.Modules))
	}
}

func TestBuildParseBuiltKeepsStyleAndI18n(t *testing.T) {
	root := t.TempDir()
	writePrebuiltPlugin(t, root)
	pkg, _, err := adat.CompilePlugin(root)
	if err != nil {
		t.Fatal(err)
	}
	built := t.TempDir()
	if _, err := pkg.Build(built); err != nil {
		t.Fatalf("Build: %v", err)
	}
	// 把产物放进插件目录的 ui/,并把源码删掉:只有预编译产物时也能装载。
	uiDir := filepath.Join(root, "ui")
	for _, name := range []string{"PreCard.tsx", "util.ts"} {
		if err := os.Remove(filepath.Join(uiDir, name)); err != nil {
			t.Fatal(err)
		}
	}
	copyFiles(t, built, uiDir)

	got, m, err := adat.CompilePlugin(root)
	if err != nil {
		t.Fatalf("预编译装载: %v", err)
	}
	if got.Artifact == nil || got.Artifact.Digest == "" {
		t.Fatal("预编译装载应带 ui.manifest.json")
	}
	// legacy format 2 不再是签名对象:ada_plugin Verify 明示失效,
	// 本地装载只认 compile 的 legacy 自洽校验。
	if _, err := ap.Verify(uiDir); err == nil {
		t.Fatal("format 2 产物应被 ada_plugin 明示失效")
	}
	want := pkg.Components[0]
	gotComp := got.Components[0]
	if !reflect.DeepEqual(gotComp.Style, want.Style) {
		t.Fatalf("style 丢失:\n got %#v\nwant %#v", gotComp.Style, want.Style)
	}
	if !reflect.DeepEqual(gotComp.I18n, want.I18n) {
		t.Fatalf("i18n 丢失:\n got %#v\nwant %#v", gotComp.I18n, want.I18n)
	}
	if got.Modules["util.ts"] == nil {
		t.Fatal("相对导入模块路径丢失")
	}
	if m.UI.Digest != "" {
		t.Fatal("源码清单没有写 ui.digest,不应被篡改")
	}
}

func TestRequirePrebuiltRejectsSource(t *testing.T) {
	root := t.TempDir()
	writePrebuiltPlugin(t, root)
	b := embed.New(embed.Options{})
	app := newHostApp(t, b, adat.AppOptions{
		SlotMode:    true,
		PluginTrust: adat.PluginTrust{RequirePrebuilt: true},
	})
	defer app.Stop()
	if err := app.RegisterSlot(plugin.SlotSidebarItem); err != nil {
		t.Fatal(err)
	}
	if _, err := app.LoadPluginDir(root); err == nil {
		t.Fatal("RequirePrebuilt 下源码目录应被拒绝")
	}

	// 现场 Build 到 ui/,再装一次;这次必须通过。
	pkg, _, err := adat.CompilePlugin(root)
	if err != nil {
		t.Fatal(err)
	}
	uiDir := filepath.Join(root, "ui")
	if _, err := pkg.Build(uiDir); err != nil {
		t.Fatal(err)
	}
	if _, err := app.LoadPluginDir(root); err != nil {
		t.Fatalf("预编译产物应可装载: %v", err)
	}
}

func TestRequireSignatureVerifiesEnvelope(t *testing.T) {
	root := t.TempDir()
	writePrebuiltPlugin(t, root)
	pkg, _, err := adat.CompilePlugin(root)
	if err != nil {
		t.Fatal(err)
	}
	uiDir := filepath.Join(root, "ui")
	built, err := pkg.Build(uiDir)
	if err != nil {
		t.Fatal(err)
	}
	// 把 ui.digest 写进清单(发布工具做的事),重新加载清单以拿到新原文。
	man, err := plugin.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	man.UI.Digest = built.Digest
	raw, _ := json.MarshalIndent(man, "", "  ")
	raw = append(raw, '\n')
	path := filepath.Join(root, plugin.ManifestName)
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	covered := map[string]bool{"ui/" + ap.ArtifactName: true}
	for _, f := range built.Files {
		covered["ui/"+f.Name] = true
	}
	extras, err := ap.ExtrasDigest(root, covered, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	digest := ap.PayloadDigest("", built.Digest, extras)
	sig := ap.Signature{Format: ap.SignatureFormat, KeyID: "k1", Algo: "ed25519", Digest: digest,
		Signature: base64.StdEncoding.EncodeToString(ap.Sign(priv, raw, digest))}
	sb, _ := json.Marshal(sig)
	if err := os.WriteFile(filepath.Join(root, ap.SignatureFile), sb, 0o644); err != nil {
		t.Fatal(err)
	}

	b := embed.New(embed.Options{})
	app := newHostApp(t, b, adat.AppOptions{
		SlotMode: true,
		PluginTrust: adat.PluginTrust{
			RequireSignature: true,
			Keys:             map[string]ed25519.PublicKey{"k1": pub},
		},
	})
	defer app.Stop()
	if err := app.RegisterSlot(plugin.SlotSidebarItem); err != nil {
		t.Fatal(err)
	}
	if _, err := app.LoadPluginDir(root); err != nil {
		t.Fatalf("签名预编译插件应可装载: %v", err)
	}

	// 篡改 ui.manifest.json 后,签名摘要与产物不符,应拒绝。
	other := embed.New(embed.Options{})
	app2 := newHostApp(t, other, adat.AppOptions{
		SlotMode: true,
		PluginTrust: adat.PluginTrust{
			RequireSignature: true,
			Keys:             map[string]ed25519.PublicKey{"k1": pub},
		},
	})
	defer app2.Stop()
	_ = app2.RegisterSlot(plugin.SlotSidebarItem)
	// 改一个产物文件,让 ParseBuilt 的校验先失败。
	if err := os.WriteFile(filepath.Join(uiDir, "PreCard.module.js"), []byte("bad"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := app2.LoadPluginDir(root); err == nil {
		t.Fatal("产物被改后应拒绝装载")
	}
}

// copyFiles 复制目录内的普通文件(单层,产物目录是扁平的)。
func copyFiles(t *testing.T, src, dst string) {
	t.Helper()
	entries, err := os.ReadDir(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		b, err := os.ReadFile(filepath.Join(src, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dst, e.Name()), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
