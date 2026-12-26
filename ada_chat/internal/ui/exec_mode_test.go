package ui

import (
	"strings"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
)

// 机器人模式:先回复+状态行+冒泡,汇报四段;宽窄窗不挤叠、弹窗深度 0。
func TestRobotExecModeUI(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "程序员", Workspace: t.TempDir(), Icon: "code", Color: "#13c2c2"}},
		ActiveID: 1,
		Sessions: []*app.Session{{
			ID: 1, BotID: 1, Title: "托盘退出", Kind: app.SessionKindMain,
			ExecMode: app.ExecModeRobot, Updated: now,
			Todo:  &app.Todo{Steps: []app.TodoStep{{Content: "定位退出链路", Status: "in_progress"}}},
			Usage: &app.Usage{ContextUsed: 124000, ContextWindow: 1000000},
			Messages: []*app.Message{
				{ID: 2, Role: app.RoleUser, Text: "修托盘退出", At: now},
				{ID: 3, Role: app.RoleAssistant, At: now.Add(-time.Minute), Streaming: true,
					ExecMode: app.ExecModeRobot,
					Ack:      "收到，这个我来办。先定位退出链路，摸清后后台推进，做完汇报。",
					Tools: []*app.ToolCall{
						{Name: "search_files", State: app.ToolRunning},
						{Name: "subagent", State: app.ToolRunning,
							Details: `{"subagent":{"childSessionId":"sess-1","agent":"explore","description":"安全护栏","startedAt":"` +
								now.Add(-2*time.Minute).Format(time.RFC3339) + `"}}`},
						{Name: "subagent", State: app.ToolRunning,
							Details: `{"subagent":{"childSessionId":"sess-2","agent":"investigate","description":"工程化","startedAt":"` +
								now.Add(-time.Minute).Format(time.RFC3339) + `"}}`},
					},
					Parts: []app.Part{{Kind: app.PartTool, ToolID: "t1"}},
				},
			},
		}},
		Questions: []app.Question{{BotID: 1, Turn: 3, ID: "q1",
			Items: []app.QuestionItem{{ID: "i1", Question: "退出时是否确认？"}}}},
	}
	u := New(a)
	for _, tc := range []struct {
		name string
		w, h int
	}{{"robot-exec-wide.png", 1280, 860}, {"robot-exec-narrow.png", 700, 860}} {
		tt := mui.NewTester(u.Root, tc.w, tc.h)
		tt.Frame()
		tt.Advance(200 * time.Millisecond)
		tt.Frame()
		texts := strings.Join(tt.Texts(), "\n")
		for _, want := range []string{"机器人模式", "收到，这个我来办", "后台执行中", "2 个子任务并行", "安全护栏", "需要你回答"} {
			if !strings.Contains(texts, want) {
				t.Fatalf("%s 应显示 %q,实际: %q", tc.name, want, texts)
			}
		}
		uiShot(t, tt, tc.name)
	}
	// 汇报
	m := a.Sessions[0].Messages[1]
	m.Streaming = false
	m.Elapsed = 3 * time.Minute
	m.Report = &app.ExecReport{
		Conclusion: "退出链路已修复", Changes: []string{"edit_file tray.go"},
		Validation: []string{"无验证记录"}, Unfinished: []string{"真机验（阻塞）"},
	}
	a.Questions = nil
	tt := mui.NewTester(u.Root, 1280, 860)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"汇报", "结论", "改动", "未完成", "退出链路已修复", "继续未完成"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("报告应显示 %q,实际: %q", want, texts)
		}
	}
	if strings.Contains(texts, "无验证记录") {
		t.Fatalf("空段占位不应展示: %q", texts)
	}
	uiShot(t, tt, "robot-report-wide.png")
	tt = mui.NewTester(u.Root, 700, 860)
	tt.Frame()
	uiShot(t, tt, "robot-report-narrow.png")
	// 深色同口径截图对照设计稿。
	a.Prefs.Theme = "dark"
	tt = mui.NewTester(u.Root, 1280, 860)
	tt.Frame()
	uiShot(t, tt, "robot-report-dark.png")
}
