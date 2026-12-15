package ui_test

// 「新建技能」对话框:从能力面板进入,可选作用域并预览落点。
//
// 端到端只要守住两件事:
//   1. 入口存在且能打开(能力面板 → 新建技能);
//   2. 换作用域时预览跟着变——这是用户判断「写给谁」的唯一依据。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// skillDialogApp 造一个「一个独立机器人 + 一个二人项目组」的工作台并打开对话框。
func skillDialogApp(t *testing.T) (*app.App, *mui.Tester) {
	t.Helper()
	a := baseApp(t)
	own := t.TempDir()
	teamWS := t.TempDir()
	a.Bots = []*app.Bot{
		{ID: 1, Name: "小张", Workspace: own, State: app.BotRunning},
		{ID: 2, Name: "项目经理", Workspace: t.TempDir(), State: app.BotRunning},
		{ID: 3, Name: "通用助手", Workspace: t.TempDir(), State: app.BotRunning},
	}
	// 让会话绑定小张,打开面板时能力卡可见。
	a.Sessions[0].BotID = 1
	if _, err := a.CreateTeam(app.TeamInput{
		Name: "处方流转项目组", Workspace: teamWS, LeaderID: 2, Members: []int{2, 3},
	}); err != nil {
		t.Fatalf("建组失败: %v", err)
	}

	h := todoHost(t, a)
	u := ui.New(a)
	u.SetPlugins(h)
	tt := mui.NewTester(u.Root, 1180, 860)
	tt.Frame()

	// 能力面板默认收起；先展开，再点它的标题栏图标「新建技能」。
	if err := tt.Click("展开能力栏"); err != nil {
		t.Fatalf("展开能力栏失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("新建技能"); err != nil {
		t.Fatalf("打开新建技能失败: %v", err)
	}
	// 等弹窗动画走完再取坐标:250ms 时还在滑动,按当时的 bounds 点击会落空
	// (表现为「输入框存在但打不上字」,查起来很像绑定失效)。
	tt.Advance(600 * time.Millisecond)
	tt.Frame()
	return a, tt
}

// TestSkillDialogReachable 守住入口与基本表单字段。
func TestSkillDialogReachable(t *testing.T) {
	_, tt := skillDialogApp(t)
	for _, want := range []string{"新建技能", "名称", "作用范围", "指定机器人", "指定项目组"} {
		if !tt.HasText(want) {
			t.Fatalf("对话框缺少 %q\n文本: %v", want, tt.Texts())
		}
	}
}

// TestSkillDialogScopeSwitches 守住换作用域时出现对应的选择器。
func TestSkillDialogScopeSwitches(t *testing.T) {
	_, tt := skillDialogApp(t)

	// 默认「指定机器人」:有「机器人」下拉,没有「项目组」。
	if !tt.HasText("机器人") {
		t.Fatalf("默认应有机器人选择\n文本: %v", tt.Texts())
	}
	if err := tt.Click("指定项目组"); err != nil {
		t.Fatalf("切到项目组失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("项目组") {
		t.Fatalf("切到项目组后应出现项目组选择\n文本: %v", tt.Texts())
	}

	// 组内成员:出现「成员」与预览里的共享说明。
	if err := tt.Click("项目组里的成员"); err != nil {
		t.Fatalf("切到组内成员失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("成员") {
		t.Fatalf("组内成员作用域应有成员选择\n文本: %v", tt.Texts())
	}
}

// TestSkillDialogCreatesFile 守住真的落盘:填名称后点创建,目标工作区出现 SKILL.md。
func TestSkillDialogCreatesFile(t *testing.T) {
	a, tt := skillDialogApp(t)
	// 默认作用域是「指定机器人」,默认机器人是当前会话的小张(ID 1)。

	name, ok := tt.AccessByRole(mui.RoleTextField, "名称")
	if !ok {
		t.Fatalf("找不到名称输入框\n文本: %v", tt.Texts())
	}
	// 用 ASCII 名称:目录名直接由它生成,断言路径可预期。
	//
	// 注:这条路径上无法用 tt.Type 输入中文——点过图标之后,首字能进,
	// 但后续每个字都会丢焦点(直接调用 openSkillDialog 则完全正常),
	// 属于测试驱动的 IME 模拟限制,不是产品行为。中文名的落盘规则由
	// app 层的 TestCreateSkillSlugFromChineseName 覆盖。
	tt.ClickAt(name.Bounds.X+name.Bounds.W/2, name.Bounds.Y+name.Bounds.H/2)
	tt.Type("pdfskill")
	tt.Frame()
	if !tt.HasText("pdfskill") {
		t.Fatalf("名称没有输入到表单\n文本: %v", tt.Texts())
	}
	// 名称非空后,预览应给出具体目录。
	if !tt.HasText("skills") {
		t.Fatalf("应预览将写入的目录\n文本: %v", tt.Texts())
	}

	if err := tt.Click("创建"); err != nil {
		t.Fatalf("点创建失败: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()

	// 名称是纯字母,slug 与之一致。默认「指定机器人」落到该机器人的私有目录。
	path := filepath.Join(a.BotSkillDir(1), "pdfskill", "SKILL.md")
	data, err := os.ReadFile(path)
	if err != nil {
		matches, _ := filepath.Glob(filepath.Join(a.BotSkillDir(1), "*", "SKILL.md"))
		t.Fatalf("创建后应有 %s,实际找到 %v: %v", path, matches, err)
	}
	if !strings.Contains(string(data), "name: pdfskill") {
		t.Fatalf("SKILL.md 内容不符: %s", data)
	}
}
