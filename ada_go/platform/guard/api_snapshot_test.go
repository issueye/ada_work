package guard_test

// 内核契约 API 快照门禁(接口冻结第三批):contract 包的导出面逐行
// 渲染成 golden 文件 testdata/contract_api.txt,任何增删改签名、
// 字段、常量值都会让本测试变红。冻结不是禁止变化,是变化必须
// 过审:更新 golden 的 diff 就是契约变更的评审材料。
//
// 更新方式:go test ./platform/guard/ -run TestContractAPISnapshot -update
// (或 UPDATE_API_SNAPSHOT=1)。破坏性变更(删/改签名、改语义、
// 改错误码字符串)除更新 golden 外还必须升 contract.APIVersion
// 并保留旧版适配,见 docs/kernel-contract.md。
// guard.ps1 §8.5 同步提示;本机无 pwsh 时以本 Go 版为准。

import (
	"bytes"
	"flag"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

var updateAPISnapshot = flag.Bool("update", false, "更新 API 快照 golden 文件")

// exprString 把 AST 表达式渲染成 gofmt 形态的一行文本。
func exprString(fset *token.FileSet, expr ast.Expr) string {
	var buf bytes.Buffer
	if err := format.Node(&buf, fset, expr); err != nil {
		return fmt.Sprintf("<无法渲染 %T>", expr)
	}
	return strings.Join(strings.Fields(buf.String()), " ")
}

// fieldListString 渲染参数/结果列表;无名参数只留类型。
func fieldListString(fset *token.FileSet, fl *ast.FieldList) string {
	if fl == nil {
		return ""
	}
	var parts []string
	for _, f := range fl.List {
		typ := exprString(fset, f.Type)
		if len(f.Names) == 0 {
			parts = append(parts, typ)
			continue
		}
		for _, n := range f.Names {
			parts = append(parts, n.Name+" "+typ)
		}
	}
	return strings.Join(parts, ", ")
}

// funcSigString 渲染函数签名(不含函数名):(参数) 结果。
func funcSigString(fset *token.FileSet, ft *ast.FuncType) string {
	sig := "(" + fieldListString(fset, ft.Params) + ")"
	if ft.Results != nil {
		if len(ft.Results.List) == 1 && len(ft.Results.List[0].Names) == 0 {
			sig += " " + exprString(fset, ft.Results.List[0].Type)
		} else {
			sig += " (" + fieldListString(fset, ft.Results) + ")"
		}
	}
	return sig
}

// typeParamsString 渲染泛型参数声明,如 [T any];无则空串。
func typeParamsString(fset *token.FileSet, tp *ast.FieldList) string {
	if tp == nil || len(tp.List) == 0 {
		return ""
	}
	return "[" + fieldListString(fset, tp) + "]"
}

// contractAPILines 遍历 contract 包非测试文件,逐行渲染导出面:
// 常量(含值)、变量、类型声明、接口方法与嵌入、结构体导出字段、
// 函数与方法签名。行序排序后与 golden 比对,文件组织不影响结果。
func contractAPILines(t *testing.T, dir string) []string {
	t.Helper()
	fset := token.NewFileSet()
	var lines []string
	// 只扫 contract 包本目录:conformance 等子包不是冻结面。
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var files []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".go") && !strings.HasSuffix(e.Name(), "_test.go") {
			files = append(files, filepath.Join(dir, e.Name()))
		}
	}
	sort.Strings(files)
	for _, file := range files {
		f, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			t.Fatalf("解析 %s 失败: %v", file, err)
		}
		for _, decl := range f.Decls {
			switch d := decl.(type) {
			case *ast.GenDecl:
				// const 块内省略类型/值的行继承上一行(iota 续行),
				// 快照必须把继承关系显式化,否则增删一行错位看不出来。
				var lastType ast.Expr
				var lastValues []ast.Expr
				for specIdx, spec := range d.Specs {
					switch s := spec.(type) {
					case *ast.TypeSpec:
						if !s.Name.IsExported() {
							continue
						}
						lines = append(lines, typeLines(fset, s)...)
					case *ast.ValueSpec:
						kind := "var"
						if d.Tok == token.CONST {
							kind = "const"
						}
						typ, values := s.Type, s.Values
						inherited := false
						if kind == "const" && len(values) == 0 && lastValues != nil {
							typ, values, inherited = lastType, lastValues, true
						}
						if kind == "const" && len(s.Values) > 0 {
							lastType, lastValues = s.Type, s.Values
						}
						for i, name := range s.Names {
							if !name.IsExported() {
								continue
							}
							line := kind + " " + name.Name
							if typ != nil {
								line += " " + exprString(fset, typ)
							}
							// 常量值是冻结面的一部分(错误码字符串、State 序数靠
							// iota 表达式呈现),必须入快照;变量初值不冻结。
							if kind == "const" && i < len(values) {
								v := exprString(fset, values[i])
								if inherited {
									v += fmt.Sprintf(" (iota=%d)", specIdx)
								}
								line += " = " + v
							}
							lines = append(lines, line)
						}
					}
				}
			case *ast.FuncDecl:
				if !d.Name.IsExported() {
					continue
				}
				if d.Recv == nil {
					lines = append(lines, "func "+d.Name.Name+
						typeParamsString(fset, d.Type.TypeParams)+funcSigString(fset, d.Type))
					continue
				}
				recv := exprString(fset, d.Recv.List[0].Type)
				// 未导出接收者的方法不是契约面。
				if !ast.IsExported(strings.TrimPrefix(recv, "*")) {
					continue
				}
				lines = append(lines, "method ("+recv+") "+d.Name.Name+funcSigString(fset, d.Type))
			}
		}
	}
	sort.Strings(lines)
	return lines
}

// typeLines 渲染一个导出类型声明:本体一行,接口方法/嵌入、
// 结构体导出字段各一行。
func typeLines(fset *token.FileSet, s *ast.TypeSpec) []string {
	name := s.Name.Name + typeParamsString(fset, s.TypeParams)
	switch tt := s.Type.(type) {
	case *ast.InterfaceType:
		lines := []string{"type " + name + " interface"}
		for _, f := range tt.Methods.List {
			if len(f.Names) == 0 {
				lines = append(lines, "type "+s.Name.Name+" embeds "+exprString(fset, f.Type))
				continue
			}
			ft, ok := f.Type.(*ast.FuncType)
			if !ok {
				continue
			}
			for _, n := range f.Names {
				if n.IsExported() {
					lines = append(lines, "method "+s.Name.Name+"."+n.Name+funcSigString(fset, ft))
				}
			}
		}
		return lines
	case *ast.StructType:
		lines := []string{"type " + name + " struct"}
		for _, f := range tt.Fields.List {
			tag := ""
			if f.Tag != nil {
				tag = " " + f.Tag.Value
			}
			if len(f.Names) == 0 {
				// 嵌入字段:导出类型才算契约面。
				if ast.IsExported(strings.TrimPrefix(exprString(fset, f.Type), "*")) {
					lines = append(lines, "field "+s.Name.Name+"."+exprString(fset, f.Type)+tag)
				}
				continue
			}
			for _, n := range f.Names {
				if n.IsExported() {
					lines = append(lines, "field "+s.Name.Name+"."+n.Name+" "+exprString(fset, f.Type)+tag)
				}
			}
		}
		return lines
	default:
		alias := ""
		if s.Assign.IsValid() {
			alias = "= "
		}
		return []string{"type " + name + " " + alias + exprString(fset, s.Type)}
	}
}

const apiSnapshotHeader = "# contract 导出面快照(内核接口冻结第三批,docs/kernel-contract.md)。\n" +
	"# 本文件由 go test ./platform/guard/ -run TestContractAPISnapshot -update 生成,勿手改。\n" +
	"# diff 即契约变更评审材料:破坏性变更须升 contract.APIVersion 并保留旧版适配。\n"

func TestContractAPISnapshot(t *testing.T) {
	root := repoRoot(t)
	lines := contractAPILines(t, filepath.Join(root, "ada_go", "platform", "kernel", "contract"))
	got := apiSnapshotHeader + strings.Join(lines, "\n") + "\n"
	goldenPath := filepath.Join("testdata", "contract_api.txt")

	if *updateAPISnapshot || os.Getenv("UPDATE_API_SNAPSHOT") == "1" {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(goldenPath, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("已更新 %s(%d 行导出面)", goldenPath, len(lines))
		return
	}

	wantBytes, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatalf("读 golden 失败: %v\n首次生成:go test ./platform/guard/ -run TestContractAPISnapshot -update", err)
	}
	if string(wantBytes) == got {
		return
	}
	// 逐行 diff:只报增删行,评审一眼看清契约动了什么。
	wantSet := map[string]bool{}
	for _, l := range strings.Split(strings.TrimSpace(string(wantBytes)), "\n") {
		wantSet[l] = true
	}
	gotSet := map[string]bool{}
	for _, l := range strings.Split(strings.TrimSpace(got), "\n") {
		gotSet[l] = true
	}
	var diff []string
	for l := range gotSet {
		if !wantSet[l] {
			diff = append(diff, "+ "+l)
		}
	}
	for l := range wantSet {
		if !gotSet[l] {
			diff = append(diff, "- "+l)
		}
	}
	sort.Strings(diff)
	t.Fatalf("contract 导出面与快照不一致:\n%s\n"+
		"确认这是有意的契约变更后更新快照:go test ./platform/guard/ -run TestContractAPISnapshot -update\n"+
		"提醒:删/改签名、改语义、改错误码字符串属破坏性变更,须升 contract.APIVersion 并保留旧版适配(docs/kernel-contract.md);新增能力优先走可选接口,不往已冻结接口加方法。",
		strings.Join(diff, "\n"))
}
