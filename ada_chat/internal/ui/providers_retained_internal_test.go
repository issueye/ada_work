package ui

// 批 E 第二轮供应商页真保留式守卫:内容视图只建一次、等值帧
// 零重跑、左栏行不重跑、切深色不重建;宽/窄/深色截图经
// ADA_CHAT_SHOT_DIR 落盘。

import (
	"testing"
	"time"

	"ada_chat/internal/app"
	"ada_chat/internal/hostui"
)

func TestProviderRetainedBuildsOnce(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	a := &app.App{
		Bots: []*app.Bot{{ID: 1, Name: "机器人", Workspace: t.TempDir(),
			Icon: "bot", Color: "#5e6ad2"}},
		ActiveID: 10,
		Sessions: []*app.Session{{ID: 10, BotID: 1, Title: "主会话",
			Kind: app.SessionKindMain, ExecMode: app.ExecModeRobot, Updated: now}},
	}
	a.Prefs.Providers = []app.Provider{
		{ID: "deepseek", Name: "DeepSeek", Kind: "openai",
			Endpoint: "https://api.deepseek.com", Model: "deepseek-chat",
			Models: []app.ModelSpec{{ID: "deepseek-chat", ContextWindow: 131072}}},
		{ID: "openai", Name: "OpenAI", Kind: "openai", Model: "gpt-5",
			Models: []app.ModelSpec{{ID: "gpt-5"}}},
	}
	a.Prefs.ActiveProvider = "deepseek"
	u := New(a)
	u.openProviderSettings()
	tt := hostui.NewTester(u.Root(), 1180, 860)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	br := u.providerRetained
	if br == nil {
		t.Fatal("桥未创建")
	}
	if !tt.HasText("DeepSeek") || !tt.HasText("供应商信息") {
		t.Fatalf("供应商页未画出: %v", tt.Texts())
	}
	if br.Builds != 1 {
		t.Fatalf("视图函数应只运行一次,实际 %d", br.Builds)
	}
	skips, rows := br.Skips, br.rowBuilds
	for i := 0; i < 5; i++ {
		tt.Frame()
	}
	if br.Builds != 1 || br.rowBuilds != rows {
		t.Fatalf("等值帧重跑: builds=%d rows %d->%d", br.Builds, rows, br.rowBuilds)
	}
	if br.Skips <= skips {
		t.Fatalf("等值快照未跳过: skips %d->%d", skips, br.Skips)
	}
	shotInternal(t, tt, "provider-retained-wide.png")
	tt.Resize(700, 860)
	tt.Frame()
	shotInternal(t, tt, "provider-retained-narrow.png")
	u.App.Prefs.Theme = "dark"
	tt.Frame()
	tt.Advance(120 * time.Millisecond)
	tt.Frame()
	if br.Builds != 1 {
		t.Fatalf("切深色重建了视图: builds=%d", br.Builds)
	}
	shotInternal(t, tt, "provider-retained-dark.png")
}
