package ui

// 批 E 第四轮侧栏+图标轨真保留式守卫:宽侧栏视图只建一次、
// 等值帧零重跑且行零重建、搜索高亮与窄轨/深色截图经
// ADA_CHAT_SHOT_DIR 落盘。

import (
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
)

func TestSidebarRetainedBuildsOnce(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	a := &app.App{
		Bots: []*app.Bot{
			{ID: 1, Name: "程序员", Workspace: t.TempDir(), Icon: "code",
				Color: "#13c2c2", State: app.BotRunning},
			{ID: 2, Name: "研究员", Workspace: t.TempDir(), Icon: "book",
				Color: "#52c41a", State: app.BotStopped},
		},
		ActiveID: 10,
		Sessions: []*app.Session{
			{ID: 10, BotID: 1, Title: "主会话标题", Kind: app.SessionKindMain,
				ExecMode: app.ExecModeRobot, Updated: now, Preview: "预览正文"},
			{ID: 11, BotID: 1, Title: "旁聊一", Kind: app.SessionKindSide,
				ExecMode: app.ExecModeAgent, Updated: now},
			{ID: 12, BotID: 2, Title: "研究主会话", Kind: app.SessionKindMain,
				ExecMode: app.ExecModeRobot, Updated: now},
		},
	}
	a.Prefs.Onboarded = true
	u := New(a)
	u.botCollapsed = map[int]bool{}
	tt := hostui.NewTester(u.Root(), 1280, 860)
	tt.Frame()
	br := u.sidebarRetained
	if br == nil {
		t.Fatal("侧栏桥未创建")
	}
	if !tt.HasText("程序员") || !tt.HasText("主会话标题") {
		t.Fatalf("侧栏未画出: %v", tt.Texts())
	}
	built, rows, skips := br.Builds, br.rowBuilds, br.Skips
	for range 5 {
		tt.Frame()
	}
	if br.Builds != built || br.rowBuilds != rows {
		t.Fatalf("等值帧重跑: builds=%d→%d rows=%d→%d",
			built, br.Builds, rows, br.rowBuilds)
	}
	if br.Skips <= skips {
		t.Fatalf("等值快照未跳过: skips %d→%d", skips, br.Skips)
	}
	shotInternal(t, tt, "sidebar-retained-wide.png")
	// 搜索:标题/片段高亮行出现,行按新快照重建但整表不重建。
	u.query = "主会话"
	tt.Frame()
	if !tt.HasText("搜索结果") {
		t.Fatalf("搜索结果未画出: %v", tt.Texts())
	}
	if br.Builds != built {
		t.Fatalf("搜索不应重建整表: builds=%d→%d", built, br.Builds)
	}
	shotInternal(t, tt, "sidebar-retained-search.png")
	u.query = ""
	// 窄窗图标轨:同一桥,轨视图单独构建一次。
	tt.Resize(640, 860)
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	shotInternal(t, tt, "sidebar-retained-rail.png")
	railBuilt := br.Builds
	for range 3 {
		tt.Frame()
	}
	if br.Builds != railBuilt {
		t.Fatalf("图标轨等值帧重建: builds=%d→%d", railBuilt, br.Builds)
	}
	u.App.Prefs.Theme = "dark"
	tt.Frame()
	tt.Advance(120 * time.Millisecond)
	tt.Frame()
	shotInternal(t, tt, "sidebar-retained-dark.png")
	// 回宽窗深色。
	tt.Resize(1280, 860)
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	shotInternal(t, tt, "sidebar-retained-wide-dark.png")
}
