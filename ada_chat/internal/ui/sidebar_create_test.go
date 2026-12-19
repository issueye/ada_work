package ui_test

import (
	"math"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/ui"
)

// TestSidebarCreateGroupUsesFloatingToolbar 守住侧栏顶部与新建区：
//   - 原「机器人」标题移除，顶部品牌行改为嵌入 Logo +「A哒」；
//   - Muted + Horizontal 的 FloatingButtonGroup 横向铺满内容区（与搜索框同宽），
//     「+ 添加机器人」在左、仅图标 Toggle 在右，中间弹性留白；
//   - 「全部收起」不再是页头图标：没有「未分组」段时位于「项目组」标题右侧。
func TestSidebarCreateGroupUsesFloatingToolbar(t *testing.T) {
	a := baseApp(t)
	u := ui.New(a)
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	for _, gone := range []string{"导入机器人", "导入项目组", "本机运行", "切到项目组", "切到机器人"} {
		if _, ok := tt.Find(gone); ok {
			t.Fatalf("侧栏/输入框不应再出现 %q", gone)
		}
	}
	for _, gone := range []string{"切换为新建项目组", "切换为添加机器人"} {
		if _, ok := tt.AccessByRole(mui.RoleButton, gone); ok {
			t.Fatalf("模式切换应是组件原生 Toggle 项，不应是普通按钮 %q", gone)
		}
	}
	if _, ok := tt.Find("全部收起"); !ok {
		t.Fatal("列表区应保留全部收起")
	}
	for _, n := range tt.AccessAll() {
		if n.Role == mui.RoleText && n.Name == "机器人" {
			t.Fatalf("侧栏顶部不应再显示「机器人」标题: %+v", n.Bounds)
		}
	}
	logo, ok := tt.Access("A哒 Logo")
	if !ok || logo.Bounds.W != 28 || logo.Bounds.H != 28 {
		t.Fatalf("侧栏品牌行应显示 28 DIP 的嵌入 Logo: ok=%v bounds=%+v", ok, logo.Bounds)
	}
	brandNames := 0
	for _, n := range tt.AccessAll() {
		if n.Role == mui.RoleText && n.Name == "A哒" && n.Bounds.X < 240 && n.Bounds.Y > float32(ui.TitleBarHeight) {
			brandNames++
		}
	}
	if brandNames != 1 {
		t.Fatalf("Logo 右侧应显示唯一的侧栏品牌名「A哒」，got=%d", brandNames)
	}
	toolbar, ok := tt.AccessByRole(mui.RoleToolbar, "新建操作")
	if !ok {
		t.Fatalf("应有 Onevra FloatingButtonGroup 的新建操作工具条: %v", tt.AccessAll())
	}
	action, ok := tt.AccessByRole(mui.RoleButton, "添加机器人")
	if !ok {
		t.Fatal("工具条里应有主操作「添加机器人」")
	}
	toggle, ok := tt.AccessByRole(mui.RoleToggleButton, "切换为新建项目组")
	if !ok {
		t.Fatal("工具条里应有仅图标的 Toggle 切换项「切换为新建项目组」")
	}
	collapse, ok := tt.AccessByRole(mui.RoleButton, "全部收起")
	if !ok {
		t.Fatal("找不到「全部收起」按钮")
	}
	search, ok := tt.Access("搜索对话")
	if !ok {
		t.Fatal("找不到侧栏搜索框")
	}
	if action.Bounds.W < 100 || action.Bounds.H != toggle.Bounds.H || action.Bounds.Y != toggle.Bounds.Y {
		t.Fatalf("主操作应为带图标与文字的横排按钮，切换项应与它同高同行: action=%+v toggle=%+v", action.Bounds, toggle.Bounds)
	}
	if toggle.Bounds.W != toggle.Bounds.H || toggle.Bounds.W > action.Bounds.W {
		t.Fatalf("切换项应是紧凑的方形图标按钮: action=%+v toggle=%+v", action.Bounds, toggle.Bounds)
	}
	if toggle.Bounds.X < action.Bounds.X+action.Bounds.W {
		t.Fatalf("主操作与切换项应在同一托盘里左右相邻不重叠: action=%+v toggle=%+v", action.Bounds, toggle.Bounds)
	}
	if toolbar.Bounds.X != search.Bounds.X || toolbar.Bounds.W != search.Bounds.W {
		t.Fatalf("工具条应横向铺满侧栏内容区，与搜索框同 X 同宽: toolbar=%+v search=%+v", toolbar.Bounds, search.Bounds)
	}
	actionMid := action.Bounds.X + action.Bounds.W/2
	toggleMid := toggle.Bounds.X + toggle.Bounds.W/2
	trayMid := toolbar.Bounds.X + toolbar.Bounds.W/2
	if action.Bounds.X < toolbar.Bounds.X || toggle.Bounds.X+toggle.Bounds.W > toolbar.Bounds.X+toolbar.Bounds.W ||
		actionMid >= trayMid || toggleMid <= trayMid {
		t.Fatalf("主操作应靠托盘左端、切换项应靠右端，二者分居横向铺满的托盘两侧: toolbar=%+v action=%+v toggle=%+v", toolbar.Bounds, action.Bounds, toggle.Bounds)
	}
	if gap := toggle.Bounds.X - (action.Bounds.X + action.Bounds.W); gap <= 8 {
		t.Fatalf("横向占满后两项之间应保留弹性空白，实际间距 %.1f DIP", gap)
	}
	if logo.Bounds.Y+logo.Bounds.H > toolbar.Bounds.Y || toolbar.Bounds.Y+toolbar.Bounds.H > search.Bounds.Y {
		t.Fatalf("布局应为品牌行 → 新建工具条 → 搜索框: logo=%+v toolbar=%+v search=%+v", logo.Bounds, toolbar.Bounds, search.Bounds)
	}
	heading, ok := tt.Find("项目组")
	if !ok {
		t.Fatal("列表区应有项目组分组标题")
	}
	if collapse.Bounds.Y < search.Bounds.Y+search.Bounds.H {
		t.Fatalf("全部收起应已从顶部移到下方分组标题行: collapse=%+v search=%+v", collapse.Bounds, search.Bounds)
	}
	if collapse.Bounds.X <= heading.X+heading.W {
		t.Fatalf("全部收起应位于分组标题右侧: collapse=%+v heading=%+v", collapse.Bounds, heading)
	}
	if math.Abs(float64((collapse.Bounds.Y+collapse.Bounds.H/2)-(heading.Y+heading.H/2))) > 1 {
		t.Fatalf("全部收起应与分组标题同一行并垂直居中: collapse=%+v heading=%+v", collapse.Bounds, heading)
	}
	if _, ok := tt.Find("新建项目组"); ok {
		t.Fatal("默认目标是添加机器人，不应提前显示新建项目组主操作")
	}
	shot(t, tt, "composer-optimized.png")
	shot(t, tt, "sidebar-create.png")

	// 指针悬停主操作时由组件共享高亮标出当前按钮。
	tt.Move(action.Bounds.X+action.Bounds.W/2, action.Bounds.Y+action.Bounds.H/2)
	tt.Advance(600 * time.Millisecond)
	tt.Frame()
	shot(t, tt, "sidebar-create-hover.png")

	// 点右侧图标只切换目标，不打开弹窗；主操作文案原地变化且宽度保持。
	if err := tt.Click("切换为新建项目组"); err != nil {
		t.Fatalf("点图标切换项失败: %v", err)
	}
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.AccessByRole(mui.RoleDialog, ""); ok {
		t.Fatal("点图标切换项只应切换目标，不应直接打开弹窗")
	}
	if _, ok := tt.Find("添加机器人"); ok {
		t.Fatal("切换到项目组目标后不应仍显示添加机器人主操作")
	}
	if _, ok := tt.AccessByRole(mui.RoleToggleButton, "切换为添加机器人"); !ok {
		t.Fatal("切换后图标项应提示可切回添加机器人")
	}
	teamAction, ok := tt.AccessByRole(mui.RoleButton, "新建项目组")
	if !ok {
		t.Fatalf("切换后主操作应显示新建项目组: %v", tt.Texts())
	}
	if teamAction.Bounds != action.Bounds {
		t.Fatalf("切换文案后主操作位置与宽度应保持稳定: before=%+v after=%+v", action.Bounds, teamAction.Bounds)
	}
	shot(t, tt, "sidebar-create-switch-team.png")

	// 主操作按钮执行当前目标：切换后直接打开项目组表单。
	if err := tt.Click("新建项目组"); err != nil {
		t.Fatalf("点新建项目组主操作失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.AccessByRole(mui.RoleDialog, ""); !ok {
		t.Fatal("点新建项目组应打开项目组弹窗")
	}
	for _, want := range []string{"软件交付组", "创建", "取消"} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("项目组表单缺少 %q: %v", want, tt.Texts())
		}
	}
}

// TestSidebarCreateSwitchKeepsBotMode 守住默认目标是添加机器人：
// 不点图标切换时直接点主操作，打开的仍是带角色模板的机器人表单。
func TestSidebarCreateSwitchKeepsBotMode(t *testing.T) {
	a := baseApp(t)
	u := ui.New(a)
	a.Draft = "测试"
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	if err := tt.Click("添加机器人"); err != nil {
		t.Fatalf("点默认添加机器人失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.AccessByRole(mui.RoleDialog, ""); !ok {
		t.Fatal("默认目标应打开机器人弹窗")
	}
	for _, want := range []string{"角色模板", "创建", "取消"} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("机器人表单缺少 %q: %v", want, tt.Texts())
		}
	}
}
