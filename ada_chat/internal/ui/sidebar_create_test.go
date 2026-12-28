package ui_test

import (
	mygoui "github.com/egoist/mygo/ui"
	"math"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// TestSidebarCreateUsesFloatingToolbar 守住侧栏顶部与新建区：
//   - 顶部品牌行是嵌入 Logo +「A哒」；
//   - 新建区横向铺满内容区（与搜索框同宽）：左边创建动作
//     「新建机器人」，右边无文字 switch（关=机器人、开=AGENT）；
//   - 「全部收起」位于「机器人」列表标题右侧。
func TestSidebarCreateUsesFloatingToolbar(t *testing.T) {
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "小A", Workspace: t.TempDir()}}
	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 980, 760)
	tt.Frame()
	for _, gone := range []string{"导入机器人", "新建项目组", "添加机器人", "未分组"} {
		if _, ok := tt.Find(gone); ok {
			t.Fatalf("侧栏不应再出现 %q", gone)
		}
	}
	if _, ok := tt.Find("全部收起"); !ok {
		t.Fatal("列表区应保留全部收起")
	}
	logo, ok := tt.Access("A哒 Logo")
	if !ok || logo.Bounds.W != 22 || logo.Bounds.H != 22 {
		t.Fatalf("侧栏品牌行应显示 22 DIP 的嵌入 Logo: ok=%v bounds=%+v", ok, logo.Bounds)
	}
	brandNames := 0
	for _, n := range tt.AccessAll() {
		if n.Role == mygoui.RoleText && n.Name == "A哒" && n.Bounds.X < 240 && n.Bounds.Y > float32(ui.TitleBarHeight) {
			brandNames++
		}
	}
	if brandNames != 1 {
		t.Fatalf("Logo 右侧应显示唯一的侧栏品牌名「A哒」，got=%d", brandNames)
	}
	toolbar, ok := tt.Access("新建操作")
	if !ok {
		t.Fatalf("应有新建操作切换按钮: %v", tt.AccessAll())
	}
	action, ok := tt.AccessByRole(mygoui.RoleButton, "新建机器人")
	if !ok {
		t.Fatal("切换按钮左边应有创建动作「新建机器人」")
	}
	sw, ok := tt.AccessByRole(mygoui.RoleSwitch, "创建模式：机器人模式，切换为 AGENT 模式")
	if !ok {
		t.Fatalf("新建区右边应有无文字 switch(可达性标签明示当前模式): %v", tt.AccessAll())
	}
	if sw.Bounds.X <= action.Bounds.X {
		t.Fatalf("switch 应在创建动作右边: action=%+v switch=%+v", action.Bounds, sw.Bounds)
	}
	for _, gone := range []string{"切换为机器人", "切换为AGENT"} {
		if _, ok := tt.AccessByRole(mygoui.RoleButton, gone); ok {
			t.Fatalf("switch 不应再有文字分段按钮 %q", gone)
		}
	}
	collapse, ok := tt.AccessByRole(mygoui.RoleButton, "全部收起")
	if !ok {
		t.Fatal("找不到「全部收起」按钮")
	}
	search, ok := tt.Access("搜索对话")
	if !ok {
		t.Fatal("找不到侧栏搜索框")
	}
	if toolbar.Bounds.X != search.Bounds.X || toolbar.Bounds.W != search.Bounds.W {
		t.Fatalf("工具条应横向铺满侧栏内容区，与搜索框同 X 同宽: toolbar=%+v search=%+v", toolbar.Bounds, search.Bounds)
	}
	if logo.Bounds.Y+logo.Bounds.H > toolbar.Bounds.Y || toolbar.Bounds.Y+toolbar.Bounds.H > search.Bounds.Y {
		t.Fatalf("布局应为品牌行 → 新建工具条 → 搜索框: logo=%+v toolbar=%+v search=%+v", logo.Bounds, toolbar.Bounds, search.Bounds)
	}
	// 分组标题「机器人」:取搜索框下方那个。
	var heading mygoui.Rect
	ok = false
	for _, n := range tt.AccessAll() {
		if n.Name == "机器人" && n.Bounds.Y > search.Bounds.Y+search.Bounds.H {
			heading, ok = n.Bounds, true
			break
		}
	}
	if !ok {
		t.Fatal("列表区应有机器人分组标题")
	}
	if collapse.Bounds.Y < search.Bounds.Y+search.Bounds.H {
		t.Fatalf("全部收起应位于下方分组标题行: collapse=%+v search=%+v", collapse.Bounds, search.Bounds)
	}
	if collapse.Bounds.X <= heading.X+heading.W {
		t.Fatalf("全部收起应位于分组标题右侧: collapse=%+v heading=%+v", collapse.Bounds, heading)
	}
	if math.Abs(float64((collapse.Bounds.Y+collapse.Bounds.H/2)-(heading.Y+heading.H/2))) > 1 {
		t.Fatalf("全部收起应与分组标题同一行并垂直居中: collapse=%+v heading=%+v", collapse.Bounds, heading)
	}
	shot(t, tt, "sidebar-create.png")

	// 指针悬停主操作时由组件共享高亮标出当前按钮。
	tt.Move(action.Bounds.X+action.Bounds.W/2, action.Bounds.Y+action.Bounds.H/2)
	tt.Advance(600 * time.Millisecond)
	tt.Frame()
	shot(t, tt, "sidebar-create-hover.png")
}

// TestSidebarCreateOpensBotDialog 守住主操作直接打开带角色模板的机器人表单。
func TestSidebarCreateOpensBotDialog(t *testing.T) {
	a := baseApp(t)
	u := ui.New(a)
	a.Draft = "测试"
	tt := hostui.NewTester(u.Root(), 980, 760)
	tt.Frame()
	if err := tt.Click("新建机器人"); err != nil {
		t.Fatalf("点新建机器人失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.AccessByRole(mygoui.RoleDialog, ""); !ok {
		t.Fatal("应打开机器人弹窗")
	}
	for _, want := range []string{"角色模板", "创建", "取消"} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("机器人表单缺少 %q: %v", want, tt.Texts())
		}
	}
}

// TestSidebarCreateToggleSwitchesMode 守住创建 switch:拨到开(AGENT)后
// 左边文案变「新建 AGENT」,点它打开的表单标题与默认模式都是 AGENT。
func TestSidebarCreateToggleSwitchesMode(t *testing.T) {
	a := baseApp(t)
	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 980, 760)
	tt.Frame()
	if err := tt.Click("创建模式：机器人模式，切换为 AGENT 模式"); err != nil {
		t.Fatalf("拨 switch 到 AGENT 失败: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.AccessByRole(mygoui.RoleButton, "新建 AGENT"); !ok {
		t.Fatalf("切到 AGENT 后左边应展示「新建 AGENT」: %v", tt.Texts())
	}
	if _, ok := tt.AccessByRole(mygoui.RoleButton, "新建机器人"); ok {
		t.Fatal("切到 AGENT 后左边不应再展示「新建机器人」")
	}
	shot(t, tt, "sidebar-create-agent.png")
	narrow := hostui.NewTester(u.Root(), 700, 860)
	narrow.Frame()
	shot(t, narrow, "sidebar-create-agent-narrow.png")
	if err := tt.Click("新建 AGENT"); err != nil {
		t.Fatalf("点新建 AGENT 失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("新建 AGENT"); !ok {
		t.Fatalf("应打开「新建 AGENT」表单: %v", tt.Texts())
	}
}

// TestBotContextMenuSingleSideSession 守住右键菜单旁聊只保留一项
// 且带模式标注:模式跟随侧栏新建 switch 的当前状态(switch 开=AGENT)。
func TestBotContextMenuSingleSideSession(t *testing.T) {
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "小A", Workspace: t.TempDir()}}
	a.Sessions = []*app.Session{{ID: 1, Title: "主线", BotID: 1, Kind: app.SessionKindMain,
		ExecMode: app.ExecModeRobot, Updated: time.Now()}}
	a.ActiveID = 1
	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 980, 760)
	tt.Frame()
	if err := tt.Click("创建模式：机器人模式，切换为 AGENT 模式"); err != nil {
		t.Fatalf("拨 switch 到 AGENT 失败: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	menuFrame(t, tt, "小A")
	if _, ok := tt.Find("新建旁聊（AGENT 模式）"); !ok {
		t.Fatalf("右键菜单应有「新建旁聊（AGENT 模式）」: %v", tt.Texts())
	}
	for _, gone := range []string{"新建机器人旁聊", "新建 AGENT 旁聊"} {
		if _, ok := tt.Find(gone); ok {
			t.Fatalf("右键菜单旁聊不应再分类型 %q", gone)
		}
	}
	shot(t, tt, "bot-menu-side.png")
	choose(t, tt, "新建旁聊（AGENT 模式）")
	s := a.SessionByID(a.ActiveID)
	if s == nil || !s.IsSideSession() || s.ExecMode != app.ExecModeAgent {
		t.Fatalf("旁聊应跟随 switch 定性为 AGENT 模式: %+v", s)
	}
}
