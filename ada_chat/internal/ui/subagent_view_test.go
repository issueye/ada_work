package ui

// 批2 子代理统一投影守卫:queued 有身份、状态口径、活动/
// 结论/用量折算、会话级合并与计数;抽屉头部/结论置顶/
// 底部状态分流渲染断言。面板与头部入口在
// subagent_panel_test.go。

import (
	"strings"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
)

func subCard(id, args, details string, state app.ToolState) *app.ToolCall {
	return &app.ToolCall{ID: id, Name: "subagent", Args: args,
		Details: details, State: state}
}

func TestSubagentViewQueuedIdentity(t *testing.T) {
	now := time.Now()
	msg := &app.Message{ID: 4, Streaming: true}
	// 已派发未启动:只有参数,没有 details。
	v := subagentViewOf(1, msg, subCard("s1",
		`{"agent":"explore","description":"后端今年工作","taskId":"T1","briefRefs":["A1"]}`,
		"", app.ToolRunning), now)
	if v.Status != SubagentQueued || v.StatusLabel() != "排队中" {
		t.Fatalf("无 details 的运行卡应排队中: %+v", v)
	}
	if v.Title() != "后端今年工作" || v.Agent != "explore" ||
		v.TaskID != "T1" || len(v.BriefRefs) != 1 || v.Key == "" {
		t.Fatalf("排队中身份应来自参数: %+v", v)
	}
	if v.Activity != "排队等待执行" || v.CanSend || v.CanView {
		t.Fatalf("排队中活动/能力不符: %+v", v)
	}
	// details 已有对象但子会话/记录未到,仍是排队。
	v = subagentViewOf(1, msg, subCard("s1",
		`{"description":"后端今年工作"}`,
		`{"subagent":{"agent":"explore","description":"后端今年工作","status":"running"}}`,
		app.ToolRunning), now)
	if v.Status != SubagentQueued {
		t.Fatalf("details 无子会话/记录应排队中: %+v", v)
	}
}

func TestSubagentViewRunningActivityAndMetrics(t *testing.T) {
	now := time.Now()
	msg := &app.Message{ID: 4, Streaming: true}
	details := `{"subagent":{"childSessionId":"c1","agent":"explore",` +
		`"description":"前端今年工作","model":"m-fast","status":"running",` +
		`"steps":7,"toolCalls":18,"startedAt":"` +
		now.Add(-9*time.Minute).Format(time.RFC3339) + `",` +
		`"transcript":[{"kind":"user","text":"任务"},` +
		`{"kind":"assistant","text":"已摸清路由。继续查组件。"},` +
		`{"kind":"tool","name":"search_files","status":"running"}]}}`
	v := subagentViewOf(1, msg, subCard("s1", `{}`, details, app.ToolRunning), now)
	if v.Status != SubagentRunning || !v.Active() || !v.CanView || v.CanSend {
		t.Fatalf("运行中投影不符: %+v", v)
	}
	if v.Activity != "正在调用 search_files" {
		t.Fatalf("当前活动应报正在跑的工具: %q", v.Activity)
	}
	if v.Model != "m-fast" || v.Steps != 7 || v.ToolCalls != 18 ||
		!strings.Contains(v.MetricsLine(), "7 步") ||
		!strings.Contains(v.MetricsLine(), "18 工具") ||
		!strings.Contains(v.StatusLine(), "运行中") {
		t.Fatalf("指标行不符: %+v / %q", v, v.StatusLine())
	}
	if v.Elapsed < 8*time.Minute {
		t.Fatalf("运行中用时应按 now 折算: %v", v.Elapsed)
	}
}

func TestSubagentViewDoneConclusionAndUsage(t *testing.T) {
	now := time.Now()
	msg := &app.Message{ID: 4}
	details := `{"subagent":{"childSessionId":"c1","agent":"explore",` +
		`"description":"配套平台与文档","model":"m1","status":"ok",` +
		`"steps":3,"toolCalls":6,"usage":{"inputTokens":2000,"outputTokens":500,"cacheRead":100},` +
		`"startedAt":"` + now.Add(-4*time.Minute).Format(time.RFC3339) + `",` +
		`"endedAt":"` + now.Add(-time.Minute).Format(time.RFC3339) + `",` +
		`"transcript":[{"kind":"assistant","text":"文档已齐。细节见报告。"}]}}`
	call := subCard("s1", `{}`, details, app.ToolDone)
	call.Result = "[ok] explore · 3 步 / 6 次工具 · 子会话 c1\n文档已齐。细节见报告。"
	v := subagentViewOf(1, msg, call, now)
	if v.Status != SubagentDone || !v.CanSend || v.Active() {
		t.Fatalf("已完成投影不符: %+v", v)
	}
	if v.ConclusionFirst != "文档已齐。" {
		t.Fatalf("结论首句不符: %q", v.ConclusionFirst)
	}
	if !strings.Contains(v.Usage.Line(), "输入 2000") ||
		!strings.Contains(v.Usage.Line(), "输出 500") {
		t.Fatalf("用量行不符: %q", v.Usage.Line())
	}
	if v.Elapsed != 3*time.Minute {
		t.Fatalf("已结束用时应按起止折算: %v", v.Elapsed)
	}
	// 阶段结论优先于最后发言。
	details2 := strings.Replace(details, `"status":"ok"`,
		`"status":"timeout","stageConclusion":"已确认一半。未完成部分明示。"`, 1)
	v = subagentViewOf(1, msg, subCard("s1", `{}`, details2, app.ToolFailed), now)
	if v.Status != SubagentTimeout ||
		v.ConclusionFirst != "已确认一半。" {
		t.Fatalf("超时/阶段结论不符: %+v", v)
	}
}

func TestSubagentViewStatusMapping(t *testing.T) {
	now := time.Now()
	streaming := &app.Message{ID: 4, Streaming: true}
	done := &app.Message{ID: 4}
	cases := []struct {
		msg     *app.Message
		details string
		state   app.ToolState
		want    SubagentStatus
	}{
		{done, `{"subagent":{"status":"denied","childSessionId":"c"}}`, app.ToolFailed, SubagentFailed},
		{done, `{"subagent":{"status":"error","childSessionId":"c"}}`, app.ToolFailed, SubagentFailed},
		{done, `{"subagent":{"status":"stopped","childSessionId":"c"}}`, app.ToolFailed, SubagentStopped},
		{done, ``, app.ToolFailed, SubagentFailed},
		{done, ``, app.ToolDone, SubagentDone},
		// 父轮已结束而卡片仍 running:中断残留,不冒充运行中。
		{done, `{"subagent":{"status":"running","childSessionId":"c"}}`, app.ToolRunning, SubagentStopped},
		{streaming, `{"subagent":{"status":"queued"}}`, app.ToolRunning, SubagentQueued},
	}
	for i, tc := range cases {
		v := subagentViewOf(1, tc.msg, subCard("s", `{"description":"x"}`, tc.details, tc.state), now)
		if v.Status != tc.want {
			t.Fatalf("case %d 状态=%s want %s", i, v.Status, tc.want)
		}
	}
	// 抽屉续聊真运行(LiveSubagent)父轮不在跑也算运行中。
	call := subCard("s", `{}`, `{"subagent":{"status":"running","childSessionId":"c"}}`, app.ToolRunning)
	call.LiveSubagent = true
	if v := subagentViewOf(1, done, call, now); v.Status != SubagentRunning {
		t.Fatalf("续聊真运行应运行中: %+v", v)
	}
}

func TestSubagentViewsOfMergeAndCounts(t *testing.T) {
	now := time.Now()
	sess := &app.Session{ID: 1, Messages: []*app.Message{
		{ID: 2, Tools: []*app.ToolCall{
			subCard("a", `{"description":"旧派发"}`,
				`{"subagent":{"childSessionId":"c1","description":"旧派发","status":"ok"}}`,
				app.ToolDone),
			subCard("b", `{"description":"已完成乙"}`,
				`{"subagent":{"childSessionId":"c2","description":"已完成乙","status":"ok"}}`,
				app.ToolDone),
		}},
		{ID: 4, Role: app.RoleAssistant, Streaming: true, Tools: []*app.ToolCall{
			// 同一子会话续派:合并为一条,以最新卡片为准。
			subCard("a2", `{"description":"续派后端","childSessionId":"c1"}`,
				`{"subagent":{"childSessionId":"c1","description":"续派后端","status":"running",`+
					`"transcript":[{"kind":"assistant","text":"继续中"}]}}`,
				app.ToolRunning),
			subCard("q", `{"agent":"explore","description":"排队丙"}`, "", app.ToolRunning),
		}},
	}}
	views := subagentViewsOf(sess, now)
	if len(views) != 3 {
		t.Fatalf("续派应合并,共 3 条: %+v", views)
	}
	if views[0].Status != SubagentRunning || views[0].Title() != "续派后端" ||
		views[0].TurnID != 4 {
		t.Fatalf("运行中在前且坐标随最新卡: %+v", views[0])
	}
	if views[1].Status != SubagentQueued || views[2].Status != SubagentDone {
		t.Fatalf("排序应运行/排队在前,已结束在后: %+v", views)
	}
	active, queued, total := subagentCounts(views)
	if active != 2 || queued != 1 || total != 3 {
		t.Fatalf("计数口径不符: %d/%d/%d", active, queued, total)
	}
	if !views[0].ParentRunning {
		t.Fatalf("父会话运行中应标 ParentRunning")
	}
	// 状态行汇总含排队。
	status := robotSubagentStatus(sess.Messages[1], now)
	if !strings.Contains(status, "排队中") || !strings.Contains(status, "续派后端") {
		t.Fatalf("状态行应含运行与排队: %q", status)
	}
}

// TestSubagentDrawerHeaderConclusionFooter 守抽屉批2形态:
// 头部状态/模型/指标、结论置顶、过程在后、底部续聊;
// 运行中底部 steer 输入与停止子代理。
func TestSubagentDrawerHeaderConclusionFooter(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	doneDetails := `{"subagent":{"childSessionId":"c1","agent":"explore",` +
		`"description":"配套平台与文档","model":"m-fast","status":"ok",` +
		`"steps":3,"toolCalls":6,"usage":{"inputTokens":2000,"outputTokens":500},` +
		`"startedAt":"` + now.Add(-4*time.Minute).Format(time.RFC3339) + `",` +
		`"endedAt":"` + now.Add(-time.Minute).Format(time.RFC3339) + `",` +
		`"transcript":[{"kind":"user","text":"查文档"},` +
		`{"kind":"tool","name":"read_file","status":"ok","text":"内容"},` +
		`{"kind":"assistant","text":"文档已齐。细节见报告。"}]}}`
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
						subCard("s1", `{"description":"配套平台与文档"}`, doneDetails, app.ToolDone),
					}},
			},
		}},
	}
	a.Prefs.Onboarded = true
	u := New(a)
	tt := hostui.NewTester(u.Root(), 1440, 900)
	tt.Frame()
	u.openSubagentByView(SubagentView{SessionID: 1, TurnID: 2, CallID: "s1"})
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"‹ 返回子代理", "配套平台与文档",
		"explore · 子会话 c1", "已完成", "m-fast", "工具\n6",
		"2k", "未配模型单价，不估费用", "结论", "文档已齐。",
		"全量过程", "3 步", "read_file", "发送"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("抽屉应显示 %q,实际: %q", want, texts)
		}
	}
	if strings.Index(texts, "\n结论\n") > strings.Index(texts, "\n全量过程\n") {
		t.Fatalf("结论应置顶于过程之前: %q", texts)
	}
	// 运行中:底部 steer 输入与停止子代理,无续聊输入。
	sess := a.Sessions[0]
	sess.Messages = append(sess.Messages, &app.Message{
		ID: 3, Role: app.RoleAssistant, At: now, Streaming: true,
		ExecMode: app.ExecModeRobot,
		Tools: []*app.ToolCall{subCard("s2", `{"description":"前端今年工作"}`,
			`{"subagent":{"childSessionId":"c2","agent":"explore","description":"前端今年工作",`+
				`"status":"running","steps":7,"toolCalls":18,"startedAt":"`+
				now.Add(-9*time.Minute).Format(time.RFC3339)+`",`+
				`"transcript":[{"kind":"tool","name":"search_files","status":"running"}]}}`,
			app.ToolRunning)},
	})
	u.openSubagentByView(SubagentView{SessionID: 1, TurnID: 3, CallID: "s2"})
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"运行中", "工具\n18", "给运行中子代理发消息", "停止子代理"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("运行中抽屉应显示 %q,实际: %q", want, texts)
		}
	}
	if strings.Contains(texts, "子会话续聊") {
		t.Fatalf("运行中不应给续聊输入假装能发: %q", texts)
	}
}
