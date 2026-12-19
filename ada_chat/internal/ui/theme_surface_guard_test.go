package ui

// 背景配色守卫:宿主自绘的选中/强调/内容卡片与交互底色统一走主色淡底,
// 文件系统里的路径扫描只读生产源码,不把测试断言文本算进去。

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

func TestHostBackgroundsStayOnAccentAxis(t *testing.T) {
	// 这些是中性填充族:用于原生输入控件或一次性按下层没问题,但宿主自绘的
	// 持久背景与悬停若直接取它们,就会在暖白画布上退回灰块。
	forbidden := map[string]bool{
		"FillSecondary":  true,
		"FillTertiary":   true,
		"FillQuaternary": true,
		"SurfaceHover":   true,
		"SurfacePressed": true,
	}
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
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		checked++
		ast.Inspect(file, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok || !forbidden[sel.Sel.Name] {
				return true
			}
			pos := fset.Position(sel.Pos())
			t.Errorf("%s:%d 宿主自绘背景仍使用中性填充 %s;请改用 PrimaryBg / PrimaryFillQuaternary,或以 BgContainer 加描边承载内容卡", pos.Filename, pos.Line, sel.Sel.Name)
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatalf("扫描界面源码失败: %v", err)
	}
	if checked == 0 {
		t.Fatal("没有扫描到任何界面源码")
	}
}
