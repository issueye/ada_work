package ui_test

import (
	"image/color"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/design"
	"ada_chat/internal/ui"
)

// onevraWorkspaceApp 是一份用于人工核对 Onevra 外观的富工作区:
// 有机器人、运行态、一段真实会话与结束后的 Markdown 回复。
func onevraWorkspaceApp(t *testing.T) *app.App {
	t.Helper()
	a := baseApp(t)
	a.Prefs.EnterToSend = true
	a.Bots = []*app.Bot{{
		ID: 1, Name: "小A", Workspace: t.TempDir(), Icon: "bot", Color: "#7858f9", State: app.BotRunning,
	}}
	now := time.Now()
	a.Sessions[0].Title = "整理设置页视觉"
	a.Sessions[0].BotID = 1
	a.Sessions[0].Updated = now
	answer := "已经按 Onevra 的风格整理完成：\n\n- 页面与卡片使用 `#fefefd` 暖白表面，边界更柔和\n- 主操作、开关与导航图标统一为赤陶强调色\n- 令牌集中在 `design.go`，保留全部设置项与键盘操作，文字对比度仍达 AA"
	a.Sessions[0].Messages = []*app.Message{
		{ID: 1, Role: app.RoleUser, At: now.Add(-2 * time.Minute), Text: "请把设置页的视觉整理得更温暖、更有层次，但不要改动任何功能。"},
		{ID: 2, Role: app.RoleAssistant, At: now.Add(-time.Minute), Text: answer, Parts: []app.Part{{Kind: app.PartText, Text: answer}}},
	}
	a.ActiveID = 1
	return a
}

// TestOnevraWorkspaceLightAndDark 渲染并(在设置 ADA_CHAT_SHOT_DIR 时)保存
// Onevra 改造后的浅色/深色工作区和深色设置页,同时用像素断言确认过渡已经
// 播完、读到的是 Onevra 调色板而不是中间帧。
func TestOnevraWorkspaceLightAndDark(t *testing.T) {
	a := onevraWorkspaceApp(t)
	a.Prefs.Theme = "light"
	u := ui.New(a)
	tt := mui.NewTester(u.Root, 1180, 820)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()

	want := func(dark bool) color.RGBA {
		p := design.Config().Tokens(dark).BgLayout
		return color.RGBA{p.R, p.G, p.B, 255}
	}
	// 设计稿:侧栏选中机器人白底 pill(BgElevated),用户气泡三档色阶最深档。
	wantSelected := func(dark bool) color.RGBA {
		c := design.Config().Tokens(dark).BgElevated
		return color.RGBA{c.R, c.G, c.B, c.A}
	}
	wantAccent := func(dark bool) color.RGBA {
		c, _ := design.UserBubbleSurface(design.Config().Tokens(dark))
		return color.RGBA{c.R, c.G, c.B, c.A}
	}
	countColor := func(want color.RGBA, x0, y0, x1, y1 int) int {
		img := tt.Image()
		n := 0
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				if img.RGBAAt(x, y) == want {
					n++
				}
			}
		}
		return n
	}
	if got := tt.Image().RGBAAt(120, 330); got != want(false) {
		t.Fatalf("浅色工作区侧栏底 = %v, want layout background %v", got, want(false))
	}
	if _, ok := tt.Find("整理设置页视觉"); !ok {
		t.Fatalf("工作区会话标题未渲染: %v", tt.Texts())
	}
	if !tt.HasText("已经按 Onevra 的风格整理完成：") {
		t.Fatalf("对话正文未渲染: %v", tt.Texts())
	}
	if n := countColor(wantSelected(false), 0, 100, 230, 760); n < 1000 {
		t.Fatalf("浅色侧栏选中行应使用白底 pill %v,只命中 %d 像素", wantSelected(false), n)
	}
	if n := countColor(wantAccent(false), 240, 0, 1180, 820); n < 1000 {
		t.Fatalf("浅色用户气泡应使用三档色阶最深档 %v,只命中 %d 像素", wantAccent(false), n)
	}
	shot(t, tt, "onevra-light-workspace.png")

	a.Prefs.Theme = "dark"
	tt.Frame()
	tt.Advance(600 * time.Millisecond)
	tt.Frame()
	if got := tt.Image().RGBAAt(120, 330); got != want(true) {
		t.Fatalf("深色工作区侧栏底 = %v, want layout background %v", got, want(true))
	}
	if n := countColor(wantSelected(true), 0, 100, 230, 760); n < 1000 {
		t.Fatalf("深色侧栏选中行应使用抬升 pill %v,只命中 %d 像素", wantSelected(true), n)
	}
	if n := countColor(wantAccent(true), 240, 0, 1180, 820); n < 1000 {
		t.Fatalf("深色用户气泡应使用三档色阶最深档 %v,只命中 %d 像素", wantAccent(true), n)
	}
	shot(t, tt, "onevra-dark-workspace.png")

	// 深色设置页:同样等到颜色过渡结束再截图。菜单 Popover 用后即收起,
	// 让画面保持单一主体。
	if err := tt.Click("老王"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("常规设置"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("外观与输入"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	surface := func(dark bool) color.RGBA {
		p := design.Config().Tokens(dark).BgContainer
		return color.RGBA{p.R, p.G, p.B, 255}
	}
	// 设置页此时独占整版：Onevra components.Settings 的左栏在 x=0..215,
	// 用原生文字色 3.5% 叠在容器面上；右栏内容区保持容器面本身。
	// 暗色下分别约为 #393834 与 #322f2a。
	if got := tt.Image().RGBAAt(100, 650); got != (color.RGBA{57, 56, 52, 255}) {
		t.Fatalf("深色设置左栏 = %v, want Settings 导航叠层 #393834", got)
	}
	if got := tt.Image().RGBAAt(900, 650); got != surface(true) {
		t.Fatalf("深色设置右栏内容底 = %v, want container surface %v", got, surface(true))
	}
	shot(t, tt, "onevra-dark-settings.png")
}
