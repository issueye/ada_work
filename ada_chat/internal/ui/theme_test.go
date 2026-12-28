package ui_test

import (
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/ui"
)

// TestThemeToggle 守住左下角用户 Popover 的明暗切换:一次切到深色,再切回浅色。
func TestThemeToggle(t *testing.T) {
	a := baseApp(t)
	a.Prefs.Theme = "light"

	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 980, 760)
	tt.Frame()

	if err := tt.Click("老王"); err != nil {
		t.Fatalf("打开用户菜单失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("明暗切换"); !ok {
		t.Fatalf("Popover 里应有明暗切换入口")
	}

	if err := tt.Click("明暗切换"); err != nil {
		t.Fatalf("切到深色失败: %v", err)
	}
	tt.Frame()
	if a.Prefs.Theme != "dark" {
		t.Fatalf("第一次切换应写入 dark: %q", a.Prefs.Theme)
	}
	// 让颜色过渡播完再截图/检查,避免拍到浅色到暖炭色的中间帧。
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	shot(t, tt, "theme-dark.png")

	if err := tt.Click("明暗切换"); err != nil {
		t.Fatalf("切回浅色失败: %v", err)
	}
	tt.Frame()
	if a.Prefs.Theme != "light" {
		t.Fatalf("第二次切换应写回 light: %q", a.Prefs.Theme)
	}
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	shot(t, tt, "theme-light.png")
}

// TestAccentSelectionAppliesAndPersists 守住「外观与输入 → 主色调」:
// 选蓝色后点标题栏「返回对话」应用，写入 Prefs.Accent，当前主题立即换成蓝色主按钮/选中标记;
// 暗色下选紫罗兰同样生效,且明暗模式不被主色调改动。
func TestAccentSelectionAppliesAndPersists(t *testing.T) {
	a := baseApp(t)
	a.Prefs.Theme = "light"
	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 980, 780)
	tt.Frame()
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
	if err := tt.Click("外观与输入"); err != nil {
		t.Fatalf("切换外观与输入失败: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("主色调"); !ok {
		t.Fatalf("外观页应有主色调字段: %v", tt.Texts())
	}
	// 预设的完整性与对比度由 design 单测守住;这里走真实点选 → 返回对话应用。
	shot(t, tt, "accent-picker-light.png")
	if err := tt.Click("蓝色"); err != nil {
		t.Fatalf("点选蓝色失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("保存并返回"); err != nil {
		t.Fatalf("保存设置失败: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if a.Prefs.Accent != "blue" {
		t.Fatalf("保存后 Prefs.Accent = %q, want blue", a.Prefs.Accent)
	}
	if a.Prefs.Theme != "light" {
		t.Fatalf("主色调不应改写明暗: %q", a.Prefs.Theme)
	}
	shot(t, tt, "accent-blue-light.png")

	// 暗色 + 紫罗兰。
	a.Prefs.Theme = "dark"
	a.Prefs.Accent = "violet"
	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	shot(t, tt, "accent-violet-dark.png")
}
