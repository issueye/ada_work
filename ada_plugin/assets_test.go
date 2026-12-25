package ada_plugin

// assets 声明门禁:非法声明逐项拒绝(agent/ui 两侧同口径)、
// 声明进组合摘要(改字段必变、重排不变、无声明与旧摘要逐字一致)。

import (
	"strings"
	"testing"
)

func validAsset() Asset {
	return Asset{
		Name:   "model",
		URL:    "https://example.com/models/m.bin",
		SHA256: strings.Repeat("a", 64),
		Size:   1024,
		Path:   "assets/m.bin",
	}
}

func manifestWithAssets(assets ...Asset) *PluginManifest {
	return &PluginManifest{
		ID: "asset-demo", Version: "0.1.0", Kind: "ts", Entry: "plugin.ts",
		Assets: assets,
	}
}

func TestAssetsValidBothSides(t *testing.T) {
	m := manifestWithAssets(validAsset())
	if err := m.ValidateAgent(); err != nil {
		t.Fatalf("合法 assets 应通过 agent 校验: %v", err)
	}
	if err := m.ValidateUI(); err != nil {
		t.Fatalf("合法 assets 应通过桌面校验: %v", err)
	}
}

func TestAssetsRejected(t *testing.T) {
	mutate := func(fn func(*Asset)) []Asset {
		a := validAsset()
		fn(&a)
		return []Asset{a}
	}
	cases := []struct {
		name   string
		assets []Asset
	}{
		{"http 明文", mutate(func(a *Asset) { a.URL = "http://example.com/m.bin" })},
		{"file 协议", mutate(func(a *Asset) { a.URL = "file:///etc/passwd" })},
		{"相对 URL", mutate(func(a *Asset) { a.URL = "/m.bin" })},
		{"URL 带凭据", mutate(func(a *Asset) { a.URL = "https://user:pass@example.com/m.bin" })},
		{"URL 带 fragment", mutate(func(a *Asset) { a.URL = "https://example.com/m.bin#x" })},
		{"哈希太短", mutate(func(a *Asset) { a.SHA256 = "abc" })},
		{"哈希大写", mutate(func(a *Asset) { a.SHA256 = strings.Repeat("A", 64) })},
		{"哈希非 hex", mutate(func(a *Asset) { a.SHA256 = strings.Repeat("g", 64) })},
		{"size 为零", mutate(func(a *Asset) { a.Size = 0 })},
		{"size 为负", mutate(func(a *Asset) { a.Size = -1 })},
		{"size 超 2GiB", mutate(func(a *Asset) { a.Size = MaxAssetSize + 1 })},
		{"name 为空", mutate(func(a *Asset) { a.Name = "" })},
		{"name 带空白", mutate(func(a *Asset) { a.Name = " model" })},
		{"path 逃逸", mutate(func(a *Asset) { a.Path = "../evil.bin" })},
		{"path 内嵌 ..", mutate(func(a *Asset) { a.Path = "assets/../../evil.bin" })},
		{"path 绝对", mutate(func(a *Asset) { a.Path = "/tmp/evil.bin" })},
		{"path 盘符", mutate(func(a *Asset) { a.Path = "C:/evil.bin" })},
		{"path 反斜杠", mutate(func(a *Asset) { a.Path = `assets\m.bin` })},
		{"path 非规范", mutate(func(a *Asset) { a.Path = "./assets/m.bin" })},
		{"path 为空", mutate(func(a *Asset) { a.Path = "" })},
		{"path 落保留名", mutate(func(a *Asset) { a.Path = "plugin.json" })},
		{"path 落签名保留名", mutate(func(a *Asset) { a.Path = "sub/plugin.sig.json" })},
		{"path 落 UI 清单保留名", mutate(func(a *Asset) { a.Path = "ui/ui.manifest.json" })},
		{"name 重复", []Asset{validAsset(), func() Asset { a := validAsset(); a.Path = "assets/other.bin"; return a }()}},
		{"path 重复", []Asset{validAsset(), func() Asset { a := validAsset(); a.Name = "other"; return a }()}},
		{"path 大小写折叠重名", []Asset{validAsset(), func() Asset {
			a := validAsset()
			a.Name = "other"
			a.Path = "Assets/M.bin"
			return a
		}()}},
		{"path 父子撞名", []Asset{validAsset(), func() Asset {
			a := validAsset()
			a.Name = "nested"
			a.Path = "assets/m.bin/inner.bin"
			return a
		}()}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := manifestWithAssets(tc.assets...).ValidateAgent(); err == nil {
				t.Fatalf("agent 侧应拒绝 %s", tc.name)
			}
			if err := manifestWithAssets(tc.assets...).ValidateUI(); err == nil {
				t.Fatalf("桌面侧应拒绝 %s", tc.name)
			}
		})
	}
	tooMany := make([]Asset, MaxAssetsPerPlugin+1)
	for i := range tooMany {
		tooMany[i] = validAsset()
		tooMany[i].Name = "a" + strings.Repeat("x", i)
		tooMany[i].Path = "assets/" + tooMany[i].Name + ".bin"
	}
	if err := manifestWithAssets(tooMany...).ValidateAgent(); err == nil {
		t.Fatal("assets 项数超上限应拒绝")
	}
}

func TestAssetsDigestBindsDeclaration(t *testing.T) {
	base := validAsset()
	other := validAsset()
	other.Name, other.Path = "tokenizer", "assets/tok.bin"
	digest := AssetsDigest([]Asset{base, other})
	if !IsDigest(digest) {
		t.Fatalf("AssetsDigest 应为 sha256 摘要,得到 %q", digest)
	}
	// 声明重排不改变摘要:顺序不是语义。
	if got := AssetsDigest([]Asset{other, base}); got != digest {
		t.Fatalf("重排声明摘要应不变: %s != %s", got, digest)
	}
	// 改任一字段摘要必变:签名覆盖声明本身。
	for name, fn := range map[string]func(*Asset){
		"改 URL": func(a *Asset) { a.URL = "https://example.com/models/other.bin" },
		"改哈希":   func(a *Asset) { a.SHA256 = strings.Repeat("b", 64) },
		"改大小":   func(a *Asset) { a.Size++ },
		"改路径":   func(a *Asset) { a.Path = "assets/renamed.bin" },
		"改名称":   func(a *Asset) { a.Name = "model2" },
	} {
		changed := base
		fn(&changed)
		if got := AssetsDigest([]Asset{changed, other}); got == digest {
			t.Fatalf("%s 应改变 assets 摘要", name)
		}
	}
	if AssetsDigest(nil) != "" {
		t.Fatal("无 assets 时分量应为空")
	}
}

func TestPayloadDigestWithAssets(t *testing.T) {
	// 无 assets:与 v2 三分量摘要逐字一致,旧签名/索引不失效。
	if got, want := PayloadDigestWithAssets("sha256:aa", "sha256:bb", "sha256:cc", ""),
		PayloadDigest("sha256:aa", "sha256:bb", "sha256:cc"); got != want {
		t.Fatalf("无 assets 组合摘要应不变: %s != %s", got, want)
	}
	withAssets := PayloadDigestWithAssets("sha256:aa", "", "", AssetsDigest([]Asset{validAsset()}))
	if withAssets == PayloadDigest("sha256:aa", "", "") {
		t.Fatal("有 assets 时组合摘要应不同")
	}
	changed := validAsset()
	changed.URL = "https://cdn.example.com/m.bin"
	if got := PayloadDigestWithAssets("sha256:aa", "", "", AssetsDigest([]Asset{changed})); got == withAssets {
		t.Fatal("改资产 URL 应改变组合摘要(验签失败)")
	}
}
