package ui

// 视觉令牌守卫(设计稿 v2):宿主自绘面只走中性灰阶+单一靛蓝小信号。
// 文件系统里的路径扫描只读生产源码,不把测试断言文本算进去。

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// scanHostSources 遍历 internal/ui 生产源码(含 rkit 子包)。
func scanHostSources(t *testing.T, visit func(fset *token.FileSet, path string, file *ast.File)) {
	t.Helper()
	fset := token.NewFileSet()
	checked := 0
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if path != "." && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
		if err != nil {
			return err
		}
		checked++
		visit(fset, path, file)
		return nil
	})
	if err != nil {
		t.Fatalf("扫描界面源码失败: %v", err)
	}
	if checked == 0 {
		t.Fatal("没有扫描到任何界面源码")
	}
}

// TestHostBackgroundsStayNeutral 守住设计稿 v2:hover/选中/面板底
// 走中性灰 FillTertiary/FillSecondary,靛蓝只留模式/未读/运行点/
// 结论脊线等小信号——宿主自绘背景不得再取 PrimaryBg/PrimaryFill*
// 大面积淡底。唯一豁免:顶栏计数徽标(conversation_retained.go
// 的 PrimaryBg 小 pill,属未读/计数小信号)。
func TestHostBackgroundsStayNeutral(t *testing.T) {
	forbidden := map[string]bool{
		"PrimaryBg":             true,
		"PrimaryBgHover":        true,
		"PrimaryFill":           true,
		"PrimaryFillSecondary":  true,
		"PrimaryFillTertiary":   true,
		"PrimaryFillQuaternary": true,
	}
	scanHostSources(t, func(fset *token.FileSet, path string, file *ast.File) {
		ast.Inspect(file, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok || !forbidden[sel.Sel.Name] {
				return true
			}
			if filepath.Base(path) == "conversation_retained.go" && sel.Sel.Name == "PrimaryBg" {
				return true // 计数徽标小 pill,见上
			}
			pos := fset.Position(sel.Pos())
			t.Errorf("%s:%d 宿主自绘背景仍使用靛蓝淡底 %s;hover 改 FillTertiary、选中改 FillSecondary(设计稿 v2)", pos.Filename, pos.Line, sel.Sel.Name)
			return true
		})
	})
}

// TestHostFontSizeFloor 守住字号下限 12 与字阶(12/13/14/16/18):
// FontSize 字面量不得 <12,也不得用字阶外的 15(标题 16、正文 14)。
func TestHostFontSizeFloor(t *testing.T) {
	scanHostSources(t, func(fset *token.FileSet, path string, file *ast.File) {
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) != 1 {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "FontSize" {
				return true
			}
			lit, ok := call.Args[0].(*ast.BasicLit)
			if !ok || lit.Kind != token.FLOAT && lit.Kind != token.INT {
				return true
			}
			v, err := strconv.ParseFloat(lit.Value, 64)
			if err != nil {
				return true
			}
			if v < 12 || v == 15 {
				pos := fset.Position(call.Pos())
				t.Errorf("%s:%d FontSize(%s) 越界:下限 12、字阶无 15(设计稿 v2)", pos.Filename, pos.Line, lit.Value)
			}
			return true
		})
	})
}

// TestHostRadiusAndShadowCeiling 守住圆角 ≤6、零阴影:Radius 字面量
// >6 只许圆形件(半径=直径一半:徽标 pill/回到底部圆钮/色点/状态点,
// 在下方按文件豁免并注明),s.Shadow 一律不许(覆盖层靠遮罩+发丝线
// 分层)。pet 插件的圆润外观是单列豁免,不在本宿主扫描内,插件侧
// rounded/shadow 守卫在插件批补。
func TestHostRadiusAndShadowCeiling(t *testing.T) {
	// 圆形件豁免:文件 -> 允许的半径字面量。
	circleExempt := map[string]map[string]bool{
		"conversation_retained.go":      {"8": true},  // 计数徽标 pill(高 16)
		"chat_shell_retained.go":        {"16": true}, // 回到底部圆钮(32×32)
		"settings_controls_retained.go": {"14": true}, // 主色调色点(28×28)
		"sidebar_retained.go":           {"9": true},  // 运行中计数 pill(高 18)
		"task_modal.go":                 {"8": true},  // 左栏步骤状态圆(16×16)
	}
	scanHostSources(t, func(fset *token.FileSet, path string, file *ast.File) {
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			pos := fset.Position(call.Pos())
			if sel.Sel.Name == "Shadow" {
				t.Errorf("%s:%d 宿主自绘阴影越界:零阴影,靠底色档位+发丝线分层(设计稿 v2)", pos.Filename, pos.Line)
				return true
			}
			if sel.Sel.Name != "Radius" || len(call.Args) != 1 {
				return true
			}
			lit, ok := call.Args[0].(*ast.BasicLit)
			if !ok {
				return true
			}
			v, err := strconv.ParseFloat(lit.Value, 64)
			if err != nil || v <= 6 {
				return true
			}
			if circleExempt[filepath.Base(path)][lit.Value] {
				return true
			}
			t.Errorf("%s:%d Radius(%s) 越界:圆角上限 6,圆形件需在守卫里单列豁免(设计稿 v2)", pos.Filename, pos.Line, lit.Value)
			return true
		})
	})
}
