package ui

// steer+路由 chip 守卫:后台异步子代理运行时输入区 chip
// 明示去向可改道;子代理详情/steer/停止归任务列表+任务
// 弹窗。宽/窄截图经 ADA_CHAT_SHOT_DIR 落盘。

import (
	"strings"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
)

func TestSubagentSteerChipAndTaskModal(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "研究员", Workspace: t.TempDir(), Icon: "bot"}},
		ActiveID: 1,
		Draft:    "补充一下,重点看移动端适配",
		Sessions: []*app.Session{{
			ID: 1, BotID: 1, Title: "分析 pbgl 今年工作", Kind: app.SessionKindMain,
			ExecMode: app.ExecModeRobot, Updated: now,
			Messages: []*app.Message{
				{ID: 1, Role: app.RoleUser, Text: "分析前后端今年工作", At: now.Add(-10 * time.Minute)},
				{ID: 2, Role: app.RoleAssistant, At: now.Add(-10 * time.Minute),
					ExecMode: app.ExecModeRobot,
					Ack:      "收到。已分发子代理后台并行分析,你可以继续发消息补充要求。",
					Report:   &app.ExecReport{Conclusion: "已分发前端分析后台运行,完成后汇报"},
					Tools: []*app.ToolCall{
						{ID: "s1", Name: "subagent", State: app.ToolRunning, LiveSubagent: true,
							Args: `{"agent":"explore","description":"前端今年工作","taskId":"T1"}`,
							Details: `{"subagent":{"childSessionId":"c1","agent":"explore","description":"前端今年工作","taskId":"T1","status":"running","async":true,"handle":"s1","model":"m-fast","steps":7,"toolCalls":18,"startedAt":"` +
								now.Add(-9*time.Minute).Format(time.RFC3339) +
								`","transcript":[{"kind":"assistant","text":"正在核查移动端适配"}]}}`},
					}},
			},
		}},
	}
	a.Prefs.Onboarded = true
	u := New(a)
	tt := hostui.NewTester(u.Root(), 1440, 900)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"去向:发给运行中的「前端今年工作」", "补充/纠正口吻", "改道",
	} {
		if !strings.Contains(texts, want) {
			t.Fatalf("宽窗应显示 %q,实际: %q", want, texts)
		}
	}
	uiShot(t, tt, "subagent-steer-impl-wide.png")
	// 子代理承接面:header 任务入口进列表,行开任务弹窗,
	// 弹窗含活动与底部 steer/停止。
	if err := tt.Click("任务（1 个活跃）"); err != nil {
		t.Fatalf("点任务入口: %v (%q)", err, tt.Texts())
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("任务·前端今年工作·运行中"); err != nil {
		t.Fatalf("点任务列表行: %v (%q)", err, tt.Texts())
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if !u.taskModalUp {
		t.Fatal("任务行应开任务弹窗")
	}
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"前端今年工作", "正在核查移动端适配", "停止"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("任务弹窗应显示 %q,实际: %q", want, texts)
		}
	}
	if err := tt.Click("关闭任务详情"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	u.taskPage = false
	tt.Frame()
	// 改道展开:全部去向内联可选。
	if err := tt.Click("改道"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"等「前端今年工作」完成后发送", "新任务 · 新一轮派发", "直接回答 · 不派子代理"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("改道展开应显示 %q,实际: %q", want, texts)
		}
	}
	if err := tt.Click("等「前端今年工作」完成后发送"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if texts = strings.Join(tt.Texts(), "\n"); !strings.Contains(texts, "已改道") {
		t.Fatalf("改道后 chip 应明示已改道: %q", texts)
	}
	// 窄窗:chip 在输入区上方不挤叠。
	tt.Resize(700, 900)
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"去向:", "前端今年工作", "改道"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("窄窗应显示 %q,实际: %q", want, texts)
		}
	}
	uiShot(t, tt, "subagent-steer-impl-narrow.png")
}
