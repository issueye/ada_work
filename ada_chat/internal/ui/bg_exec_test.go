package ui

import (
	"github.com/egoist/mygo/ui"
	"strings"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
)

// 轮次详情一级呈现(批3 下钻,抽屉三点批提到第一级):
// 状态行直达检查器运行页签当前轮次详情,无详情弹窗/下钻
// 层;plan 浮卡/工具流水/子任务/停止;完成后转汇报摘要;
// 查看子会话开任务弹窗覆于检查器、关弹窗回详情,深度 ≤1。
func TestBgExecDialogUI(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "程序员", Workspace: t.TempDir(), Icon: "code", Color: "#13c2c2"}},
		ActiveID: 1,
		Sessions: []*app.Session{{
			ID: 1, BotID: 1, Title: "分析 mygo-tailwind", Kind: app.SessionKindMain,
			ExecMode: app.ExecModeRobot, Updated: now,
			Todo: &app.Todo{Title: "生成使用说明技能", Steps: []app.TodoStep{
				{Content: "抓取并分析 README", Status: "in_progress", BriefRefs: []string{"D1"}},
				{Content: "写技能并检查产物", Status: "pending"},
			}},
			Messages: []*app.Message{
				{ID: 2, Role: app.RoleUser, Text: "分析并生成技能", At: now},
				{ID: 3, Role: app.RoleAssistant, At: now.Add(-time.Minute), Streaming: true,
					ExecMode: app.ExecModeRobot, ReasoningElapsed: 20 * time.Second,
					Brief: &app.TaskBrief{Goal: "分析并生成技能",
						Deliverables: []app.BriefItem{{ID: "D1", Text: "完成目标对应的改动并落盘"}},
						Acceptance:   []app.BriefItem{{ID: "A1", Text: "改动覆盖目标且不越出边界"}}},
					Ack: "收到。目标：分析并生成技能；交付：完成目标对应的改动并落盘；验收：改动覆盖目标且不越出边界。后台推进，做完逐项汇报。",
					Tools: []*app.ToolCall{
						{ID: "t1", Name: "read_file", Args: `{"path":"README.zh-CN.md"}`, State: app.ToolDone, Took: time.Second},
						{ID: "t2", Name: "subagent", State: app.ToolRunning,
							Details: `{"subagent":{"childSessionId":"sess-1","agent":"explore","description":"仓库结构","status":"running","startedAt":"` +
								now.Add(-time.Minute).Format(time.RFC3339) + `"}}`},
					},
				},
			},
		}},
	}
	u := New(a)
	for _, tc := range []struct {
		name string
		w, h int
	}{{"bg-exec-wide.png", 1280, 860}, {"bg-exec-narrow.png", 700, 860}} {
		tt := hostui.NewTester(u.Root(), tc.w, tc.h)
		tt.Frame()
		// 状态行点击直达检查器运行页签本轮详情,不开弹窗。
		if err := tt.Click("在检查器查看"); err != nil {
			t.Fatalf("%s 点状态行: %v", tc.name, err)
		}
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
		if !u.inspectorOpen || u.inspectorTab != inspectorTabRun {
			t.Fatalf("%s 状态行应直达运行页签 inspector=%v tab=%d", tc.name, u.inspectorOpen, u.inspectorTab)
		}
		if _, ok := tt.AccessByRole(ui.RoleDialog, "详情"); ok {
			t.Fatalf("%s 详情弹窗应已退役,不应存在", tc.name)
		}
		texts := strings.Join(tt.Texts(), "\n")
		// 设计稿行式:四格短值/活动条/契约行/分段段头;
		// 一级详情单栏子任务段折叠行,子会话入口在展开后。
		// 计划在对话区任务浮卡,最近工具/运行记录已移除。
		// 状态只报一处(UI v2 批2):执行条降为入口+计数,
		// 不重复「后台运行中」/已用时/当前活动(状态条主报)。
		if strings.Contains(texts, "后台运行中") ||
			!strings.Contains(texts, "在检查器查看 ›") {
			t.Fatalf("%s 执行条应收为入口: %q", tc.name, texts)
		}
		want := []string{
			"执行中", "思考 33%", "第 1 轮/共 1 轮",
			"正在：抓取并分析 README",
			"任务契约", "分析并生成技能", "抓取并分析 README",
			"子任务任务图 · 1",
			"子任务 · 1", "仓库结构", "停止本轮",
		}
		if tc.w >= 1240 {
			// 入流抽屉时浮卡收缩条计数可见;覆盖抽屉打开
			// 时浮卡隐藏不盖抽屉(UI v2 批2)。
			want = append(want, "0/2")
		} else if _, ok := tt.Find("任务回顾浮卡"); ok {
			t.Fatalf("%s 覆盖抽屉打开时浮卡应隐藏: %q", tc.name, texts)
		}
		for _, want := range want {
			if !strings.Contains(texts, want) {
				t.Fatalf("%s 详情应显示 %q,实际: %q", tc.name, want, texts)
			}
		}
		if strings.Contains(texts, "监听") {
			t.Fatalf("%s 详情不应残留监听文案: %q", tc.name, texts)
		}
		for _, banned := range []string{"最近工具", "运行记录", "返回运行", "打开轮次详情"} {
			if strings.Contains(texts, banned) {
				t.Fatalf("%s 详情不应再有 %q: %q", tc.name, banned, texts)
			}
		}
		// 单栏上下堆叠:子任务任务图段在契约之下。
		brief, okB := tt.Find("展开任务契约")
		tools, okT := tt.Find("子任务任务图 · 1")
		if !okB || !okT {
			t.Fatalf("%s 应能定位契约/任务图标题 okB=%v okT=%v", tc.name, okB, okT)
		}
		if tools.Y <= brief.Y {
			t.Fatalf("%s 详情应单栏堆叠: brief=%+v graph=%+v", tc.name, brief, tools)
		}
		uiShot(t, tt, tc.name)
		// 关闭检查器:详情随抽屉收起,无下钻层要先退。
		if err := tt.Click("关闭检查器"); err != nil {
			t.Fatalf("%s 关闭检查器: %v", tc.name, err)
		}
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
		if u.inspectorOpen {
			t.Fatalf("%s 关闭后检查器应收起", tc.name)
		}
		if texts := strings.Join(tt.Texts(), "\n"); strings.Contains(texts, "检查器抽屉") {
			t.Fatalf("%s 关闭后详情不应在画面: %q", tc.name, texts)
		}
	}

	// 查看子会话:详情内展开子任务段开任务弹窗,详情保留在
	// 弹窗下,关弹窗回详情,不弹窗套面板。
	tt := hostui.NewTester(u.Root(), 1280, 860)
	tt.Frame()
	openDetailViaInspector(t, tt)
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	tt.Scroll(1100, 450, 0, 800)
	tt.Frame()
	if err := tt.Click("展开子任务"); err != nil {
		t.Fatal(err)
	}
	tt.Scroll(1100, 450, 0, 500)
	tt.Frame()
	if err := tt.Click("查看子会话"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if !u.taskModalUp || !u.inspectorOpen {
		t.Fatalf("查看子会话应开任务弹窗且保留详情,taskModalUp=%v inspector=%v", u.taskModalUp, u.inspectorOpen)
	}
	if err := tt.Click("关闭任务详情"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if u.taskModalUp || !u.inspectorOpen {
		t.Fatalf("关弹窗应回详情,taskModalUp=%v inspector=%v", u.taskModalUp, u.inspectorOpen)
	}
	if err := tt.Click("关闭检查器"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	// 完成后详情转汇报摘要:经检查器重开(批1 对话区无汇报卡)。
	m := a.Sessions[0].Messages[1]
	m.Streaming = false
	m.Elapsed = 4 * time.Minute
	m.Report = &app.ExecReport{
		Conclusion: "技能已生成", Changes: []string{"新增 mygo-tailwind 技能"},
		Unfinished: []string{"真机验"},
	}
	tt = hostui.NewTester(u.Root(), 1280, 860)
	tt.Frame()
	openDetailViaInspector(t, tt)
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"已完成", "技能已生成", "新增 mygo-tailwind 技能", "真机验", "子任务 · 1"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("完成详情应显示 %q,实际: %q", want, texts)
		}
	}
	if strings.Contains(texts, "停止本轮") {
		t.Fatalf("完成后不应有停止本轮: %q", texts)
	}
	uiShot(t, tt, "bg-exec-report.png")
}

// 一级详情实时刷新:执行中打开后排定时帧拾取新工具/活动
// (长工具无流式事件也不冻),跟随最新轮,切旧轮不打断,
// 关检查器停链。
func TestBgExecDialogLiveRefresh(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	sess := &app.Session{
		ID: 1, BotID: 1, Title: "实时", Kind: app.SessionKindMain,
		ExecMode: app.ExecModeRobot, Updated: now,
		Messages: []*app.Message{
			{ID: 2, Role: app.RoleUser, Text: "做 PPT", At: now},
			{ID: 3, Role: app.RoleAssistant, At: now.Add(-time.Minute),
				Streaming: true, ExecMode: app.ExecModeRobot,
				Ack: "收到，后台推进。",
				Tools: []*app.ToolCall{
					{ID: "t1", Name: "run_shell", State: app.ToolRunning},
				}},
		},
	}
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "研究员", Workspace: t.TempDir()}},
		ActiveID: 1, Sessions: []*app.Session{sess},
	}
	u := New(a)
	tt := hostui.NewTester(u.Root(), 1280, 860)
	tt.Frame()
	openDetailViaInspector(t, tt)
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if !u.inspectorOpen || !u.bgFollow {
		t.Fatalf("打开最新轮应跟随 inspector=%v follow=%v", u.inspectorOpen, u.bgFollow)
	}
	if u.bgTickAt.IsZero() {
		t.Fatal("执行中打开详情应排实时刷新定时帧")
	}
	// 过程默认折叠(400 宽),展开后时间线实时拾取新工具。
	if err := tt.Click("展开过程"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	firstTick := u.bgTickAt
	// 长工具期间新工具落账:定时帧到点拾取,不靠手动帧。
	sess.Messages[1].Tools = append(sess.Messages[1].Tools,
		&app.ToolCall{ID: "t2", Name: "read_file", State: app.ToolDone})
	tt.Advance(2 * time.Second)
	tt.Frame()
	if !u.bgTickAt.After(firstTick) {
		t.Fatalf("定时帧应续链 tick %v -> %v", firstTick, u.bgTickAt)
	}
	if texts := strings.Join(tt.Texts(), "\n"); !strings.Contains(texts, "read_file") {
		t.Fatalf("详情应实时显示新工具: %q", texts)
	}
	// 跟随:新轮次开始自动跟过去。
	sess.Messages[1].Streaming = false
	sess.Messages = append(sess.Messages,
		&app.Message{ID: 4, Role: app.RoleUser, Text: "继续", At: now},
		&app.Message{ID: 5, Role: app.RoleAssistant, At: now,
			Streaming: true, ExecMode: app.ExecModeRobot, Ack: "收到。"})
	tt.Frame()
	if u.bgTurn != 5 {
		t.Fatalf("跟随应切到新轮 5,实际 %d", u.bgTurn)
	}
	// 手动切回旧轮停跟随:再来新轮不打断。
	if err := tt.Click("上一轮"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if u.bgTurn != 3 || u.bgFollow {
		t.Fatalf("切旧轮应停跟随 turn=%d follow=%v", u.bgTurn, u.bgFollow)
	}
	sess.Messages = append(sess.Messages,
		&app.Message{ID: 6, Role: app.RoleAssistant, At: now,
			Streaming: true, ExecMode: app.ExecModeRobot, Ack: "收到。"})
	tt.Frame()
	if u.bgTurn != 3 {
		t.Fatalf("停跟随后不应被新轮抢走,实际 %d", u.bgTurn)
	}
	// 关检查器停链。
	if err := tt.Click("关闭检查器"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if u.inspectorOpen || !u.bgTickAt.IsZero() {
		t.Fatalf("关闭应停实时链 inspector=%v tick=%v", u.inspectorOpen, u.bgTickAt)
	}
}
