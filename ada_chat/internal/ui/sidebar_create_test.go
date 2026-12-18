package ui_test

import (
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/ui"
)

// TestSidebarMergedCreateSwitch 守住左侧改造:导入机器人/导入项目组入口移除,
// 添加机器人与新建项目组共用一个可切换按钮;主段执行当前目标,双箭头切换目标。
func TestSidebarMergedCreateSwitch(t *testing.T) {
	a := baseApp(t)
	u := ui.New(a)
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	for _, gone := range []string{"导入机器人", "导入项目组", "本机运行"} {
		if _, ok := tt.Find(gone); ok {
			t.Fatalf("侧栏/输入框不应再出现 %q", gone)
		}
	}
	if _, ok := tt.Find("全部收起"); !ok {
		t.Fatal("侧栏顶部应保留全部收起")
	}
	createButtons := 0
	for _, a := range tt.AccessAll() {
		if a.Role == mui.RoleButton && a.Name == "添加机器人" {
			createButtons++
		}
	}
	if createButtons != 1 {
		t.Fatalf("默认只应有一个「添加机器人」新建按钮，got=%d: %v", createButtons, tt.AccessAll())
	}
	if _, ok := tt.Find("新建项目组"); ok {
		t.Fatal("未切换前不应同时出现新建项目组按钮")
	}

	// 切到项目组目标:同一个按钮文字/动作随之切换。
	if err := tt.Click("切换为新建项目组"); err != nil {
		t.Fatalf("切换新建目标失败: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("新建项目组"); !ok {
		t.Fatalf("切换后按钮应显示新建项目组: %v", tt.Texts())
	}
	if _, ok := tt.Find("添加机器人"); ok {
		t.Fatal("切换后不应仍显示添加机器人动作")
	}
	shot(t, tt, "sidebar-create-switch-team.png")
	if err := tt.Click("新建项目组"); err != nil {
		t.Fatalf("切换后的新建项目组按钮点击失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("创建"); !ok {
		t.Fatalf("点击新建项目组应打开对应弹窗: %v", tt.Texts())
	}
	if _, ok := tt.Find("取消"); !ok {
		t.Fatal("项目组弹窗缺少取消按钮")
	}
}

// TestSidebarCreateSwitchKeepsBotMode 守住默认目标仍是添加机器人:
// 不点击切换时直接点按钮,打开的仍是机器人表单。
func TestSidebarCreateSwitchKeepsBotMode(t *testing.T) {
	a := baseApp(t)
	u := ui.New(a)
	a.Draft = "测试"
	tt := mui.NewTester(u.Root, 980, 760)
	tt.Frame()
	shot(t, tt, "composer-optimized.png")
	if err := tt.Click("添加机器人"); err != nil {
		t.Fatalf("点默认添加机器人失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("创建"); !ok {
		t.Fatalf("默认目标应打开添加机器人弹窗: %v", tt.Texts())
	}
	if _, ok := tt.Find("角色模板"); !ok {
		t.Fatal("打开的应是机器人表单(含角色模板)")
	}
}
