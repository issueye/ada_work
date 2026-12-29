package ui

import (
	"strings"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
)

// 机器人模式:先回复+状态行+冒泡;完成后对话区极简结论,
// 全量进详情弹窗;宽窄窗不挤叠、弹窗深度 ≤1。
func TestRobotExecModeUI(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "程序员", Workspace: t.TempDir(), Icon: "code", Color: "#13c2c2"}},
		ActiveID: 1,
		Sessions: []*app.Session{{
			ID: 1, BotID: 1, Title: "托盘退出", Kind: app.SessionKindMain,
			ExecMode: app.ExecModeRobot, Updated: now,
			Todo:  &app.Todo{Steps: []app.TodoStep{{Content: "定位退出链路", Status: "in_progress", BriefRefs: []string{"A1", "D1"}}}},
			Usage: &app.Usage{ContextUsed: 124000, ContextWindow: 1000000},
			Messages: []*app.Message{
				{ID: 2, Role: app.RoleUser, Text: "修托盘退出", At: now},
				{ID: 3, Role: app.RoleAssistant, At: now.Add(-time.Minute), Streaming: true,
					ExecMode: app.ExecModeRobot,
					Brief: &app.TaskBrief{Goal: "修托盘退出",
						Deliverables: []app.BriefItem{{ID: "D1", Text: "完成目标对应的改动并落盘"}},
						Acceptance:   []app.BriefItem{{ID: "A1", Text: "改动覆盖目标且不越出边界"}}},
					Ack: "收到。目标：修托盘退出；交付：完成目标对应的改动并落盘；验收：改动覆盖目标且不越出边界。后台推进，做完逐项汇报。",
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
		tt := hostui.NewTester(u.Root(), tc.w, tc.h)
		tt.Frame()
		tt.Advance(200 * time.Millisecond)
		tt.Frame()
		texts := strings.Join(tt.Texts(), "\n")
		// 执行条收敛为入口+子代理计数,不再报子代理名字
		// (名字在检查器运行页签子代理段)。
		for _, want := range []string{"机器人模式", "目标：修托盘退出", "交付：", "验收：", "子代理 2 活跃", "需要你回答"} {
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
		Conclusion: "退出链路已修复",
		Checks: []app.BriefCheck{
			{ID: "D1", Text: "完成目标对应的改动并落盘", Done: true, State: "done", Evidence: "改动文件：tray.go"},
			{ID: "A1", Text: "改动覆盖目标且不越出边界", State: "unverified", Evidence: "无关联 plan 证据，未核对"},
		},
		Changes: []string{"tray.go"}, DiffStat: "1 个文件，+3 −1（按写入工具参数计）",
		Artifacts:  []string{"your_files/ada-chat-windows-amd64.exe"},
		Validation: []string{"run_shell go test ./...（通过）：ok"},
		Unfinished: []string{"真机验（阻塞）"}, Risks: []string{"1 项契约无可追溯证据，未核对"},
		// 插件汇报段(批 3):判定段之后、恒标来源;空段不展示。
		Extra: []app.ReportSection{
			{PluginID: "export-tool", Title: "导出明细", Lines: []string{"共 3 个文件，耗时 2 秒"}},
			{PluginID: "lint-tool", Title: "空段", Lines: []string{" ", ""}},
		},
	}
	a.Questions = nil
	tt := hostui.NewTester(u.Root(), 1280, 860)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	// 批1 极简:对话区只结论+待办(+继续行),核对/验证/改动/
	// 产物/插件段/先回复/过程全部进头部「详情」弹窗。
	for _, want := range []string{"退出链路已修复", "待办", "真机验（阻塞）",
		"继续未完成", "详情"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("极简对话应显示 %q,实际: %q", want, texts)
		}
	}
	for _, notWant := range []string{"汇报", "改动 1 个文件", "契约核对",
		"1/2 已核对", "tray.go", "产物", "验证", "导出明细",
		"先回复已折叠", "查看过程", "完成 D1", "未核对 A1"} {
		if strings.Contains(texts, notWant) {
			t.Fatalf("对话区不应再显示 %q,实际: %q", notWant, texts)
		}
	}
	uiShot(t, tt, "robot-report-wide.png")
	uiShot(t, tt, "report-extra-wide.png")
	// 头部详情带异常徽标(1 项未核对),点开弹窗看全量。
	openTurnDetailPanel(t, tt)
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("展开改动"); err != nil {
		t.Fatal(err)
	}
	// 轮次详情弹窗宽档过程默认展开;窄档才有「展开过程」。
	if _, ok := tt.Find("展开过程"); ok {
		if err := tt.Click("展开过程"); err != nil {
			t.Fatal(err)
		}
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"先回复", "契约核对", "1/2 已核对 · 1 项未核对",
		"改动", "tray.go", "产物", "验证", "1 项全部通过 · go test ./...",
		"导出明细 · 插件 export-tool", "共 3 个文件，耗时 2 秒",
		"全量过程"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("详情弹窗应显示 %q,实际: %q", want, texts)
		}
	}
	// 回顾浮卡在对话区:先关轮次详情模态再点(深度 ≤1)。
	if err := tt.Click("关闭轮次详情"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("展开回顾卡"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if texts := strings.Join(tt.Texts(), "\n"); !strings.Contains(texts, "本轮没有回顾记录") {
		t.Fatalf("回顾浮卡应明示无记录,实际: %q", texts)
	}
	if err := tt.Click("收缩回顾卡"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, notWant := range []string{"无可追溯证据", "无验证记录", "空段"} {
		if strings.Contains(texts, notWant) {
			t.Fatalf("一级详情不应显示 %q,实际: %q", notWant, texts)
		}
	}
	// 点展开契约核对:重开轮次详情,详情内展开逐项证据。
	openTurnDetailPanel(t, tt)
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if r, ok := tt.Find("展开契约核对"); ok && r.Y > 520 {
		tt.Scroll(r.X+r.W/2, 400, 0, r.Y-420)
		tt.Frame()
	}
	if err := tt.Click("展开契约核对"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if texts := strings.Join(tt.Texts(), "\n"); !strings.Contains(texts, "完成 D1") ||
		!strings.Contains(texts, "未核对 A1") {
		t.Fatalf("展开后应显示逐项核对: %q", texts)
	}
	if err := tt.Click("关闭轮次详情"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	// 窄窗极简同样:结论+详情入口可见,不挤叠。
	tt = hostui.NewTester(u.Root(), 700, 860)
	tt.Frame()
	if texts := strings.Join(tt.Texts(), "\n"); !strings.Contains(texts, "退出链路已修复") ||
		!strings.Contains(texts, "详情") || strings.Contains(texts, "契约核对") {
		t.Fatalf("窄窗极简对话不符: %q", texts)
	}
	uiShot(t, tt, "robot-report-narrow.png")
	uiShot(t, tt, "report-extra-narrow.png")
	// 深色同口径截图对照设计稿。
	a.Prefs.Theme = "dark"
	tt = hostui.NewTester(u.Root(), 1280, 860)
	tt.Frame()
	uiShot(t, tt, "robot-report-dark.png")
}

// extraReportSections:两处渲染(汇报卡/后台弹窗)共用口径——
// 标来源、空段过滤、旧汇报无 Extra 返回空。
func TestExtraReportSections(t *testing.T) {
	if got := extraReportSections(nil); got != nil {
		t.Fatalf("nil 汇报应返回空: %v", got)
	}
	if got := extraReportSections(&app.ExecReport{Conclusion: "完成"}); len(got) != 0 {
		t.Fatalf("旧汇报无 Extra 应返回空: %v", got)
	}
	got := extraReportSections(&app.ExecReport{Extra: []app.ReportSection{
		{PluginID: "demo", Title: "明细", Lines: []string{" 一行 ", ""}},
		{PluginID: "demo", Title: "空段", Lines: []string{" "}},
	}})
	if len(got) != 1 || got[0].Title != "明细 · 插件 demo" || len(got[0].Lines) != 1 {
		t.Fatalf("应标来源且过滤空段: %+v", got)
	}
}
