package watchpolicy

import (
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

func okResult() tools.Result { return tools.Result{Status: tools.StatusOK} }

// 只探索不写入达到阈值注入纠正;写入后重置;提示只注入一次。
func TestExploreOnlyAlert(t *testing.T) {
	tr := newTracker(config{ExploreThreshold: 4, PlanStaleSteps: -1})
	call := tools.CallInfo{Name: "read_file", SessionID: "s1"}
	for i := 0; i < 2; i++ {
		if a := tr.observe(call, okResult()); a != nil {
			t.Fatalf("未达阈值不应提醒: %+v", a)
		}
	}
	// 批 T:第 3 步无 plan 先提醒 plan 前置,不阻断探索计数。
	if a := tr.observe(call, okResult()); a == nil || a.Reasons[0] != ReasonPlanMissing {
		t.Fatalf("前 3 步无 plan 应提醒: %+v", a)
	}
	a := tr.observe(call, okResult())
	if a == nil || !strings.Contains(a.Text, "只探索未写入") {
		t.Fatalf("达阈值应提醒: %+v", a)
	}
	if got := tr.takePending("s1"); got == nil {
		t.Fatal("pending 应可取走注入")
	}
	if got := tr.takePending("s1"); got != nil {
		t.Fatal("提示只注入一次")
	}
	tr.observe(tools.CallInfo{Name: "write_file", SessionID: "s1"}, okResult())
	for i := 0; i < 3; i++ {
		if a := tr.observe(call, okResult()); a != nil {
			t.Fatalf("写入后计数应重置: %+v", a)
		}
	}
	// 写后未验证随探索提醒一并指出。
	a = tr.observe(call, okResult())
	if a == nil || !strings.Contains(a.Text, "未验证") {
		t.Fatalf("应指出写后未验证: %+v", a)
	}
}

// plan 停滞提醒;plan_update 后重置。
func TestPlanStaleAlert(t *testing.T) {
	tr := newTracker(config{ExploreThreshold: -1, PlanStaleSteps: 3})
	tr.observe(tools.CallInfo{Name: "plan_set", SessionID: "s"}, okResult())
	read := tools.CallInfo{Name: "read_file", SessionID: "s"}
	tr.observe(read, okResult())
	tr.observe(read, okResult())
	a := tr.observe(read, okResult())
	if a == nil || a.Reasons[0] != ReasonPlanStale {
		t.Fatalf("plan 停滞应提醒: %+v", a)
	}
	tr.observe(tools.CallInfo{Name: "plan_update", SessionID: "s"}, okResult())
	if a := tr.observe(read, okResult()); a != nil {
		t.Fatalf("更新后不应立刻再提醒: %+v", a)
	}
}

// 批 Q:默认阈值 12;达阈值硬闸收窄工具面,探索类被拒回转向提示,
// 转向成功放行恢复,全程不停轮(放行面始终可用)。
func TestExploreGateNarrowsAndReleases(t *testing.T) {
	tr := newTracker(config{PlanStaleSteps: -1})
	if tr.conf.ExploreThreshold != 12 {
		t.Fatalf("默认 explore 阈值应为 12,实际 %d", tr.conf.ExploreThreshold)
	}
	call := tools.CallInfo{Name: "read_file", SessionID: "s", TurnID: "t1"}
	for i := 0; i < 11; i++ {
		a := tr.observe(call, okResult())
		if i == 2 {
			// 批 T plan 前置 hint,不收窄、不阻断。
			if a == nil || a.Level != "hint" || a.Reasons[0] != ReasonPlanMissing {
				t.Fatalf("第 3 步应 plan 前置提醒: %+v", a)
			}
		} else if a != nil {
			t.Fatalf("未达阈值不应提醒: %+v", a)
		}
	}
	if err := tr.check(nil, call); err != nil {
		t.Fatalf("未收窄不应拒绝: %v", err)
	}
	a := tr.observe(call, okResult())
	if a == nil || a.Level != "correct" || !strings.Contains(a.Text, "收窄") {
		t.Fatalf("12 步应强纠正并收窄: %+v", a)
	}
	// 探索类被拒:read/search/list/只读 shell/tool_exec 都拒,文案可操作且计数变文案。
	denied := tools.Result{Status: tools.StatusDenied}
	for _, name := range []string{"read_file", "search_files", "search_code", "list_dir", "tool_exec"} {
		c := tools.CallInfo{Name: name, SessionID: "s", TurnID: "t1"}
		err := tr.check(nil, c)
		if err == nil || !strings.Contains(err.Error(), "plan_set") || !strings.Contains(err.Error(), "ask_user") {
			t.Fatalf("收窄后 %s 应被拒并给转向提示: %v", name, err)
		}
		// 被拒结果冻结计数,不刷屏提醒。
		if got := tr.observe(c, denied); got != nil {
			t.Fatalf("被拒不应再提醒: %+v", got)
		}
	}
	shell := tools.CallInfo{Name: "run_shell", SessionID: "s", TurnID: "t1", Args: []byte(`{"command":"ls ~/go/pkg/mod"}`)}
	if err := tr.check(nil, shell); err == nil {
		t.Fatal("只读检索 shell 应被拒")
	}
	// 放行面:plan/subagent/写入/ask_user/验证 shell 不停轮。
	for _, name := range []string{"plan_set", "plan_update", "plan_show", "subagent", "edit_file", "write_file", "ask_user"} {
		if err := tr.check(nil, tools.CallInfo{Name: name, SessionID: "s", TurnID: "t1"}); err != nil {
			t.Fatalf("收窄后 %s 应放行: %v", name, err)
		}
	}
	verify := tools.CallInfo{Name: "run_shell", SessionID: "s", TurnID: "t1", Args: []byte(`{"command":"go test ./..."}`)}
	if err := tr.check(nil, verify); err != nil {
		t.Fatalf("验证型 shell 应放行: %v", err)
	}
	// 转向(plan_set 成功)放行恢复,探索预算重置。
	tr.observe(tools.CallInfo{Name: "plan_set", SessionID: "s", TurnID: "t1"}, okResult())
	if err := tr.check(nil, call); err != nil {
		t.Fatalf("转向后应恢复: %v", err)
	}
	for i := 0; i < 11; i++ {
		if got := tr.observe(call, okResult()); got != nil {
			t.Fatalf("转向后应重新计数: %+v", got)
		}
	}
	// 再次达阈值再次收窄;写入转向同样放行。
	if a := tr.observe(call, okResult()); a == nil || !strings.Contains(a.Text, "第 2 次") {
		t.Fatalf("第二次收窄应变文案: %+v", a)
	}
	tr.observe(tools.CallInfo{Name: "write_file", SessionID: "s", TurnID: "t1"}, okResult())
	if err := tr.check(nil, call); err != nil {
		t.Fatalf("写入后应恢复: %v", err)
	}
	// 新一轮不继承收窄。
	for i := 0; i < 12; i++ {
		tr.observe(call, okResult())
	}
	next := tools.CallInfo{Name: "read_file", SessionID: "s", TurnID: "t2"}
	if err := tr.check(nil, next); err != nil {
		t.Fatalf("新一轮不应继承收窄: %v", err)
	}
	// 子代理调用豁免:派 subagent 是转向,其调研不被父预算收窄。
	for i := 0; i < 12; i++ {
		tr.observe(next, okResult())
	}
	sub := tools.CallInfo{Name: "read_file", SessionID: "s", TurnID: "t2", Origin: "subagent:research"}
	if err := tr.check(nil, sub); err != nil {
		t.Fatalf("子代理应豁免硬闸: %v", err)
	}
}

// 关硬闸保留旧阶梯:hint 后再探索 8 步升 warning,不拒绝任何调用。
func TestExploreGateDisabledKeepsLadder(t *testing.T) {
	tr := newTracker(config{PlanStaleSteps: -1, DisableExploreGate: true})
	call := tools.CallInfo{Name: "read_file", SessionID: "s"}
	var a *Alert
	for i := 0; i < 12; i++ {
		a = tr.observe(call, okResult())
	}
	if a == nil || a.Level != "hint" {
		t.Fatalf("12 步应 hint: %+v", a)
	}
	if err := tr.check(nil, call); err != nil {
		t.Fatalf("关硬闸不应拒绝: %v", err)
	}
	for i := 0; i < 7; i++ {
		if got := tr.observe(call, okResult()); got != nil {
			t.Fatalf("hint 后 8 步内不应重复: %+v", got)
		}
	}
	a = tr.observe(call, okResult())
	if a == nil || a.Level != "warning" || !strings.Contains(a.Text, "plan_set") {
		t.Fatalf("hint 后再探索 8 步应 warning 强制 plan_set: %+v", a)
	}
}

// correct 被无视 2 次升级收窄;转向清零;同文注入 ≤2 次去重。
func TestCorrectIgnoredEscalatesAndDedup(t *testing.T) {
	tr := newTracker(config{ExploreThreshold: 100, PlanStaleSteps: -1})
	read := tools.CallInfo{Name: "read_file", SessionID: "s", TurnID: "t1"}
	// 第一条 correct 后仍探索:无视 1 次,不收窄。
	tr.noteCorrect("s", "t1", 1)
	tr.observe(read, okResult())
	if err := tr.check(nil, read); err != nil {
		t.Fatalf("无视 1 次不应收窄: %v", err)
	}
	// 同一条 correct 在历史里重复出现不重复计数。
	tr.noteCorrect("s", "t1", 1)
	tr.observe(read, okResult())
	if err := tr.check(nil, read); err != nil {
		t.Fatalf("同一条 correct 不应重复计无视: %v", err)
	}
	// 第二条 correct 后仍探索:无视 2 次升级收窄。
	tr.noteCorrect("s", "t1", 2)
	a := tr.observe(read, okResult())
	if a == nil || a.Level != "correct" || !strings.Contains(a.Text, "无视 2 次") {
		t.Fatalf("无视 2 次应升级收窄并强纠正: %+v", a)
	}
	if err := tr.check(nil, read); err == nil {
		t.Fatal("升级后探索应被拒")
	}
	// 转向放行且清零无视计数。
	tr.observe(tools.CallInfo{Name: "subagent", SessionID: "s", TurnID: "t1"}, okResult())
	if err := tr.check(nil, read); err != nil {
		t.Fatalf("subagent 转向后应恢复: %v", err)
	}
	// 去重:同文连发第 3 次抑制。
	st := tr.state("s", "t1")
	same := &Alert{SessionID: "s", Level: "correct", Reasons: []string{ReasonExploreOnly}, Text: "同文"}
	if st.emitAlert(same) == nil || st.emitAlert(same) == nil {
		t.Fatal("同文前 2 次应放行")
	}
	if st.emitAlert(same) != nil {
		t.Fatal("同文第 3 次应去重抑制")
	}
	// 批 V 去重按级别+原因计:步数变化的同因文案也抑制,换原因才放行。
	if st.emitAlert(&Alert{SessionID: "s", Level: "correct", Reasons: []string{ReasonExploreOnly}, Text: "步数变了的同因文案"}) != nil {
		t.Fatal("同因变文案应去重抑制")
	}
	if st.emitAlert(&Alert{SessionID: "s", Level: "correct", Reasons: []string{ReasonPlanStale}, Text: "变文案"}) == nil {
		t.Fatal("换原因应放行")
	}
}

// 验证阶段连跑测试不误报:验证型 shell 与推进型工具不计探索(批 O3)。
func TestVerifyShellNotExplore(t *testing.T) {
	tr := newTracker(config{ExploreThreshold: 4, PlanStaleSteps: -1})
	verify := tools.CallInfo{Name: "run_shell", SessionID: "s", Args: []byte(`{"command":"go test ./... -count=1"}`)}
	for i := 0; i < 20; i++ {
		if a := tr.observe(verify, okResult()); a != nil {
			t.Fatalf("验证型 shell 不应触发探索提醒: %+v", a)
		}
	}
	for _, name := range []string{"plan_update", "subagent", "background_wait"} {
		for i := 0; i < 10; i++ {
			if a := tr.observe(tools.CallInfo{Name: name, SessionID: "s"}, okResult()); a != nil {
				t.Fatalf("%s 是推进型工具,不应计探索: %+v", name, a)
			}
		}
	}
}

// 批 R 指定派单:探索达阈值且本轮未派过 subagent,强纠正与硬闸
// 拒绝都指定立即派 explore,prompt 按 plan 第一步拟好;派过之后
// 再触发只给转向选项,不重复指定;新一轮重新可指定。
func TestDesignatedDispatchOnGate(t *testing.T) {
	tr := newTracker(config{ExploreThreshold: 3, PlanStaleSteps: -1})
	plan := tools.CallInfo{Name: "plan_set", SessionID: "s", TurnID: "t1",
		Args: []byte(`{"steps":[{"content":"盘点 mygo 框架调用点","status":"in_progress","acceptance":"列出文件清单"},{"content":"落盘"}]}`)}
	tr.observe(plan, okResult())
	read := tools.CallInfo{Name: "read_file", SessionID: "s", TurnID: "t1"}
	var alert *Alert
	for i := 0; i < 3; i++ {
		alert = tr.observe(read, okResult())
	}
	if alert == nil || alert.Level != "correct" {
		t.Fatalf("达阈值应强纠正: %+v", alert)
	}
	for _, want := range []string{"指定动作", `agent="explore"`, "盘点 mygo 框架调用点", "列出文件清单"} {
		if !strings.Contains(alert.Text, want) {
			t.Fatalf("强纠正应指定派单且 prompt 按 plan 第一步,缺 %q: %s", want, alert.Text)
		}
	}
	err := tr.check(nil, read)
	if err == nil || !strings.Contains(err.Error(), "指定动作") || !strings.Contains(err.Error(), "盘点 mygo") {
		t.Fatalf("硬闸拒绝应指定派单: %v", err)
	}
	// 照指定派单成功:放行恢复。
	tr.observe(tools.CallInfo{Name: "subagent", SessionID: "s", TurnID: "t1"}, okResult())
	if err := tr.check(nil, read); err != nil {
		t.Fatalf("派单转向后应恢复: %v", err)
	}
	// 同轮再探索达阈值:已派过,不重复指定,只给落盘/阻塞转向。
	// 批 V 累计制:subagent 折扣不清零,2 步即再撞闸。
	alert = nil
	for i := 0; i < 3; i++ {
		if a := tr.observe(read, okResult()); a != nil {
			alert = a
		}
	}
	if alert == nil || strings.Contains(alert.Text, "指定动作") {
		t.Fatalf("已派过不应重复指定派单: %+v", alert)
	}
	if err := tr.check(nil, read); err == nil || strings.Contains(err.Error(), "指定动作") {
		t.Fatalf("已派过拒绝文案不应再指定: %v", err)
	}
	// 新一轮未派过:重新指定,主题回退到当前任务文本。
	tr.noteTaskHint("s", "t2", "给 ftp 客户端加 sftp 支持")
	read2 := tools.CallInfo{Name: "read_file", SessionID: "s", TurnID: "t2"}
	alert = nil
	for i := 0; i < 3; i++ {
		alert = tr.observe(read2, okResult())
	}
	if alert == nil || !strings.Contains(alert.Text, "指定动作") || !strings.Contains(alert.Text, "sftp") {
		t.Fatalf("新一轮应重新指定派单且主题为当前任务: %+v", alert)
	}
}

// 批 R:指定派单主题提取——plan 注入文本第一步未完成步优先,
// 其次最后一条真实用户消息,correct 注入不算任务。
func TestTaskHintFromMessages(t *testing.T) {
	msgs := []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Block{{Kind: llm.BlockText, Text: "把 ftp 换成 sftp"}}},
		{Role: llm.RoleSystem, Content: []llm.Block{{Kind: llm.BlockText, Text: "# 当前计划: 迁移\n1. [x] 第一步已完成\n2. [~] 第二步盘点调用点 | 验收: 清单\n3. [ ] 第三步落盘"}}},
		{Role: llm.RoleUser, Content: []llm.Block{{Kind: llm.BlockText, Text: CorrectMarker + "程序员:连续探索"}}},
	}
	if got := taskHintFromMessages(msgs); !strings.Contains(got, "第二步") {
		t.Fatalf("应取 plan 第一步未完成步,实际 %q", got)
	}
	// 无 plan 时回退最后一条真实用户消息,correct 注入不算。
	if got := taskHintFromMessages([]llm.Message{msgs[0], msgs[2]}); !strings.Contains(got, "sftp") {
		t.Fatalf("无 plan 应回退用户任务,实际 %q", got)
	}
}

// 批 T plan 前置:前 3 个任务步无 plan 提醒一次不阻断;先 plan 不提醒;
// 验证/中性/推进不计数;已有 plan 跨轮不重复;负数关闭;correct 先 plan_update。
func TestPlanEarlyReminder(t *testing.T) {
	tr := newTracker(config{ExploreThreshold: 100, PlanStaleSteps: -1})
	if tr.conf.PlanEarlySteps != 3 {
		t.Fatalf("默认 plan 前置步数应为 3,实际 %d", tr.conf.PlanEarlySteps)
	}
	read := tools.CallInfo{Name: "read_file", SessionID: "s", TurnID: "t1"}
	// 验证/提问不算任务步,不触发。
	for _, name := range []string{"ask_user", "background_wait"} {
		if a := tr.observe(tools.CallInfo{Name: name, SessionID: "s", TurnID: "t1"}, okResult()); a != nil {
			t.Fatalf("%s 不应触发 plan 前置: %+v", name, a)
		}
	}
	verify := tools.CallInfo{Name: "run_shell", SessionID: "s", TurnID: "t1", Args: []byte(`{"command":"go test ./..."}`)}
	if a := tr.observe(verify, okResult()); a != nil {
		t.Fatalf("验证 shell 不应触发 plan 前置: %+v", a)
	}
	tr.observe(read, okResult())
	tr.observe(tools.CallInfo{Name: "write_file", SessionID: "s", TurnID: "t1"}, okResult())
	a := tr.observe(read, okResult())
	if a == nil || a.Level != "hint" || len(a.Reasons) != 1 || a.Reasons[0] != ReasonPlanMissing ||
		!strings.Contains(a.Text, "plan_set") {
		t.Fatalf("第 3 个任务步无 plan 应 hint 提醒: %+v", a)
	}
	if err := tr.check(nil, read); err != nil {
		t.Fatalf("plan 前置只提醒不阻断: %v", err)
	}
	if a := tr.observe(read, okResult()); a != nil {
		t.Fatalf("同轮只提醒一次: %+v", a)
	}
	// 新一轮仍无 plan:重新提醒。
	read2 := tools.CallInfo{Name: "read_file", SessionID: "s", TurnID: "t2"}
	var a2 *Alert
	for i := 0; i < 3; i++ {
		a2 = tr.observe(read2, okResult())
	}
	if a2 == nil || a2.Reasons[0] != ReasonPlanMissing {
		t.Fatalf("新一轮无 plan 应重新提醒: %+v", a2)
	}
	// 建 plan 后跨轮不重复提醒。
	tr.observe(tools.CallInfo{Name: "plan_set", SessionID: "s", TurnID: "t2"}, okResult())
	read3 := tools.CallInfo{Name: "read_file", SessionID: "s", TurnID: "t3"}
	for i := 0; i < 5; i++ {
		if a := tr.observe(read3, okResult()); a != nil {
			t.Fatalf("已有 plan 不应重复提醒: %+v", a)
		}
	}
	// 先 plan 后探索:不提醒。负数关闭:不提醒。
	for _, conf := range []config{
		{ExploreThreshold: 100, PlanStaleSteps: -1},
		{ExploreThreshold: 100, PlanStaleSteps: -1, PlanEarlySteps: -1},
	} {
		tr2 := newTracker(conf)
		if conf.PlanEarlySteps >= 0 {
			tr2.observe(tools.CallInfo{Name: "plan_set", SessionID: "x"}, okResult())
		}
		for i := 0; i < 5; i++ {
			if a := tr2.observe(tools.CallInfo{Name: "read_file", SessionID: "x"}, okResult()); a != nil {
				t.Fatalf("conf=%+v 不应提醒: %+v", conf, a)
			}
		}
	}
	// correct 联动:硬闸强纠正与拒绝文案都要求先 plan_update。
	tr3 := newTracker(config{ExploreThreshold: 3, PlanStaleSteps: -1, PlanEarlySteps: -1})
	var alert *Alert
	for i := 0; i < 3; i++ {
		alert = tr3.observe(read, okResult())
	}
	if alert == nil || alert.Level != "correct" || !strings.Contains(alert.Text, "先 plan_update 同步") {
		t.Fatalf("correct 应要求先 plan_update: %+v", alert)
	}
	if err := tr3.check(nil, read); err == nil || !strings.Contains(err.Error(), "先 plan_update 同步") {
		t.Fatalf("硬闸拒绝应要求先 plan_update: %v", err)
	}
	if err := tr3.check(nil, tools.CallInfo{Name: "plan_update", SessionID: "s", TurnID: "t1"}); err != nil {
		t.Fatalf("收窄后 plan_update 应放行: %v", err)
	}
}

// 批 V:草稿写入后只读 shell 永远算探索;预算累计制 plan_update
// 减半/subagent 不清零;整轮总量上限兜底;分析类给结论出口。
func TestExploreGateCumulativeV(t *testing.T) {
	tr := newTracker(config{ExploreThreshold: 4, ExploreTotalCap: 10, PlanStaleSteps: -1, PlanEarlySteps: -1})
	tr.noteTaskHint("s", "t1", "分析托盘退出失效")
	read := tools.CallInfo{Name: "read_file", SessionID: "s", TurnID: "t1"}
	roShell := tools.CallInfo{Name: "run_shell", SessionID: "s", TurnID: "t1", Args: []byte(`{"command":"Select-String Quit tray.go"}`)}
	for i := 0; i < 4; i++ {
		tr.observe(read, okResult())
	}
	if err := tr.check(nil, roShell); err == nil || !strings.Contains(err.Error(), "直接用正文给出结论") {
		t.Fatalf("分析类收窄应给结论出口: %v", err)
	}
	// 写草稿只折扣:只读 shell 仍算探索,2 步再撞闸(不是通行证)。
	tr.observe(tools.CallInfo{Name: "write_file", SessionID: "s", TurnID: "t1"}, okResult())
	tr.observe(roShell, okResult())
	tr.observe(roShell, okResult())
	if err := tr.check(nil, read); err == nil {
		t.Fatal("草稿后只读 shell 应继续计探索并再收窄")
	}
	// plan_update 减半不清零。
	tr.observe(tools.CallInfo{Name: "plan_update", SessionID: "s", TurnID: "t1"}, okResult())
	st := tr.state("s", "t1")
	if st.exploreTotal < 6 || st.exploreSinceWrite == 0 {
		t.Fatalf("累计制总量不清零、连续减半: total=%d since=%d", st.exploreTotal, st.exploreSinceWrite)
	}
	// 总量上限:继续探索到 total>=10 必收窄,即使中途写入重置连续。
	for st.exploreTotal < 10 {
		tr.observe(tools.CallInfo{Name: "write_file", SessionID: "s", TurnID: "t1"}, okResult())
		tr.observe(read, okResult())
	}
	if err := tr.check(nil, read); err == nil {
		t.Fatal("整轮探索总量达上限应收窄")
	}
	// 验证 shell 仍放行。
	verify := tools.CallInfo{Name: "run_shell", SessionID: "s", TurnID: "t1", Args: []byte(`{"command":"go test ./..."}`)}
	if err := tr.check(nil, verify); err != nil {
		t.Fatalf("验证 shell 应放行: %v", err)
	}
}
