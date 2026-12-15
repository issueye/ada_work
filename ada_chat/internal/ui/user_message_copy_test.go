package ui_test

import (
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/ui"
)

// TestUserMessageCanBeCopied 守住用户发出的文字也能从消息旁复制，而不是只有助手回复能复制。
func TestUserMessageCanBeCopied(t *testing.T) {
	a := baseApp(t)
	const text = "这是用户发出的第一行\n还有第二行"
	a.Sessions[0].Messages = []*app.Message{{
		ID: 101, Role: app.RoleUser, Text: text, At: time.Now(),
	}}
	u := ui.New(a)
	tt := mui.NewTester(u.Root, 1000, 760)
	tt.Frame()

	if _, ok := tt.Find("复制消息"); !ok {
		t.Fatalf("用户消息旁应有复制入口: %v", tt.Texts())
	}
	shot(t, tt, "user-message-copy.png")
	if err := tt.Click("复制消息"); err != nil {
		t.Fatalf("点复制消息失败: %v", err)
	}
	tt.Frame()
	if got := tt.Clipboard(); got != text {
		t.Fatalf("剪贴板应为完整用户内容:\nwant %q\ngot  %q", text, got)
	}
}
