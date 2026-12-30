package ui

// 批 E 第五轮对话标题栏真保留式守卫:只建一次、等值帧零
// 重跑、菜单可开;宽/窄/深色截图经 ADA_CHAT_SHOT_DIR 落盘。

import (
	"github.com/egoist/mygo/ui"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
)

func TestChatHeaderRetainedBuildsOnce(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "程序员", Workspace: t.TempDir(), Icon: "code"}},
		ActiveID: 1,
		Sessions: []*app.Session{{
			ID: 1, BotID: 1, Title: "修好登录", Kind: app.SessionKindMain,
			ExecMode: app.ExecModeRobot, Pinned: true, Updated: now,
			Messages: []*app.Message{
				{ID: 2, Role: app.RoleUser, Text: "修好登录", At: now},
				{ID: 3, Role: app.RoleAssistant, Text: "已修复", At: now},
			},
		}},
	}
	a.Prefs.Onboarded = true
	u := New(a)
	tt := hostui.NewTester(u.Root(), 1280, 860)
	tt.Frame()
	br := u.chatHeaderRetained
	if br == nil {
		t.Fatal("标题栏桥未创建")
	}
	for _, want := range []string{"修好登录", "机器人模式", "已置顶",
		"程序员 · 主会话", "2 条消息", "任务", "对话操作"} {
		if !tt.HasText(want) {
			t.Fatalf("标题栏应显示 %q: %v", want, tt.Texts())
		}
	}
	built, skips := br.Builds, br.Skips
	for range 5 {
		tt.Frame()
	}
	if br.Builds != built {
		t.Fatalf("等值帧不应重建: builds=%d→%d", built, br.Builds)
	}
	if br.Skips <= skips {
		t.Fatalf("等值快照未跳过: skips %d→%d", skips, br.Skips)
	}
	if err := tt.Click("对话操作"); err != nil {
		t.Fatalf("打开对话菜单失败: %v", err)
	}
	tt.Advance(100 * time.Millisecond)
	tt.Frame()
	for _, want := range []string{"取消置顶", "重命名", "复制对话", "创建分支", "删除对话"} {
		if !tt.HasText(want) {
			t.Fatalf("对话菜单应显示 %q: %v", want, tt.Texts())
		}
	}
	shotInternal(t, tt, "chat-header-retained-menu.png")
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	shotInternal(t, tt, "chat-header-retained-wide.png")
	tt.Resize(700, 860)
	tt.Frame()
	shotInternal(t, tt, "chat-header-retained-narrow.png")
	u.App.Prefs.Theme = "dark"
	tt.Frame()
	shotInternal(t, tt, "chat-header-retained-dark.png")
}
