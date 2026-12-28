package ui

import (
	"github.com/egoist/mygo/ui"
	"strings"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
)

// 详情弹窗:头部「详情」点开单层弹窗(批2 状态行有子代理时改开面板),plan/工具流水/子任务/停止/关闭;
// 完成后转汇报摘要;查看子会话先关弹窗再开抽屉,深度 ≤1。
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
		// 批2:本轮有子代理,状态行点击开子代理面板;详情弹窗
		// 走头部「详情」。
		if err := tt.Click("查看子代理"); err != nil {
			t.Fatalf("%s 点状态行: %v", tc.name, err)
		}
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
		if !u.subPanelOpen || u.bgUp {
			t.Fatalf("%s 状态行应开面板不开弹窗 panel=%v bg=%v", tc.name, u.subPanelOpen, u.bgUp)
		}
		u.subPanelOpen = false
		tt.Frame()
		if err := tt.Click("详情"); err != nil {
			t.Fatalf("%s 点头部详情: %v", tc.name, err)
		}
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
		texts := strings.Join(tt.Texts(), "\n")
		// 设计稿行式:四格短值/活动条/契约行/计划行/分段段头;
		// 窄窗工具与子任务段折叠行,子会话入口在展开后。
		want := []string{
			"详情", "执行中", "思考 33%", "正在：抓取并分析 README",
			"任务契约", "分析并生成技能", "计划 0/2", "抓取并分析 README",
			"最近工具 · 共 2", "read_file", "子任务任务图 · 1",
			"子任务 · 1", "仓库结构", "停止本轮", "关闭",
		}
		if tc.w >= 980 {
			want = append(want, "查看子会话", "子会话 ›", "契约 D1")
		}
		for _, want := range want {
			if !strings.Contains(texts, want) {
				t.Fatalf("%s 弹窗应显示 %q,实际: %q", tc.name, want, texts)
			}
		}
		if strings.Contains(texts, "监听") {
			t.Fatalf("%s 弹窗不应残留监听文案: %q", tc.name, texts)
		}
		// 高度固定为窗体 80%,不随内容多少伸缩。
		dlg, ok := tt.AccessByRole(ui.RoleDialog, "详情")
		if !ok {
			t.Fatalf("%s 应能定位弹窗", tc.name)
		}
		if want := float32(tc.h) * 0.8; dlg.Bounds.H < want-2 || dlg.Bounds.H > want+2 {
			t.Fatalf("%s 弹窗高应为窗体 80%%(%.0f),实际 %.0f", tc.name, want, dlg.Bounds.H)
		}
		// 左右布局:宽窗契约在左、工具流水在右;窄窗上下堆叠。
		brief, okB := tt.AccessByRole(ui.RoleText, "任务契约")
		// 窄窗工具段是折叠行按钮,标题不在 RoleText 上,用 Find。
		tools, okT := tt.Find("最近工具 · 共 2")
		if !okB || !okT {
			t.Fatalf("%s 应能定位契约/工具标题 okB=%v okT=%v", tc.name, okB, okT)
		}
		if tc.w >= 980 {
			if tools.X <= brief.Bounds.X+200 {
				t.Fatalf("%s 宽窗应左右两栏: brief=%+v tools=%+v", tc.name, brief.Bounds, tools)
			}
		} else if tools.Y <= brief.Bounds.Y {
			t.Fatalf("%s 窄窗应上下堆叠: brief=%+v tools=%+v", tc.name, brief.Bounds, tools)
		}
		uiShot(t, tt, tc.name)
		if err := tt.Click("关闭"); err != nil {
			t.Fatalf("%s 关弹窗: %v", tc.name, err)
		}
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
		if u.bgUp {
			t.Fatalf("%s 关闭后 bgUp 应为 false", tc.name)
		}
	}

	// 查看子会话:先关弹窗再开抽屉,不叠层。
	tt := hostui.NewTester(u.Root(), 1280, 860)
	tt.Frame()
	if err := tt.Click("详情"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("查看子会话"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if u.bgUp || !u.subagentUp {
		t.Fatalf("查看子会话应关弹窗开抽屉,bgUp=%v subagentUp=%v", u.bgUp, u.subagentUp)
	}
	u.subagentUp = false

	// 完成后弹窗转汇报摘要:头部「详情」重开(批1 对话区无汇报卡)。
	m := a.Sessions[0].Messages[1]
	m.Streaming = false
	m.Elapsed = 4 * time.Minute
	m.Report = &app.ExecReport{
		Conclusion: "技能已生成", Changes: []string{"新增 mygo-tailwind 技能"},
		Unfinished: []string{"真机验"},
	}
	tt = hostui.NewTester(u.Root(), 1280, 860)
	tt.Frame()
	if err := tt.Click("详情"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"详情", "已完成", "技能已生成", "新增 mygo-tailwind 技能", "真机验", "子任务 · 1"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("完成弹窗应显示 %q,实际: %q", want, texts)
		}
	}
	if strings.Contains(texts, "停止本轮") {
		t.Fatalf("完成后不应有停止本轮: %q", texts)
	}
	uiShot(t, tt, "bg-exec-report.png")
}

// 详情实时刷新:执行中打开后排定时帧拾取新工具/活动(长工具
// 无流式事件也不冻),跟随最新轮,手动切旧轮不打断,关闭停链。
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
	if err := tt.Click("详情"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if !u.bgUp || !u.bgFollow {
		t.Fatalf("打开最新轮应跟随 bgUp=%v follow=%v", u.bgUp, u.bgFollow)
	}
	if u.bgTickAt.IsZero() {
		t.Fatal("执行中打开详情应排实时刷新定时帧")
	}
	firstTick := u.bgTickAt
	// 长工具期间新工具落账:定时帧到点拾取,不靠手动帧。
	sess.Messages[1].Tools = append(sess.Messages[1].Tools,
		&app.ToolCall{ID: "t2", Name: "read_file", State: app.ToolDone})
	tt.Advance(2 * time.Second)
	tt.Frame()
	if !u.bgTickAt.After(firstTick) {
		t.Fatalf("定时帧应续链 tick %v -> %v", firstTick, u.bgTickAt)
	}
	if texts := strings.Join(tt.Texts(), "\n"); !strings.Contains(texts, "最近工具 · 共 2") {
		t.Fatalf("详情应实时显示新工具数: %q", texts)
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
	// 关闭停链。
	if err := tt.Click("关闭"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if u.bgUp || !u.bgTickAt.IsZero() {
		t.Fatalf("关闭应停实时链 bgUp=%v tick=%v", u.bgUp, u.bgTickAt)
	}
}
