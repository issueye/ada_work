package ui

// 批 E 第四轮插件托盘真保留式守卫:打开只建一次、等值帧
// 零重跑;宽/窄/深色截图经 ADA_CHAT_SHOT_DIR 落盘。

import (
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
)

func TestPluginTrayRetainedBuildsOnce(t *testing.T) {
	isolateStatePath(t)
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "程序员", Workspace: t.TempDir(), Icon: "code"}},
		ActiveID: 1,
		Sessions: []*app.Session{{
			ID: 1, BotID: 1, Title: "任务", Kind: app.SessionKindMain,
			Updated: time.Now(),
		}},
	}
	a.Prefs.Onboarded = true
	u := New(a)
	u.pluginTrayUp = true
	tt := hostui.NewTester(u.Root(), 1280, 860)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	br := u.pluginTrayRetained
	if br == nil {
		t.Fatal("插件托盘桥未创建")
	}
	if !tt.HasText("桌面插件") || !tt.HasText("插件列表") {
		t.Fatalf("托盘未画出: %v", tt.Texts())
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
	shotInternal(t, tt, "plugin-tray-retained-wide.png")
	tt.Resize(700, 860)
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	shotInternal(t, tt, "plugin-tray-retained-narrow.png")
	u.App.Prefs.Theme = "dark"
	tt.Frame()
	tt.Advance(120 * time.Millisecond)
	tt.Frame()
	shotInternal(t, tt, "plugin-tray-retained-dark.png")
}
