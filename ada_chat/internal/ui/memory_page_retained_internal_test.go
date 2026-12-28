package ui

// 批 E 记忆页真保留式守卫:视图只建一次、等值帧零重跑、筛选只
// 重建受影响行;宽/窄/深色截图经 ADA_CHAT_SHOT_DIR 落盘。

import (
	"testing"
	"time"

	"ada_chat/internal/hostui"
)

func TestMemoryPageRetainedBuildsOnce(t *testing.T) {
	u, _ := memoryPageFixture(t)
	tt := hostui.NewTester(u.Root(), 1180, 900)
	tt.Frame()
	tt.Advance(120 * time.Millisecond)
	tt.Frame()
	br := u.memoryRetained
	if br == nil {
		t.Fatal("桥未创建")
	}
	if br.Builds != 1 {
		t.Fatalf("视图函数应只运行一次,实际 %d", br.Builds)
	}
	rows, skips := br.rowBuilds, br.Skips
	if rows == 0 {
		t.Fatal("行函数未运行")
	}
	for i := 0; i < 5; i++ {
		tt.Frame()
	}
	if br.Builds != 1 || br.rowBuilds != rows {
		t.Fatalf("等值帧重跑: builds=%d rows %d->%d", br.Builds, rows, br.rowBuilds)
	}
	if br.Skips <= skips {
		t.Fatalf("等值快照未跳过: skips %d->%d", skips, br.Skips)
	}
	// 作用域筛选:行表收窄,视图主体不重跑。
	u.memScope = "bot"
	tt.Frame()
	if br.Builds != 1 {
		t.Fatalf("筛选后视图函数重跑: builds=%d", br.Builds)
	}
	if !tt.HasText("项目代号是凤凰") || tt.HasText("用户偏好中文回答") {
		t.Fatalf("筛选后行表不对: %v", tt.Texts())
	}
	shotInternal(t, tt, "memory-retained-wide.png")
	tt.Resize(700, 900)
	tt.Frame()
	shotInternal(t, tt, "memory-retained-narrow.png")
	// 深色:只重跑样式绑定,不重建视图。
	u.App.Prefs.Theme = "dark"
	tt.Frame()
	tt.Advance(120 * time.Millisecond)
	tt.Frame()
	if br.Builds != 1 {
		t.Fatalf("切深色重建了视图: builds=%d", br.Builds)
	}
	shotInternal(t, tt, "memory-retained-dark.png")
}
