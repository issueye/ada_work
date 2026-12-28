package ui

// 批 E 第五轮图片预览真保留式守卫:视图只建一次、等值帧零
// 重跑、点遮罩/Esc 关闭;宽/窄/深色截图经 ADA_CHAT_SHOT_DIR 落盘。

import (
	"github.com/egoist/mygo/ui"
	"os"
	"path/filepath"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
)

func TestImagePreviewRetainedBuildsOnce(t *testing.T) {
	isolateStatePath(t)
	// 1×1 PNG。
	png := []byte{
		0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d,
		0x49, 0x48, 0x44, 0x52, 0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4, 0x89, 0x00, 0x00, 0x00,
		0x0a, 0x49, 0x44, 0x41, 0x54, 0x78, 0x9c, 0x63, 0x00, 0x01, 0x00, 0x00,
		0x05, 0x00, 0x01, 0x0d, 0x0a, 0x2d, 0xb4, 0x00, 0x00, 0x00, 0x00,
		0x49, 0x45, 0x4e, 0x44, 0xae, 0x42, 0x60, 0x82,
	}
	src := filepath.Join(t.TempDir(), "shot.png")
	if err := os.WriteFile(src, png, 0o644); err != nil {
		t.Fatal(err)
	}
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "程序员", Workspace: t.TempDir(), Icon: "code"}},
		ActiveID: 1,
		Sessions: []*app.Session{{
			ID: 1, BotID: 1, Title: "看图", Kind: app.SessionKindMain,
			ExecMode: app.ExecModeAgent, Updated: time.Now(),
			Messages: []*app.Message{{
				ID: 1, Role: app.RoleUser, Text: "看图", At: time.Now(),
				Images: []app.ImageAttachment{{Path: src, Name: "shot.png", Bytes: len(png)}},
			}},
		}},
	}
	a.Prefs.Onboarded = true
	u := New(a)
	tt := hostui.NewTester(u.Root(), 1280, 900)
	tt.Frame()
	br := u.previewRetained
	if br == nil {
		t.Fatal("预览桥未创建")
	}
	built, skips := br.Builds, br.Skips
	for range 5 {
		tt.Frame()
	}
	if br.Builds != built {
		t.Fatalf("等值帧不应重跑: builds=%d→%d", built, br.Builds)
	}
	if br.Skips <= skips {
		t.Fatalf("等值快照未跳过: skips %d→%d", skips, br.Skips)
	}
	if err := tt.Click("预览图片 shot.png"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if u.PreviewPath() != src {
		t.Fatalf("预览未打开: %q", u.PreviewPath())
	}
	if !tt.HasText("shot.png") {
		t.Fatalf("预览说明应含文件名: %v", tt.Texts())
	}
	shotInternal(t, tt, "image-preview-retained-wide.png")
	tt.Resize(700, 900)
	tt.Frame()
	shotInternal(t, tt, "image-preview-retained-narrow.png")
	u.App.Prefs.Theme = "dark"
	tt.Frame()
	shotInternal(t, tt, "image-preview-retained-dark.png")
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if u.PreviewPath() != "" {
		t.Fatalf("Esc 应关闭预览: %q", u.PreviewPath())
	}
}
