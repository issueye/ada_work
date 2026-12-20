package compile

// 回归测试:构建确定性、组件重名、Verify 摘要/路径安全、多入口报错、诊断行号。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildDeterministic(t *testing.T) {
	files := map[string]string{
		"A.tsx": `export const template = (
<Column><Text>a</Text></Column>
)
`,
		"B.tsx": `export const template = (
<Column><Text>b</Text></Column>
)
`,
		"C.tsx": `export const template = (
<Column><Text>c</Text></Column>
)
`,
	}
	var digest string
	for i := 0; i < 3; i++ {
		pkg, err := CompileFiles("A.tsx", files, Options{})
		if err != nil {
			t.Fatal(err)
		}
		if len(pkg.Components) != 3 {
			t.Fatalf("组件数 = %d", len(pkg.Components))
		}
		// 组件顺序固定按名字排序,保证 manifest/digest 可复现。
		for j := 1; j < len(pkg.Components); j++ {
			if pkg.Components[j-1].Name > pkg.Components[j].Name {
				t.Fatalf("组件未排序: %s > %s", pkg.Components[j-1].Name, pkg.Components[j].Name)
			}
		}
		m, err := pkg.Build(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			digest = m.Digest
		} else if m.Digest != digest {
			t.Fatalf("同输入 digest 不稳定:\n%s\n%s", digest, m.Digest)
		}
	}
}

func TestDuplicateComponentName(t *testing.T) {
	const src = `export default { name: 'Same', setup() { return {} } }
export const template = (
<Column><Text>x</Text></Column>
)
`
	_, err := CompileFiles("A.tsx", map[string]string{"A.tsx": src, "B.tsx": src}, Options{Entry: "Same"})
	if err == nil || !strings.Contains(err.Error(), "重复") {
		t.Fatalf("组件重名应报错: %v", err)
	}
}

func TestVerifyRejectsManifestTamper(t *testing.T) {
	pkg, err := CompileFiles("Counter.tsx", files(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if _, err := pkg.Build(dir); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "ui.manifest.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	m.Digest = "sha256:" + strings.Repeat("0", 64)
	out, _ := json.MarshalIndent(m, "", "  ")
	if err := os.WriteFile(path, out, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(dir); err == nil || !strings.Contains(err.Error(), "EUIARTIFACT") {
		t.Fatalf("被篡改的 manifest digest 应报 EUIARTIFACT: %v", err)
	}
}

func TestVerifyRejectsUnsafeArtifactName(t *testing.T) {
	dir := t.TempDir()
	m := Manifest{
		Format:      ArtifactFormat,
		PlanVersion: PlanVersion,
		Entry:       "A",
		Components:  []CompEntry{{Name: "A", Plan: "A.plan.json", Module: "A.tsx.js", ModuleFile: "A.module.js"}},
		Files:       []FileEntry{{Name: "../outside", SHA256: "x", Bytes: 1}},
	}
	digest, err := m.ComputeDigest()
	if err != nil {
		t.Fatal(err)
	}
	m.Digest = digest
	raw, _ := json.MarshalIndent(m, "", "  ")
	if err := os.WriteFile(filepath.Join(dir, "ui.manifest.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(dir); err == nil || !strings.Contains(err.Error(), "非法文件名") {
		t.Fatalf("越界产物路径应拒绝: %v", err)
	}
}

func TestCompileDirRequiresEntryForMultipleTSX(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"A.tsx", "B.tsx"} {
		src := "export const template = (\n<Column><Text>" + name + "</Text></Column>\n)\n"
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := CompileDir(dir, Options{}); err == nil || !strings.Contains(err.Error(), "多个 .tsx") {
		t.Fatalf("多组件目录未指定入口应报错: %v", err)
	}
	if _, err := CompileDir(dir, Options{Entry: "A"}); err != nil {
		t.Fatalf("显式入口应通过: %v", err)
	}
}

// TestPackageDigest:产物摘要同输入稳定、内容变化即变(插件完整性校验用)。
func TestPackageDigest(t *testing.T) {
	files := map[string]string{
		"A.tsx": `import { reactive } from 'ada:surface'
export default { setup() { const state = reactive({ n: 1 }); return { state } } }

export const template = (
<Column><Text>{state.n}</Text></Column>
)

export const style = ".x { color: #abc; }"

export const i18n = { "zh-CN": { "k": "v" } }
`,
		"util.ts": "export const K = 1",
	}
	p1, err := CompileFiles("A.tsx", files, Options{})
	if err != nil {
		t.Fatalf("编译: %v", err)
	}
	p2, err := CompileFiles("A.tsx", files, Options{})
	if err != nil {
		t.Fatalf("编译(第二次): %v", err)
	}
	if p1.Digest() != p2.Digest() {
		t.Fatalf("同输入摘要不稳定: %s != %s", p1.Digest(), p2.Digest())
	}
	if len(p1.Digest()) != len("sha256:")+64 {
		t.Fatalf("摘要格式异常: %q", p1.Digest())
	}
	files["util.ts"] = "export const K = 2"
	p3, err := CompileFiles("A.tsx", files, Options{})
	if err != nil {
		t.Fatalf("编译(改依赖后): %v", err)
	}
	if p3.Digest() == p1.Digest() {
		t.Fatal("依赖模块变化后摘要应变化")
	}
}

// TestWarningUsesFileCoordinates: TSX 模板告警直接使用源文件行列。
func TestWarningUsesFileCoordinates(t *testing.T) {
	src := `export const template = (
<Column>
    <Row a-for="x in xs"><Text>{x}</Text></Row>
  </Column>
)
`
	pkg, err := CompileFiles("W.tsx", map[string]string{"W.tsx": src}, Options{})
	if err != nil {
		t.Fatalf("编译: %v", err)
	}
	if len(pkg.Warnings) == 0 {
		t.Fatal("缺 a-key 应产生告警")
	}
	// a-for 在源文件第 3 行。
	if !strings.Contains(pkg.Warnings[0], "W.tsx:3:") {
		t.Fatalf("告警应使用源文件行号: %v", pkg.Warnings)
	}
}

// TestScriptErrorUsesFileCoordinates: esbuild 诊断保留 TSX 源文件行列（去除块偏移）。
func TestScriptErrorUsesFileCoordinates(t *testing.T) {
	src := `export default {
  setup() {
    const = 1
  },
}

export const template = (
<Column><Text>x</Text></Column>
)
`
	_, err := CompileFiles("E.tsx", map[string]string{"E.tsx": src}, Options{})
	if err == nil {
		t.Fatal("语法错误应报错")
	}
	if !strings.Contains(err.Error(), "E.tsx:3:") || strings.Contains(err.Error(), ".tsx.js:") {
		t.Fatalf("脚本诊断应使用源文件坐标(第 3 行): %v", err)
	}
}

// TestStyleErrorUsesFileCoordinates: 样式模板字符串诊断保留 TSX 源文件行列。
func TestStyleErrorUsesFileCoordinates(t *testing.T) {
	src := "export const template = (\n<Column><Text>x</Text></Column>\n)\n\n" +
		"export const style = `\n.x {\n  color: #12;\n}\n`\n"
	_, err := CompileFiles("F.tsx", map[string]string{"F.tsx": src}, Options{})
	if err == nil {
		t.Fatal("非法颜色应报错")
	}
	if !strings.Contains(err.Error(), "F.tsx:7:") || !strings.Contains(err.Error(), "EUISTYLE") {
		t.Fatalf("样式诊断应使用源文件坐标(第 7 行): %v", err)
	}
}

func TestDiagnosticLineUsesFileCoordinates(t *testing.T) {
	src := `export const template = (
<Column>
    <Column badattr="1"><Text>x</Text></Column>
  </Column>
)
`
	_, err := CompileFiles("L.tsx", map[string]string{"L.tsx": src}, Options{})
	if err == nil {
		t.Fatal("非法属性应报错")
	}
	// 真实源文件第 3 行。
	if !strings.Contains(err.Error(), "L.tsx:") || !strings.Contains(err.Error(), "EUITEMPLATE 3:") {
		t.Fatalf("诊断应使用源文件行号: %v", err)
	}
}
