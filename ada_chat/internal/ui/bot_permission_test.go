package ui_test

import (
	mygoui "github.com/egoist/mygo/ui"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// TestBotPermissionPicker 守住「创建机器人时可以选权限」:
// 对话框默认选「工作区修改」;改成「仅可查看」创建后写进 Bot.Permission;
// 再编辑成「完全权限」时同一个选择器仍然生效。
func TestBotPermissionPicker(t *testing.T) {
	a := baseApp(t)
	a.Workspace = t.TempDir()
	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 1180, 780)
	tt.Frame()

	if err := tt.Click("新建机器人"); err != nil {
		t.Fatalf("打开对话框失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("权限"); !ok {
		t.Fatalf("基本页缺少权限选择")
	}
	// 默认档位是工作区修改;点开下拉才能看到另外两档。
	if err := tt.Click("工作区修改"); err != nil {
		t.Fatalf("打开权限下拉失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	for _, label := range []string{"仅可查看", "完全权限"} {
		if _, ok := tt.Find(label); !ok {
			t.Fatalf("权限下拉缺少 %q", label)
		}
	}
	shot(t, tt, "bot-permission-picker.png")

	if err := tt.Click("仅可查看"); err != nil {
		t.Fatalf("选只读失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	shot(t, tt, "bot-permission-selected.png")

	// 名称是必填项:按可访问角色找到输入框再输入(标题「名称」与输入框同名)。
	name, ok := tt.AccessByRole(mygoui.RoleTextField, "名称")
	if !ok {
		t.Fatalf("找不到名称输入框")
	}
	tt.ClickAt(name.Bounds.X+name.Bounds.W/2, name.Bounds.Y+name.Bounds.H/2)
	tt.Type("权限测试")
	tt.Frame()
	// 弹窗已去掉顶部预览,直接核对输入框自己的值(而不是预览里的回显)。
	if field, ok := tt.AccessByRole(mygoui.RoleTextField, "名称"); !ok || field.Value != "权限测试" {
		t.Fatalf("名称没有输入到表单: ok=%v field=%+v", ok, field)
	}
	if err := tt.Click("创建"); err != nil {
		t.Fatalf("创建机器人失败: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if len(a.Bots) != 1 {
		t.Fatalf("应添加 1 个机器人,实际 %d", len(a.Bots))
	}
	if got := a.Bots[0].Permission; got != app.PermissionReadOnly {
		t.Fatalf("创建时选的权限应写进机器人,实际 %q", got)
	}
	// 等创建成功的 Toast 消失(默认 5 秒):它贴在窗口底部,会盖住对话框的「保存」。
	// 指针停在 Toast 上会让倒计时暂停,所以先把指针挪开再推时间。
	tt.Move(10, 10)
	tt.Advance(6 * time.Second)
	tt.Frame()

	// 编辑同一个机器人:选择器显示当前档位,改成完全权限并保存。
	menuFrame(t, tt, "权限测试")
	choose(t, tt, "编辑信息")
	tt.Frame()
	if err := tt.Click("仅可查看"); err != nil {
		t.Fatalf("打开权限下拉失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("完全权限"); err != nil {
		t.Fatalf("改选完全权限失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("保存失败: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if got := a.Bots[0].Permission; got != app.PermissionFull {
		t.Fatalf("编辑后权限应更新,实际 %q", got)
	}
}
