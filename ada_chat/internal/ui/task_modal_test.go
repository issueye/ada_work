package ui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"ada_chat/internal/app"
	"ada_chat/internal/hostui"
)

// 弹窗几何:宽窗 1120×760(留边距钳制),窄窗全屏化。
func TestTaskModalGeometry(t *testing.T) {
	if w, h, narrow := taskModalGeometry(1440, 900); w != 1120 || h != 760 || narrow {
		t.Fatalf("宽窗应 1120×760,实际 %v×%v narrow=%v", w, h, narrow)
	}
	if w, h, narrow := taskModalGeometry(700, 900); w != 700 || h != 900 || !narrow {
		t.Fatalf("窄窗应全屏,实际 %v×%v narrow=%v", w, h, narrow)
	}
	if w, h, _ := taskModalGeometry(1000, 700); w != 944 || h != 644 {
		t.Fatalf("中窗应留 28 边距钳制,实际 %v×%v", w, h)
	}
}

// 任务弹窗:左栏大步骤+本任务子代理、右栏结论置顶+用量
// 一行+全量过程筛选,左栏点选定位过程行,Esc 关闭回焦。
func TestTaskModalUI(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	u := New(taskFixtureApp(t, now))
	u.openTaskPage()
	tt := hostui.NewTester(u.Root(), 1440, 900)
	tt.Frame()
	rowLabel := "任务·T7 单元/类名去旧业务命名并验证·已完成"
	if err := tt.Focus(rowLabel); err != nil {
		t.Fatalf("聚焦任务行: %v", err)
	}
	if err := tt.Click(rowLabel); err != nil {
		t.Fatalf("点任务行: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if !u.taskModalUp || u.taskModalCallID != "c-done" {
		t.Fatalf("应开任务弹窗(c-done): up=%v call=%s",
			u.taskModalUp, u.taskModalCallID)
	}
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"已完成", "T7 单元/类名去旧业务命名并验证",
		"程序员", "第 1 轮", "execute", "m1",
		"大步骤 契约 2/2", "复核旧名清单", "改启动类和引用",
		"子代理 execute · 已完成",
		"结论", "结论：改名完成，compile 与 test 通过。",
		"状态", "用时", "工具", "产出", "输入", "输出", "缓存命中",
		"全量过程", "全部", "正文", "思考", "工具", "注入",
		"打开来源会话",
	} {
		if !strings.Contains(texts, want) {
			t.Fatalf("任务弹窗应显示 %q,实际: %q", want, texts)
		}
	}
	// 同轮另一任务(c-run)的子代理不进本任务弹窗。
	if strings.Contains(texts, "子代理 02") ||
		strings.Contains(texts, "【任务】T8") {
		t.Fatalf("弹窗不应展示同轮其它任务子代理: %q", texts)
	}
	uiShot(t, tt, "task-modal-wide.png")
	// 左栏点选大步骤定位右栏过程行。
	if err := tt.Click("步骤·改启动类和引用"); err != nil {
		t.Fatalf("点大步骤: %v", err)
	}
	tt.Advance(100 * time.Millisecond)
	tt.Frame()
	if u.taskModalSelStep != "big:child:child-done:1" || u.taskModalSelProc < 0 {
		t.Fatalf("点选应选中步并定位过程行: step=%s proc=%d",
			u.taskModalSelStep, u.taskModalSelProc)
	}
	// 过程筛选:思考无记录明示。
	if err := tt.Click("任务过程筛选·思考"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "本任务没有思考记录") {
		t.Fatalf("思考筛选无记录应明示: %q", tt.Texts())
	}
	if err := tt.Click("任务过程筛选·全部"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	// Esc 关闭并回焦到任务行。
	tt.Key(0, ui.KeyEscape)
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if u.taskModalUp {
		t.Fatal("Esc 应关闭任务弹窗")
	}
	if !tt.Focused(rowLabel) {
		t.Fatalf("Esc 关闭后焦点应回任务行,实际焦点不在 %q", rowLabel)
	}
	// 窄窗全屏化:同内容上下排布不挤叠。
	tt.Resize(700, 900)
	u.openTaskModal(10, 11, "c-done")
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"大步骤 契约 2/2", "结论", "全量过程"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("窄窗弹窗应显示 %q: %q", want, texts)
		}
	}
	uiShot(t, tt, "task-modal-narrow.png")
	tt.Key(0, ui.KeyEscape)
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if u.taskModalUp {
		t.Fatal("窄窗 Esc 应关闭任务弹窗")
	}
}

// 弹窗深度 1:收件箱与任务弹窗同开只显一个,排队不丢。
func TestTaskModalDepthOne(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	u := New(taskFixtureApp(t, now))
	u.inboxUp = true
	u.openTaskModal(10, 11, "c-done")
	tt := hostui.NewTester(u.Root(), 1440, 900)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	inboxShown := strings.Contains(texts, "不报普通工具流水")
	modalShown := strings.Contains(texts, "大步骤 契约")
	if inboxShown == modalShown {
		t.Fatalf("深度 1 应只显一个弹窗: inbox=%v modal=%v %q",
			inboxShown, modalShown, texts)
	}
	// 关当前显示的,排队的随后打开不丢。
	if inboxShown {
		u.inboxUp = false
	} else {
		u.taskModalUp = false
	}
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if inboxShown && !strings.Contains(texts, "大步骤 契约") {
		t.Fatalf("排队的任务弹窗应随后打开: %q", texts)
	}
	if modalShown && !strings.Contains(texts, "不报普通工具流水") {
		t.Fatalf("排队的收件箱应随后打开: %q", texts)
	}
}

// 三入口同弹窗:任务列表行、对话区任务浮卡、
// 任务列表行都开同一任务弹窗(同坐标)。
func TestTaskModalEntriesUnified(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	a := taskFixtureApp(t, now)
	// 浮卡需要计划才显示。
	a.Sessions[0].Todo = &app.Todo{Title: "T7", Steps: []app.TodoStep{
		{Content: "复核旧名清单", Status: "completed"},
		{Content: "改启动类和引用", Status: "in_progress"},
	}}
	u := New(a)

	// 入口一:header「任务」进任务列表点行。
	tt := hostui.NewTester(u.Root(), 1440, 900)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("任务"); err != nil {
		t.Fatalf("点 header 任务入口: %v (%q)", err, tt.Texts())
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("任务·T8 检查其余单元旧命名残留·运行中"); err != nil {
		t.Fatalf("点任务列表行: %v (%q)", err, tt.Texts())
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if !u.taskModalUp {
		t.Fatal("任务列表行应开任务弹窗")
	}
	firstCall := u.taskModalCallID
	tt.Key(0, ui.KeyEscape)
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	u.taskPage = false

	// 入口二:对话区任务浮卡「查看任务详情 ›」。
	tt = hostui.NewTester(u.Root(), 1440, 900)
	tt.Frame()
	if err := tt.Click("展开任务卡"); err != nil {
		t.Fatalf("展开任务浮卡: %v (%q)", err, tt.Texts())
	}
	tt.Frame()
	if err := tt.Click("查看任务详情 ›"); err != nil {
		t.Fatalf("点浮卡查看任务详情: %v (%q)", err, tt.Texts())
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if !u.taskModalUp {
		t.Fatal("浮卡应开任务弹窗")
	}
	// 浮卡认活跃优先(c-run),列表行同为活跃优先。
	if u.taskModalCallID != firstCall {
		t.Fatalf("三入口应同弹窗同任务: inspector=%s float=%s",
			firstCall, u.taskModalCallID)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(300 * time.Millisecond)
	tt.Frame()

	// 入口三:任务列表行。
	u.openTaskPage()
	tt.Frame()
	if err := tt.Click("任务·T8 检查其余单元旧命名残留·运行中"); err != nil {
		t.Fatalf("点任务列表行: %v (%q)", err, tt.Texts())
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if !u.taskModalUp || u.taskModalCallID != firstCall {
		t.Fatalf("列表行应开同一弹窗: up=%v call=%s want=%s",
			u.taskModalUp, u.taskModalCallID, firstCall)
	}
}

// 任务弹窗全量过程筛选 chips 与行展开(原任务弹窗
// 守卫迁移):筛工具只剩工具行,筛思考无记录明示,
// 注入/工具行可展开明细,切回全部恢复。
func TestTaskModalProcessFilter(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	u := New(taskFixtureApp(t, now))
	u.openTaskModal(10, 11, "c-done")
	tt := hostui.NewTester(u.Root(), 1440, 900)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "全量过程\n3 步") {
		t.Fatalf("默认全部过程: %q", texts)
	}
	if err := tt.Click("任务过程筛选·工具"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "plan_set") ||
		!strings.Contains(texts, "全量过程\n3 步") {
		t.Fatalf("筛工具后: %q", texts)
	}
	if err := tt.Click("任务过程筛选·思考"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), "\n"),
		"本任务没有思考记录。") {
		t.Fatalf("筛思考无记录应明示: %v", tt.Texts())
	}
	if err := tt.Click("任务过程筛选·全部"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "plan_set") {
		t.Fatalf("切回全部应恢复: %v", tt.Texts())
	}
}

// 回归:依次点不同任务行,弹窗标题/过程应随所点任务切换,
// 不串话到先打开的那个(真机:点每个任务都同一子代理)。
func TestTaskModalSwitchesBetweenTasks(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	u := New(taskFixtureApp(t, now))
	u.openTaskPage()
	tt := hostui.NewTester(u.Root(), 1440, 900)
	tt.Frame()
	cases := []struct{ row, call, title string }{
		{"任务·T7 单元/类名去旧业务命名并验证·已完成", "c-done", "T7 单元/类名去旧业务命名并验证"},
		{"任务·T8 检查其余单元旧命名残留·运行中", "c-run", "T8 检查其余单元旧命名残留"},
		{"任务·T3 汇总分析并落盘交付物·失败", "c-fail", "T3 汇总分析并落盘交付物"},
		{"任务·T7 单元/类名去旧业务命名并验证·已完成", "c-done", "T7 单元/类名去旧业务命名并验证"},
	}
	for _, tc := range cases {
		if err := tt.Click(tc.row); err != nil {
			t.Fatalf("点任务行 %s: %v (%q)", tc.row, err, tt.Texts())
		}
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
		if !u.taskModalUp || u.taskModalCallID != tc.call {
			t.Fatalf("点 %s 应开 %s: up=%v call=%s", tc.row, tc.call, u.taskModalUp, u.taskModalCallID)
		}
		texts := strings.Join(tt.Texts(), "\n")
		if !strings.Contains(texts, "【任务】"+tc.title) {
			t.Fatalf("弹窗过程应是 %s 的,实际: %q", tc.title, texts)
		}
		for _, other := range cases {
			if other.title != tc.title && strings.Contains(texts, "【任务】"+other.title) {
				t.Fatalf("弹窗串话:点 %s 却显示 %s 过程: %q", tc.title, other.title, texts)
			}
		}
		tt.Key(0, ui.KeyEscape)
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
		if u.taskModalUp {
			t.Fatal("Esc 应关闭任务弹窗")
		}
	}
}

// 回归:队列信封坐标卡片找不到时按子会话 id 回查真卡
// (标题/过程真实、坐标修正);真卡也不在记录时用队列
// 留存文本明示,不出「子任务」空壳,底部文案与按钮一致。
func TestTaskModalMissingCardFallback(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	u := New(taskFixtureApp(t, now))
	// 坐标轮次错位(信封归属新轮),子会话 id 指回真卡。
	u.openTaskModal(10, 999, "c-done")
	u.taskModalChildID = "child-done"
	u.taskModalFallbackTitle = "队列留存标题"
	u.taskModalFallbackText = "队列留存文本"
	tt := hostui.NewTester(u.Root(), 1440, 900)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "T7 单元/类名去旧业务命名并验证") ||
		!strings.Contains(texts, "【任务】T7") {
		t.Fatalf("应按子会话回查真卡显示真实标题与过程: %q", texts)
	}
	if u.taskModalTurn != 11 || u.taskModalCallID != "c-done" {
		t.Fatalf("回查后坐标应修正: turn=%d call=%s", u.taskModalTurn, u.taskModalCallID)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(300 * time.Millisecond)
	tt.Frame()

	// 真卡不在记录且来源会话已删:留存文本+明示+无按钮。
	u.openTaskModal(999, 999, "gone")
	u.taskModalChildID = "child-gone"
	u.taskModalFallbackTitle = "被中断的调研任务"
	u.taskModalFallbackText = "后台子代理失败留存结论"
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"被中断的调研任务", "原任务卡片已不在会话记录里",
		"不能续聊；可在主对话里重新派发",
	} {
		if !strings.Contains(texts, want) {
			t.Fatalf("缺失卡弹窗应显示 %q,实际: %q", want, texts)
		}
	}
	if strings.Contains(texts, "打开来源会话") {
		t.Fatalf("来源会话已删不应给打开按钮: %q", texts)
	}
	if strings.Contains(texts, "没有子会话 id") {
		t.Fatalf("有子会话 id 时不应报没有: %q", texts)
	}
}

// 回归:同轮创建两个任务(并行派发两个子代理)时,点哪个
// 任务弹窗只展示哪个任务的子代理/大步骤/结论/全量过程,
// 不能两个弹窗都列全部子代理串展示。会话 Todo 是全会话
// 契约,无本任务计划时也只取 briefRefs 关联步,不整份摆。
func TestTaskModalTwoTasksNoCrossTalk(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	details := func(child, desc, ref, step, marker, conclusion string) string {
		return fmt.Sprintf(`{"subagent":{"childSessionId":%q,"agent":"execute",`+
			`"description":%q,"status":"ok","model":"m1","briefRefs":[%q],`+
			`"planSteps":[{"content":%q,"status":"completed"}],`+
			`"transcript":[{"kind":"user","text":%q},`+
			`{"kind":"assistant","text":%q}]}}`,
			child, desc, ref, step, marker, conclusion)
	}
	a := &app.App{
		Bots: []*app.Bot{{ID: 1, Name: "程序员", Workspace: t.TempDir(),
			Icon: "bot", Color: "#5e6ad2"}},
		ActiveID: 10,
		Sessions: []*app.Session{{
			ID: 10, BotID: 1, Title: "主会话", Kind: app.SessionKindMain,
			ExecMode: app.ExecModeRobot, Updated: now,
			Todo: &app.Todo{Title: "契约", Steps: []app.TodoStep{
				{Content: "甲契约步", Status: "completed", BriefRefs: []string{"A1"}},
				{Content: "乙契约步", Status: "completed", BriefRefs: []string{"B1"}},
				{Content: "无关契约步", Status: "pending"},
			}},
			Messages: []*app.Message{{
				ID: 11, Role: app.RoleAssistant, At: now.Add(-time.Hour),
				Tools: []*app.ToolCall{
					{ID: "c-a", Name: "subagent", State: app.ToolDone,
						Details: details("child-a", "任务甲", "A1",
							"甲大步", "【过程甲】", "结论甲完成。")},
					{ID: "c-b", Name: "subagent", State: app.ToolDone,
						Details: details("child-b", "任务乙", "B1",
							"乙大步", "【过程乙】", "结论乙完成。")},
				},
			}},
		}},
	}
	u := New(a)
	cases := []struct {
		call, child, step, marker, conclusion string
		otherStep, otherMarker, otherConc     string
	}{
		{"c-a", "child-a", "甲大步", "【过程甲】", "结论甲完成。",
			"乙大步", "【过程乙】", "结论乙完成。"},
		{"c-b", "child-b", "乙大步", "【过程乙】", "结论乙完成。",
			"甲大步", "【过程甲】", "结论甲完成。"},
	}
	for _, tc := range cases {
		u.openTaskModal(10, 11, tc.call)
		snap := u.taskModalSnapshotOf(now, false)
		if len(snap.Groups) != 1 || snap.Groups[0].CallID != tc.call ||
			!snap.Groups[0].Current {
			t.Fatalf("%s 弹窗子代理分组应只有自己一个: %+v",
				tc.call, snap.Groups)
		}
		if snap.View.ChildSessionID != tc.child {
			t.Fatalf("%s 弹窗主体子会话不对: %s", tc.call, snap.View.ChildSessionID)
		}
		var left []string
		for _, st := range snap.BigSteps {
			left = append(left, st.Content)
		}
		for _, st := range snap.Groups[0].Steps {
			left = append(left, st.Content)
		}
		joined := strings.Join(left, "\n")
		if !strings.Contains(joined, tc.step) ||
			strings.Contains(joined, tc.otherStep) {
			t.Fatalf("%s 左栏大步骤/子代理步串话: %q", tc.call, joined)
		}
		if snap.Conclusion != tc.conclusion {
			t.Fatalf("%s 结论串话: %q", tc.call, snap.Conclusion)
		}
		var proc []string
		for _, ev := range snap.Process {
			proc = append(proc, ev.Text, ev.Detail)
		}
		joined = strings.Join(proc, "\n")
		if !strings.Contains(joined, tc.marker) ||
			strings.Contains(joined, tc.otherMarker) ||
			strings.Contains(joined, tc.otherConc) {
			t.Fatalf("%s 全量过程串话: %q", tc.call, joined)
		}
	}
	// 无本任务计划时大步骤只取 briefRefs 关联的契约步:
	// 甲只见甲契约步,乙/无关步不进;无 briefRefs 不摆整份。
	sess := a.Sessions[0]
	steps, _ := taskBigSteps(
		SubagentView{Key: "child:child-a", BriefRefs: []string{"A1"}},
		sess, nil)
	if len(steps) != 1 || steps[0].Content != "甲契约步" {
		t.Fatalf("契约大步骤应只取本任务关联步: %+v", steps)
	}
	if steps, _ := taskBigSteps(
		SubagentView{Key: "child:child-x"}, sess, nil); len(steps) != 0 {
		t.Fatalf("无契约关联不应摆整份会话 Todo: %+v", steps)
	}
	// UI 层:任务列表逐个点开,弹窗文本同样不串。
	u.taskModalUp = false
	u.openTaskPage()
	tt := hostui.NewTester(u.Root(), 1440, 900)
	tt.Frame()
	for _, tc := range []struct{ row, own, other string }{
		{"任务·任务甲·已完成", "甲大步", "乙大步"},
		{"任务·任务乙·已完成", "乙大步", "甲大步"},
	} {
		if err := tt.Click(tc.row); err != nil {
			t.Fatalf("点任务行 %s: %v (%q)", tc.row, err, tt.Texts())
		}
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
		texts := strings.Join(tt.Texts(), "\n")
		if !strings.Contains(texts, tc.own) ||
			strings.Contains(texts, tc.other) ||
			strings.Contains(texts, "子代理 02") {
			t.Fatalf("点 %s 弹窗串展示: %q", tc.row, texts)
		}
		tt.Key(0, ui.KeyEscape)
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
		if u.taskModalUp {
			t.Fatal("Esc 应关闭任务弹窗")
		}
	}
}
