package ui

// 轮次详情下钻守卫:步进器切换+状态条、元信息四格、
// 改动文件行(+N −N/新建/已不存在)、用量四格不截断、
// 窄窗单栏。纯折算另测 usageCellsOf/changeSnapsOf。

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ada_chat/internal/app"
	"ada_chat/internal/hostui"
)

func TestUsageCellsOf(t *testing.T) {
	msg := &app.Message{Usage: &app.Usage{
		Model: "deepseek-flash", InputTokens: 128400,
		OutputTokens: 3100, CacheRead: 79608,
	}}
	cells := usageCellsOf(nil, msg)
	want := []bgStatCell{
		{Label: "模型", Value: "deepseek-flash"},
		{Label: "输入", Value: "128.4k"},
		{Label: "输出", Value: "3.1k"},
		{Label: "缓存命中", Value: "62%"},
	}
	if fmt.Sprintf("%+v", cells) != fmt.Sprintf("%+v", want) {
		t.Fatalf("用量四格: %+v want %+v", cells, want)
	}
	// 旧轮次退回 Models 解析,多模型名全列不截断、数字求和。
	r := &app.ExecReport{Models: []string{
		"model-a-very-long-name：输入 1000 · 输出 200 · 缓存读 500",
		"model-b：输入 1000 · 输出 300 · 缓存读 500",
	}}
	cells = usageCellsOf(r, &app.Message{})
	if cells[0].Value != "model-a-very-long-name · model-b" ||
		cells[1].Value != "2k" || cells[2].Value != "500" ||
		cells[3].Value != "50%" {
		t.Fatalf("多模型用量四格: %+v", cells)
	}
	if usageCellsOf(&app.ExecReport{}, &app.Message{}) != nil {
		t.Fatal("无用量数据不应编造四格")
	}
}

func TestChangeSnapsOf(t *testing.T) {
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "摘要.md"),
		[]byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	content := strings.Repeat("行\n", 86)
	msg := &app.Message{Tools: []*app.ToolCall{
		{ID: "t1", Name: "create_file", State: app.ToolDone,
			Args: fmt.Sprintf(`{"path":"摘要.md","content":%q}`, content)},
		{ID: "t2", Name: "edit_file", State: app.ToolDone,
			Args: `{"path":"main.go","old":"a\nb","new":"a\nc\nd"}`},
		{ID: "t3", Name: "write_file", State: app.ToolFailed,
			Args: `{"path":"摘要.md","content":"不应计入"}`},
	}}
	r := &app.ExecReport{Changes: []string{"摘要.md", "main.go", "gone.md"}}
	changes := changeSnapsOf(msg, r, ws, "")
	if len(changes) != 3 {
		t.Fatalf("改动行应 3: %+v", changes)
	}
	if !changes[0].DiffKnown || changes[0].Added != 86 ||
		changes[0].Removed != 0 || !changes[0].IsNew ||
		!changes[0].File.Exists {
		t.Fatalf("新建文件行: %+v", changes[0])
	}
	if changes[1].Added != 2 || changes[1].Removed != 1 ||
		changes[1].IsNew {
		t.Fatalf("编辑文件行: %+v", changes[1])
	}
	if changes[2].DiffKnown || changes[2].File.Exists {
		t.Fatalf("无工具记录/已删文件不编数字: %+v", changes[2])
	}
}

func TestBgExecDetailStepperAndCells(t *testing.T) {
	isolateStatePath(t)
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "工作会话摘要.md"),
		[]byte("# 摘要\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	content := strings.Repeat("行\n", 86)
	mkTurn := func(id int, conclusion string) *app.Message {
		return &app.Message{
			ID: id, Role: app.RoleAssistant, At: now,
			ExecMode: app.ExecModeRobot,
			Report:   &app.ExecReport{Conclusion: conclusion},
		}
	}
	turn8 := mkTurn(16, "已把本轮工作整理成工作会话摘要.md，含已完成事项。")
	turn8.Elapsed = 161 * time.Second
	turn8.ReasoningElapsed = 61 * time.Second
	turn8.Usage = &app.Usage{
		Model: "deepseek-flash", InputTokens: 128400,
		OutputTokens: 3100, CacheRead: 79608,
	}
	turn8.Report.Changes = []string{"工作会话摘要.md"}
	turn8.Report.Todos = []string{"确认摘要口径"}
	turn8.Tools = []*app.ToolCall{
		{ID: "t1", Name: "read_file", State: app.ToolDone,
			Args: `{"path":"notes/会话记录.md"}`, Took: time.Second},
		{ID: "t2", Name: "create_file", State: app.ToolDone,
			Args: fmt.Sprintf(`{"path":"工作会话摘要.md","content":%q}`, content)},
		{ID: "t3", Name: "run_shell", State: app.ToolFailed,
			Args: `{"command":"go test ./..."}`},
	}
	var msgs []*app.Message
	for i := 1; i <= 12; i++ {
		msgs = append(msgs, &app.Message{
			ID: i*2 - 1, Role: app.RoleUser, Text: "做事", At: now,
		})
		if i == 8 {
			msgs = append(msgs, turn8)
		} else {
			m := mkTurn(i*2, fmt.Sprintf("第 %d 轮结论。", i))
			if i == 4 {
				m.Failed = true
			}
			msgs = append(msgs, m)
		}
	}
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "研究员", Workspace: ws, Icon: "bot"}},
		ActiveID: 1,
		Sessions: []*app.Session{{
			ID: 1, BotID: 1, Title: "任务", Kind: app.SessionKindMain,
			ExecMode: app.ExecModeRobot, Updated: now, Messages: msgs,
		}},
	}
	a.Prefs.Onboarded = true
	u := New(a)
	u.openTurnDetail(a.Sessions[0], turn8)
	tt := hostui.NewTester(u.Root(), 1280, 900)
	tt.Frame()
	dialogFrame(tt)
	snap := u.bgExecRetained.snap()
	if snap.TurnIndex != 8 || snap.TurnTotal != 12 ||
		snap.PrevMsgID != 14 || snap.NextMsgID != 18 ||
		len(snap.StripTurns) != 12 {
		t.Fatalf("步进器口径: idx=%d total=%d prev=%d next=%d strip=%d",
			snap.TurnIndex, snap.TurnTotal, snap.PrevMsgID,
			snap.NextMsgID, len(snap.StripTurns))
	}
	for _, want := range []string{
		"第 8 轮/共 12 轮", "研究员 · 第 8 轮",
		"已完成", "2 分 41 秒 · 思考 38% · 工具 3 · 失败 1 · 产出 1 个文件",
		"结论", "工作会话摘要.md", "待办", "改动",
		"核对与风险", "契约与改动", "过程",
		"用量", "deepseek-flash", "输入 128.4k", "输出 3.1k",
		"缓存命中 62%",
	} {
		if !tt.HasText(want) {
			t.Fatalf("详情应显示 %q: %v", want, tt.Texts())
		}
	}
	// 改动折叠行展开见文件行增删与新建标注。
	if err := tt.Click("展开改动"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, want := range []string{"+86", "−0", "新建 · 右键定位"} {
		if !tt.HasText(want) {
			t.Fatalf("改动展开应显示 %q: %v", want, tt.Texts())
		}
	}
	shotInternal(t, tt, "bg-exec-detail-wide.png")
	// 步进下一轮/上一轮。
	if err := tt.Click("下一轮"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if u.bgTurn != 18 {
		t.Fatalf("下一轮应切到 msg 18,实际 %d", u.bgTurn)
	}
	if err := tt.Click("上一轮"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if u.bgTurn != 16 {
		t.Fatalf("上一轮应切回 msg 16,实际 %d", u.bgTurn)
	}
	// 下拉选轮。
	if err := tt.Click("选择轮次"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("第 4 轮 · 失败"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if u.bgTurn != 8 {
		t.Fatalf("下拉选轮应切到 msg 8,实际 %d", u.bgTurn)
	}
	// 窄窗单栏:状态行/用量不挤叠。
	u.openTurnDetail(a.Sessions[0], turn8)
	tt.Resize(700, 900)
	tt.Frame()
	dialogFrame(tt)
	for _, want := range []string{
		"第 8 轮/共 12 轮", "deepseek-flash", "128.4k", "62%",
		"工作会话摘要.md",
	} {
		if !tt.HasText(want) {
			t.Fatalf("窄窗详情应显示 %q: %v", want, tt.Texts())
		}
	}
	shotInternal(t, tt, "bg-exec-detail-narrow.png")
}

// TestProcessEventsOf 守住全量过程结构化事件折算:Parts 顺序、
// 注入压来源一行、正文 Markdown 全文、思考摘要+字数+展开态、
// 工具名/参数/状态;无 Parts 退工具清单,空消息无事件。
func TestProcessEventsOf(t *testing.T) {
	think := strings.Repeat("思考内容。", 30) + "尾巴标记"
	msg := &app.Message{
		Parts: []app.Part{
			{Kind: app.PartContext, Text: "工具索引",
				Detail: "【工具索引】\n以下工具按需加载。"},
			{Kind: app.PartText,
				Text: "先查**全部技能**，再复查。\n\n第二段正文。"},
			{Kind: app.PartTool, ToolID: "t1"},
			{Kind: app.PartReasoning, Text: think},
			{Kind: app.PartContext, Text: "预算"},
			{Kind: app.PartTool, ToolID: "t2"},
			{Kind: app.PartText, Text: "  "},
			{Kind: app.PartReasoning, Text: ""},
		},
		Tools: []*app.ToolCall{
			{ID: "t1", Name: "skill_list", State: app.ToolDone,
				Args: `{"title":"查找美化相关技能"}`},
			{ID: "t2", Name: "run_shell", State: app.ToolFailed,
				Args: `{"command":"go test ./..."}`},
		},
	}
	events := processEventsOf(msg, func(idx int) bool { return idx == 3 })
	wantKinds := []int{procKindInject, procKindText, procKindTool,
		procKindThink, procKindInject, procKindTool}
	if len(events) != len(wantKinds) {
		t.Fatalf("事件数: %+v", events)
	}
	for i, kind := range wantKinds {
		if events[i].Kind != kind || events[i].Idx != i {
			t.Fatalf("事件 %d 顺序/下标: %+v", i, events[i])
		}
	}
	if events[0].Text != "工具索引" || events[4].Text != "预算" {
		t.Fatalf("注入应压来源一行: %+v", events)
	}
	if !strings.Contains(events[1].Text, "**全部技能**") ||
		!strings.Contains(events[1].Text, "第二段正文。") {
		t.Fatalf("正文应保留 Markdown 全文: %q", events[1].Text)
	}
	th := events[3]
	if th.Runes != len([]rune(think)) || !th.Open ||
		strings.Contains(th.Summary, "尾巴标记") ||
		!strings.HasSuffix(th.Summary, "…") || th.Text != think {
		t.Fatalf("思考摘要/字数/展开态: %+v", th)
	}
	if events[2].Name != "skill_list" ||
		!strings.Contains(events[2].Param, "查找美化相关技能") ||
		events[2].State != int(app.ToolDone) ||
		events[5].State != int(app.ToolFailed) {
		t.Fatalf("工具事件: %+v / %+v", events[2], events[5])
	}
	// 无 Parts 退工具清单;空来源注入标用户上下文;空消息无事件。
	fallback := processEventsOf(&app.Message{Tools: msg.Tools}, nil)
	if len(fallback) != 2 || fallback[0].Kind != procKindTool {
		t.Fatalf("无 Parts 应退工具清单: %+v", fallback)
	}
	anon := processEventsOf(&app.Message{Parts: []app.Part{
		{Kind: app.PartContext, Detail: "补充"},
	}}, nil)
	if len(anon) != 1 || anon[0].Text != "用户上下文" {
		t.Fatalf("空来源注入: %+v", anon)
	}
	if got := processEventsOf(&app.Message{}, nil); len(got) != 0 {
		t.Fatalf("空消息不应编造事件: %+v", got)
	}
}

// TestBgExecProcessTimeline 守住详情全量过程时间线:段头步数+
// 筛选 chips、类型标签、注入一行、正文 Markdown、思考默认
// 折叠摘要+字数点开全文、工具一行状态右对齐、筛选只隐行、
// 窄窗单列 chips 保留。
func TestBgExecProcessTimeline(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	think := strings.Repeat("思考内容。", 30) + "尾巴标记"
	turn := &app.Message{
		ID: 3, Role: app.RoleAssistant, At: now,
		ExecMode: app.ExecModeRobot, Elapsed: 37 * time.Second,
		Report: &app.ExecReport{Conclusion: "已查完。"},
		Parts: []app.Part{
			{Kind: app.PartContext, Text: "工具索引",
				Detail: "【工具索引】\n以下工具按需加载。"},
			{Kind: app.PartText,
				Text: "先查**全部技能**，再按关键词复查。\n\n第二段正文。"},
			{Kind: app.PartTool, ToolID: "t1"},
			{Kind: app.PartReasoning, Text: think},
			{Kind: app.PartContext, Text: "预算"},
			{Kind: app.PartTool, ToolID: "t2"},
		},
		Tools: []*app.ToolCall{
			{ID: "t1", Name: "skill_list", State: app.ToolDone,
				Args: `{"title":"查找美化相关技能"}`},
			{ID: "t2", Name: "run_shell", State: app.ToolFailed,
				Args: `{"command":"go test ./..."}`},
		},
	}
	plain := &app.Message{
		ID: 5, Role: app.RoleAssistant, At: now,
		ExecMode: app.ExecModeRobot,
		Report:   &app.ExecReport{Conclusion: "只有正文。"},
		Parts: []app.Part{
			{Kind: app.PartText, Text: "只有正文的一轮。"},
		},
	}
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "研究员", Workspace: t.TempDir(), Icon: "bot"}},
		ActiveID: 1,
		Sessions: []*app.Session{{
			ID: 1, BotID: 1, Title: "任务", Kind: app.SessionKindMain,
			ExecMode: app.ExecModeRobot, Updated: now,
			Messages: []*app.Message{
				{ID: 2, Role: app.RoleUser, Text: "查找技能", At: now},
				turn,
				{ID: 4, Role: app.RoleUser, Text: "继续", At: now},
				plain,
			},
		}},
	}
	a.Prefs.Onboarded = true
	u := New(a)
	u.openTurnDetail(a.Sessions[0], turn)
	tt := hostui.NewTester(u.Root(), 1280, 900)
	tt.Frame()
	dialogFrame(tt)
	// 过程折叠行(400 宽默认收起)展开见三段+全量时间线。
	// 轮次详情弹窗宽档过程默认展开;窄档才有「展开过程」。
	if _, ok := tt.Find("展开过程"); ok {
		if err := tt.Click("展开过程"); err != nil {
			t.Fatal(err)
		}
	}
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"全量过程", "6 步", "全部", "注入", "正文", "思考", "工具",
		"工具索引", "预算", "全部技能", "第二段正文。",
		"skill_list", "查找美化相关技能", "已完成", "失败",
		fmt.Sprintf("%d 字", len([]rune(think))), "展开 ›",
	} {
		if !strings.Contains(texts, want) {
			t.Fatalf("时间线应显示 %q: %q", want, texts)
		}
	}
	for _, banned := range []string{"尾巴标记", "正文：", "思考：", "上下文注入："} {
		if strings.Contains(texts, banned) {
			t.Fatalf("时间线不应出现 %q(思考未展开/旧拼串): %q",
				banned, texts)
		}
	}
	shotInternal(t, tt, "bg-exec-timeline-wide.png")
	// 展开思考看全文,再收起。
	if err := tt.Click("展开思考 4"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if texts = strings.Join(tt.Texts(), "\n"); !strings.Contains(texts, "尾巴标记") ||
		!strings.Contains(texts, "收起 ›") {
		t.Fatalf("展开思考应显全文: %q", texts)
	}
	shotInternal(t, tt, "bg-exec-timeline-think-open.png")
	if err := tt.Click("收起思考 4"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if strings.Contains(strings.Join(tt.Texts(), "\n"), "尾巴标记") {
		t.Fatal("收起思考应隐全文")
	}
	// 筛选工具:正文/注入/思考行隐去,步数不变;切回全部恢复。
	if err := tt.Click("全量过程筛选·工具"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if strings.Contains(texts, "全部技能") ||
		strings.Contains(texts, "工具索引") ||
		!strings.Contains(texts, "skill_list") ||
		!strings.Contains(texts, "6 步") {
		t.Fatalf("筛选工具后: %q", texts)
	}
	if err := tt.Click("全量过程筛选·全部"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "工具索引") {
		t.Fatal("切回全部应恢复注入行")
	}
	// 无该类记录时明示,不留空段。
	u.openTurnDetail(a.Sessions[0], plain)
	tt.Frame()
	dialogFrame(tt)
	// 轮次详情弹窗宽档过程默认展开;窄档才有「展开过程」。
	if _, ok := tt.Find("展开过程"); ok {
		if err := tt.Click("展开过程"); err != nil {
			t.Fatal(err)
		}
	}
	tt.Frame()
	if err := tt.Click("全量过程筛选·思考"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), "\n"),
		"本轮没有思考记录。") {
		t.Fatalf("筛选无记录应明示: %v", tt.Texts())
	}
	// 窄窗单列:时间线全宽在右栏段之前,chips 保留。
	u.openTurnDetail(a.Sessions[0], turn)
	tt.Resize(700, 900)
	tt.Frame()
	dialogFrame(tt)
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"全量过程", "6 步", "全部", "工具索引", "全部技能",
	} {
		if !strings.Contains(texts, want) {
			t.Fatalf("窄窗时间线应显示 %q: %q", want, texts)
		}
	}
	proc, okP := tt.Find("全量过程")
	if !okP || proc.W <= 0 {
		t.Fatalf("窄窗时间线应单列全宽 proc=%+v", proc)
	}
	if strings.Contains(texts, "最近工具") {
		t.Fatalf("最近工具段已移除不应再有: %q", texts)
	}
	shotInternal(t, tt, "bg-exec-timeline-narrow.png")
}
