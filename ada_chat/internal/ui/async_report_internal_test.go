package ui

// 真机截图回归(UI 投影,T8):异步子代理完成回送后主对话
// 投影含结论关键结果,派发轮继续入口与待办状态行清掉。

import (
	"strings"
	"testing"
	"time"

	"ada_chat/internal/app"
	"ada_chat/internal/hostui"
)

func TestAsyncCompletionMainProjection(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	card := &app.ToolCall{ID: "call-t8", Name: "subagent",
		State: app.ToolRunning, LiveSubagent: true,
		Args:    `{"description":"T8 拷贝前端项目 web-v3 到工作区","taskId":"T8"}`,
		Details: `{"subagent":{"childSessionId":"sess-1","agent":"execute","description":"T8 拷贝前端项目 web-v3 到工作区","taskId":"T8","status":"running","async":true,"handle":"call-t8"}}`}
	m := &app.Message{ID: 2, Role: app.RoleAssistant, At: now,
		ExecMode: app.ExecModeRobot,
		Text:     "已派出执行子代理 T8（异步运行中）：把前端项目拷贝到工作区。\n\n待办：s7 T8 拷贝前端项目 web-v3 到工作区并验证",
		PlanSteps: []app.TodoStep{
			{ID: "s7", Content: "T8 拷贝前端项目 web-v3 到工作区并验证",
				Status: "in_progress"},
		},
		Report: &app.ExecReport{
			Conclusion: "已派出执行子代理 T8（异步运行中）",
			Todos:      []string{"s7 T8 拷贝前端项目 web-v3 到工作区并验证"},
			Unfinished: []string{"T8 拷贝前端项目 web-v3 到工作区并验证"},
		},
		Tools: []*app.ToolCall{card}}
	sess := &app.Session{ID: 7, BotID: 1, Title: "拷贝", Kind: app.SessionKindMain,
		ExecMode: app.ExecModeRobot, Updated: now,
		Todo: &app.Todo{Steps: []app.TodoStep{
			{ID: "s7", Content: "T8 拷贝前端项目 web-v3 到工作区并验证",
				Status: "in_progress"},
		}},
		Messages: []*app.Message{
			{ID: 1, Role: app.RoleUser, Text: "拷贝前端项目", At: now},
			m,
		}}
	a := &app.App{Bots: []*app.Bot{{ID: 1, Name: "程序员", Icon: "code"}},
		ActiveID: 7, Sessions: []*app.Session{sess}}
	a.Prefs.Onboarded = true
	u := New(a)

	a.NoteAsyncSubagentProgress(1, 2, app.ToolEvent{ID: "call-t8", Status: "running",
		Details: `{"subagent":{"childSessionId":"sess-1","agent":"execute","description":"T8 拷贝前端项目 web-v3 到工作区","taskId":"T8","status":"ok","async":true,"final":true,"handle":"call-t8","summary":"T8 完成汇报\n\n结论：已把 web-v3 拷贝到 /workspace/web-v3（229 文件），清单完全一致。","transcript":[]}}`})

	snap, _, _ := u.transcriptSnapshotOf(&hostui.Context{}, sess)
	var all strings.Builder
	for _, row := range snap.Rows {
		all.WriteString(row.Text)
		all.WriteString("\n")
		if row.Report != nil {
			all.WriteString(row.Report.Conclusion)
			all.WriteString(strings.Join(row.Report.Todos, " "))
		}
		if row.Continue != nil {
			t.Fatalf("完成后继续入口应消失: %+v", row.Continue)
		}
		if row.ID == 2 && row.Report != nil && len(row.Report.Todos) != 0 {
			t.Fatalf("派发轮待办状态行应清: %v", row.Report.Todos)
		}
	}
	if !strings.Contains(all.String(), "已把 web-v3 拷贝到 /workspace/web-v3") ||
		!strings.Contains(all.String(), "229 文件") {
		t.Fatalf("主对话投影应含结论关键结果: %q", all.String())
	}
	// 真渲染同样可见结论、无继续未完成按钮。
	tt := hostui.NewTester(u.Root(), 1000, 900)
	tt.Frame()
	if !tt.HasText("已把 web-v3 拷贝到 /workspace/web-v3（229 文件），清单完全一致。") &&
		!tt.HasText("后台任务汇报") {
		t.Fatalf("渲染应含完成结论: %v", tt.Texts())
	}
	if tt.HasText("继续未完成") {
		t.Fatalf("渲染不应再有继续未完成: %v", tt.Texts())
	}
}
