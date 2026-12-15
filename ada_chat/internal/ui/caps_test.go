package ui_test

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// capsWorkspace 造一个带两个技能的工作区。
func capsWorkspace(t *testing.T) string {
	t.Helper()
	ws := t.TempDir()
	for _, s := range []struct{ id, name, desc string }{
		{"github-trending", "GitHub Trending", "抓取趋势榜并生成中文报告"},
		{"weather", "天气查询", "按城市查询天气"},
	} {
		dir := filepath.Join(ws, "skills", s.id)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		head := "---\nname: " + s.name + "\ndescription: " + s.desc + "\n---\n"
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(head), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return ws
}

// capsApp 造一个会话绑定小张、小张报告了工具与插件的工作台。
func capsApp(t *testing.T) (*app.App, *mui.Tester) {
	t.Helper()
	a := baseApp(t)
	a.Bots = []*app.Bot{{
		ID: 1, Name: "小张", Workspace: capsWorkspace(t), State: app.BotRunning,
		Caps: &app.Capabilities{
			Tools:   []string{"read_file", "shell_exec", "skill_list"},
			Plugins: []string{"fs-local", "text-helper", "skill-helper", "agent-control"},
		},
	}}
	a.Sessions[0].BotID = 1

	u := ui.New(a)
	tt := mui.NewTester(u.Root, 1180, 820)
	tt.Frame()
	return a, tt
}

// expandCaps 点开默认收起的能力栏；涉及栏内清单的用例先调用它。
func expandCaps(t *testing.T, tt *mui.Tester) {
	t.Helper()
	if err := tt.Click("展开能力栏"); err != nil {
		t.Fatalf("展开能力栏失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
}

// TestCapsSidebarListsAndCollapses 守住右侧能力栏:工具/插件来自 agent 报告的能力
// 清单,技能来自工作区扫描;明细直接列在栏里,标题栏右上角的开关收起整栏。
//
// 与旧的悬浮卡相比有两条新约束:
//   - 栏在对话区右侧,不盖住正文(它进布局,消息区按剩余宽度排版);
//   - 名字默认就能看到,不需要先点开类目。
func TestCapsSidebarListsAndCollapses(t *testing.T) {
	_, tt := capsApp(t)

	// 默认收起：只留标题栏上的「展开能力栏」，不占对话宽度、也不显示明细。
	if _, ok := tt.Find("能力"); ok {
		t.Fatal("能力栏默认应处于收起状态")
	}
	if _, ok := tt.Find("展开能力栏"); !ok {
		t.Fatalf("收起时标题栏右上角应有展开开关\n文本: %v", tt.Texts())
	}
	expandCaps(t, tt)
	for _, want := range []string{
		"能力", "工具", "技能", "插件",
		"read_file", "shell_exec", "skill_list",
		"GitHub Trending", "天气查询",
		"fs-local", "text-helper",
	} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("能力栏缺少 %q\n文本: %v", want, tt.Texts())
		}
	}
	// 收缩开关就画在栏的上方右侧:和栏同一条右边缘,而不是浮在正文中间。
	title, _ := tt.Find("能力")
	toggle, ok := tt.Find("收起能力栏")
	if !ok {
		t.Fatalf("标题栏右上角应有收起开关\n文本: %v", tt.Texts())
	}
	if title.X < 600 {
		t.Fatalf("能力栏应在对话区右侧,实际 x=%v", title.X)
	}
	if toggle.X < title.X {
		t.Fatalf("开关应在能力栏之上(x=%v),实际 x=%v", title.X, toggle.X)
	}
	shot(t, tt, "caps-sidebar.png")

	// 收起:整栏消失,名字与标题都不见了,但开关还在(变成展开态)。
	if err := tt.Click("收起能力栏"); err != nil {
		t.Fatalf("点收起失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("能力"); ok {
		t.Fatal("收起后不该再显示「能力」标题")
	}
	if tt.HasText("read_file") || tt.HasText("GitHub Trending") {
		t.Fatal("收起后不该再有明细")
	}
	if _, ok := tt.Find("展开能力栏"); !ok {
		t.Fatal("收起后开关应变成「展开能力栏」")
	}
	shot(t, tt, "caps-sidebar-collapsed.png")

	// 再点开:明细回来。
	if err := tt.Click("展开能力栏"); err != nil {
		t.Fatalf("点展开失败: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("read_file"); !ok {
		t.Fatalf("展开后应重新列出工具\n文本: %v", tt.Texts())
	}
}

// TestCapsSidebarSkillScope 守住技能的作用域写在说明最前面:
// 私有技能只在这个机器人身上生效,这一点比描述更该先看到。
func TestCapsSidebarSkillScope(t *testing.T) {
	a, tt := capsApp(t)
	expandCaps(t, tt)
	dir := filepath.Join(a.BotSkillDir(1), "only-mine")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	head := "---\nname: 只给我的技能\ndescription: 仅当前机器人可用\n---\n"
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(head), 0o644); err != nil {
		t.Fatal(err)
	}
	a.InvalidateSkills()
	tt.Frame()

	if _, ok := tt.Find("只给我的技能"); !ok {
		t.Fatalf("机器人家目录的技能应出现在能力栏\n文本: %v", tt.Texts())
	}
	if !tt.HasText("私有") {
		t.Fatalf("私有技能应标出作用域\n文本: %v", tt.Texts())
	}
}

// TestCapsSectionCollapses 守住每个类目都能单独收起、再展开:
// 收起「技能」后只剩标题与数量,工具与插件不受影响,整栏也还在。
func TestCapsSectionCollapses(t *testing.T) {
	_, tt := capsApp(t)
	expandCaps(t, tt)

	if err := tt.Click("技能"); err != nil {
		t.Fatalf("点技能类目失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("GitHub Trending"); ok {
		t.Fatalf("收起后不该再列出技能\n文本: %v", tt.Texts())
	}
	if _, ok := tt.Find("2"); !ok {
		t.Fatalf("收起后数量仍要显示\n文本: %v", tt.Texts())
	}
	// 别的类目与整栏都不受影响。
	for _, want := range []string{"read_file", "fs-local", "能力"} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("收起技能不该影响 %q\n文本: %v", want, tt.Texts())
		}
	}
	shot(t, tt, "caps-section-collapsed.png")

	if err := tt.Click("技能"); err != nil {
		t.Fatalf("再点技能类目失败: %v", err)
	}
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("GitHub Trending"); !ok {
		t.Fatalf("再点一次应展开技能\n文本: %v", tt.Texts())
	}
}

// TestCapsSidebarUnknownWithoutAgent 守住「对端没报告能力」的显示:没有 Caps 时
// 工具与插件显示「—」并说明原因,不假装 0;技能仍然可以统计(它是工作区数据)。
func TestCapsSidebarUnknownWithoutAgent(t *testing.T) {
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "小张", Workspace: capsWorkspace(t), State: app.BotStopped}}
	a.Sessions[0].BotID = 1

	u := ui.New(a)
	tt := mui.NewTester(u.Root, 1180, 820)
	tt.Frame()
	expandCaps(t, tt)
	if _, ok := tt.Find("—"); !ok {
		t.Fatalf("没有能力清单时工具/插件应显示「—」\n文本: %v", tt.Texts())
	}
	if !tt.HasText("机器人没报告能力") {
		t.Fatalf("应说明为什么是未知\n文本: %v", tt.Texts())
	}
	if _, ok := tt.Find("天气查询"); !ok {
		t.Fatalf("技能来自工作区,离线时也应列出\n文本: %v", tt.Texts())
	}
}

// TestCapsSectionScrollsInside 守住「类目明细限高、在类目内部滚动」:
// 工具动辄几十个,不封顶会把技能和插件两段整块推出视口,用户要滚整个栏才看得到。
//
// 断言的是两件事:工具再多,下面两个类目的标题仍在视口里;滚轮落在工具列表上时
// 只有工具列表在动,类目标题与下面的类目都不挪。
func TestCapsSectionScrollsInside(t *testing.T) {
	a := baseApp(t)
	ws := capsWorkspace(t)
	tools := make([]string, 0, 40)
	for i := 0; i < 40; i++ {
		tools = append(tools, "tool_"+strconv.Itoa(i))
	}
	a.Bots = []*app.Bot{{
		ID: 1, Name: "小张", Workspace: ws, State: app.BotRunning,
		Caps: &app.Capabilities{Tools: tools, Plugins: []string{"fs-local"}},
	}}
	a.Sessions[0].BotID = 1

	u := ui.New(a)
	tt := mui.NewTester(u.Root, 1180, 820)
	tt.Frame()
	expandCaps(t, tt)

	// 40 个工具按每行约 21 DIP 算要 800 多,不限高时「插件」会被挤到窗口外。
	pluginHead, ok := tt.Find("插件")
	if !ok || pluginHead.Y > 780 {
		t.Fatalf("工具列表不该把下面的类目推出视口(插件标题 y=%v,找到=%v)", pluginHead.Y, ok)
	}
	toolHead, _ := tt.Find("工具")
	skillHead, _ := tt.Find("技能")
	shot(t, tt, "caps-sidebar-list-limit.png")

	// 滚轮落在工具列表上:只有列表滚,类目标题不动。
	tt.Scroll(toolHead.X+40, toolHead.Y+60, 0, 160)
	tt.Frame()
	toolHead2, _ := tt.Find("工具")
	skillHead2, _ := tt.Find("技能")
	pluginHead2, _ := tt.Find("插件")
	if toolHead2.Y != toolHead.Y || skillHead2.Y != skillHead.Y || pluginHead2.Y != pluginHead.Y {
		t.Fatalf("类目不该跟着列表滚:工具 %v→%v,技能 %v→%v,插件 %v→%v",
			toolHead.Y, toolHead2.Y, skillHead.Y, skillHead2.Y, pluginHead.Y, pluginHead2.Y)
	}
	shot(t, tt, "caps-sidebar-list-scroll.png")
}
