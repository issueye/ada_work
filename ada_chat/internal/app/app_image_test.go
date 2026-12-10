package app

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// imageEngine 记录带图发送;Send 的纯文字路径用它验证不会被误走。
type imageEngine struct {
	text   string
	images []ImageAttachment
}

func (e *imageEngine) Start(*Bot) error                  { return nil }
func (e *imageEngine) Stop(int) error                    { return nil }
func (e *imageEngine) Send(*Bot, int, string, int) error { return nil }
func (e *imageEngine) SendImages(_ *Bot, _ int, text string, images []ImageAttachment, _ int) error {
	e.text, e.images = text, images
	return nil
}
func (e *imageEngine) Cancel(int, int) error { return nil }
func (e *imageEngine) Approve(int, string, bool, string) error {
	return nil
}
func (e *imageEngine) Close() error { return nil }

func writePNG(t *testing.T, path string) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestSendWithImage 守住图片发送链路:附件复制进聊天目录、消息记下附件、
// 带图的一轮走 SendImages;发送后草稿与待发送图片都清空。
func TestSendWithImage(t *testing.T) {
	dir := t.TempDir()
	withStatePath(t, filepath.Join(dir, "state.json"))
	src := filepath.Join(dir, "shot.png")
	writePNG(t, src)

	a := New()
	a.Sessions = []*Session{{ID: 1, BotID: 1}}
	a.ActiveID = 1
	a.Bots = []*Bot{{ID: 1, Name: "小张", Workspace: dir, State: BotRunning}}
	eng := &imageEngine{}
	a.Engine = eng

	img, err := a.AttachImage(src)
	if err != nil {
		t.Fatalf("添加图片失败: %v", err)
	}
	if img.Mime != "image/png" || img.Bytes <= 0 {
		t.Fatalf("附件元数据不正确: %+v", img)
	}
	if img.Path == src {
		t.Fatalf("图片应复制到聊天目录,而不是引用原路径")
	}
	if !strings.HasPrefix(img.Path, filepath.Join(dir, "images")) {
		t.Fatalf("图片副本应落在 state 同级 images/: %s", img.Path)
	}
	if len(a.DraftImages) != 1 || a.DraftImages[0].Path != img.Path {
		t.Fatalf("添加图片应挂到待发送列表: %+v", a.DraftImages)
	}

	a.Draft = "看图"
	a.Send()

	if eng.text != "看图" || len(eng.images) != 1 || eng.images[0].Path != img.Path {
		t.Fatalf("应走 SendImages 并带上附件: %q %+v", eng.text, eng.images)
	}
	if a.Draft != "" || len(a.DraftImages) != 0 {
		t.Fatalf("发送后应清空草稿与待发送图片: %q %+v", a.Draft, a.DraftImages)
	}
	s := a.Sessions[0]
	if len(s.Messages) == 0 {
		t.Fatal("应落下用户消息")
	}
	msg := s.Messages[0]
	if msg.Text != "看图" || len(msg.Images) != 1 || msg.Images[0].Path != img.Path {
		t.Fatalf("用户消息没有记录图片: %+v", msg)
	}
}

// TestAttachImageRejectsNonImage 非图片文件与超限图片都给出可读错误。
func TestAttachImageRejectsNonImage(t *testing.T) {
	dir := t.TempDir()
	withStatePath(t, filepath.Join(dir, "state.json"))
	src := filepath.Join(dir, "note.txt")
	if err := os.WriteFile(src, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	a := New()
	if _, err := a.AttachImage(src); err == nil || !strings.Contains(err.Error(), "不支持") {
		t.Fatalf("文本文件应被拒绝,实际 %v", err)
	}

	big := filepath.Join(dir, "big.png")
	if err := os.WriteFile(big, make([]byte, MaxImageBytes+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.AttachImage(big); err == nil || !strings.Contains(err.Error(), "太大") {
		t.Fatalf("超限图片应被拒绝,实际 %v", err)
	}
}
