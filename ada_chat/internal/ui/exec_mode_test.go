package ui

import (
	"strings"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
)

// 静默执行:应答+状态行+冒泡,完成报告四段;宽窄窗不挤叠、弹窗深度 0。
func TestQuietExecModeUI(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "程序员", Workspace: t.TempDir(), Icon: "code", Color: "#13c2c2"}},
		ActiveID: 1,
		Sessions: []*app.Session{{
			ID: 1, BotID: 1, Title: "托盘退出", Kind: app.SessionKindMain,
			ExecMode: app.ExecModeQuiet, Updated: now,
			Todo: &app.Todo{Steps: []app.TodoStep{{Content: "定位退出链路", Status: "in_progress"}}},
			Messages: []*app.Message{
				{ID: 2, Role: app.RoleUser, Text: "修托盘退出", At: now},
				{ID: 3, Role: app.RoleAssistant, At: now.Add(-time.Minute), Streaming: true,
					ExecMode: app.ExecModeQuiet,
					Ack:      "收到，我来处理「修托盘退出」。先推进：定位退出链路；后台执行，完成后给你报告。",
					Tools:    []*app.ToolCall{{Name: "search_files", State: app.ToolRunning}},
					Parts:    []app.Part{{Kind: app.PartTool, ToolID: "t1"}},
				},
			},
			WatchEvents: []app.BotWatchEvent{{At: now, Level: "correct", Text: "先 plan_update 再继续"}},
		}},
		Questions: []app.Question{{BotID: 1, Turn: 3, ID: "q1",
			Items: []app.QuestionItem{{ID: "i1", Question: "退出时是否确认？"}}}},
	}
	u := New(a)
	for _, tc := range []struct {
		name string
		w, h int
	}{{"quiet-exec-wide.png", 1280, 860}, {"quiet-exec-narrow.png", 700, 860}} {
		tt := mui.NewTester(u.Root, tc.w, tc.h)
		tt.Frame()
		tt.Advance(200 * time.Millisecond)
		tt.Frame()
		texts := strings.Join(tt.Texts(), "\n")
		for _, want := range []string{"静默执行", "收到，我来处理", "后台执行中", "当前：定位退出链路", "需要你回答", "监听强纠正"} {
			if !strings.Contains(texts, want) {
				t.Fatalf("%s 应显示 %q,实际: %q", tc.name, want, texts)
			}
		}
		uiShot(t, tt, tc.name)
	}
	// 完成报告
	m := a.Sessions[0].Messages[1]
	m.Streaming = false
	m.Elapsed = 3 * time.Minute
	m.Report = &app.ExecReport{
		Conclusion: "退出链路已修复", Changes: []string{"edit_file tray.go"},
		Validation: []string{"go test 通过"}, Unfinished: []string{"真机验（阻塞）"},
	}
	a.Questions = nil
	tt := mui.NewTester(u.Root, 1280, 860)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"完成报告", "结论", "改动", "验证", "未完成", "退出链路已修复"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("报告应显示 %q,实际: %q", want, texts)
		}
	}
	uiShot(t, tt, "quiet-report-wide.png")
	tt = mui.NewTester(u.Root, 700, 860)
	tt.Frame()
	uiShot(t, tt, "quiet-report-narrow.png")
}
