package ui_test

import (
	mygoui "github.com/egoist/mygo/ui"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// TestPopoverBatchBWide 批 B 浮层收敛宽窗回归:新建机器人思考
// 等级下拉(原生 PopoverBase+MatchWidth)、用户菜单(SideTop)、
// 右键菜单(PopoverMenus 自绘)锚点几何 + 截图实证。
func TestPopoverBatchBWide(t *testing.T) {
	a := baseApp(t)
	a.Workspace = t.TempDir()
	a.Prefs.ThinkingTags = []string{"low", "medium", "high"}
	a.Prefs.Providers = []app.Provider{{
		ID: "p", Name: "供应商", Kind: "openai", Model: "model-a",
		Models: []app.ModelSpec{{ID: "model-a", Thinking: "medium"}},
	}}
	a.Prefs.ActiveProvider = "p"
	a.Prefs.Model = "model-a"
	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 1180, 820)
	tt.Frame()

	// 思考等级下拉:选项贴触发器下方、同宽左对齐、不出窗。
	if err := tt.Click("新建机器人"); err != nil {
		t.Fatalf("打开新建机器人失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	trig, ok := tt.AccessByRole(mygoui.RoleButton, "思考等级")
	if !ok {
		t.Fatalf("找不到思考等级触发器,texts=%v", tt.Texts())
	}
	if err := tt.Click("跟随模型"); err != nil {
		t.Fatalf("打开思考等级下拉失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	first, ok := tt.AccessByRole(mygoui.RoleMenuItem, "跟随模型")
	if !ok {
		t.Fatalf("下拉未展开,texts=%v", tt.Texts())
	}
	t.Logf("宽窗下拉 触发器=%+v 首项=%+v", trig.Bounds, first.Bounds)
	if first.Bounds.X < trig.Bounds.X || first.Bounds.X > trig.Bounds.X+10 {
		t.Fatalf("首项左缘 %v 应贴触发器左缘 %v", first.Bounds.X, trig.Bounds.X)
	}
	if first.Bounds.Y < trig.Bounds.Y+trig.Bounds.H-2 || first.Bounds.Y > trig.Bounds.Y+trig.Bounds.H+20 {
		t.Fatalf("首项顶边 %v 应贴触发器底边 %v", first.Bounds.Y, trig.Bounds.Y+trig.Bounds.H)
	}
	if first.Bounds.X+first.Bounds.W > 1180-8 || first.Bounds.Y+first.Bounds.H > 820 {
		t.Fatalf("下拉面板溢出窗口:%+v", first.Bounds)
	}
	shot(t, tt, "batch-b-thinking-dropdown-wide.png")
	// Esc 只关下拉,不关新建机器人弹窗(弹窗深度 1)。
	tt.Key(0, mygoui.KeyEscape)
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if tt.HasText("high") {
		t.Fatalf("Esc 后下拉应关闭,texts=%v", tt.Texts())
	}
	if !tt.HasText("新建机器人") {
		t.Fatalf("Esc 不应连带关弹窗,texts=%v", tt.Texts())
	}
	tt.Key(0, mygoui.KeyEscape)
	tt.Advance(200 * time.Millisecond)
	tt.Frame()

	// 用户菜单:贴用户行上方展开。
	if err := tt.Click("老王"); err != nil {
		t.Fatalf("点用户区失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	user, ok := tt.Find("老王")
	if !ok {
		t.Fatalf("找不到用户行")
	}
	mem, ok := tt.Find("记忆")
	if !ok {
		t.Fatalf("用户菜单未展开,texts=%v", tt.Texts())
	}
	t.Logf("宽窗用户菜单 用户行=%+v 末项=%+v", user, mem)
	if mem.Y+mem.H > user.Y+2 {
		t.Fatalf("用户菜单应贴用户行上方:末项=%+v 用户行=%+v", mem, user)
	}
	shot(t, tt, "batch-b-user-menu-wide.png")
	tt.Key(0, mygoui.KeyEscape)
	tt.Advance(150 * time.Millisecond)
	tt.Frame()

	// 右键菜单:贴会话行展开。
	row, ok := tt.Find("你好")
	if !ok {
		t.Fatalf("找不到会话行")
	}
	menuFrame(t, tt, "你好")
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	item, ok := tt.Find("复制会话 ID")
	if !ok {
		t.Fatalf("右键菜单未展开,texts=%v", tt.Texts())
	}
	t.Logf("宽窗右键 会话行=%+v 首项=%+v", row, item)
	if item.X < 0 || item.X > row.X+row.W+80 || item.Y < row.Y-40 || item.Y > row.Y+row.H+120 {
		t.Fatalf("右键菜单首项 %+v 未贴会话行 %+v", item, row)
	}
	shot(t, tt, "batch-b-context-menu-wide.png")
	tt.Key(0, mygoui.KeyEscape)
	tt.Frame()
}

// TestPopoverBatchBNarrow 批 B 窄窗(640,图标轨)回归:用户菜单
// 夹进窗口、思考等级下拉不溢出、菜单按钮自绘贴锚点 + 截图。
func TestPopoverBatchBNarrow(t *testing.T) {
	a := baseApp(t)
	a.Workspace = t.TempDir()
	a.Prefs.ThinkingTags = []string{"low", "medium", "high"}
	a.Prefs.Providers = []app.Provider{{
		ID: "p", Name: "供应商", Kind: "openai", Model: "model-a",
		Models: []app.ModelSpec{{ID: "model-a", Thinking: "medium"}},
	}}
	a.Prefs.ActiveProvider = "p"
	a.Prefs.Model = "model-a"
	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 640, 760)
	tt.Frame()

	// 窄轨用户菜单:宽 224 面板左缘贴轨、整体夹进 640 窗口。
	if err := tt.Click("老王"); err != nil {
		t.Fatalf("点窄轨用户入口失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	mem, ok := tt.Find("记忆")
	if !ok {
		t.Fatalf("窄窗用户菜单未展开,texts=%v", tt.Texts())
	}
	t.Logf("窄窗用户菜单 末项=%+v", mem)
	if mem.X < 0 || mem.X+mem.W > 640-8 || mem.Y < 0 {
		t.Fatalf("窄窗用户菜单溢出窗口:%+v", mem)
	}
	shot(t, tt, "batch-b-user-menu-narrow.png")
	tt.Key(0, mygoui.KeyEscape)
	tt.Advance(150 * time.Millisecond)
	tt.Frame()

	// 窄窗新建机器人思考等级下拉:面板同宽贴触发器、不出窗。
	if err := tt.Click("新建机器人"); err != nil {
		t.Fatalf("窄窗打开新建机器人失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	trig, ok := tt.AccessByRole(mygoui.RoleButton, "思考等级")
	if !ok {
		t.Fatalf("窄窗找不到思考等级触发器,texts=%v", tt.Texts())
	}
	if err := tt.Click("跟随模型"); err != nil {
		t.Fatalf("窄窗打开思考等级下拉失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	first, ok := tt.AccessByRole(mygoui.RoleMenuItem, "跟随模型")
	if !ok {
		t.Fatalf("窄窗下拉未展开,texts=%v", tt.Texts())
	}
	t.Logf("窄窗下拉 触发器=%+v 首项=%+v", trig.Bounds, first.Bounds)
	if first.Bounds.X < 0 || first.Bounds.X+first.Bounds.W > 640-8 {
		t.Fatalf("窄窗下拉溢出窗口:%+v", first.Bounds)
	}
	shot(t, tt, "batch-b-thinking-dropdown-narrow.png")
	tt.Key(0, mygoui.KeyEscape)
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	tt.Key(0, mygoui.KeyEscape)
	tt.Advance(200 * time.Millisecond)
	tt.Frame()

	// 窄窗菜单按钮(对话操作)自绘菜单贴锚点、不出窗。
	if err := tt.Click("对话操作"); err != nil {
		t.Fatalf("窄窗打开对话操作菜单失败: %v", err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	item, ok := tt.Find("删除对话")
	if !ok {
		t.Fatalf("窄窗菜单按钮未展开,texts=%v", tt.Texts())
	}
	t.Logf("窄窗菜单按钮 项=%+v", item)
	if item.X < 0 || item.X+item.W > 640 || item.Y < 0 || item.Y+item.H > 760 {
		t.Fatalf("窄窗菜单溢出窗口:%+v", item)
	}
	shot(t, tt, "batch-b-menu-button-narrow.png")
	tt.Key(0, mygoui.KeyEscape)
	tt.Frame()
}
