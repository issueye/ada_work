package ui

// 批2 子代理面板守卫(批1 后列表在检查器运行页签):
// 头部徽标汇总、停靠列/窄窗底部 sheet、行内容读统一投影、发消息分流
// (已结束行内续聊/运行中 steer/父轮互斥)、详情开抽屉、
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
	// 头部徽标汇总活跃 3(2 运行+1 排队),旧子代理入口已移除。
	if head := u.chatHeaderRetained.snap(); head == nil ||
		head.Inspector.Badge != "3" {
		t.Fatalf("头部检查器徽标应为活跃 3: %+v", head)
	}
	if strings.Contains(strings.Join(tt.Texts(), "\n"), "子代理 3/4") {
		t.Fatal("头部旧子代理入口应已移除")
	}
	// 状态行点击直达检查器运行页签本轮一级详情;再切
	// 子代理页签看列表(子代理单独 tab)。
	if err := tt.Click("在检查器查看"); err != nil {
		t.Fatalf("状态行应可点开检查器: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if !u.inspectorOpen || u.inspectorTab != inspectorTabRun {
		t.Fatal("状态行点击应直达运行页签一级详情")
	}
	if texts := strings.Join(tt.Texts(), "\n"); !strings.Contains(texts, "选择轮次") ||
		strings.Contains(texts, "返回运行") {
		t.Fatalf("运行页签应一级详情无返回运行: %q", texts)
	}
	if err := tt.Click("检查器页签 子代理（3 个活跃子代理）"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"子代理", "活跃 3 · 排队 1 · 共 4",
		"全部", "活跃 3", "已结束 1",
		"后端今年工作", "运行中", "explore · m-fast · 同步派发",
		"正在统计提交与模块改动",
		"前端今年工作", "汇总报告复核", "排队中", "排队等待执行",
		"配套平台与文档", "已完成", "配套文档已齐。",
		"发消息", "停止", "主轮运行中，结束后可续聊重派", "详情 ›"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("面板应显示 %q,实际: %q", want, texts)
		}
	}
	uiShot(t, tt, "subagent-panel-impl-wide.png")
	// 窄窗抽屉覆盖:同内容不挤叠。
	tt.Resize(700, 900)
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"子代理\n3", "后端今年工作", "排队中", "详情 ›"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("窄窗抽屉应显示 %q,实际: %q", want, texts)
		}
	}
	uiShot(t, tt, "subagent-panel-impl-narrow.png")
	// 行内详情开抽屉,检查器留在抽屉下。
	tt.Resize(1440, 900)
	tt.Frame()
	if err := tt.Click("详情 ›"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if !u.subagentUp || !u.inspectorOpen {
		t.Fatalf("详情应开抽屉且检查器保留: drawer=%v inspector=%v", u.subagentUp, u.inspectorOpen)
	}
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "‹ 返回子代理") ||
		!strings.Contains(texts, "explore · 子会话 c1") {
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
	// 全结束无活跃徽标,经检查器子代理页签看子代理。
	if err := tt.Click("检查器"); err != nil {
		t.Fatalf("头部检查器开关应可点: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("检查器页签 子代理"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "续聊") || !strings.Contains(texts, "后端结论已齐。") {
		t.Fatalf("面板应有续聊与结论首句: %q", texts)
	}
	if err := tt.Click("续聊"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "给子代理发消息") ||
		!strings.Contains(texts, "还没有计划") ||
		!strings.Contains(texts, "9 步 · 23 工具") {
		t.Fatalf("续聊应行内展开计划/指标/续聊输入: %q", texts)
	}
	// 无子代理时子代理页签明示空状态(页签恒定不藏)。
	a.Sessions[0].Messages[1].Tools = nil
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "本会话还没有子代理") {
		t.Fatalf("无子代理应明示空状态: %q", texts)
	}
}
