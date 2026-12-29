package ui_test

import (
	mygoui "github.com/egoist/mygo/ui"
	"strings"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/design"
	"ada_chat/internal/ui"
)

// openSettingsForTest 打开常规设置页，供本文件的布局测试用。
func openSettingsForTest(t *testing.T, tt *hostui.Tester) {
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
//   - 整页从标题栏下方铺到窗口四边，对话侧栏隐藏；
//   - 「返回对话」位于窗口标题栏（header）内，「设置」标题上方不再有独立返回条；
//   - 设置页内不绘制取消、保存或关闭按钮；
//   - 左栏有「搜索设置」和「常用 / 高级」分组导航；
//   - 右栏顶部有页面大标题与常驻副标题；
//   - 字段说明直接可见，不再藏进「查看说明」tooltip；
//   - 深浅色改为同屏可见的三段式分段控件。
func TestSettingsLayout(t *testing.T) {
	a := baseApp(t)
	a.Prefs.Theme = "light"
	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 980, 780)
	tt.Frame()
	openSettingsForTest(t, tt)

	back, ok := tt.AccessByRole(mygoui.RoleButton, "返回对话")
	if !ok {
		t.Fatal("设置页标题栏应有「返回对话」按钮")
	}
	if back.Bounds.Y < 0 || back.Bounds.Y+back.Bounds.H > float32(ui.TitleBarHeight) {
		t.Fatalf("「返回对话」应位于窗口标题栏 header 内: back=%+v headerHeight=%d", back.Bounds, ui.TitleBarHeight)
	}
	heading, ok := tt.AccessByRole(mygoui.RoleText, "设置")
	if !ok {
		t.Fatal("设置页左栏应有「设置」标题")
	}
	if back.Bounds.Y+back.Bounds.H > heading.Bounds.Y {
		t.Fatalf("「返回对话」应位于「设置」标题上方: back=%+v heading=%+v", back.Bounds, heading.Bounds)
	}
	// 设计稿 v2:返回键是中性描边键,不再主色淡底。断言按钮面
	// 无靛蓝淡底像素,且控件边界描边真实绘制(不是透明裸文字)。
	tk := design.Config().Tokens(false)
	accentBg := tk.PrimaryBg
	border := design.ControlBorder(tk)
	img := tt.Image()
	accentFilled, borderFilled := 0, 0
	for y := int(back.Bounds.Y); y < int(back.Bounds.Y+back.Bounds.H); y++ {
		for x := int(back.Bounds.X); x < int(back.Bounds.X+back.Bounds.W); x++ {
			px := img.RGBAAt(x, y)
			if px.R == accentBg.R && px.G == accentBg.G && px.B == accentBg.B && px.A == accentBg.A {
				accentFilled++
			}
			if px.R == border.R && px.G == border.G && px.B == border.B && px.A == border.A {
				borderFilled++
			}
		}
	}
	if accentFilled > 0 {
		t.Fatalf("「返回对话」不应再有主色淡底,命中 %d 像素: bounds=%+v", accentFilled, back.Bounds)
	}
	if borderFilled < 40 {
		t.Fatalf("「返回对话」应绘制中性控件描边 %v,只命中 %d 像素: bounds=%+v", border, borderFilled, back.Bounds)
	}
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

// TestSettingsSearch 守住 Onevra Settings 的搜索：按条目匹配标题/说明/关键词，
// 右栏跨分类显示搜索结果，左栏导航保留；无结果给空态，Esc 清空后恢复当前分类。
func TestSettingsSearch(t *testing.T) {
	a := baseApp(t)
	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 980, 780)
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
	if !tt.HasText("搜索结果") {
		t.Fatalf("搜索时右栏标题应为「搜索结果」: %v", tt.Texts())
	}
	if _, ok := tt.Find("个人资料"); !ok {
		t.Fatal("Onevra Settings 搜索保留完整分类导航，不应隐藏「个人资料」")
	}
	shot(t, tt, "settings-search.png")

	tt.Type("zzz")
	tt.Frame()
	tt.Frame()
	if !tt.HasText("没有找到匹配的设置项") {
		t.Fatalf("搜索无结果时右栏应显示空态: %v", tt.Texts())
	}

	tt.Key(0, mygoui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Find("个人资料"); !ok {
		t.Fatalf("Esc 清空搜索后应恢复全部导航项: %v", tt.Texts())
	}
	if _, ok := tt.Find("显示名称"); !ok {
		t.Fatalf("Esc 清空搜索后应恢复搜索前的个人资料页: %v", tt.Texts())
	}
	// 关键词已清空时再按 Esc，与标题栏「返回对话」一样应用并退出设置页。
	tt.Key(0, mygoui.KeyEscape)
	tt.Frame()
	if _, ok := tt.Find("显示名称"); ok {
		t.Fatal("搜索框为空时 Esc 应退出设置页")
	}
}

// TestSettingsNarrowUsesCategorySelector 守住 Onevra Settings 的窄屏分支:
// 设置页独占整窗后直接按窗口宽度判断：不足 620 DIP 时左栏分类导航换成一个
// 「设置分类」选择器，内容仍可搜索与编辑，标题栏仍保留返回对话。
func TestSettingsNarrowUsesCategorySelector(t *testing.T) {
	a := baseApp(t)
	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 560, 760)
	tt.Frame()
	openSettingsForTest(t, tt)

	if _, ok := tt.AccessByRole(mygoui.RoleButton, "返回对话"); !ok {
		t.Fatal("窄屏设置页标题栏仍应显示「返回对话」按钮")
	}
	if _, ok := tt.Access("设置分类"); !ok {
		t.Fatalf("窄屏设置页应提供 Onevra Settings 的「设置分类」选择器: %v", tt.AccessAll())
	}
	if _, ok := tt.Access("搜索设置"); !ok {
		t.Fatal("窄屏仍应显示设置搜索框")
	}
	if _, ok := tt.Find("显示名称"); !ok {
		t.Fatal("窄屏默认仍应显示个人资料设置项")
	}
	shot(t, tt, "settings-narrow.png")
}

// TestSettingsThemeSegmentedSaves 守住「深浅色」分段控件仍把值写回表单，
// 并在点击标题栏「返回对话」时应用到 Prefs 并落盘。
func TestSettingsThemeSegmentedSaves(t *testing.T) {
	a := baseApp(t)
	a.Prefs.Theme = "dark"
	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 980, 780)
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
	if a.Prefs.Theme != "dark" {
		t.Fatalf("点返回前不应提前应用草稿: %q", a.Prefs.Theme)
	}
	if err := tt.Click("保存并返回"); err != nil {
		t.Fatalf("点保存并返回应用设置失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if a.Prefs.Theme != "light" {
		t.Fatalf("返回对话后 Prefs.Theme = %q, want light", a.Prefs.Theme)
	}
}
