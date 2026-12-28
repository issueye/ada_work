package ui_test

import (
	mygoui "github.com/egoist/mygo/ui"
	"os"
	"path/filepath"
	"testing"

	"ada_chat/internal/hostui"
	"github.com/egoist/mygo/transfer"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// clipboardPNG 造一份「截图工具写进剪贴板」的数据:只有 PNG,没有文字。
func clipboardPNG(t *testing.T, path string) transfer.Data {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读测试图片失败: %v", err)
	}
	return transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, raw)))
}

// TestComposerPasteImage 守住输入框的粘贴图片:剪贴板里是截图时,
// Cmd/Ctrl+V 把图挂成待发送图片,而不是往草稿里插一段空文字。
func TestComposerPasteImage(t *testing.T) {
	a := baseApp(t)
	a.Bots = []*app.Bot{{ID: 1, Name: "小张", Workspace: t.TempDir(), State: app.BotRunning}}
	a.Sessions[0].BotID = 1
	a.Draft = "看图"

	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 1180, 780)
	tt.Frame()

	src := filepath.Join(t.TempDir(), "shot.png")
	writeTestPNG(t, src)
	tt.SetClipboardData(clipboardPNG(t, src))

	if err := tt.Click("给 小张 发消息"); err != nil {
		t.Fatalf("点输入框失败: %v", err)
	}
	tt.Key(mygoui.Cmd, mygoui.KeyV)
	tt.Frame()

	if len(a.DraftImages) != 1 {
		t.Fatalf("粘贴后应有一张待发送图片,实际 %d 张", len(a.DraftImages))
	}
	if a.Draft != "看图" {
		t.Fatalf("粘贴图片不应改动草稿文字: %q", a.Draft)
	}
	if _, ok := tt.Find("移除图片"); !ok {
		t.Fatalf("输入框上方应显示刚粘贴图片的移除按钮")
	}
	shot(t, tt, "composer-paste-image.png")

	// 连粘两次同一张图:内容哈希去重,但仍是两个附件(与选择文件一致)。
	// 这里不重新点输入框:粘贴出缩略图之后,焦点与光标应留在原处。
	tt.Key(mygoui.Cmd, mygoui.KeyV)
	tt.Frame()
	if len(a.DraftImages) != 2 {
		t.Fatalf("再粘贴一次应再加一张附件,实际 %d 张", len(a.DraftImages))
	}

	// 发出去:图片随消息落到历史里。
	if err := tt.Click("发送"); err != nil {
		t.Fatalf("发送失败: %v", err)
	}
	tt.Frame()
	msg := a.Sessions[0].Messages[0]
	if len(msg.Images) != 2 {
		t.Fatalf("用户消息没有带上粘贴的图片: %+v", msg)
	}
	if msg.Images[0].Mime != "image/png" {
		t.Fatalf("粘贴的图片应识别为 png,实际 %q", msg.Images[0].Mime)
	}
}

// TestComposerPasteText 守住粘贴的默认路径:纯文字剪贴板照旧插入草稿,
// 不会被图片处理拦住。
func TestComposerPasteText(t *testing.T) {
	a := baseApp(t)
	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 1180, 780)
	tt.Frame()

	tt.SetClipboard("粘来的文字")
	if err := tt.Click("给 机器人 发消息"); err != nil {
		t.Fatalf("点输入框失败: %v", err)
	}
	tt.Key(mygoui.Cmd, mygoui.KeyV)
	tt.Frame()

	if a.Draft != "粘来的文字" {
		t.Fatalf("文字粘贴应插入草稿,实际 %q", a.Draft)
	}
	if len(a.DraftImages) != 0 {
		t.Fatalf("文字粘贴不应产生图片附件")
	}
}

// TestComposerPasteTextWithImage 守住「文字优先」:浏览器里复制图片常常同时
// 带来 alt 文本,这时按文字粘贴,不偷偷改成附件。
func TestComposerPasteTextWithImage(t *testing.T) {
	a := baseApp(t)
	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 1180, 780)
	tt.Frame()

	src := filepath.Join(t.TempDir(), "shot.png")
	writeTestPNG(t, src)
	raw, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	tt.SetClipboardData(transfer.New(transfer.NewItem(
		transfer.Bytes(transfer.PNG, raw),
		transfer.Bytes(transfer.Text, []byte("图片说明")),
	)))

	if err := tt.Click("给 机器人 发消息"); err != nil {
		t.Fatalf("点输入框失败: %v", err)
	}
	tt.Key(mygoui.Cmd, mygoui.KeyV)
	tt.Frame()

	if a.Draft != "图片说明" {
		t.Fatalf("带文字的剪贴板应按文字粘贴,实际 %q", a.Draft)
	}
	if len(a.DraftImages) != 0 {
		t.Fatalf("带文字的剪贴板不应挂成图片附件")
	}
}

// TestComposerPasteImageFile 守住「在资源管理器里复制图片文件再粘贴」:
// 与点「添加图片」选中同一个文件等价。
func TestComposerPasteImageFile(t *testing.T) {
	a := baseApp(t)
	u := ui.New(a)
	tt := hostui.NewTester(u.Root(), 1180, 780)
	tt.Frame()

	src := filepath.Join(t.TempDir(), "shot.png")
	writeTestPNG(t, src)
	files, err := transfer.FileData(src)
	if err != nil {
		t.Fatal(err)
	}
	tt.SetClipboardData(files)

	if err := tt.Click("给 机器人 发消息"); err != nil {
		t.Fatalf("点输入框失败: %v", err)
	}
	tt.Key(mygoui.Cmd, mygoui.KeyV)
	tt.Frame()

	if len(a.DraftImages) != 1 {
		t.Fatalf("粘贴图片文件应挂成一张附件,实际 %d 张", len(a.DraftImages))
	}
	if name := a.DraftImages[0].Name; name != "shot.png" {
		t.Fatalf("附件应保留原文件名,实际 %q", name)
	}
}
