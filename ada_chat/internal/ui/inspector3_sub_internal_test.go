package ui

// 检查器深化批6守卫(inspector3 子代理页):计数行+筛选段
// +活跃/已结束分组、状态只在行首报一次、同一时刻只展开
// 一行(计划步骤/步数工具用时/用量 token/steer 输入/停止
// 行内确认不叠弹窗/详情入口)、已结束完成摘要与失败原因、
// 续聊与主轮运行中不可续聊明示、空状态、320 窄、深色。
// 截图经 ADA_CHAT_SHOT_DIR 落盘 inspector3-sub-*。

import (
	"strings"
	"testing"
	"time"

	"ada_chat/internal/hostui"

	"ada_chat/internal/app"
)

// inspector3SubFixture 造设计稿同构四行:运行中(带计划/
// 用量/异步)+排队+已完成+失败,主轮不在跑(异步子代理
// 后台运行)。
func inspector3SubFixture(t *testing.T) (*app.App, time.Time) {
	t.Helper()
	now := time.Now()
	rfc := func(d time.Duration) string {
		return now.Add(d).Format(time.RFC3339)
	}
	a := &app.App{
		Bots:     []*app.Bot{{ID: 1, Name: "研究员", Workspace: t.TempDir(), Icon: "bot"}},
		ActiveID: 1,
		Sessions: []*app.Session{{
			ID: 1, BotID: 1, Title: "总结昨日", Kind: app.SessionKindMain,
			ExecMode: app.ExecModeRobot, Updated: now,
			Messages: []*app.Message{
				{ID: 1, Role: app.RoleUser, Text: "帮我核查并安装", At: now.Add(-20 * time.Minute)},
				{ID: 2, Role: app.RoleAssistant, At: now.Add(-19 * time.Minute),
					ExecMode: app.ExecModeRobot,
					Report:   &app.ExecReport{Conclusion: "已分发"},
					Tools: []*app.ToolCall{
						{ID: "s1", Name: "subagent", State: app.ToolRunning, LiveSubagent: true,
							Args:    `{"agent":"researcher","description":"查 LongCat 官方条款"}`,
							Details: `{"subagent":{"childSessionId":"c1","agent":"researcher","description":"查 LongCat 官方条款","status":"running","async":true,"handle":"s1","model":"deepseek-flash-1214","steps":12,"toolCalls":18,"usage":{"inputTokens":86420,"outputTokens":3108,"cacheRead":61204},"startedAt":"` + rfc(-161*time.Second) + `","planSteps":[{"id":"s1","content":"找到官方活动入口","status":"completed"},{"id":"s2","content":"核对实名赠送额度与有效期","status":"completed"},{"id":"s3","content":"整理结论并标注证据边界","status":"in_progress"},{"id":"s4","content":"回送主轮汇报","status":"pending"}],"transcript":[{"kind":"assistant","text":"正在核对官方活动页的额度与截止时间…"}]}}`},
						{ID: "s2", Name: "subagent", State: app.ToolRunning, LiveSubagent: true,
							Args:    `{"agent":"executor","description":"整理昨日记录"}`,
							Details: `{"subagent":{"agent":"executor","description":"整理昨日记录","status":"queued","async":true,"handle":"s2","transcript":[]}}`},
						subCard("s3", `{"agent":"executor","description":"安装 luobo-ppt 技能"}`,
							`{"subagent":{"childSessionId":"c3","agent":"executor","description":"安装 luobo-ppt 技能","status":"ok","steps":43,"toolCalls":130,"startedAt":"`+rfc(-16*time.Hour-9*time.Minute)+`","endedAt":"`+rfc(-16*time.Hour)+`","transcript":[{"kind":"assistant","text":"已完成，116 个文件落盘，skill_list 命中，环境自检通过。"}]}}`,
							app.ToolDone),
						subCard("s4", `{"agent":"executor","description":"真机窗口截图"}`,
							`{"subagent":{"childSessionId":"c4","agent":"executor","description":"真机窗口截图","status":"error","steps":6,"toolCalls":9,"error":"无头环境不可用，未能截取真实 Windows 窗口；已明示边界，未伪造截图。","startedAt":"`+rfc(-70*time.Second)+`","endedAt":"`+rfc(-7*time.Second)+`","transcript":[]}}`,
							app.ToolFailed),
					}},
			},
		}},
	}
	a.Prefs.Onboarded = true
	return a, now
}

func TestInspector3SubPage(t *testing.T) {
	isolateStatePath(t)
	a, _ := inspector3SubFixture(t)
	u := New(a)
	u.inspectorDrawerW = 400
	u.openInspector(inspectorTabSub)
	// 默认展开运行中行(设计稿态)。
	u.subPanelSendKey = "child:c1"
	tt := hostui.NewTester(u.Root(), 1600, 900)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"活跃 2 · 排队 1 · 共 4", "失败 1",
		"全部", "活跃 2", "已结束 2",
		"查 LongCat 官方条款", "运行中",
		"researcher · deepseek-flash-1214 · 异步派发",
		"正在核对官方活动页的额度与截止时间…",
		"找到官方活动入口", "核对实名赠送额度与有效期",
		"整理结论并标注证据边界", "回送主轮汇报",
		"12 步 · 18 工具 · 用时 2 分 41 秒",
		"输入 86,420 · 输出 3,108 token · 缓存读 61,204",
		"给子代理发消息", "发送", "停止", "详情 ›",
		"整理昨日记录", "排队中", "executor · 排队等待执行", "发消息",
		"安装 luobo-ppt 技能", "已完成", "43 步 · 130 工具",
		"已完成，116 个文件落盘", "续聊",
		"真机窗口截图", "失败", "6 步 · 9 工具",
		"无头环境不可用，未能截取真实 Windows 窗口",
		"16 小时前",
	} {
		if !strings.Contains(texts, want) {
			t.Fatalf("子代理页应显示 %q: %q", want, texts)
		}
	}
	// 状态只报一次:运行中/排队中各出现一次(页签徽标等
	// 无障碍名不含状态字)。
	if n := strings.Count(texts, "运行中"); n != 1 {
		t.Fatalf("运行中状态应只报一次,实际 %d: %q", n, texts)
	}
	shotInternal(t, tt, "inspector3-sub.png")

	// 筛选已结束:活跃行消失,分组只剩已结束。
	if err := tt.Click("筛选已结束子代理"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if strings.Contains(texts, "查 LongCat 官方条款") ||
		!strings.Contains(texts, "安装 luobo-ppt 技能") ||
		!strings.Contains(texts, "已结束 2") {
		t.Fatalf("已结束筛选不对: %q", texts)
	}
	// 筛选活跃:已结束行消失。
	if err := tt.Click("筛选活跃子代理"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if strings.Contains(texts, "安装 luobo-ppt 技能") ||
		!strings.Contains(texts, "整理昨日记录") {
		t.Fatalf("活跃筛选不对: %q", texts)
	}
	if err := tt.Click("筛选全部子代理"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	// 同一时刻只展开一行:展开排队行,运行中计划收起,
	// 排队行明示还没有计划。
	if err := tt.Click("展开子代理「整理昨日记录」"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if strings.Contains(texts, "找到官方活动入口") ||
		!strings.Contains(texts, "还没有计划") {
		t.Fatalf("只应展开一行且无计划明示: %q", texts)
	}

	// 停止行内确认:点停止不直接停,确认区明示后果,
	// 取消收起;再点停止→确认停止,无引擎明示失败不静默。
	if err := tt.Click("展开子代理「查 LongCat 官方条款」"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("停止"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"停止「查 LongCat 官方条款」？",
		"停止后已完成的步骤保留，结论按已中断汇报。",
		"确认停止", "取消",
	} {
		if !strings.Contains(texts, want) {
			t.Fatalf("停止确认应显示 %q: %q", want, texts)
		}
	}
	shotInternal(t, tt, "inspector3-sub-stop.png")
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if texts = strings.Join(tt.Texts(), "\n"); strings.Contains(texts, "确认停止") {
		t.Fatalf("取消后确认区应收起: %q", texts)
	}
	if err := tt.Click("停止"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("确认停止"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	// 无 steer 引擎:停止失败 toast 明示,不静默假成功。
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "停止子代理失败") {
		t.Fatalf("停止失败应明示: %q", texts)
	}

	// 主轮运行中:已结束行不可续聊明示(展开区与动作行)。
	a.Sessions[0].Messages[1].Streaming = true
	u.subPanelSendKey = ""
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "主轮运行中，结束后可续聊重派") {
		t.Fatalf("主轮运行中应明示不可续聊: %q", texts)
	}
	if err := tt.Click("展开子代理「安装 luobo-ppt 技能」"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "主轮运行中，结束后可续聊重派。") ||
		strings.Contains(texts, "给子代理发消息") {
		t.Fatalf("展开区应明示不可续聊且无输入: %q", texts)
	}
	a.Sessions[0].Messages[1].Streaming = false
	u.subPanelSendKey = "child:c1"
	tt.Frame()

	// 320 窄档:同内容不挤叠(计划/用量/输入都在)。
	u.inspectorDrawerW = 320
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	texts = strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"活跃 2 · 排队 1 · 共 4", "整理结论并标注证据边界",
		"输入 86,420", "给子代理发消息", "安装 luobo-ppt 技能",
	} {
		if !strings.Contains(texts, want) {
			t.Fatalf("320 子代理页应显示 %q: %q", want, texts)
		}
	}
	shotInternal(t, tt, "inspector3-sub-320.png")

	// 深色同口径。
	a.Prefs.Theme = "dark"
	u2 := New(a)
	u2.inspectorDrawerW = 400
	u2.openInspector(inspectorTabSub)
	u2.subPanelSendKey = "child:c1"
	tt2 := hostui.NewTester(u2.Root(), 1600, 900)
	tt2.Frame()
	tt2.Advance(300 * time.Millisecond)
	tt2.Frame()
	if texts = strings.Join(tt2.Texts(), "\n"); !strings.Contains(
		texts, "整理结论并标注证据边界") {
		t.Fatalf("深色子代理页应显示计划: %q", texts)
	}
	shotInternal(t, tt2, "inspector3-sub-dark.png")

	// 空状态:计数 0/0+下一步,无筛选段。
	a.Prefs.Theme = ""
	a.Sessions[0].Messages[1].Tools = nil
	u3 := New(a)
	u3.inspectorDrawerW = 400
	u3.openInspector(inspectorTabSub)
	tt3 := hostui.NewTester(u3.Root(), 1600, 900)
	tt3.Frame()
	tt3.Advance(300 * time.Millisecond)
	tt3.Frame()
	texts = strings.Join(tt3.Texts(), "\n")
	for _, want := range []string{
		"活跃 0 · 共 0", "本会话还没有子代理",
		"机器人派发子任务后会出现在这里",
		"下一步：在对话里让机器人把可并行的核查拆出去派发。",
		"去对话派发",
	} {
		if !strings.Contains(texts, want) {
			t.Fatalf("空状态应显示 %q: %q", want, texts)
		}
	}
	if strings.Contains(texts, "筛选全部子代理") {
		t.Fatalf("空状态不应有筛选段: %q", texts)
	}
	shotInternal(t, tt3, "inspector3-sub-empty.png")
}

// 计划投影回放:旧卡片无 details.planSteps 时从
// transcript plan_set/plan_update 参数折算;无计划为空。
func TestSubagentPlanStepsProjection(t *testing.T) {
	now := time.Now()
	msg := &app.Message{ID: 2, Role: app.RoleAssistant, At: now}
	call := subCard("s1", `{"agent":"explore","description":"核查"}`,
		`{"subagent":{"childSessionId":"c1","agent":"explore","description":"核查","status":"running","transcript":[`+
			`{"kind":"tool","name":"plan_set","args":"{\"steps\":[{\"id\":\"s1\",\"content\":\"盘点\",\"status\":\"in_progress\"},{\"id\":\"s2\",\"content\":\"汇总\"}]}","status":"ok"},`+
			`{"kind":"tool","name":"plan_update","args":"{\"id\":\"s1\",\"status\":\"completed\",\"evidence\":\"x\"}","status":"ok"},`+
			`{"kind":"tool","name":"plan_update","args":"{\"index\":2,\"status\":\"in_progress\"}","status":"ok"}]}}`,
		app.ToolRunning)
	call.LiveSubagent = true
	v := subagentViewOf(1, msg, call, now)
	if len(v.PlanSteps) != 2 || v.PlanSteps[0].Status != "completed" ||
		v.PlanSteps[1].Status != "in_progress" ||
		v.PlanSteps[0].Content != "盘点" {
		t.Fatalf("旧卡片计划回放不对: %+v", v.PlanSteps)
	}
	// details.planSteps 优先于 transcript 回放。
	call.Details = `{"subagent":{"childSessionId":"c1","agent":"explore","description":"核查","status":"running","planSteps":[{"id":"a","content":"宿主投影步","status":"blocked"}],"transcript":[]}}`
	v = subagentViewOf(1, msg, call, now)
	if len(v.PlanSteps) != 1 || v.PlanSteps[0].Content != "宿主投影步" ||
		v.PlanSteps[0].Status != "blocked" {
		t.Fatalf("宿主计划投影应优先: %+v", v.PlanSteps)
	}
	// 无计划:为空,不编造。
	call.Details = `{"subagent":{"childSessionId":"c1","status":"running","transcript":[]}}`
	if v = subagentViewOf(1, msg, call, now); len(v.PlanSteps) != 0 {
		t.Fatalf("无计划应为空: %+v", v.PlanSteps)
	}
}
