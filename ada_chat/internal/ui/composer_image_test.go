package ui_test

import (
	"bytes"
	mygoui "github.com/egoist/mygo/ui"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

func writeTestPNG(t *testing.T, path string) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 320, 200))
	// 一块够大的色块:截图里能看出缩略图与气泡里的图片没有被画成 1 像素。
	for y := 0; y < 200; y++ {
		for x := 0; x < 320; x++ {
			img.Set(x, y, color.RGBA{R: uint8(200 + y/8), G: uint8(80 + x/8), B: 60, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestComposerAttachButtonAddsImage 守住「添加图片」按钮:选完图后真的挂到
// 待发送列表上。AttachImage 只返回附件、由 App 自己入列,这里防的是
// 调用方把返回值丢掉那种回归。
func TestComposerAttachButtonAddsImage(t *testing.T) {
	a := baseApp(t)
	u := ui.New(a)
	src := filepath.Join(t.TempDir(), "shot.png")
	writeTestPNG(t, src)
	picked := false
	u.SetImagePicker(func() ([]string, error) {
		picked = true
		return []string{src}, nil
	})

	tt := hostui.NewTester(u.Root(), 1180, 780)
	tt.Frame()
	if err := tt.Click("添加图片"); err != nil {
		t.Fatalf("点添加图片失败: %v", err)
	}
	tt.Frame()

	if !picked {
		t.Fatal("点添加图片应打开文件选择器")
	}
	if len(a.DraftImages) != 1 {
		t.Fatalf("选完图后应有一张待发送图片,实际 %d 张", len(a.DraftImages))
	}
	if _, ok := tt.Find("移除图片"); !ok {
		t.Fatalf("选完图后应显示缩略图的移除按钮")
	}
}

// TestComposerImageAttachment 守住输入框图片:缩略图可移除;发送后消息记下图片,
// 气泡里按图片渲染而不是当成文字。
func TestComposerImageAttachment(t *testing.T) {
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "小张", Workspace: t.TempDir(), State: app.BotRunning}}
	a.Sessions[0].BotID = 1

	src := filepath.Join(t.TempDir(), "shot.png")
	writeTestPNG(t, src)
	img, err := a.AttachImage(src)
	if err != nil {
		t.Fatalf("添加图片失败: %v", err)
	}
	a.Draft = "看图"

	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 1180, 780)
	tt.Frame()
	if _, ok := tt.Find("移除图片"); !ok {
		t.Fatalf("输入框上方应显示待发送图片的移除按钮")
	}
	if area, ok := tt.AccessByRole(mygoui.RoleTextField, "给 小张 发消息"); !ok || area.Value != "看图" {
		t.Fatalf("草稿文字应仍在输入框: %+v", area)
	}
	shot(t, tt, "composer-image.png")

	// 点移除:图片从草稿里消失,文字保留。
	if err := tt.Click("移除图片"); err != nil {
		t.Fatalf("移除图片失败: %v", err)
	}
	tt.Frame()
	if len(a.DraftImages) != 0 {
		t.Fatalf("移除后不应还有待发送图片")
	}
	if area, ok := tt.AccessByRole(mygoui.RoleTextField, "给 小张 发消息"); !ok || area.Value != "看图" {
		t.Fatalf("移除图片不应清掉文字: %+v", area)
	}

	// 重新放一张,发送后落在消息里。
	a.DraftImages = []app.ImageAttachment{img}
	tt.Frame()
	if err := tt.Click("发送"); err != nil {
		t.Fatalf("发送失败: %v", err)
	}
	tt.Frame()
	if len(a.Sessions[0].Messages) == 0 {
		t.Fatal("应落下用户消息")
	}
	msg := a.Sessions[0].Messages[0]
	if len(msg.Images) != 1 || msg.Images[0].Path != img.Path {
		t.Fatalf("用户消息没有记录图片: %+v", msg)
	}
	tt.Frame()
	shot(t, tt, "message-image.png")
}
