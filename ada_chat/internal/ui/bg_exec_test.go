package ui

import (
	"strings"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
)

// 轮次详情一级呈现(检查器移除批归单层弹窗):状态行直达
// 本轮轮次详情弹窗;plan 浮卡/工具流水/子任务/停止;完成
// 后转汇报摘要;查看子会话开任务弹窗并关详情,深度 ≤1。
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
		// 状态行点击直达本轮轮次详情弹窗。
		if err := tt.Click("查看轮次详情"); err != nil {
			t.Fatalf("%s 点状态行: %v", tc.name, err)
		}
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
		if !u.turnDetailUp {
			t.Fatalf("%s 状态行应直达轮次详情弹窗", tc.name)
		}
		texts := strings.Join(tt.Texts(), "\n")
		// 设计稿行式:四格短值/活动条/契约行/分段段头;
		// 一级详情单栏子任务段折叠行,子会话入口在展开后。
		// 计划在对话区任务浮卡,最近工具/运行记录已移除。
		// 状态只报一处(UI v2 批2):执行条降为入口+计数,
		// 不重复「后台运行中」/已用时/当前活动(状态条主报)。
		if strings.Contains(texts, "后台运行中") ||
			!strings.Contains(texts, "查看轮次详情 ›") {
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
			// 宽窗浮卡收缩条计数可见(弹窗模态在其上)。
			want = append(want, "0/2")
		}
		// 窄窗轮次详情全屏模态盖住浮卡,浮卡在树里但被
		// 遮罩挡住不可点,不再断言隐藏(检查器抽屉已删)。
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
		// 关闭轮次详情弹窗。
		if err := tt.Click("关闭轮次详情"); err != nil {
			t.Fatalf("%s 关闭轮次详情: %v", tc.name, err)
		}
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
		if u.turnDetailUp {
			t.Fatalf("%s 关闭后轮次详情应收起", tc.name)
		}
		if texts := strings.Join(tt.Texts(), "\n"); strings.Contains(texts, "选择轮次") {
			t.Fatalf("%s 关闭后详情不应在画面: %q", tc.name, texts)
		}
	}

	// 查看子会话:详情内展开子任务段开任务弹窗,详情弹窗
	// 关闭互斥,不弹窗套弹窗。
	tt := hostui.NewTester(u.Root(), 1280, 860)
	tt.Frame()
	openTurnDetailPanel(t, tt)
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
	if !u.taskModalUp || u.turnDetailUp {
		t.Fatalf("查看子会话应开任务弹窗且关详情,taskModalUp=%v detail=%v", u.taskModalUp, u.turnDetailUp)
	}
	if err := tt.Click("关闭任务详情"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if u.taskModalUp {
		t.Fatalf("任务弹窗应已关闭,taskModalUp=%v", u.taskModalUp)
	}

	// 完成后详情转汇报摘要:经菜单重开轮次详情。
	m := a.Sessions[0].Messages[1]
	m.Streaming = false
	m.Elapsed = 4 * time.Minute
	m.Report = &app.ExecReport{
		Conclusion: "技能已生成", Changes: []string{"新增 mygo-tailwind 技能"},
		Unfinished: []string{"真机验"},
	}
	tt = hostui.NewTester(u.Root(), 1280, 860)
	tt.Frame()
	openTurnDetailPanel(t, tt)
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
// 关弹窗停链。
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
	openTurnDetailPanel(t, tt)
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if !u.turnDetailUp || !u.bgFollow {
		t.Fatalf("打开最新轮应跟随 detail=%v follow=%v", u.turnDetailUp, u.bgFollow)
	}
	if u.liveTickAt.IsZero() {
		t.Fatal("执行中打开详情应排全局 tick")
	}
	// 过程默认折叠(400 宽),展开后时间线实时拾取新工具。
	// 轮次详情弹窗宽档过程默认展开;窄档才有「展开过程」。
	if _, ok := tt.Find("展开过程"); ok {
		if err := tt.Click("展开过程"); err != nil {
			t.Fatal(err)
		}
	}
	tt.Frame()
	firstTick := u.liveTickAt
	// 长工具期间新工具落账:定时帧到点拾取,不靠手动帧。
	sess.Messages[1].Tools = append(sess.Messages[1].Tools,
		&app.ToolCall{ID: "t2", Name: "read_file", State: app.ToolDone})
	tt.Advance(2 * time.Second)
	tt.Frame()
	if !u.liveTickAt.After(firstTick) {
		t.Fatalf("全局 tick 应续链 tick %v -> %v", firstTick, u.liveTickAt)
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
	// 关弹窗:详情不再声明 tick(主轮仍执行中,状态条
	// 继续声明全局 tick 属预期,不在此断言停链)。
	if err := tt.Click("关闭轮次详情"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if u.turnDetailUp {
		t.Fatalf("关闭后详情应关 detail=%v", u.turnDetailUp)
	}
}
