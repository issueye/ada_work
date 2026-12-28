package ui

// 批 E 第二轮能力栏真保留式守卫:内容视图只建一次、等值帧零
// 重跑、切深色不重建;宽/窄/深色截图经 ADA_CHAT_SHOT_DIR 落盘。

import (
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
)

func TestCapsRetainedBuildsOnce(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	a := &app.App{
		Bots: []*app.Bot{{ID: 1, Name: "小张", Workspace: t.TempDir(), Icon: "bot",
			Color: "#5e6ad2", State: app.BotRunning,
			Caps: &app.Capabilities{
				Tools:   []string{"read_file", "shell_exec"},
				Plugins: []string{"fs-local"},
				ToolDetails: []app.CapTool{
					{Name: "read_file", Summary: "读取工作区文件", ReadOnly: true},
					{Name: "shell_exec", Summary: "执行 shell 命令"},
				},
			}}},
		ActiveID: 10,
		Sessions: []*app.Session{{ID: 10, BotID: 1, Title: "主会话",
			Kind: app.SessionKindMain, ExecMode: app.ExecModeRobot, Updated: now}},
	}
	u := New(a)
	// 批2:能力内容只在检查器能力页签;分类默认技能,
	// 本用例看工具行,预选工具分类(1)。
	u.openInspector(inspectorTabCaps)
	u.capsTab = 1
	tt := hostui.NewTester(u.Root(), 1500, 900)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	br := u.capsRetained
	if br == nil {
		t.Fatal("桥未创建")
	}
	if !tt.HasText("read_file") || !tt.HasText("shell_exec") {
		t.Fatalf("条目未画出: %v", tt.Texts())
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
	shotInternal(t, tt, "caps-retained-wide.png")
	tt.Resize(900, 900)
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	shotInternal(t, tt, "caps-retained-narrow.png")
	u.App.Prefs.Theme = "dark"
	tt.Frame()
	tt.Advance(120 * time.Millisecond)
	tt.Frame()
	shotInternal(t, tt, "caps-retained-dark.png")
}
