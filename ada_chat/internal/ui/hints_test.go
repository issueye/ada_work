package ui_test

import (
	"strings"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/ui"
)

// openSettingsForTest 打开常规设置页，供本文件的布局测试用。
func openSettingsForTest(t *testing.T, tt *mui.Tester) {
	t.Helper()
	if err := tt.Click("老王"); err != nil {
		t.Fatalf("打开用户菜单失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("常规设置"); err != nil {
		t.Fatalf("打开设置失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
}

// TestSettingsLayout 守住常规设置的新布局：
//   - 左栏有「搜索设置」和「常用 / 高级」分组导航；
//   - 右栏顶部有页面大标题与常驻副标题；
//   - 字段说明直接可见，不再藏进「查看说明」tooltip；
//   - 深浅色改为同屏可见的三段式分段控件。
func TestSettingsLayout(t *testing.T) {
	a := baseApp(t)
	a.Prefs.Theme = "light"
	u := ui.New(a)
	tt := mui.NewTester(u.Root, 980, 780)
	tt.Frame()
	openSettingsForTest(t, tt)

	if _, ok := tt.Find("你在对话里的显示名称"); !ok {
		t.Fatalf("右栏顶部应有个人资料页的副标题: %v", tt.Texts())
	}
	if _, ok := tt.Find("常用"); !ok {
		t.Fatal("左栏应有「常用」分组标题")
	}
	if _, ok := tt.Find("高级"); !ok {
		t.Fatal("左栏应有「高级」分组标题")
	}
	if _, ok := tt.Access("搜索设置"); !ok {
		t.Fatal("左栏应有「搜索设置」输入框")
	}

	if err := tt.Click("外观与输入"); err != nil {
		t.Fatalf("切换外观与输入失败: %v", err)
	}
	tt.Frame()
	for _, want := range []string{
		"深浅色", "跟随系统", "浅色", "深色",
		"按钮、开关和选中项的颜色",
		"关闭后 Enter 换行，用 Cmd 或 Ctrl + Enter 发送",
	} {
		if !tt.HasText(want) {
			t.Fatalf("外观与输入页缺少可见文案 %q: %v", want, tt.Texts())
		}
	}
	// 说明文字现在是常驻副标题，外观页不再挂「查看说明」按钮。
	for _, n := range tt.AccessAll() {
		if n.Name == "查看说明" &&
			(strings.Contains(n.Description, "主按钮") ||
				strings.Contains(n.Description, "Enter 换行") ||
				strings.Contains(n.Description, "跟随系统，或固定浅色/深色")) {
			t.Fatalf("外观页不应再使用「查看说明」tooltip: %+v", n)
		}
	}
	shot(t, tt, "settings-appearance.png")
}

// TestSettingsSearch 守住左栏的「搜索设置」：
// 输入字段关键词后只剩匹配的页面并自动切到第一个结果；无结果时给出空态；
// Esc 清空关键词后恢复全部大项。
func TestSettingsSearch(t *testing.T) {
	a := baseApp(t)
	u := ui.New(a)
	tt := mui.NewTester(u.Root, 980, 780)
	tt.Frame()
	openSettingsForTest(t, tt)

	if _, ok := tt.Find("显示名称"); !ok {
		t.Fatal("默认应显示个人资料页的显示名称字段")
	}
	if err := tt.Click("搜索设置"); err != nil {
		t.Fatalf("聚焦搜索框失败: %v", err)
	}
	tt.Type("主题色")
	tt.Frame()
	tt.Frame()

	if _, ok := tt.Find("主色调"); !ok {
		t.Fatalf("搜索「主题色」应命中外观与输入页: %v", tt.Texts())
	}
	if _, ok := tt.Find("个人资料"); ok {
		t.Fatal("搜索过滤后不应还显示「个人资料」导航项")
	}
	shot(t, tt, "settings-search.png")

	tt.Type("zzz")
	tt.Frame()
	tt.Frame()
	if !tt.HasText("没有找到设置项") {
		t.Fatalf("搜索无结果时左栏应显示空态: %v", tt.Texts())
	}
	if !tt.HasText("没有找到匹配的设置项") {
		t.Fatalf("搜索无结果时右栏应显示空态: %v", tt.Texts())
	}

	tt.Key(0, mui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Find("个人资料"); !ok {
		t.Fatalf("Esc 清空搜索后应恢复全部导航项: %v", tt.Texts())
	}
	// 关键词已清空时再按 Esc，和旧设置弹窗一样退出设置页。
	tt.Key(0, mui.KeyEscape)
	tt.Frame()
	if _, ok := tt.Find("显示名称"); ok {
		t.Fatal("搜索框为空时 Esc 应退出设置页")
	}
}

// TestSettingsThemeSegmentedSaves 守住「深浅色」分段控件仍把值写回表单并落盘。
func TestSettingsThemeSegmentedSaves(t *testing.T) {
	a := baseApp(t)
	a.Prefs.Theme = "dark"
	u := ui.New(a)
	tt := mui.NewTester(u.Root, 980, 780)
	tt.Frame()
	openSettingsForTest(t, tt)
	if err := tt.Click("外观与输入"); err != nil {
		t.Fatalf("切换外观与输入失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("浅色"); err != nil {
		t.Fatalf("点选分段控件「浅色」失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("保存设置失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if a.Prefs.Theme != "light" {
		t.Fatalf("保存后 Prefs.Theme = %q, want light", a.Prefs.Theme)
	}
}
