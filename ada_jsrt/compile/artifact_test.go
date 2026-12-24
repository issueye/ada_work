package compile_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strings"
	"testing"

	"github.com/issueye/ada_jsrt/compile"
)

// historicalDigest 是无 Deps 时的旧公式:按路径排序喂「路径\0内容\0」。
// 存量产物靠它校验,公式一变全部失效——这个辅助函数就是兼容性契约本身。
func historicalDigest(files map[string]string) string {
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	h := sha256.New()
	for _, name := range names {
		h.Write([]byte(name))
		h.Write([]byte{0})
		h.Write([]byte(files[name]))
		h.Write([]byte{0})
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

// 1. 无 Deps 的旧 artifact:digest 公式不变、JSON 不出现 deps 字段,
// 历史产物(手工按旧公式算 digest)仍能 ParseArtifact。
func TestArtifactNoDepsDigestCompat(t *testing.T) {
	files := map[string]string{"plugin.ts": "export const x = 1;"}
	old := map[string]any{
		"id": "demo", "entry": "plugin.ts", "files": files,
		"digest": historicalDigest(files),
	}
	raw, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	art, err := compile.ParseArtifact(raw)
	if err != nil {
		t.Fatalf("旧产物应能解析: %v", err)
	}
	if len(art.Deps) != 0 {
		t.Fatalf("旧产物不应有 Deps: %+v", art.Deps)
	}

	built, err := compile.Build("demo", "plugin.ts", files, compile.Options{})
	if err != nil {
		t.Fatalf("构建失败: %v", err)
	}
	if built.Digest != historicalDigest(built.Files) {
		t.Fatalf("无 Deps 时 digest 应与历史公式一致")
	}
	out, err := built.JSON()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), `"deps"`) {
		t.Fatalf("无 Deps 时 JSON 不应出现 deps 字段:\n%s", out)
	}
}

// 2. 有 Deps:Resolve 只认清单里精确声明的说明符;bundle 内容、清单字段
// 任一被改,Verify 都拒绝(digest 覆盖文件与清单,bundle 另有锁定 digest)。
func TestArtifactDepsDigestAndVerify(t *testing.T) {
	bundle := "export const x = 1;"
	deps := []compile.Dependency{{
		Name: "tiny", Version: "1.2.0", Specifier: "tiny",
		File: "__mmnode_deps__/tiny-12345678.js", Digest: compile.ContentDigest(bundle),
	}}
	build := func() *compile.Artifact {
		t.Helper()
		art, err := compile.BuildWithDeps("demo", "plugin.ts",
			map[string]string{"plugin.ts": `import { x } from "tiny"; export const y = x;`},
			map[string]string{deps[0].File: bundle}, deps, compile.Options{})
		if err != nil {
			t.Fatalf("构建失败: %v", err)
		}
		return art
	}

	art := build()
	if err := art.Verify(); err != nil {
		t.Fatalf("自检失败: %v", err)
	}
	if name, ok := art.Resolve("plugin.ts", "tiny"); !ok || name != deps[0].File {
		t.Fatalf("已声明说明符应解析到 bundle,实际 %q(%v)", name, ok)
	}
	if _, ok := art.Resolve("plugin.ts", "tiny/sub"); ok {
		t.Fatalf("未声明的子路径不应解析(精确匹配)")
	}
	if _, ok := art.Resolve("plugin.ts", "other"); ok {
		t.Fatalf("未声明的裸说明符不应解析")
	}

	// 改 bundle 内容:产物 digest 与锁定 digest 双双对不上。
	tampered := build()
	tampered.Files[deps[0].File] = "export const x = 2;"
	if err := tampered.Verify(); err == nil {
		t.Fatalf("bundle 被改后 Verify 应拒绝")
	}
	// 只改清单里的锁定版本:文件没动,digest 覆盖清单所以仍拒绝。
	tampered = build()
	tampered.Deps[0].Version = "9.9.9"
	if err := tampered.Verify(); err == nil {
		t.Fatalf("清单被改后 Verify 应拒绝")
	}
	// 只改锁定 digest 本身。
	tampered = build()
	tampered.Deps[0].Digest = compile.ContentDigest("export const x = 2;")
	if err := tampered.Verify(); err == nil {
		t.Fatalf("锁定 digest 被改后 Verify 应拒绝")
	}
}

// 3. 清单不完整/重复/指向缺失文件,以及 Files 混入 .node,构建与校验都拒绝。
func TestArtifactDepsRejectsBadManifest(t *testing.T) {
	src := map[string]string{"plugin.ts": "export const y = 1;"}
	bundle := "export const x = 1;"
	good := compile.Dependency{
		Name: "tiny", Version: "1.0.0", Specifier: "tiny",
		File: "__mmnode_deps__/tiny.js", Digest: compile.ContentDigest(bundle),
	}
	cases := []struct {
		name string
		deps []compile.Dependency
		pre  map[string]string
	}{
		{"bundle 不在 files", []compile.Dependency{good}, nil},
		{"说明符重复", []compile.Dependency{good, good}, map[string]string{good.File: bundle}},
		{"条目缺版本", []compile.Dependency{{Name: "tiny", Specifier: "tiny", File: good.File, Digest: good.Digest}},
			map[string]string{good.File: bundle}},
		{"锁定 digest 对不上", []compile.Dependency{{Name: "tiny", Version: "1.0.0", Specifier: "tiny",
			File: good.File, Digest: compile.ContentDigest("other")}}, map[string]string{good.File: bundle}},
	}
	for _, c := range cases {
		if _, err := compile.BuildWithDeps("demo", "plugin.ts", src, c.pre, c.deps, compile.Options{}); err == nil {
			t.Fatalf("%s:构建应拒绝", c.name)
		}
	}

	// 纵深防御:手工拼一份 digest 正确的产物塞 .node,Verify 仍拒绝。
	files := map[string]string{"plugin.ts": "export const y = 1;", "addon.node": "native"}
	art := &compile.Artifact{ID: "demo", Entry: "plugin.ts", Files: files, Digest: historicalDigest(files)}
	if err := art.Verify(); err == nil || !strings.Contains(err.Error(), ".node") {
		t.Fatalf("含 .node 的产物应被拒绝,实际: %v", err)
	}
}
