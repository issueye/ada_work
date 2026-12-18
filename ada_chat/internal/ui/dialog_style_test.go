package ui

import (
	"testing"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
)

// TestBotDialogsShareFieldRowStyle 守住新建与编辑机器人弹窗的统一风格：
// 都是同一个宽度、同一套常驻说明字段行和同一条左侧导航。
func TestBotDialogsShareFieldRowStyle(t *testing.T) {
	isolateStatePath(t)
	ws := t.TempDir()
	a := &app.App{Workspace: ws}
	a.Prefs.Onboarded = true
	bot := &app.Bot{ID: 41, Name: "小A", Workspace: ws, Icon: "bot", Color: "#7858f9"}
	a.Bots = []*app.Bot{bot}
	u := New(a)
	tt := mui.NewTester(u.Root, 1100, 820)
	tt.Frame()

	u.openBotDialog()
	dialogFrame(tt)
	info, ok := tt.AccessByRole(mui.RoleDialog, "")
	if !ok || info.Bounds.W != formDialogWidth {
		t.Fatalf("新建机器人弹窗宽度应为 %.0f，得到 ok=%v %.0f", formDialogWidth, ok, info.Bounds.W)
	}
	for _, want := range []string{
		"侧栏和对话里都用这个名字",
		"机器人进程在这个目录里启动，也是它的工作区",
		"创建后会立即出现在左侧栏",
		"角色模板",
		"挑一个起点快速填入名称、提示词与权限",
	} {
		if !tt.HasText(want) {
			t.Fatalf("新建机器人弹窗缺少常驻说明 %q: %v", want, tt.Texts())
		}
	}
	teamShot(t, tt, "bot-dialog-unified.png")

	if err := tt.Click("取消"); err != nil {
		t.Fatalf("关闭新建机器人弹窗失败: %v", err)
	}
	dialogFrame(tt)
	u.openBotEdit(bot)
	dialogFrame(tt)
	info, ok = tt.AccessByRole(mui.RoleDialog, "")
	if !ok || info.Bounds.W != formDialogWidth {
		t.Fatalf("编辑机器人弹窗宽度应为 %.0f，得到 ok=%v %.0f", formDialogWidth, ok, info.Bounds.W)
	}
	for _, want := range []string{
		"侧栏和对话里都用这个名字",
		"改名与图标立即生效；工作目录、权限、模型或环境变量改动会重启该机器人的进程；系统提示词在下一次进程启动时生效。",
	} {
		if !tt.HasText(want) {
			t.Fatalf("编辑机器人弹窗缺少常驻说明 %q: %v", want, tt.Texts())
		}
	}
	teamShot(t, tt, "bot-edit-dialog-unified.png")
}

// TestTeamDialogsShareFieldRowStyle 守住新建与编辑项目组弹窗与机器人弹窗同宽、
// 同一种字段行：字段说明直接可见，不再藏在标题旁的问号 tooltip 里。
func TestTeamDialogsShareFieldRowStyle(t *testing.T) {
	isolateStatePath(t)
	ws := t.TempDir()
	a := &app.App{Workspace: ws}
	a.Prefs.Onboarded = true
	bot := &app.Bot{ID: 41, Name: "小A", Workspace: ws, Icon: "bot", Color: "#7858f9"}
	a.Bots = []*app.Bot{bot}
	u := New(a)
	tt := mui.NewTester(u.Root, 1100, 820)
	tt.Frame()

	u.openTeamDialog(nil)
	dialogFrame(tt)
	info, ok := tt.AccessByRole(mui.RoleDialog, "")
	if !ok || info.Bounds.W != formDialogWidth {
		t.Fatalf("新建项目组弹窗宽度应为 %.0f，得到 ok=%v %.0f", formDialogWidth, ok, info.Bounds.W)
	}
	for _, want := range []string{
		"侧栏和对话里都用这个名字",
		"每个任务在项目副本里执行，结束后按基线应用回基准目录",
		"基准工作区：成员进程在这里启动，任务默认在项目副本里执行。",
		"leader 自动加入；已在其它项目组的机器人不可选。",
		"默认开启：项目组成员共享已安装的插件",
		"点一下选好角色编组",
	} {
		if !tt.HasText(want) {
			t.Fatalf("新建项目组弹窗缺少常驻说明 %q: %v", want, tt.Texts())
		}
	}
	teamShot(t, tt, "team-dialog-unified.png")

	if err := tt.Click("取消"); err != nil {
		t.Fatalf("关闭新建项目组弹窗失败: %v", err)
	}
	dialogFrame(tt)
	team := &app.Team{
		ID: 7, Name: "前端组", Workspace: ws, LeaderID: bot.ID,
		Members: []app.TeamMember{{BotID: bot.ID}},
	}
	a.Teams = []*app.Team{team}
	u.openTeamEdit(team)
	dialogFrame(tt)
	info, ok = tt.AccessByRole(mui.RoleDialog, "")
	if !ok || info.Bounds.W != formDialogWidth {
		t.Fatalf("编辑项目组弹窗宽度应为 %.0f，得到 ok=%v %.0f", formDialogWidth, ok, info.Bounds.W)
	}
	for _, want := range []string{
		"侧栏和对话里都用这个名字",
		"基准工作区：成员进程在这里启动，任务默认在项目副本里执行。",
		"leader 会自动加入成员；保存后可在团队页打开 leader 会话。",
	} {
		if !tt.HasText(want) {
			t.Fatalf("编辑项目组弹窗缺少常驻说明 %q: %v", want, tt.Texts())
		}
	}
	teamShot(t, tt, "team-edit-dialog-unified.png")
}

// TestLeftPanesUsePageBackground 守住左右布局的左侧导航不再铺灰色容器：
// 常规设置、供应商页和机器人弹窗的左侧空白处，像素应与右侧/弹窗底色相同。
func TestLeftPanesUsePageBackground(t *testing.T) {
	isolateStatePath(t)
	a := &app.App{Workspace: t.TempDir()}
	a.Prefs.Onboarded = true
	a.Prefs.Theme = "light"
	a.Prefs.Providers = []app.Provider{{
		ID: "deepseek", Name: "DeepSeek", Kind: "openai", Models: []app.ModelSpec{{ID: "deepseek-chat"}},
	}}
	u := New(a)
	tt := mui.NewTester(u.Root, 980, 720)
	tt.Frame()
	u.openSettings()
	tt.Frame()
	img := tt.Image()
	left := img.RGBAAt(330, 620)
	right := img.RGBAAt(850, 620)
	if left.R != 255 || left.G != 255 || left.B != 255 || left != right {
		t.Fatalf("常规设置左栏应透出白色底: left=%v right=%v", left, right)
	}

	u.openProviderSettings()
	tt = mui.NewTester(u.Root, 1200, 860)
	tt.Frame()
	img = tt.Image()
	left = img.RGBAAt(330, 500)
	right = img.RGBAAt(1000, 500)
	if left.R != 255 || left.G != 255 || left.B != 255 || left != right {
		t.Fatalf("供应商页左栏应透出白色底: left=%v right=%v", left, right)
	}

	u.openBotDialog()
	dialogFrame(tt)
	img = tt.Image()
	left = img.RGBAAt(200, 560)
	if left.R != 255 || left.G != 255 || left.B != 255 {
		t.Fatalf("机器人弹窗左栏应透出弹窗底色: got=%v", left)
	}
}
