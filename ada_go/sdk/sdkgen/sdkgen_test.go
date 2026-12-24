package sdkgen_test

// SDK 生成门禁:生成物入仓且与源逐字节一致,词表/契约改了而没重跑
// 生成时这里变红。重跑方式:在 ada_go 目录 go generate ./sdk/sdkgen/

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/caps"
	"github.com/issueye/ada_go_v2/sdk/sdkgen"
)

// sdkTSdir 定位 sdk/ts(本包在 sdk/sdkgen,生成物在同级 ts 目录)。
func sdkTSdir(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("无法定位测试文件路径")
	}
	return filepath.Join(filepath.Dir(file), "..", "ts")
}

func TestGeneratedFilesMatchSource(t *testing.T) {
	files, err := sdkgen.Generate()
	if err != nil {
		t.Fatalf("生成失败: %v", err)
	}
	if len(files) == 0 {
		t.Fatal("生成物为空")
	}
	for _, f := range files {
		path := filepath.Join(sdkTSdir(t), f.Name)
		current, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("生成物 %s 缺失(重跑 go generate ./sdk/sdkgen/): %v", f.Name, err)
		}
		if !bytes.Equal(current, f.Content) {
			t.Fatalf("生成物 %s 与源漂移:改了词表/契约后须重跑 go generate ./sdk/sdkgen/ 并提交生成物", f.Name)
		}
		if !bytes.Contains(f.Content, []byte("DO NOT EDIT")) {
			t.Fatalf("生成物 %s 缺少勿手改标注", f.Name)
		}
		if bytes.Contains(f.Content, []byte("\r\n")) {
			t.Fatalf("生成物 %s 含 CRLF,生成必须确定性输出 LF", f.Name)
		}
	}
}

func TestGenerateDeterministic(t *testing.T) {
	first, err := sdkgen.Generate()
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		next, err := sdkgen.Generate()
		if err != nil {
			t.Fatal(err)
		}
		if len(next) != len(first) {
			t.Fatalf("生成物数量不稳定: %d vs %d", len(first), len(next))
		}
		for j := range first {
			if next[j].Name != first[j].Name || !bytes.Equal(next[j].Content, first[j].Content) {
				t.Fatalf("第 %d 次生成 %s 与首次不一致(排序/时间戳泄漏?)", i+2, first[j].Name)
			}
		}
	}
}

func TestGeneratedTypesCoverVocabulary(t *testing.T) {
	files, err := sdkgen.Generate()
	if err != nil {
		t.Fatal(err)
	}
	var types string
	for _, f := range files {
		if f.Name == "generated.d.ts" {
			types = string(f.Content)
		}
	}
	if types == "" {
		t.Fatal("缺少 generated.d.ts")
	}
	// host 命名空间全集、caps 命名空间与形态、信任等级都必须出现在类型里。
	for _, ns := range caps.HostNamespaces() {
		if !strings.Contains(types, strconv.Quote(ns)) {
			t.Errorf("generated.d.ts 缺少 host 命名空间 %q", ns)
		}
	}
	for _, ns := range caps.CapNamespaces() {
		if !strings.Contains(types, "\n  "+ns+":") {
			t.Errorf("generated.d.ts 的 CapHostNamespaces 缺少 caps 命名空间 %q", ns)
		}
	}
	for _, form := range caps.CapForms() {
		want := strconv.Quote(form)
		if strings.HasSuffix(form, ".*") {
			want = "`" + strings.TrimSuffix(form, "*") + "${string}`"
		}
		if !strings.Contains(types, want) {
			t.Errorf("generated.d.ts 缺少 cap 形态 %q(期望 %s)", form, want)
		}
	}
	for _, level := range caps.TrustLevels() {
		if !strings.Contains(types, strconv.Quote(string(level))) {
			t.Errorf("generated.d.ts 缺少信任等级 %q", level)
		}
	}
	// 服务版本声明相关类型(件二的 provideVersions / inject.versions)。
	for _, name := range []string{
		"ProvideVersions", "InjectVersions", "InjectDeclaration",
		"ServiceVersionDeclaration", "KernelInject", "ServiceSpec",
		"provideVersions?:", "versions?: InjectVersions",
		"minVersion?:", "maxVersion?:",
	} {
		if !strings.Contains(types, name) {
			t.Errorf("generated.d.ts 缺少 %q", name)
		}
	}
}

// TestKernelCodesComplete 解析 contract/errors.go 的 Code 常量全集,
// 核对生成器登记无遗漏:contract 新增错误码而生成器没跟上时变红。
func TestKernelCodesComplete(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("无法定位测试文件路径")
	}
	errorsPath := filepath.Join(filepath.Dir(file), "..", "..",
		"platform", "kernel", "contract", "errors.go")
	fset := token.NewFileSet()
	parsed, err := parser.ParseFile(fset, errorsPath, nil, 0)
	if err != nil {
		t.Fatalf("解析 %s 失败: %v", errorsPath, err)
	}
	var declared []string
	for _, decl := range parsed.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.CONST {
			continue
		}
		for _, spec := range gen.Specs {
			value, ok := spec.(*ast.ValueSpec)
			if !ok || value.Type == nil {
				continue
			}
			if ident, ok := value.Type.(*ast.Ident); !ok || ident.Name != "Code" {
				continue
			}
			for _, expr := range value.Values {
				lit, ok := expr.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					continue
				}
				code, err := strconv.Unquote(lit.Value)
				if err != nil {
					t.Fatalf("错误码字面量 %s 无法解析: %v", lit.Value, err)
				}
				declared = append(declared, code)
			}
		}
	}
	if len(declared) == 0 {
		t.Fatal("未从 contract/errors.go 解析到任何错误码,门禁失效")
	}
	files, err := sdkgen.Generate()
	if err != nil {
		t.Fatal(err)
	}
	var types string
	for _, f := range files {
		if f.Name == "generated.d.ts" {
			types = string(f.Content)
		}
	}
	for _, code := range declared {
		if !strings.Contains(types, strconv.Quote(code)) {
			t.Errorf("contract 错误码 %q 未进入 generated.d.ts:在 sdkgen 的 kernelCodes 登记后重跑生成", code)
		}
	}
}
