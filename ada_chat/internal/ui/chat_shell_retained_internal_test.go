package ui

// 批 E 第五轮对话骨架真保留式守卫:骨架/标题栏/消息流/输入区
// 视图只建一次、等值帧零重跑;宽/窄/深色截图经
// ADA_CHAT_SHOT_DIR 落盘。

import (
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
)

func TestChatShellRetainedBuildsOnce(t *testing.T) {
	isolateStatePath(t)
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "程序员", Workspace: t.TempDir(), Icon: "code"}},
		ActiveID: 1,
		Sessions: []*app.Session{{
			ID: 1, BotID: 1, Title: "骨架", Kind: app.SessionKindMain,
			ExecMode: app.ExecModeAgent, Updated: time.Now(),
			Messages: []*app.Message{
				{ID: 1, Role: app.RoleUser, Text: "你好", At: time.Now()},
				{ID: 2, Role: app.RoleAssistant, Text: "你好，有什么可以帮你", At: time.Now()},
			},
			Todo: &app.Todo{Steps: []app.TodoStep{{ID: "s1", Content: "一步", Status: "completed"}}},
		}},
	}
	a.Prefs.Onboarded = true
	u := New(a)
	tt := hostui.NewTester(u.Root(), 1280, 900)
	tt.Frame()
	shell := u.chatShellRetained
	if shell == nil || u.chatHeaderRetained == nil ||
		u.transcriptRetained == nil || u.composerRetained == nil {
		t.Fatal("对话区桥未创建")
	}
	for _, want := range []string{"骨架", "你好", "图片"} {
		if !tt.HasText(want) {
			t.Fatalf("骨架应显示 %q: %v", want, tt.Texts())
		}
	}
	built := [4]int{shell.Builds, u.chatHeaderRetained.Builds,
		u.transcriptRetained.Builds, u.composerRetained.Builds}
	skips := shell.Skips
	for range 5 {
		tt.Frame()
	}
	now := [4]int{shell.Builds, u.chatHeaderRetained.Builds,
		u.transcriptRetained.Builds, u.composerRetained.Builds}
	if now != built {
		t.Fatalf("等值帧不应重跑: %v→%v", built, now)
	}
	if shell.Skips <= skips {
		t.Fatalf("等值快照未跳过: skips %d→%d", skips, shell.Skips)
	}
	shotInternal(t, tt, "chat-shell-retained-wide.png")
	tt.Resize(700, 900)
	tt.Frame()
	shotInternal(t, tt, "chat-shell-retained-narrow.png")
	u.App.Prefs.Theme = "dark"
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	shotInternal(t, tt, "chat-shell-retained-dark.png")
}

func TestChatShellRetainedWelcome(t *testing.T) {
	isolateStatePath(t)
	a := &app.App{}
	a.Prefs.Onboarded = true
	u := New(a)
	tt := hostui.NewTester(u.Root(), 1280, 900)
	tt.Frame()
	if !tt.HasText("还没有对话") {
		t.Fatalf("无会话应显示欢迎空态: %v", tt.Texts())
	}
	shotInternal(t, tt, "chat-shell-retained-welcome.png")
}
