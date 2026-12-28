package ui

// 批 E 第三轮设置页真保留式守卫:壳视图只建一次、等值帧零
// 重跑、切深色不重建;宽/窄/深色截图经 ADA_CHAT_SHOT_DIR 落盘。

import (
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
)

func TestSettingsRetainedBuildsOnce(t *testing.T) {
	isolateStatePath(t)
	ws := t.TempDir()
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "小A", Workspace: ws, Icon: "bot", Color: "#5e6ad2"}},
		ActiveID: 10,
		Sessions: []*app.Session{{ID: 10, BotID: 1, Title: "主会话",
			Kind: app.SessionKindMain, ExecMode: app.ExecModeRobot, Updated: time.Now()}},
	}
	a.Prefs.Onboarded = true
	u := New(a)
	u.openSettings()
	tt := hostui.NewTester(u.Root(), 1180, 860)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	br := u.settingsRetained
	if br == nil {
		t.Fatal("设置桥未创建")
	}
	if !tt.HasText("个人资料") || !tt.HasText("显示名称") {
		t.Fatalf("设置页未画出: %v", tt.Texts())
	}
	if br.Builds != 1 {
		t.Fatalf("视图函数应只运行一次,实际 %d", br.Builds)
	}
	skips := br.Skips
	for i := 0; i < 5; i++ {
		tt.Frame()
	}
	if br.Builds != 1 || br.Skips <= skips {
		t.Fatalf("等值帧重跑: builds=%d skips %d->%d", br.Builds, skips, br.Skips)
	}
	shotInternal(t, tt, "settings-retained-wide.png")
	if err := tt.Click("外观与输入"); err != nil {
		t.Fatalf("切换外观失败: %v", err)
	}
	tt.Frame()
	shotInternal(t, tt, "settings-retained-appearance.png")
	tt.Resize(560, 860)
	tt.Frame()
	shotInternal(t, tt, "settings-retained-narrow.png")
	tt.Resize(1180, 860)
	tt.Frame()
	// 窄/宽切换经宿主路由重挂载子树属预期;切深色不应重建。
	builds := br.Builds
	u.App.Prefs.Theme = "dark"
	tt.Frame()
	tt.Advance(120 * time.Millisecond)
	tt.Frame()
	if br.Builds != builds {
		t.Fatalf("切深色重建了视图: builds %d->%d", builds, br.Builds)
	}
	shotInternal(t, tt, "settings-retained-dark.png")
}
