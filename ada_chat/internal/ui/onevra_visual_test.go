package ui_test

import (
	"image/color"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"
	onevra "github.com/oneo-me/onevra/source/theme"

	"ada_chat/internal/app"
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
	answer := "已经按 Onevra 的风格整理完成：\n\n- 页面与卡片使用暖白 / 暖炭表面，边界更柔和\n- 主操作、开关与导航图标统一为赤陶强调色\n- 保留全部设置项与键盘操作，文字对比度仍达 AA"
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
		p := onevra.Palette(dark)
		return color.RGBA{p.Background.R, p.Background.G, p.Background.B, 255}
	}
	if got := tt.Image().RGBAAt(120, 330); got != want(false) {
		t.Fatalf("浅色工作区侧栏底 = %v, want Onevra background %v", got, want(false))
	}
	if _, ok := tt.Find("整理设置页视觉"); !ok {
		t.Fatalf("工作区会话标题未渲染: %v", tt.Texts())
	}
	if !tt.HasText("已经按 Onevra 的风格整理完成：") {
		t.Fatalf("对话正文未渲染: %v", tt.Texts())
	}
	shot(t, tt, "onevra-light-workspace.png")

	a.Prefs.Theme = "dark"
	tt.Frame()
	tt.Advance(600 * time.Millisecond)
	tt.Frame()
	if got := tt.Image().RGBAAt(120, 330); got != want(true) {
		t.Fatalf("深色工作区侧栏底 = %v, want Onevra background %v", got, want(true))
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
	if got := tt.Image().RGBAAt(250, 650); got != want(true) {
		t.Fatalf("深色设置内容底 = %v, want Onevra surface/background family %v", got, want(true))
	}
	shot(t, tt, "onevra-dark-settings.png")
}
