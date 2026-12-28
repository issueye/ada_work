package ui

// 批 E 运行日志真保留式守卫:内容视图只建一次、等值帧零重跑;
// 宽/窄/深色截图经 ADA_CHAT_SHOT_DIR 落盘。

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
)

func TestLogsRetainedBuildsOnce(t *testing.T) {
	dir := t.TempDir()
	t.Cleanup(app.SetStatePath(filepath.Join(dir, "state.json")))
	t.Cleanup(app.SetConfigPath(filepath.Join(dir, "config.json")))
	hostPath, err := app.HostLogPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hostPath, []byte("宿主日志第一行\n插件装载失败: 示例\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := &app.App{
		ActiveID: 1,
		Bots:     []*app.Bot{{ID: 1, Name: "小张", State: app.BotRunning}},
		Sessions: []*app.Session{{ID: 1, BotID: 1, Title: "会话", Updated: time.Now()}},
	}
	u := New(a)
	u.openLogs()
	tt := hostui.NewTester(u.Root(), 1180, 860)
	tt.Frame()
	tt.Advance(600 * time.Millisecond)
	tt.Frame()
	br := u.logsRetained
	if br == nil {
		t.Fatal("桥未创建")
	}
	if !tt.HasText("宿主日志第一行") {
		t.Fatalf("日志行未画出: %v", tt.Texts())
	}
	if br.Builds != 1 {
		t.Fatalf("视图函数应只运行一次,实际 %d", br.Builds)
	}
	rows, skips := br.rowBuilds, br.Skips
	for i := 0; i < 5; i++ {
		tt.Frame()
	}
	if br.Builds != 1 || br.rowBuilds != rows {
		t.Fatalf("等值帧重跑: builds=%d rows %d->%d", br.Builds, rows, br.rowBuilds)
	}
	if br.Skips <= skips {
		t.Fatalf("等值快照未跳过: skips %d->%d", skips, br.Skips)
	}
	shotInternal(t, tt, "logs-retained-wide.png")
	tt.Resize(760, 860)
	tt.Frame()
	shotInternal(t, tt, "logs-retained-narrow.png")
	u.App.Prefs.Theme = "dark"
	tt.Frame()
	tt.Advance(120 * time.Millisecond)
	tt.Frame()
	if br.Builds != 1 {
		t.Fatalf("切深色重建了视图: builds=%d", br.Builds)
	}
	shotInternal(t, tt, "logs-retained-dark.png")
}
