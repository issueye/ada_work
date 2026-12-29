package ui

// 批1 对话极简化守卫:机器人对话区只用户气泡/先回复/结论+
// 待办/状态一行;契约核对/验证/用量/过程/回顾进头部「详情」
// 弹窗(任务徽标、轮次选择器);右轨已删;AGENT 不被误伤。
// 宽/窄截图经 ADA_CHAT_SHOT_DIR 落盘 chat-minimal-impl-*。

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
)

func TestChatMinimalRobotDialogueAndDetail(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "研究员", Workspace: t.TempDir(), Icon: "bot"}},
		ActiveID: 1,
		Sessions: []*app.Session{{
			ID: 1, BotID: 1, Title: "分析 pbgl 今年工作", Kind: app.SessionKindMain,
			ExecMode: app.ExecModeRobot, Updated: now,
			Todo: &app.Todo{Steps: []app.TodoStep{
				{Content: "后端统计", Status: "completed"},
				{Content: "前端统计", Status: "in_progress"},
			}},
			Messages: []*app.Message{
				{ID: 1, Role: app.RoleUser, Text: "先分析后端", At: now.Add(-20 * time.Minute)},
				{ID: 2, Role: app.RoleAssistant, At: now.Add(-19 * time.Minute),
					ExecMode: app.ExecModeRobot, Elapsed: 5 * time.Minute,
					Ack:   "收到。只读分析后端今年工作，后台推进。",
					Brief: &app.TaskBrief{Goal: "分析后端今年工作"},
					Parts: []app.Part{
						{Kind: app.PartReasoning, Text: "先看提交历史再看模块"},
						{Kind: app.PartTool, ToolID: "t1"},
						{Kind: app.PartText, Text: "后端结论正文"},
					},
					Tools: []*app.ToolCall{
						{ID: "t1", Name: "run_shell", State: app.ToolDone,
							Args: `{"command":"git log"}`, Took: time.Second},
					},
					Review: &app.ReviewInfo{Action: "remember", Written: 2,
						Reason: "后端模块边界稳定", Kinds: []string{"归纳"}},
					Report: &app.ExecReport{
						Conclusion: "后端今年以接口收敛为主",
						Todos:      []string{"等前端汇总后合稿"},
						Checks: []app.BriefCheck{
							{ID: "D1", Text: "完成分析", Done: true, State: "done"},
						},
						Changes:    []string{"report.md"},
						Validation: []string{"run_shell go test ./...（失败）：exit 1"},
						Models:     []string{"m1：输入 2000 · 输出 500"},
						Cost:       "输入 2000 · 输出 500 token · 缓存命中 0%（读 0） · 费用约 $0.0123（按配置单价估算）",
					}},
				{ID: 3, Role: app.RoleUser, Text: "再分析前端，重点看移动端适配", At: now.Add(-10 * time.Minute)},
				{ID: 4, Role: app.RoleAssistant, At: now.Add(-9 * time.Minute),
					Streaming: true, ExecMode: app.ExecModeRobot,
					Ack: "收到。已分发子代理并行分析前端，你可以继续发消息补充要求。",
					Tools: []*app.ToolCall{
						{ID: "s1", Name: "subagent", State: app.ToolRunning,
							Details: `{"subagent":{"childSessionId":"c1","agent":"explore","description":"前端今年工作","startedAt":"` +
								now.Add(-9*time.Minute).Format(time.RFC3339) + `"}}`},
						{ID: "s2", Name: "subagent", State: app.ToolRunning,
							Details: `{"subagent":{"childSessionId":"c2","agent":"explore","description":"配套平台与文档","startedAt":"` +
								now.Add(-9*time.Minute).Format(time.RFC3339) + `"}}`},
					}},
			},
		}},
	}
	a.Prefs.Onboarded = true
	u := New(a)
	tt := hostui.NewTester(u.Root(), 1440, 900)
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	// 对话区极简:用户气泡/结论+待办/先回复/状态一行/头部入口。
	for _, want := range []string{"先分析后端", "后端今年以接口收敛为主",
		"待办", "等前端汇总后合稿", "已分发子代理并行分析前端",
		"子代理 2 活跃", "1/2", "查看轮次详情 ›",
		"对话", "看板", "任务"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("极简对话应显示 %q,实际: %q", want, texts)
		}
	}
	for _, gone := range []string{"契约核对", "验证失败", "费用约",
		"查看过程", "先回复已折叠", "汇报", "改动", "任务浮层", "展开能力栏",
		"技能"} {
		if strings.Contains(texts, gone) {
			t.Fatalf("对话区不应再有 %q,实际: %q", gone, texts)
		}
	}
	uiShot(t, tt, "chat-minimal-impl-wide.png")
	// 窄窗同口径:结论/状态行/任务入口在,不挤叠。
	tt.Resize(700, 900)
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "任务") || !strings.Contains(texts, "子代理 2 活跃") ||
		strings.Contains(texts, "后台运行中") ||
		strings.Contains(texts, "契约核对") {
		t.Fatalf("窄窗极简对话不符: %q", texts)
	}
	uiShot(t, tt, "chat-minimal-impl-narrow.png")
	tt.Resize(1440, 900)
	tt.Frame()

	// 详情默认开最新轮,
	// 步进器切回第 1 轮看全量。
	openTurnDetailPanel(t, tt)
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"第 2 轮/共 2 轮", "执行中"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("一级详情应显示 %q,实际: %q", want, texts)
		}
	}
	if err := tt.Click("上一轮"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if u.bgTurn != 2 {
		t.Fatalf("轮次选择应切到第 1 轮(msg 2),实际 bgTurn=%d", u.bgTurn)
	}
	// 弹窗宽档过程默认展开;窄档折叠时点开。
	if tt.HasText("展开过程") {
		if err := tt.Click("展开过程"); err != nil {
			t.Fatal(err)
		}
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"先回复", "只读分析后端今年工作",
		"任务契约", "分析后端今年工作",
		"契约核对", "验证", "1 项验证失败",
		"改动", "report.md", "费用约 $0.0123",
		"全量过程", "先看提交历史再看模块", "run_shell"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("详情第 1 轮应显示 %q,实际: %q", want, texts)
		}
	}
	// 回顾浮卡:先关轮次详情弹窗(模态),再展开看最近回顾。
	if err := tt.Click("关闭轮次详情"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("展开回顾卡"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"记住 2 条", "后端模块边界稳定"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("回顾浮卡应显示 %q,实际: %q", want, texts)
		}
	}
}

// AGENT 模式不被机器人极简化误伤:过程折叠行/最终正文保持,
// 经轮次详情同样可用(过程/回顾明示)。
func TestChatMinimalAgentNotAffected(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	call := &app.ToolCall{ID: "c1", Name: "run_shell", State: app.ToolDone,
		Args: `{"command":"go test ./..."}`, Result: "ok", Took: time.Second}
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "程序员", Workspace: t.TempDir(), Icon: "code"}},
		ActiveID: 1,
		Sessions: []*app.Session{{
			ID: 1, BotID: 1, Title: "修登录", Kind: app.SessionKindMain,
			ExecMode: app.ExecModeAgent, Updated: now,
			Messages: []*app.Message{
				{ID: 1, Role: app.RoleUser, Text: "修登录", At: now},
				{ID: 2, Role: app.RoleAssistant, At: now, Text: "登录已修复",
					ExecMode: app.ExecModeAgent, Elapsed: time.Minute,
					Parts: []app.Part{
						{Kind: app.PartReasoning, Text: "先定位会话校验"},
						{Kind: app.PartTool, ToolID: call.ID},
						{Kind: app.PartText, Text: "登录已修复"},
					},
					Tools: []*app.ToolCall{call}},
			},
		}},
	}
	a.Prefs.Onboarded = true
	u := New(a)
	tt := hostui.NewTester(u.Root(), 1280, 860)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"AGENT 模式", "已完成", "用时 1 分钟",
		"1 个工具", "登录已修复", "任务"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("AGENT 对话应保持 %q,实际: %q", want, texts)
		}
	}
	openTurnDetailPanel(t, tt)
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	// 弹窗宽档过程默认展开;窄档折叠时点开。
	if tt.HasText("展开过程") {
		if err := tt.Click("展开过程"); err != nil {
			t.Fatal(err)
		}
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"全量过程", "先定位会话校验"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("AGENT 详情应显示 %q,实际: %q", want, texts)
		}
	}
	if err := tt.Click("关闭轮次详情"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("展开回顾卡"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if texts := strings.Join(tt.Texts(), "\n"); !strings.Contains(texts, "本轮没有回顾记录") {
		t.Fatalf("回顾浮卡应明示无记录,实际: %q", texts)
	}
}

// 完整回复展开判定:长于结论/含清单才留入口,短回复与结论
// 等同、仅标签标点差异、结论已含清单排版时不留多余入口。
func TestFullReplyNeedsExpand(t *testing.T) {
	cases := []struct {
		name       string
		full       string
		conclusion string
		want       bool
	}{
		{"短回复等同", "已完成。", "已完成。", false},
		{"仅标签差异", "结论：已完成。", "已完成。", false},
		{"仅标点差异", "**已完成**", "已完成。", false},
		{"尾巴太短", "已修复。好。", "已修复。", false},
		{"多句长于结论", "已修复。测试全部通过。", "已修复。", true},
		{"清单被首句藏起", "共有 3 个技能。\n\n1. 技能甲\n2. 技能乙\n3. 技能丙",
			"共有 3 个技能。", true},
		{"项目符号清单", "如下：\n- 甲\n- 乙", "如下：", true},
		{"清单被结论压平", "- 甲\n- 乙\n- 丙", "甲 乙 丙", true},
		{"结论已含清单", "- 甲\n- 乙", "- 甲\n- 乙", false},
		{"小数不是编号", "提升 3.5 倍。\n增长 2.5 倍。", "提升 3.5 倍。增长 2.5 倍。", false},
		{"无结论有全文", "这是完整说明，包含全部细节。", "", true},
		{"全文为空", "", "已完成。", false},
		{"结论覆盖全文", "已完成。", "已完成，测试通过。", false},
	}
	for _, c := range cases {
		if got := fullReplyNeedsExpand(c.full, c.conclusion); got != c.want {
			t.Errorf("%s: fullReplyNeedsExpand(%q, %q)=%v, want %v",
				c.name, c.full, c.conclusion, got, c.want)
		}
	}
}

// 机器人极简对话:结论只留首句时清单看不到,结论下「展开
// 完整回复」页内展开完整 Markdown、可收起;短回复轮次不
// 出现多余入口(全场只有一个入口)。
func TestChatMinimalFullReplyExpand(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	var list strings.Builder
	list.WriteString("共有 19 个技能。\n")
	for i := 1; i <= 19; i++ {
		fmt.Fprintf(&list, "\n%d. 技能%02d", i, i)
	}
	full := list.String()
	ack := "收到，正在列技能清单。"
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "研究员", Workspace: t.TempDir(), Icon: "bot"}},
		ActiveID: 1,
		Sessions: []*app.Session{{
			ID: 1, BotID: 1, Title: "技能清单", Kind: app.SessionKindMain,
			ExecMode: app.ExecModeRobot, Updated: now,
			Messages: []*app.Message{
				{ID: 1, Role: app.RoleUser, Text: "先确认一下", At: now.Add(-2 * time.Minute)},
				{ID: 2, Role: app.RoleAssistant, At: now.Add(-time.Minute),
					ExecMode: app.ExecModeRobot, Text: "已确认。",
					Parts:  []app.Part{{Kind: app.PartText, Text: "已确认。"}},
					Report: &app.ExecReport{Conclusion: "已确认。"}},
				{ID: 3, Role: app.RoleUser, Text: "列出19个技能", At: now},
				{ID: 4, Role: app.RoleAssistant, At: now,
					ExecMode: app.ExecModeRobot, Ack: ack,
					Text:   ack + "\n\n" + full,
					Parts:  []app.Part{{Kind: app.PartText, Text: full}},
					Report: &app.ExecReport{Conclusion: "共有 19 个技能。"}},
			},
		}},
	}
	a.Prefs.Onboarded = true
	u := New(a)
	tt := hostui.NewTester(u.Root(), 1280, 900)
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "共有 19 个技能。") ||
		!strings.Contains(texts, "展开完整回复") {
		t.Fatalf("结论与展开入口应可见,实际: %q", texts)
	}
	if n := strings.Count(texts, "展开完整回复"); n != 1 {
		t.Fatalf("短回复不应有入口,展开入口应只有 1 个,实际 %d: %q", n, texts)
	}
	// 行无障碍标签带正文截断(含清单头),以清单尾项判可见性。
	if strings.Contains(texts, "技能19") {
		t.Fatalf("未展开时清单不应可见,实际: %q", texts)
	}
	// 窄窗入口仍在,不挤叠。
	tt.Resize(700, 900)
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if texts = strings.Join(tt.Texts(), "\n"); !strings.Contains(texts, "展开完整回复") {
		t.Fatalf("窄窗展开入口应可见,实际: %q", texts)
	}
	tt.Resize(1280, 900)
	tt.Frame()

	// 页内展开完整回复 Markdown:清单首尾都在,先回复不重复。
	if err := tt.Click("展开完整回复 ›"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"技能01", "技能19", "收起完整回复"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("展开后应显示 %q,实际: %q", want, texts)
		}
	}
	// 先回复只应出现在行无障碍标签里,展开正文不重复一份。
	if n := strings.Count(texts, ack); n != 1 {
		t.Fatalf("展开的完整回复不应重复先回复,实际出现 %d 次: %q", n, texts)
	}
	uiShot(t, tt, "chat-minimal-full-reply-wide.png")

	// 收起后清单消失,入口回到展开态。
	if err := tt.Click("收起完整回复 ‹"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if strings.Contains(texts, "技能19") ||
		!strings.Contains(texts, "展开完整回复") {
		t.Fatalf("收起后清单应消失且入口复原,实际: %q", texts)
	}
}

// 极简不藏关键信息:结论默认首段多句,修复方向三选一/待办
// 关键段默认进对话区,不用进轮次详情或展开完整回复才看得到。
func TestChatMinimalKeyExcerptDefault(t *testing.T) {
	// 单元口径:首段多句升级、关键段摘录、核对段不摘。
	full := "根因是派发给了只读档案。主轮被迫自己接管，验证也没闭环。\n\n" +
		"修复方向三选一：\n1. 新增可写执行档案\n2. role 自动映射可写档案\n3. 派发前拦截明示\n\n" +
		"契约核对：D1 已完成。\n\n待办：等你选方向后开工。"
	if got := displayConclusionText(full, "根因是派发给了只读档案。"); !strings.Contains(got, "验证也没闭环") {
		t.Fatalf("结论应默认首段多句: %q", got)
	}
	key := keyReplyExcerpt(full, "根因是派发给了只读档案。主轮被迫自己接管，验证也没闭环。", nil)
	for _, want := range []string{"修复方向三选一", "新增可写执行档案", "派发前拦截明示", "等你选方向后开工"} {
		if !strings.Contains(key, want) {
			t.Fatalf("关键段应摘 %q: %q", want, key)
		}
	}
	if strings.Contains(key, "契约核对") {
		t.Fatalf("核对段不应摘进对话: %q", key)
	}

	isolateStatePath(t)
	now := time.Now()
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "研究员", Workspace: t.TempDir(), Icon: "bot"}},
		ActiveID: 1,
		Sessions: []*app.Session{{
			ID: 1, BotID: 1, Title: "派发失败", Kind: app.SessionKindMain,
			ExecMode: app.ExecModeRobot, Updated: now,
			Messages: []*app.Message{
				{ID: 1, Role: app.RoleUser, Text: "为什么失败", At: now},
				{ID: 2, Role: app.RoleAssistant, At: now,
					ExecMode: app.ExecModeRobot, Text: full,
					Parts:  []app.Part{{Kind: app.PartText, Text: full}},
					Report: &app.ExecReport{Conclusion: "根因是派发给了只读档案。"}},
			},
		}},
	}
	a.Prefs.Onboarded = true
	u := New(a)
	tt := hostui.NewTester(u.Root(), 1280, 900)
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"根因是派发给了只读档案", "验证也没闭环",
		"修复方向三选一", "新增可写执行档案", "role 自动映射可写档案",
		"派发前拦截明示", "等你选方向后开工",
	} {
		if !strings.Contains(texts, want) {
			t.Fatalf("对话区默认应显示 %q,实际: %q", want, texts)
		}
	}
	if strings.Contains(texts, "契约核对") {
		t.Fatalf("核对段仍应只在详情: %q", texts)
	}
	uiShot(t, tt, "chat-minimal-key-excerpt-wide.png")
}
