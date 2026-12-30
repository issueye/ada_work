package ui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"ada_chat/internal/app"
	"ada_chat/internal/hostui"
)

// taskFixtureApp 造跨机器人任务数据:运行中/今天完成/
// 昨天失败/待拍板各一,时刻以 now 为准。
func taskFixtureApp(t *testing.T, now time.Time) *app.App {
	t.Helper()
	sub := func(child, desc, status string, start, end time.Time) string {
		return fmt.Sprintf(`{"subagent":{"childSessionId":%q,"agent":"execute",`+
			`"description":%q,"status":%q,"model":"m1","steps":5,"toolCalls":66,`+
			`"usage":{"inputTokens":467000,"outputTokens":14900,"cacheRead":410000},`+
			`"startedAt":%q,"endedAt":%q,`+
			`"planSteps":[{"content":"复核旧名清单","status":"completed"},`+
			`{"content":"改启动类和引用","status":"completed"}],`+
			`"transcript":[{"kind":"user","text":"【任务】%s"},`+
			`{"kind":"tool","name":"plan_set","args":"{}","status":"done"},`+
			`{"kind":"assistant","text":"结论：改名完成，compile 与 test 通过。"}]}}`,
			child, desc, status,
			start.Format(time.RFC3339), end.Format(time.RFC3339), desc)
	}
	yesterday := now.AddDate(0, 0, -1)
	return &app.App{
		Bots: []*app.Bot{
			{ID: 1, Name: "程序员", Workspace: t.TempDir(), Icon: "bot", Color: "#5e6ad2"},
			{ID: 2, Name: "研究员", Workspace: t.TempDir(), Icon: "bot", Color: "#62626a"},
		},
		ActiveID: 10,
		Sessions: []*app.Session{
			{ID: 10, BotID: 1, Title: "主会话", Kind: app.SessionKindMain,
				ExecMode: app.ExecModeRobot, Updated: now,
				Messages: []*app.Message{
					{ID: 11, Role: app.RoleAssistant, At: now.Add(-time.Hour),
						Tools: []*app.ToolCall{
							{ID: "c-done", Name: "subagent", State: app.ToolDone,
								Details: sub("child-done", "T7 单元/类名去旧业务命名并验证", "ok",
									now.Add(-time.Hour), now.Add(-30*time.Minute))},
							{ID: "c-run", Name: "subagent", State: app.ToolRunning,
								LiveSubagent: true,
								Details: sub("child-run", "T8 检查其余单元旧命名残留", "running",
									now.Add(-41*time.Second), time.Time{})},
						}},
				}},
			{ID: 20, BotID: 2, Title: "主会话", Kind: app.SessionKindMain,
				ExecMode: app.ExecModeRobot, Updated: yesterday,
				Messages: []*app.Message{
					{ID: 21, Role: app.RoleAssistant, At: yesterday,
						Tools: []*app.ToolCall{
							{ID: "c-fail", Name: "subagent", State: app.ToolFailed,
								Details: sub("child-fail", "T3 汇总分析并落盘交付物", "error",
									yesterday.Add(-time.Hour), yesterday)},
						}},
				}},
		},
		Inbox: []*app.InboxEntry{
			{ID: 7, Key: "decision:ask:q1", Kind: app.InboxDecision, BotID: 1,
				SessionID: 10, Turn: 11,
				Title: "旧 tb_* 模块是否清除", Detail: "T4 报告遗留，未动",
				At: yesterday.Add(time.Hour)},
		},
	}
}

// 任务列表分组/筛选/计数:运行中首节、今天/昨天分组、
// chips 过滤、运行中计数、待拍板并入。
func TestTaskListGroupingFilterCount(t *testing.T) {
	isolateStatePath(t)
	now := time.Date(2026, 12, 29, 13, 0, 0, 0, time.Local)
	u := New(taskFixtureApp(t, now))
	rows := u.collectTaskRows(now)
	if len(rows) != 4 {
		t.Fatalf("应折算 4 条任务,实际 %d: %+v", len(rows), rows)
	}
	if got := u.taskRunningCount(now); got != 1 {
		t.Fatalf("运行中计数应为 1,实际 %d", got)
	}
	groups := groupTaskRows(rows, taskFilterAll, now)
	wantGroups := []struct {
		title string
		n     int
	}{{"运行中", 1}, {"今天", 1}, {"昨天", 2}}
	if len(groups) != len(wantGroups) {
		t.Fatalf("分组应为 %v,实际 %+v", wantGroups, groups)
	}
	for i, want := range wantGroups {
		if groups[i].Title != want.title || len(groups[i].Rows) != want.n {
			t.Fatalf("第 %d 节应为 %s/%d,实际 %s/%d",
				i, want.title, want.n, groups[i].Title, len(groups[i].Rows))
		}
	}
	if groups[0].Rows[0].StatusLabel != "运行中" ||
		!strings.Contains(groups[0].Rows[0].Sub, "程序员") {
		t.Fatalf("运行中行应带状态与机器人: %+v", groups[0].Rows[0])
	}
	for filter, want := range map[int]int{
		taskFilterRunning: 1, taskFilterDone: 1,
		taskFilterFailed: 1, taskFilterDecision: 1,
	} {
		gs := groupTaskRows(rows, filter, now)
		n := 0
		for _, g := range gs {
			n += len(g.Rows)
		}
		if n != want {
			t.Fatalf("筛选 %s 应剩 %d 条,实际 %d",
				taskFilterLabels[filter], want, n)
		}
	}
	// 待拍板行状态文字与机器人归属。
	var decision *taskRow
	for i := range rows {
		if rows[i].Decision {
			decision = &rows[i]
		}
	}
	if decision == nil || decision.StatusLabel != "待拍板" ||
		decision.BotName != "程序员" {
		t.Fatalf("待拍板行折算不对: %+v", decision)
	}
}

// 任务整页 UI:侧栏「任务」带运行中徽标,点开整页看
// 分组与 chips,筛选生效,点行打开详情。
func TestTaskPageUI(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	u := New(taskFixtureApp(t, now))
	tt := hostui.NewTester(u.Root(), 1280, 860)
	tt.Frame()
	if err := tt.Click("任务"); err != nil {
		t.Fatalf("点侧栏任务入口: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if !u.taskPage {
		t.Fatal("点侧栏任务应开任务整页")
	}
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"任务", "全部机器人的任务与子代理执行记录",
		"全部", "运行中", "已完成", "失败", "待拍板",
		"T8 检查其余单元旧命名残留", "T7 单元/类名去旧业务命名并验证",
		"T3 汇总分析并落盘交付物", "旧 tb_* 模块是否清除",
		"通知与里程碑",
	} {
		if !strings.Contains(texts, want) {
			t.Fatalf("任务页应显示 %q,实际: %q", want, texts)
		}
	}
	uiShot(t, tt, "task-list-wide.png")
	if err := tt.Click("任务筛选·失败·1 条"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "T3 汇总分析并落盘交付物") ||
		strings.Contains(texts, "T7 单元/类名去旧业务命名并验证") {
		t.Fatalf("失败筛选应只剩失败行: %q", texts)
	}
	if err := tt.Click("任务筛选·全部·4 条"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("任务·T7 单元/类名去旧业务命名并验证·已完成"); err != nil {
		t.Fatalf("点任务行: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if !u.taskModalUp {
		t.Fatal("点任务行应开任务弹窗")
	}
}

// 运行中行刷新不重建:行/节 Equal 只认身份,每秒用时变化
// 不销毁行元素;多次 tick 后一次点击必开弹窗。回归:
// 运行中任务要点很多次才能弹窗。
func TestTaskRunningRowClickAfterTicks(t *testing.T) {
	isolateStatePath(t)
	now := time.Now()
	u := New(taskFixtureApp(t, now))
	// 身份等值:同 Key 内容变(用时/活动)仍复用,异 Key 不复用。
	a := taskRow{Key: "sub:child-run", Sub: "已用时 41 秒"}
	b := taskRow{Key: "sub:child-run", Sub: "已用时 42 秒 · 刚完成 run_shell"}
	if !a.Equal(b) || a.Equal(taskRow{Key: "sub:other"}) {
		t.Fatal("taskRow.Equal 应只认 Key 身份")
	}
	g1 := taskGroup{Title: "运行中", Rows: []taskRow{a}}
	g2 := taskGroup{Title: "运行中", Rows: []taskRow{b}}
	if !g1.Equal(g2) || g1.Equal(taskGroup{Title: "今天"}) {
		t.Fatal("taskGroup.Equal 应只认标题身份")
	}
	tt := hostui.NewTester(u.Root(), 1280, 860)
	tt.Frame()
	if err := tt.Click("任务"); err != nil {
		t.Fatalf("点侧栏任务入口: %v", err)
	}
	// 多个 1 秒刷新 tick 后,运行中行一次点击开弹窗。
	for i := 0; i < 3; i++ {
		tt.Advance(1100 * time.Millisecond)
		tt.Frame()
	}
	if err := tt.Click("任务·T8 检查其余单元旧命名残留·运行中"); err != nil {
		t.Fatalf("点运行中任务行: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if !u.taskModalUp {
		t.Fatal("运行中行一次点击应开任务弹窗")
	}
	if u.taskModalCallID != "c-run" {
		t.Fatalf("弹窗坐标应是运行中行: %q", u.taskModalCallID)
	}
}

// 任务页返回会话:回进入前的会话;已在任务页重复打开不覆盖
// 来源;无来源/来源已删时回主会话。
func TestTaskPageReturnSession(t *testing.T) {
	isolateStatePath(t)
	now := time.Date(2026, 12, 30, 22, 0, 0, 0, time.Local)
	a := taskFixtureApp(t, now)
	// 机器人 1 的旁聊会话 11,进入任务页前停在它上面。
	a.Sessions = append(a.Sessions, &app.Session{
		ID: 11, BotID: 1, Title: "旁聊", Kind: app.SessionKindSide,
		ExecMode: app.ExecModeRobot, Updated: now,
	})
	a.ActiveID = 11
	u := New(a)
	u.openTaskPage()
	if !u.taskPage || u.pageReturnSessionID != 11 {
		t.Fatalf("进入任务页应记来源会话 11: taskPage=%v return=%d", u.taskPage, u.pageReturnSessionID)
	}
	// 已在任务页再点侧栏入口:来源不被当前 ActiveID 覆盖。
	a.ActiveID = 20
	u.openTaskPage()
	if u.pageReturnSessionID != 11 {
		t.Fatalf("重复打开任务页不应覆盖来源: %d", u.pageReturnSessionID)
	}
	u.backToReturnSession()
	if u.taskPage || a.ActiveID != 11 {
		t.Fatalf("返回应回来源会话 11: taskPage=%v active=%d", u.taskPage, a.ActiveID)
	}

	// 无来源(直接置任务页):回当前机器人主会话。
	a.ActiveID = 11
	u.taskPage = true
	u.pageReturnSessionID = 0
	u.backToReturnSession()
	if u.taskPage || a.ActiveID != 10 {
		t.Fatalf("无来源应回主会话 10: taskPage=%v active=%d", u.taskPage, a.ActiveID)
	}

	// 来源已删:同样回主会话,不停在已删会话。
	a.ActiveID = 11
	u.openTaskPage()
	kept := a.Sessions[:0]
	for _, s := range a.Sessions {
		if s.ID != 11 {
			kept = append(kept, s)
		}
	}
	a.Sessions = kept
	u.backToReturnSession()
	if u.taskPage || a.ActiveID != 10 {
		t.Fatalf("来源已删应回主会话 10: taskPage=%v active=%d", u.taskPage, a.ActiveID)
	}
}
