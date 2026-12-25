package ui_test

import (
	"math"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// TestSidebarCreateUsesFloatingToolbar 守住侧栏顶部与新建区：
//   - 顶部品牌行是嵌入 Logo +「A哒」；
//   - Muted + Horizontal 的 FloatingButtonGroup 横向铺满内容区（与搜索框同宽），
//     只有一个主操作「添加机器人」，没有新建目标切换（协作在机器人右键里开）；
//   - 「全部收起」位于「机器人」列表标题右侧。
func TestSidebarCreateUsesFloatingToolbar(t *testing.T) {
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "小A", Workspace: t.TempDir()}}
	u := ui.New(a)
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	for _, gone := range []string{"导入机器人", "新建项目组", "切换为新建项目组", "切换为添加机器人", "未分组"} {
		if _, ok := tt.Find(gone); ok {
			t.Fatalf("侧栏不应再出现 %q", gone)
		}
	}
	if _, ok := tt.Find("全部收起"); !ok {
		t.Fatal("列表区应保留全部收起")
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
	collapse, ok := tt.AccessByRole(mui.RoleButton, "全部收起")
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
	heading, ok := tt.Find("机器人")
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
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	if err := tt.Click("添加机器人"); err != nil {
		t.Fatalf("点添加机器人失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.AccessByRole(mui.RoleDialog, ""); !ok {
		t.Fatal("应打开机器人弹窗")
	}
	for _, want := range []string{"角色模板", "创建", "取消"} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("机器人表单缺少 %q: %v", want, tt.Texts())
		}
	}
}
