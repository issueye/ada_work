package ui

// 批 E 第四轮后台执行弹窗真保留式守卫:正文打开只建一次、
// 等值帧零重跑;宽/窄/深色截图经 ADA_CHAT_SHOT_DIR 落盘。

import (
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
)

func TestBgExecRetainedBuildsOnce(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "程序员", Workspace: t.TempDir(), Icon: "code", Color: "#13c2c2"}},
		ActiveID: 1,
		Sessions: []*app.Session{{
			ID: 1, BotID: 1, Title: "任务", Kind: app.SessionKindMain,
			ExecMode: app.ExecModeRobot, Updated: now,
			Messages: []*app.Message{
				{ID: 2, Role: app.RoleUser, Text: "做事", At: now},
				{ID: 3, Role: app.RoleAssistant, At: now, ExecMode: app.ExecModeRobot,
					Elapsed: time.Minute,
					Report: &app.ExecReport{
						Conclusion: "已完成改动并验证。",
						Todos:      []string{"等实测"},
					},
					Tools: []*app.ToolCall{
						{ID: "t1", Name: "read_file", State: app.ToolDone, Took: time.Second},
					}},
			},
		}},
	}
	a.Prefs.Onboarded = true
	u := New(a)
	u.openBgExec(a.Sessions[0], a.Sessions[0].Messages[1])
	tt := hostui.NewTester(u.Root(), 1280, 860)
	tt.Frame()
	dialogFrame(tt)
	br := u.bgExecRetained
	if br == nil {
		t.Fatal("后台执行桥未创建")
	}
	if !tt.HasText("后台执行") || !tt.HasText("已完成改动并验证。") {
		t.Fatalf("弹窗未画出: %v", tt.Texts())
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
	shotInternal(t, tt, "bg-exec-retained-wide.png")
	tt.Resize(700, 860)
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	shotInternal(t, tt, "bg-exec-retained-narrow.png")
	u.App.Prefs.Theme = "dark"
	tt.Frame()
	tt.Advance(120 * time.Millisecond)
	tt.Frame()
	shotInternal(t, tt, "bg-exec-retained-dark.png")
}
