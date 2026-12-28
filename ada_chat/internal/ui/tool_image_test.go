package ui_test

import (
	mygoui "github.com/egoist/mygo/ui"
	"os"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// TestToolImageShownInChat 守住「工具读图片在 ada_chat 也展示」:
// image_read 返回的图片在生成中与回合结束后(过程折起/展开)都以缩略图出现,
// 点缩略图能打开全窗口预览。
func TestToolImageShownInChat(t *testing.T) {
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "小张", Workspace: t.TempDir(), State: app.BotRunning}}
	a.Sessions[0].BotID = 1
	src := t.TempDir() + "/shot.png"
	writeTestPNG(t, src)
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	a.Sessions[0].Messages = []*app.Message{{
		ID: 5, Role: app.RoleAssistant, At: time.Now().Add(-2 * time.Minute), Streaming: true,
	}}
	a.BotTool(1, 5, app.ToolEvent{
		ID: "call-img", Name: "image_read", Args: `{"path":"shot.png"}`, Status: "ok",
		Text:   "已读取图片 shot.png：原图 320×200，返回 320×200 PNG。",
		Images: []app.ToolImage{{Name: "shot.png", Data: data}},
	})
	a.BotDelta(1, 5, "图里是一片暖色渐变。")

	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 1100, 820)
	tt.Frame()

	// 生成中:图片在对应 image_read 工具卡展开后才显示，不再挂在整条消息末尾。
	waitText(t, tt, "image_read")
	if tt.HasText("读取的图片") {
		t.Fatalf("图片不应脱离 image_read 卡片单独展示: %v", tt.Texts())
	}
	if err := tt.Click("image_read"); err != nil {
		t.Fatalf("展开 image_read 卡片失败: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	waitText(t, tt, "读取的图片")
	// 展开 image_read 卡片后内容变高，把卡片内的缩略图滚进对话视口。
	tt.Scroll(500, 400, 0, 600)
	tt.Frame()
	if _, ok := tt.Find("预览工具图片 shot.png"); !ok {
		t.Fatalf("展开 image_read 卡片后应展示工具读取的图片: %v", tt.Texts())
	}
	shot(t, tt, "tool-image-streaming.png")

	call := a.Sessions[0].Messages[0].Tools[0]
	if len(call.Images) != 1 {
		t.Fatalf("工具调用应挂上图片: %+v", call.Images)
	}
	if err := tt.Click("预览工具图片 shot.png"); err != nil {
		t.Fatalf("点工具图片失败: %v", err)
	}
	tt.Frame()
	if u.PreviewPath() != call.Images[0].Path {
		t.Fatalf("点缩略图应打开原图预览,实际 %q", u.PreviewPath())
	}
	tt.Key(0, mygoui.KeyEscape)
	tt.Frame()
	if u.PreviewPath() != "" {
		t.Fatalf("按 Esc 后应关闭预览")
	}

	// 回合结束:过程折成一行,image_read 卡片也随过程收起，图片不单独外露。
	a.BotTurnDone(1, 5, "图里是一片暖色渐变。")
	tt.Frame()
	summary := "已完成 · 用时 2 分钟 · 1 个工具"
	waitText(t, tt, summary)
	if _, ok := tt.Find("预览工具图片 shot.png"); ok {
		t.Fatalf("过程折起后图片不应独立出现在消息里: %v", tt.Texts())
	}
	if _, ok := tt.Find("image_read"); ok {
		t.Fatalf("工具卡片本身应折起,图片也只属于折叠的卡片: %v", tt.Texts())
	}
	shot(t, tt, "tool-image-folded.png")

	// 展开过程后 image_read 卡片随回合收尾已折起；再点开它，图片就在对应卡片内。
	if err := tt.Click(summary); err != nil {
		t.Fatalf("展开过程失败: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("image_read"); !ok {
		t.Fatalf("展开后应看到工具卡片: %v", tt.Texts())
	}
	if err := tt.Click("image_read"); err != nil {
		t.Fatalf("展开过程后重新打开 image_read 失败: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("预览工具图片 shot.png"); !ok {
		t.Fatalf("展开过程后图片应在 image_read 卡片内可见: %v", tt.Texts())
	}
	shot(t, tt, "tool-image-expanded.png")
}
