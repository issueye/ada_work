package ui

// 批2 子代理面板守卫:头部「子代理 活跃/总数」入口、右侧
// 面板/窄窗底部 sheet、行内容读统一投影、发消息分流
// (已结束行内续聊/运行中明示批3/父轮互斥)、详情开抽屉、
// 状态行点击开面板。宽/窄截图经 ADA_CHAT_SHOT_DIR 落盘
// subagent-panel-impl-*。

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
)

func panelFixture(t *testing.T) (*app.App, time.Time) {
	t.Helper()
	now := time.Now()
	running := func(id, child, desc string, steps, tools int, activity string) *app.ToolCall {
		return subCard(id, `{"agent":"explore","description":"`+desc+`"}`,
			`{"subagent":{"childSessionId":"`+child+`","agent":"explore","description":"`+desc+`",`+
				`"model":"m-fast","status":"running","steps":`+strconv.Itoa(steps)+
				`,"toolCalls":`+strconv.Itoa(tools)+`,"startedAt":"`+
				now.Add(-9*time.Minute).Format(time.RFC3339)+`",`+
				`"transcript":[{"kind":"assistant","text":"`+activity+`"}]}}`,
			app.ToolRunning)
	}
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "研究员", Workspace: t.TempDir(), Icon: "bot"}},
		ActiveID: 1,
		Sessions: []*app.Session{{
			ID: 1, BotID: 1, Title: "分析 pbgl 今年工作", Kind: app.SessionKindMain,
			ExecMode: app.ExecModeRobot, Updated: now,
			Messages: []*app.Message{
				{ID: 1, Role: app.RoleUser, Text: "分析 pbgl 今年工作", At: now.Add(-12 * time.Minute)},
				{ID: 2, Role: app.RoleAssistant, At: now.Add(-11 * time.Minute),
					ExecMode: app.ExecModeRobot,
					Tools: []*app.ToolCall{
						subCard("s0", `{"agent":"explore","description":"配套平台与文档"}`,
							`{"subagent":{"childSessionId":"c0","agent":"explore","description":"配套平台与文档",`+
								`"status":"ok","steps":2,"toolCalls":6,`+
								`"startedAt":"`+now.Add(-11*time.Minute).Format(time.RFC3339)+`",`+
								`"endedAt":"`+now.Add(-8*time.Minute).Format(time.RFC3339)+`",`+
								`"transcript":[{"kind":"assistant","text":"配套文档已齐。结论已回带主会话。"}]}}`,
							app.ToolDone),
					},
					Report: &app.ExecReport{Conclusion: "配套部分已完成"}},
				{ID: 3, Role: app.RoleUser, Text: "继续分析前后端", At: now.Add(-10 * time.Minute)},
				{ID: 4, Role: app.RoleAssistant, At: now.Add(-10 * time.Minute),
					Streaming: true, ExecMode: app.ExecModeRobot,
					Ack: "收到。已分发子代理并行分析，你可以继续发消息补充要求。",
					Tools: []*app.ToolCall{
						running("s1", "c1", "后端今年工作", 9, 23, "正在统计提交与模块改动"),
						running("s2", "c2", "前端今年工作", 7, 18, "正在核查移动端适配"),
						// 排队中:只有参数,没有 details。
						subCard("s3", `{"agent":"review","description":"汇总报告复核"}`, "", app.ToolRunning),
					}},
			},
		}},
	}
	a.Prefs.Onboarded = true
	return a, now
}

func TestSubagentPanelWideAndNarrow(t *testing.T) {
	isolateStatePath(t)
	a, _ := panelFixture(t)
	u := New(a)
	tt := hostui.NewTester(u.Root(), 1440, 900)
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	// 头部计数口径:活跃 3(2 运行+1 排队)/共 4。
	if !strings.Contains(texts, "子代理 3/4") {
		t.Fatalf("头部应有子代理 3/4 入口: %q", texts)
	}
	// 状态行点击开面板(本轮有子代理)。
	if err := tt.Click("查看子代理"); err != nil {
		t.Fatalf("状态行应可点开面板: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if !u.subPanelOpen {
		t.Fatal("状态行点击应打开子代理面板")
	}
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"子代理", "活跃 3（排队 1）· 共 4",
		"后端今年工作", "运行中 · 9 步 · 23 工具", "正在统计提交与模块改动",
		"前端今年工作", "18 工具", "汇总报告复核", "排队中", "排队等待执行",
		"配套平台与文档", "已完成", "配套文档已齐。",
		"运行中发消息 · 批3", "主轮结束后续聊", "详情 ›"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("面板应显示 %q,实际: %q", want, texts)
		}
	}
	uiShot(t, tt, "subagent-panel-impl-wide.png")
	// 窄窗底部 sheet:同内容不挤叠。
	tt.Resize(700, 900)
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"子代理 3/4", "后端今年工作", "排队中", "详情 ›"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("窄窗 sheet 应显示 %q,实际: %q", want, texts)
		}
	}
	uiShot(t, tt, "subagent-panel-impl-narrow.png")
	// 详情开抽屉,面板留在抽屉下。
	tt.Resize(1440, 900)
	tt.Frame()
	if err := tt.Click("详情 ›"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if !u.subagentUp || !u.subPanelOpen {
		t.Fatalf("详情应开抽屉且面板保留: drawer=%v panel=%v", u.subagentUp, u.subPanelOpen)
	}
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "子会话 · explore") {
		t.Fatalf("抽屉应打开: %q", texts)
	}
}

func TestSubagentPanelSendMessageExpand(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	// 父轮不在跑:已结束子代理可发消息(行内展开续聊输入)。
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "研究员", Workspace: t.TempDir(), Icon: "bot"}},
		ActiveID: 1,
		Sessions: []*app.Session{{
			ID: 1, BotID: 1, Title: "分析", Kind: app.SessionKindMain,
			ExecMode: app.ExecModeRobot, Updated: now,
			Messages: []*app.Message{
				{ID: 1, Role: app.RoleUser, Text: "分析", At: now},
				{ID: 2, Role: app.RoleAssistant, At: now,
					ExecMode: app.ExecModeRobot,
					Tools: []*app.ToolCall{
						subCard("s1", `{"agent":"explore","description":"后端今年工作"}`,
							`{"subagent":{"childSessionId":"c1","agent":"explore","description":"后端今年工作",`+
								`"status":"ok","steps":9,"toolCalls":23,`+
								`"transcript":[{"kind":"assistant","text":"后端结论已齐。"}]}}`,
							app.ToolDone),
					},
					Report: &app.ExecReport{Conclusion: "已完成"}},
			},
		}},
	}
	a.Prefs.Onboarded = true
	u := New(a)
	tt := hostui.NewTester(u.Root(), 1440, 900)
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	// 全结束只报总数。
	if err := tt.Click("子代理 1"); err != nil {
		t.Fatalf("头部子代理入口应可点: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "发消息") || !strings.Contains(texts, "后端结论已齐。") {
		t.Fatalf("面板应有发消息与结论首句: %q", texts)
	}
	if err := tt.Click("发消息"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "给子代理发消息") || !strings.Contains(texts, "收起") {
		t.Fatalf("发消息应行内展开续聊输入: %q", texts)
	}
	// 无子代理会话不展示头部入口。
	a.Sessions[0].Messages[1].Tools = nil
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if strings.Contains(texts, "子代理 1") {
		t.Fatalf("无子代理不应展示头部入口: %q", texts)
	}
}
