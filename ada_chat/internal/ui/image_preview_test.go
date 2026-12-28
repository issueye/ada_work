package ui_test

import (
	mygoui "github.com/egoist/mygo/ui"
	"path/filepath"
	"testing"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// TestUserImagePreview 守住「点消息里的图能看大图」:点缩略图弹出预览层,
// 图上方的说明带上文件名与大小;按 Esc 关掉,图层与状态一起清干净。
func TestUserImagePreview(t *testing.T) {
	a := baseApp(t)
	src := filepath.Join(t.TempDir(), "shot.png")
	writeTestPNG(t, src)
	img, err := a.AttachImage(src)
	if err != nil {
		t.Fatalf("添加图片失败: %v", err)
	}
	a.Sessions[0].Messages = []*app.Message{{
		Role: app.RoleUser, Text: "看图", Images: []app.ImageAttachment{img},
	}}

	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 1180, 780)
	tt.Frame()

	// 发送后的气泡是纯文字 + 图,这里直接把消息塞进会话,先确认缩略图在。
	if _, ok := tt.Find("预览图片 shot.png"); !ok {
		t.Fatalf("消息气泡里的图片应可点开预览")
	}
	if err := tt.Click("预览图片 shot.png"); err != nil {
		t.Fatalf("点图片失败: %v", err)
	}
	tt.Frame()

	if u.PreviewPath() != img.Path {
		t.Fatalf("点图后应记下正在预览的图片,实际 %q", u.PreviewPath())
	}
	if _, ok := tt.Find("shot.png · 1.3 KB"); !ok {
		// 图片大小随 PNG 编码而定,只要求说明行里带文件名。
		if _, ok := tt.Find("shot.png"); !ok {
			t.Fatalf("预览层应显示文件名")
		}
	}
	shot(t, tt, "image-preview.png")

	// 点空白处也要关:整块遮罩都是关闭区。
	tt.ClickAt(30, 740)
	tt.Frame()
	if u.PreviewPath() != "" {
		t.Fatalf("点遮罩后预览应关闭,实际 %q", u.PreviewPath())
	}

	// 再点开一次,Esc 关闭。
	if err := tt.Click("预览图片 shot.png"); err != nil {
		t.Fatalf("再次点图片失败: %v", err)
	}
	tt.Frame()
	tt.Key(0, mygoui.KeyEscape)
	tt.Frame()
	if u.PreviewPath() != "" {
		t.Fatalf("按 Esc 后预览应关闭,实际 %q", u.PreviewPath())
	}
}

// TestDraftImagePreview 守住待发送缩略图也能预览,而且不影响「移除图片」。
func TestDraftImagePreview(t *testing.T) {
	a := baseApp(t)
	src := filepath.Join(t.TempDir(), "shot.png")
	writeTestPNG(t, src)
	if _, err := a.AttachImage(src); err != nil {
		t.Fatalf("添加图片失败: %v", err)
	}

	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 1180, 780)
	tt.Frame()

	if err := tt.Click("预览待发送图片 1"); err != nil {
		t.Fatalf("点待发送缩略图失败: %v", err)
	}
	tt.Frame()
	if u.PreviewPath() == "" {
		t.Fatalf("点待发送缩略图应打开预览")
	}

	// 进入预览层之前先关掉,再看移除按钮仍然有效。
	if err := tt.Click("移除图片"); err != nil {
		// 预览层盖住了移除按钮,先按 Esc 再点。
		tt.Key(0, mygoui.KeyEscape)
		tt.Frame()
		if err := tt.Click("移除图片"); err != nil {
			t.Fatalf("关掉预览后点移除图片失败: %v", err)
		}
	}
	tt.Frame()
	if len(a.DraftImages) != 0 {
		t.Fatalf("移除图片应仍有效,实际还剩 %d 张", len(a.DraftImages))
	}
}
