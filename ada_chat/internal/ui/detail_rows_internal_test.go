package ui

// 详情/看板设计稿行式守卫:结构化行折算(任务图/契约/成本
// 拆分/折叠摘要)+详情弹窗渲染(四格短值/活动条/状态条封顶
// 12/工具展开全部/任务图预期展开/窄窗折叠行)。

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"ada_chat/internal/app"
	"ada_chat/internal/hostui"
)

func TestTaskNodeSnapsAndSummary(t *testing.T) {
	nodes := taskNodeSnaps([]app.TaskNode{
		{ID: "T1", Label: "后端分析", State: "done", Declared: true,
			TurnSeq: 2, BriefRefs: []string{"D1", "A1", "A2"},
			Expected: "后端工作清单"},
		{ID: "T2", Label: "前端分析", State: "running", Declared: true,
			TurnSeq: 2, DependsOn: []string{"T1"}},
		{ID: "U1", Label: "散活", State: "done", TurnSeq: 1},
	})
	if nodes[0].Meta != "已完成 · 第2轮" || nodes[0].Tone != rowToneSuccess ||
		nodes[0].Refs != "D1,A1,A2" {
		t.Fatalf("完成节点行: %+v", nodes[0])
	}
	if strings.Join(nodes[0].Detail, "|") != "契约 D1,A1,A2|预期：后端工作清单" {
		t.Fatalf("完成节点展开明细: %v", nodes[0].Detail)
	}
	if nodes[1].Meta != "运行中 · 第2轮" || nodes[1].Tone != rowTonePrimary ||
		strings.Join(nodes[1].Detail, "|") != "依赖 T1" {
		t.Fatalf("运行节点行: %+v", nodes[1])
	}
	if got := strings.Join(nodes[2].Detail, "|"); got != "未声明 taskId" {
		t.Fatalf("未声明节点明细: %q", got)
	}
	if got := taskGraphSummary(nodes[:1]); got != "T1 已完成" {
		t.Fatalf("单节点摘要: %q", got)
	}
	done := taskNodeSnaps([]app.TaskNode{
		{ID: "T1", State: "done"}, {ID: "T3", State: "done"},
	})
	if got := taskGraphSummary(done); got != "T1–T3 已完成" {
		t.Fatalf("全完成摘要: %q", got)
	}
	if got := taskGraphSummary(nodes); got != "已完成 2/3 · 运行中 1" {
		t.Fatalf("混合摘要: %q", got)
	}
}

func TestFoldSummariesAndCostSplit(t *testing.T) {
	tools := []*app.ToolCall{
		{Name: "run_shell"}, {Name: "run_shell"},
		{Name: "run_shell", State: app.ToolFailed},
	}
	if got := toolsFoldSummary(tools, 1); got != "run_shell ×3 · 失败 1" {
		t.Fatalf("工具折叠摘要: %q", got)
	}
	if got := toolsFoldSummary(nil, 0); got != "尚未调用工具" {
		t.Fatalf("无工具摘要: %q", got)
	}
	main, note := costSplitOf(
		"输入 660000 · 输出 1100 token · 缓存命中 66%（读 435600）" +
			" · 未配模型单价，不估费用（供应商→模型编辑可填单价）")
	if !strings.HasPrefix(main, "输入 660000") ||
		note != "未配单价，不估费用" {
		t.Fatalf("成本拆分: %q / %q", main, note)
	}
	main, note = costSplitOf("输入 10 · 输出 2 token · 费用约 $0.0012（按配置单价估算）")
	if main != "输入 10 · 输出 2 token" ||
		note != "费用约 $0.0012（按配置单价估算）" {
		t.Fatalf("费用拆分: %q / %q", main, note)
	}
	rows := briefRowSnaps(&app.TaskBrief{
		Goal:         "做年终总结",
		Deliverables: []app.BriefItem{{ID: "D1", Text: "docx 一份"}},
		Acceptance: []app.BriefItem{
			{ID: "A1", Text: "旧口径", SupersededBy: "A2"}},
		Decisions: []string{"模板选哪年"},
	})
	if len(rows) != 4 || rows[0].Kind != "目标" ||
		rows[1].ID != "D1" || rows[2].Note == "" ||
		rows[3].Kind != "需拍板" {
		t.Fatalf("契约行折算: %+v", rows)
	}
}

// TestBgExecDetailDesignRows 按设计稿同轮数据构造执行中详情:
// 16 轮封顶状态条、四格短值、活动条、右栏分段、窄窗折叠行。
func TestBgExecDetailDesignRows(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	sub := func(id, taskID, desc string) *app.ToolCall {
		return &app.ToolCall{
			ID: id, Name: "subagent", State: app.ToolDone,
			Args: `{"description":"` + desc + `","taskId":"` + taskID +
				`","briefRefs":["D1","A1"],"expectedOutput":"` + desc + `清单"}`,
			Details: `{"subagent":{"childSessionId":"c-` + taskID +
				`","description":"` + desc + `","status":"done",` +
				`"steps":10,"toolCalls":20}}`,
		}
	}
	current := &app.Message{
		ID: 32, Role: app.RoleAssistant, At: now.Add(-30 * time.Second),
		Streaming: true, ExecMode: app.ExecModeRobot,
		Ack: "这一轮以模板为格式，把项目分析整理成总结。",
		Usage: &app.Usage{Model: "m", InputTokens: 660000,
			OutputTokens: 1100, CacheRead: 435600},
		Tools: []*app.ToolCall{
			{ID: "s1", Name: "run_shell", State: app.ToolDone,
				Args: `{"command":"x","title":"检查模板可用性"}`},
			{ID: "s2", Name: "run_shell", State: app.ToolFailed,
				Args: `{"command":"x","title":"导出段落结构"}`},
			{ID: "s3", Name: "run_shell", State: app.ToolDone,
				Args: `{"command":"x","title":"读取剩余段落"}`},
			{ID: "s4", Name: "run_shell", State: app.ToolDone,
				Args: `{"command":"x","title":"核对样式"}`},
		},
	}
	// 子任务在第 2 轮声明(任务图会话合并,meta 带第2轮)。
	turn2 := &app.Message{
		ID: 4, Role: app.RoleAssistant, At: now, ExecMode: app.ExecModeRobot,
		Report: &app.ExecReport{Conclusion: "已派子任务。"},
		Tools: []*app.ToolCall{
			sub("a1", "T1", "后端今年工作分析"),
			sub("a2", "T2", "前端今年工作分析"),
			sub("a3", "T3", "配套平台与项目文档盘点"),
		},
	}
	var msgs []*app.Message
	for i := 1; i <= 16; i++ {
		msgs = append(msgs, &app.Message{
			ID: i*2 - 1, Role: app.RoleUser, Text: "做事", At: now,
		})
		switch i {
		case 2:
			msgs = append(msgs, turn2)
		case 16:
			msgs = append(msgs, current)
		default:
			msgs = append(msgs, &app.Message{
				ID: i * 2, Role: app.RoleAssistant, At: now,
				ExecMode: app.ExecModeRobot,
				Report:   &app.ExecReport{Conclusion: "完成。"},
			})
		}
	}
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "研究员", Workspace: t.TempDir(), Icon: "bot"}},
		ActiveID: 1,
		Sessions: []*app.Session{{
			ID: 1, BotID: 1, Title: "你好", Kind: app.SessionKindMain,
			ExecMode: app.ExecModeRobot, Updated: now, Messages: msgs,
			Todo: &app.Todo{Title: "按 2025 模板生成 2026 年终总结 docx",
				Steps: []app.TodoStep{
					{ID: "y1", Content: "读取 2025 年终总结 docx 模板，提取章节结构与样式",
						Status: "in_progress"},
					{ID: "y2", Content: "基于已完成的 2026 各项目分析，按模板版式撰写",
						Status: "pending"},
					{ID: "y3", Content: "回读生成的 docx 校验章节与格式，报告字数",
						Status: "pending"},
				}},
		}},
	}
	a.Prefs.Onboarded = true
	u := New(a)
	u.openTurnDetail(a.Sessions[0], current)
	tt := hostui.NewTester(u.Root(), 1280, 900)
	tt.Frame()
	dialogFrame(tt)
	snap := u.bgExecRetained.snap()
	if len(snap.StripTurns) != 12 || snap.TurnTotal != 16 {
		t.Fatalf("状态条应封顶 12: strip=%d total=%d",
			len(snap.StripTurns), snap.TurnTotal)
	}
	if snap.MetaCells[0].Value != "执行中" || !snap.MetaCells[0].HasDot ||
		snap.MetaCells[2].Value != "4 · 失败 1" {
		t.Fatalf("四格短值: %+v", snap.MetaCells)
	}
	for _, want := range []string{
		"第 16 轮/共 16 轮", "…共 16 轮",
		"状态", "执行中", "工具", "4 · 失败 1", "产出", "0 个文件",
		"正在：读取 2025 年终总结 docx 模板，提取章节结构与样式",
		"计划 0/3", "y1", "进行中",
		"最近工具 · 共 4", "本轮成本", "子任务任务图 · 3",
	} {
		if !tt.HasText(want) {
			t.Fatalf("详情应显示 %q: %v", want, tt.Texts())
		}
	}
	// 下钻单栏:计划/工具/成本/任务图折叠行逐段展开。
	expandFold := func(label string) {
		t.Helper()
		// 浮卡比旧停靠列矮:折叠行在卡内可见时不滚动
		// (滚过头会被下钻滚动区裁掉),低于卡底才滚入。
		if r, ok := tt.Find(label); ok && r.Y > 560 {
			tt.Scroll(1100, 450, 0, r.Y-400)
			tt.Frame()
		}
		if err := tt.Click(label); err != nil {
			t.Fatalf("展开 %q: %v", label, err)
		}
		tt.Frame()
	}
	expandFold("展开计划 0/3")
	for _, want := range []string{"y2", "待处理", "y3"} {
		if !tt.HasText(want) {
			t.Fatalf("计划展开应显示 %q: %v", want, tt.Texts())
		}
	}
	expandFold("展开最近工具")
	// 工具默认最近 3 行:最早一条摘要只在全量过程时间线出现
	// 1 处(参数独立节点),展开全部后共 2 处。
	countNode := func(text string) int {
		n := 0
		for _, s := range tt.Texts() {
			if s == text {
				n++
			}
		}
		return n
	}
	if countNode("检查模板可用性") != 1 {
		t.Fatal("工具默认应只显最近 3 行(摘要仅时间线 1 处)")
	}
	if err := tt.Click("最近工具展开全部 ›"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if countNode("检查模板可用性") != 2 {
		t.Fatal("展开全部后应显全部工具行(时间线+工具段)")
	}
	expandFold("展开本轮成本")
	for _, want := range []string{
		"输入 660k · 输出 1.1k · 缓存命中 66%", "未配单价，不估费用",
	} {
		if !tt.HasText(want) {
			t.Fatalf("成本展开应显示 %q: %v", want, tt.Texts())
		}
	}
	expandFold("展开子任务任务图")
	for _, want := range []string{"T1", "后端今年工作分析", "已完成 · 第2轮"} {
		if !tt.HasText(want) {
			t.Fatalf("任务图展开应显示 %q: %v", want, tt.Texts())
		}
	}
	// 任务图预期默认折叠,段内展开后可见。
	if tt.HasText("预期：后端今年工作分析清单") {
		t.Fatal("任务图预期应默认折叠")
	}
	tt.Scroll(1100, 450, 0, 300)
	tt.Frame()
	if err := tt.Click("子任务任务图展开 ›"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("预期：后端今年工作分析清单") ||
		!tt.HasText("契约 D1,A1") {
		t.Fatalf("展开后应显预期/契约: %v", tt.Texts())
	}
	shotInternal(t, tt, "bg-exec-design-wide.png")
	// 窄窗单栏折叠行:段名+摘要,不挤叠;点开计划行内展开。
	tt.Resize(700, 900)
	tt.Frame()
	dialogFrame(tt)
	for _, want := range []string{
		"执行中", "4 · 失败 1",
		"正在：读取 2025 年终总结 docx 模板，提取章节结构与样式",
		"计划 0/3", "run_shell ×4 · 失败 1",
		"输入 660k · 输出 1.1k · 缓存 66%", "T1–T3 已完成",
	} {
		if !tt.HasText(want) {
			t.Fatalf("窄窗详情应显示 %q: %v", want, tt.Texts())
		}
	}
	// 计划折叠展开态跨宽窄保留(宽窗段已展开),步骤行可见。
	if !tt.HasText("基于已完成的 2026 各项目分析，按模板版式撰写") {
		t.Fatalf("窄窗计划展开应显步骤行: %v", tt.Texts())
	}
	shotInternal(t, tt, "bg-exec-design-narrow.png")
}

// TestBotBoardDesignRows 按设计稿看板数据构造:完成单行行式
// 带契约引用(窄窗隐藏)、任务图一行式 meta 带契约、预期展开、
// 子代理紧凑行指标同行+结论首句。
func TestBotBoardDesignRows(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	sub := func(id, taskID, desc string, steps, tools int) *app.ToolCall {
		return &app.ToolCall{
			ID: id, Name: "subagent", State: app.ToolDone,
			Args: `{"description":"` + desc + `","taskId":"` + taskID +
				`","briefRefs":["D1","A1","A2"],"expectedOutput":"` + desc + `清单"}`,
			Details: `{"subagent":{"childSessionId":"c-` + taskID +
				`","description":"` + desc + `","status":"done","steps":` +
				strconv.Itoa(steps) + `,"toolCalls":` + strconv.Itoa(tools) +
				`,"stageConclusion":"` + desc + `已盘点完毕。细节见记录。"}}`,
		}
	}
	a := &app.App{
		Bots: []*app.Bot{{ID: 1, Name: "研究员", Workspace: t.TempDir(), Icon: "bot"}},
		Sessions: []*app.Session{{
			ID: 1, BotID: 1, Title: "你好", Kind: app.SessionKindMain,
			ExecMode: app.ExecModeRobot, Updated: now,
			Todo: &app.Todo{Steps: []app.TodoStep{
				{ID: "y1", Content: "读取 2025 年终总结 docx 模板，提取章节结构、标题/正文样式与字体",
					Status: "completed", BriefRefs: []string{"D1", "A1"},
					Evidence: "模板段落已导出"},
				{ID: "y2", Content: "基于已完成的 2026 各项目分析，按模板版式撰写并生成 docx",
					Status: "completed", BriefRefs: []string{"D1", "A1"}},
				{ID: "y3", Content: "回读生成的 docx 校验章节与格式，报告字数",
					Status: "completed", BriefRefs: []string{"D2", "A2", "A3"}},
			}},
			Messages: []*app.Message{
				{ID: 2, Role: app.RoleUser, Text: "做总结", At: now},
				{ID: 3, Role: app.RoleAssistant, At: now,
					ExecMode: app.ExecModeRobot,
					Report:   &app.ExecReport{Conclusion: "完成。"}},
				{ID: 4, Role: app.RoleAssistant, At: now,
					ExecMode: app.ExecModeRobot,
					Tools: []*app.ToolCall{
						sub("a1", "T1", "后端今年工作分析", 47, 100),
						sub("a2", "T2", "前端今年工作分析", 31, 57),
						sub("a3", "T3", "配套平台与项目文档盘点", 43, 130),
					}},
			},
			Usage: &app.Usage{InputTokens: 2021000, OutputTokens: 5700,
				ContextUsed: 44000, ContextWindow: 200000},
		}},
	}
	a.Prefs.Onboarded = true
	u := New(a)
	u.openBotBoard(1)
	tt := hostui.NewTester(u.Root(), 1280, 900)
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	for _, want := range []string{
		"看板 · 研究员", "你好", "完成 3",
		"y1", "契约 D1·A1", "契约 D2·A2·A3", "证据 ›",
		"子任务任务图 · 3", "预期/证据展开 ›",
		"T1", "后端今年工作分析", "已完成 · 第2轮 · D1,A1,A2",
		"子代理 · 3", "43 步 · 130 工具",
		"配套平台与项目文档盘点已盘点完毕。", "子会话 ›",
	} {
		if !tt.HasText(want) {
			t.Fatalf("看板应显示 %q: %v", want, tt.Texts())
		}
	}
	// 任务图预期默认折叠,段头展开后可见。
	if tt.HasText("预期：后端今年工作分析清单") {
		t.Fatal("任务图预期应默认折叠")
	}
	if err := tt.Click("子任务任务图 · 3预期/证据展开 ›"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("预期：后端今年工作分析清单") {
		t.Fatalf("展开后应显预期: %v", tt.Texts())
	}
	shotInternal(t, tt, "bot-board-design-wide.png")
	// 窄窗:契约引用隐藏,行式不挤叠,任务图 meta 仍带契约。
	tt.Resize(760, 900)
	tt.Frame()
	if tt.HasText("契约 D1·A1") {
		t.Fatal("窄窗应隐藏步骤契约引用")
	}
	for _, want := range []string{
		"完成 3", "证据 ›", "子任务任务图 · 3",
		"已完成 · 第2轮 · D1,A1,A2", "子代理 · 3", "子会话 ›",
	} {
		if !tt.HasText(want) {
			t.Fatalf("窄窗看板应显示 %q: %v", want, tt.Texts())
		}
	}
	shotInternal(t, tt, "bot-board-design-narrow.png")
}
