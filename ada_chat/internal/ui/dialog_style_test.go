package ui

import (
	"image/color"
	"math"
	"testing"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/design"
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
		"机器人进程在这个目录里启动，也是它的工作区",
		"决定它能改哪些文件、能不能执行命令",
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
		"编排落在 leader 机器人身上;它自动在名单首位。已有编排的机器人不能再当 leader。",
		"名单成员可被多个 leader 引用;leader 自动加入。",
		"每个任务在项目副本里执行，结束后按基线应用回基准目录；和基准冲突的改动记为冲突，不动源文件。",
		"任务在这里执行(copy 任务在它的副本里);成员常驻进程仍用各自的工作区。",
		"默认开启：任务进程装载编排共享插件目录；关闭后各自只用自己的插件。",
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
	if _, err := a.SetOrchestration(bot.ID, app.OrchInput{Workspace: ws, Members: []int{bot.ID}}); err != nil {
		t.Fatal(err)
	}
	u.openTeamEdit(u.orchViewOf(bot.ID))
	dialogFrame(tt)
	info, ok = tt.AccessByRole(mui.RoleDialog, "")
	if !ok || info.Bounds.W != formDialogWidth {
		t.Fatalf("编辑项目组弹窗宽度应为 %.0f，得到 ok=%v %.0f", formDialogWidth, ok, info.Bounds.W)
	}
	for _, want := range []string{
		"名单成员可被多个 leader 引用;leader 自动加入。",
		"任务在这里执行(copy 任务在它的副本里);成员常驻进程仍用各自的工作区。",
		"默认开启：任务进程装载编排共享插件目录；关闭后各自只用自己的插件。",
	} {
		if !tt.HasText(want) {
			t.Fatalf("编辑项目组弹窗缺少常驻说明 %q: %v", want, tt.Texts())
		}
	}
	teamShot(t, tt, "team-edit-dialog-unified.png")
}

// TestLeftPanesUsePageBackground 守住左右布局的背景归属:
// 常规设置独占整版,整块由 Onevra components.Settings 绘制,导航自带官方规定的
// 3.5% 文字色叠层,宿主只负责提供统一的 Surface 底并让整页铺到窗口四边;
// 供应商页与机器人弹窗仍自己画左栏,继续透出暖白容器/玻璃底。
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
	// 设置页占满窗口宽度:原生导航在 x=0..215,右侧从 x=216 起一直铺到右缘。
	left := img.RGBAAt(100, 620)
	right := img.RGBAAt(850, 620)
	cfg := design.Config()
	surface := cfg.Tokens(false).BgContainer
	warm := color.RGBA{surface.R, surface.G, surface.B, 255}
	native := cfg.Theme(false)
	tint := func(fg color.RGBA, bg color.RGBA, alpha float64) color.RGBA {
		mix := func(a, b uint8) uint8 {
			return uint8(math.Round(float64(a)*(1-alpha) + float64(b)*alpha))
		}
		return color.RGBA{mix(bg.R, fg.R), mix(bg.G, fg.G), mix(bg.B, fg.B), 255}
	}
	nav := tint(color.RGBA{native.Text.R, native.Text.G, native.Text.B, 255}, warm, 0.035)
	if right != warm {
		t.Fatalf("常规设置右栏应透出 Onevra 暖白容器底 %v: right=%v", warm, right)
	}
	if left != nav {
		t.Fatalf("常规设置左栏应为 Onevra Settings 的 3.5%% 导航叠层 %v: left=%v", nav, left)
	}
	// 不再套 pageFrame:「返回对话」已移入标题栏，标题栏以下紧跟原生 Settings，
	// 左侧原生导航叠层与右侧 Surface 从窗口最上沿一直铺到底部和右缘。
	if got := img.RGBAAt(4, 44); got != nav {
		t.Fatalf("标题栏下方应直接是 Onevra 原生导航叠层 %v: top-left=%v", nav, got)
	}
	if got := img.RGBAAt(979, 44); got != warm {
		t.Fatalf("标题栏下方右侧应直接是设置页 Surface %v、不留卡片外边距: right=%v", warm, got)
	}
	// 窗口最外沿的圆角由系统裁切，取样避开四个角上的圆角像素。
	for _, edge := range []struct {
		x, y int
		want color.RGBA
	}{
		{979, 620, warm},
		{500, 715, warm},
		{100, 715, nav},
	} {
		if got := img.RGBAAt(edge.x, edge.y); got != edge.want {
			t.Fatalf("设置整页应铺满到窗口边缘, 像素 (%d,%d) = %v, want %v", edge.x, edge.y, got, edge.want)
		}
	}

	u.openProviderSettings()
	tt = mui.NewTester(u.Root, 1200, 860)
	tt.Frame()
	img = tt.Image()
	left = img.RGBAAt(330, 500)
	right = img.RGBAAt(1000, 500)
	if left != warm || left != right {
		t.Fatalf("供应商页左栏应透出 Onevra 暖白容器底 %v: left=%v right=%v", warm, left, right)
	}

	u.openBotDialog()
	dialogFrame(tt)
	img = tt.Image()
	left = img.RGBAAt(200, 560)
	// Onevra Dialog 的暖色玻璃面比容器面略亮；关键是三个通道都偏暖且不再发冷蓝。
	if left.R < left.G || left.G < left.B || left.R < 245 {
		t.Fatalf("机器人弹窗左栏应透出 Onevra 暖色玻璃底: got=%v", left)
	}
}
