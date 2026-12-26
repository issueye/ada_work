package app

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func runningSession(id, botID int, tools []*ToolCall) *Session {
	return &Session{
		ID: id, BotID: botID, Updated: time.Now(),
		Messages: []*Message{{ID: 1, Role: RoleAssistant, Streaming: true, Tools: tools}},
	}
}

func exploreTools(n int) []*ToolCall {
	out := make([]*ToolCall, n)
	for i := range out {
		out[i] = &ToolCall{ID: fmt.Sprint(i), Name: "read_file", State: ToolDone}
	}
	return out
}

// 只探索场景:慢路 hint→warning→correct 强纠正,任何信号绝不停轮(批 P)。
func TestBotWatchExploreLadder(t *testing.T) {
	now := time.Now()
	a := &App{
		Bots:     []*Bot{{ID: 1, Name: "程序员"}},
		Sessions: []*Session{runningSession(1, 1, exploreTools(40))},
	}
	a.Sessions[0].Updated = now
	cfg := DefaultWatchConfig()
	if got := a.scanBotSessions(now, cfg); got != 1 {
		t.Fatalf("应干预 1 次,实际 %d", got)
	}
	evs := a.Sessions[0].WatchEvents
	if len(evs) != 1 || evs[0].Level != "hint" {
		t.Fatalf("第一级应是 hint: %+v", evs)
	}
	// 冷却内不重复。
	if got := a.scanBotSessions(now.Add(time.Minute), cfg); got != 0 {
		t.Fatalf("冷却内不应干预,实际 %d", got)
	}
	if got := a.scanBotSessions(now.Add(3*time.Minute), cfg); got != 1 {
		t.Fatalf("冷却后应 warning,实际 %d", got)
	}
	if evs := a.Sessions[0].WatchEvents; evs[len(evs)-1].Level != "warning" {
		t.Fatalf("第二级应是 warning: %+v", evs)
	}
	a.Sessions[0].Updated = now.Add(6 * time.Minute)
	if got := a.scanBotSessions(now.Add(6*time.Minute), cfg); got != 1 {
		t.Fatalf("第三级应强纠正,实际 %d", got)
	}
	evs = a.Sessions[0].WatchEvents
	if evs[len(evs)-1].Level != "correct" {
		t.Fatalf("探索类第三级应 correct 强纠正: %+v", evs)
	}
	if !a.Sessions[0].Running() {
		t.Fatal("探索类信号不得停轮")
	}
}

// 工具连错+相同调用重复信号;每机器人开关关闭后不监听;任务会话不重复监听。
func TestBotWatchSignalsAndSwitch(t *testing.T) {
	now := time.Now()
	tools := []*ToolCall{
		{ID: "1", Name: "edit_file", Args: `{"path":"a"}`, State: ToolFailed, Result: "ESCHEMA: 缺 new"},
		{ID: "2", Name: "edit_file", Args: `{"path":"a"}`, State: ToolFailed, Result: "ESCHEMA: 缺 old"},
		{ID: "3", Name: "edit_file", Args: `{"path":"a"}`, State: ToolFailed, Result: "ESCHEMA: 缺 new"},
	}
	s := runningSession(1, 1, tools)
	s.Updated = now
	sig := botWatchScanSignals(s)
	reasons := botWatchReasons(s, sig, now, DefaultWatchConfig())
	joined := fmt.Sprint(reasons)
	for _, want := range []string{WatchReasonToolFailures, WatchReasonRepeatedCall} {
		found := false
		for _, r := range reasons {
			if r == want {
				found = true
			}
		}
		if !found {
			t.Fatalf("原因缺 %s: %s", want, joined)
		}
	}
	a := &App{Bots: []*Bot{{ID: 1, Name: "x", WatchOff: true}}, Sessions: []*Session{s}}
	if got := a.scanBotSessions(now, DefaultWatchConfig()); got != 0 {
		t.Fatalf("WatchOff 不应监听,实际 %d", got)
	}
	if err := a.SetBotWatch(1, true); err != nil {
		t.Fatal(err)
	}
	// persist 在无目录的测试 App 上应是空操作或不 panic;直接扫描验证开关生效。
	if got := a.scanBotSessions(now, DefaultWatchConfig()); got != 1 {
		t.Fatalf("打开后应监听,实际 %d", got)
	}
	// 编排任务会话不进单机监听。
	taskSess := runningSession(2, 1, exploreTools(40))
	taskSess.TaskID = 9
	taskSess.Updated = now
	a.Sessions = []*Session{taskSess}
	if got := a.scanBotSessions(now.Add(time.Hour), DefaultWatchConfig()); got != 0 {
		t.Fatalf("任务会话不应重复监听,实际 %d", got)
	}
}

// 批 N:慢路 hint 提前到 16 步探索。
func TestBotWatchExploreThreshold16(t *testing.T) {
	now := time.Now()
	a := &App{
		Bots:     []*Bot{{ID: 1, Name: "程序员"}},
		Sessions: []*Session{runningSession(1, 1, exploreTools(15))},
	}
	a.Sessions[0].Updated = now
	if got := a.scanBotSessions(now, DefaultWatchConfig()); got != 0 {
		t.Fatalf("15 步不应干预,实际 %d", got)
	}
	a.Sessions[0].Messages[0].Tools = exploreTools(16)
	if got := a.scanBotSessions(now, DefaultWatchConfig()); got != 1 {
		t.Fatalf("16 步应 hint,实际 %d", got)
	}
}

// 批 B:快路事件桥落盘与慢路合并、去重;面板快照含开关/阈值/事件来源。
func TestNoteWatchAlertBridgeAndPanelInfo(t *testing.T) {
	now := time.Now()
	sess := runningSession(1, 1, exploreTools(3))
	sess.Updated = now
	a := &App{Bots: []*Bot{{ID: 1, Name: "程序员"}}, Sessions: []*Session{sess}}
	a.NoteWatchAlert(1, 1, "hint", []string{WatchReasonExploreOnly}, "【监听提醒】只探索未写入")
	a.NoteWatchAlert(1, 1, "hint", []string{WatchReasonExploreOnly}, "【监听提醒】只探索未写入") // 重复去重
	a.NoteWatchAlert(1, 1, "warning", []string{WatchReasonExploreOnly}, "【监听警告】强制 plan_set")
	evs := a.Sessions[0].WatchEvents
	if len(evs) != 2 || evs[0].Source != "快路" || evs[1].Level != "warning" {
		t.Fatalf("快路事件应落盘去重: %+v", evs)
	}
	info := a.WatchPanelInfo()
	if len(info.Bots) != 1 || info.Bots[0].WatchOff {
		t.Fatalf("面板开关汇总不对: %+v", info.Bots)
	}
	if len(info.Events) != 2 || info.Events[0].Source != "快路" || info.Events[0].BotName != "程序员" {
		t.Fatalf("面板事件流应新→旧带来源: %+v", info.Events)
	}
	joined := fmt.Sprint(info.Thresholds, info.Ladder)
	for _, want := range []string{"12 步", "16 步", "correct", "永不停轮", "plan 前置", "先 plan_update 同步"} {
		found := false
		for _, line := range append(info.Thresholds, info.Ladder...) {
			if len(line) >= len(want) {
				for i := 0; i+len(want) <= len(line); i++ {
					if line[i:i+len(want)] == want {
						found = true
					}
				}
			}
		}
		if !found {
			t.Fatalf("面板口径缺 %q: %s", want, joined)
		}
	}
}

// 验证阶段连跑测试不误报:验证型 shell 不计探索,16+ 步也不触发。
func TestBotWatchVerifyShellNotExplore(t *testing.T) {
	now := time.Now()
	var tools []*ToolCall
	for i := 0; i < 20; i++ {
		tools = append(tools, &ToolCall{
			ID: fmt.Sprint(i), Name: "run_shell", State: ToolDone,
			Args: `{"command":"go test ./internal/sftp/ -count=1","title":"验证"}`,
		})
	}
	s := runningSession(1, 1, tools)
	s.Updated = now
	sig := botWatchScanSignals(s)
	if sig.exploreSinceWrite != 0 {
		t.Fatalf("验证型 shell 不应计探索,实际 %d", sig.exploreSinceWrite)
	}
	if reasons := botWatchReasons(s, sig, now, DefaultWatchConfig()); len(reasons) != 0 {
		t.Fatalf("验证阶段不应触发监听: %v", reasons)
	}
	// 批 V:写入后的非验证 shell 算探索,草稿不是通行证。
	tools2 := []*ToolCall{{ID: "w", Name: "edit_file", State: ToolDone}}
	for i := 0; i < 20; i++ {
		tools2 = append(tools2, &ToolCall{ID: fmt.Sprint(i), Name: "run_shell", State: ToolDone, Args: `{"command":"./check.sh"}`})
	}
	s2 := runningSession(2, 1, tools2)
	if sig2 := botWatchScanSignals(s2); sig2.exploreSinceWrite != 20 || sig2.verified {
		t.Fatalf("写后非验证 shell 应计探索: %+v", sig2)
	}
}

// 批 P:硬卡死也不停轮——同类失败连击走满阶梯到强纠正,注入具体
// 下一步后继续生成;监听永不终止单机器人会话。
func TestBotWatchErrorStreakCorrectsNeverStops(t *testing.T) {
	now := time.Now()
	var tools []*ToolCall
	for i := 0; i < 3; i++ {
		tools = append(tools, &ToolCall{
			ID: fmt.Sprint(i), Name: "edit_file", Args: `{"path":"a"}`,
			State: ToolFailed, Result: "ESCHEMA: 缺 new",
		})
	}
	a := &App{
		Bots:     []*Bot{{ID: 1, Name: "程序员"}},
		Sessions: []*Session{runningSession(1, 1, tools)},
	}
	a.Sessions[0].Updated = now
	cfg := DefaultWatchConfig()
	for _, at := range []time.Duration{0, 3 * time.Minute, 6 * time.Minute} {
		a.Sessions[0].Updated = now.Add(at)
		if got := a.scanBotSessions(now.Add(at), cfg); got != 1 {
			t.Fatalf("第 %v 应干预 1 次,实际 %d", at, got)
		}
	}
	evs := a.Sessions[0].WatchEvents
	last := evs[len(evs)-1]
	if last.Level != "correct" {
		t.Fatalf("硬卡死第三级应 correct 强纠正: %+v", evs)
	}
	if !a.Sessions[0].Running() {
		t.Fatal("监听不得停轮,强纠正后应继续生成")
	}
	for _, want := range []string{"强纠正", "不要原样重试", "blocked"} {
		if !strings.Contains(last.Text, want) {
			t.Fatalf("强纠正应含 %q: %s", want, last.Text)
		}
	}
	// 阶梯封顶 correct:再扫描仍注入强纠正,不停轮。
	a.Sessions[0].Updated = now.Add(9 * time.Minute)
	if got := a.scanBotSessions(now.Add(9*time.Minute), cfg); got != 1 {
		t.Fatalf("封顶后应继续强纠正,实际 %d", got)
	}
	if evs := a.Sessions[0].WatchEvents; evs[len(evs)-1].Level != "correct" || !a.Sessions[0].Running() {
		t.Fatalf("封顶 correct 且不停轮: %+v", evs)
	}
}

// 批 P:强纠正带 plan 剩余步作主线下一步,任务接近完成时不终止。
func TestBotWatchCorrectCarriesPlanRemainder(t *testing.T) {
	now := time.Now()
	sess := runningSession(1, 1, exploreTools(20))
	sess.Updated = now
	sess.Todo = &Todo{Title: "ftp 改 sftp", Updated: now, Steps: []TodoStep{
		{Content: "核对半成品", Status: "completed"},
		{Content: "补齐 UI 接线", Status: "completed"},
		{Content: "清理残留", Status: "completed"},
		{Content: "运行构建测试并汇报", Status: "in_progress"},
	}}
	a := &App{Bots: []*Bot{{ID: 1, Name: "程序员"}}, Sessions: []*Session{sess}}
	cfg := DefaultWatchConfig()
	for _, at := range []time.Duration{0, 3 * time.Minute, 6 * time.Minute} {
		sess.Updated = now.Add(at)
		if got := a.scanBotSessions(now.Add(at), cfg); got != 1 {
			t.Fatalf("第 %v 应干预 1 次,实际 %d", at, got)
		}
	}
	evs := sess.WatchEvents
	last := evs[len(evs)-1]
	if last.Level != "correct" || !sess.Running() {
		t.Fatalf("应强纠正且不停轮: %+v running=%v", last, sess.Running())
	}
	for _, want := range []string{"3/4", "运行构建测试并汇报", "不终止任务"} {
		if !strings.Contains(last.Text, want) {
			t.Fatalf("强纠正应含 %q: %s", want, last.Text)
		}
	}
}

// 批 V:同因 correct 最多注入 2 次,之后慢路抑制(快路硬闸已收窄);不停轮。
func TestBotWatchCorrectSameTextDedup(t *testing.T) {
	now := time.Now()
	a := &App{
		Bots:     []*Bot{{ID: 1, Name: "程序员"}},
		Sessions: []*Session{runningSession(1, 1, exploreTools(40))},
	}
	cfg := DefaultWatchConfig()
	// hint/warning/correct 后继续同信号扫描:探索数不变,correct 文案同文。
	for i := 0; i < 8; i++ {
		at := now.Add(time.Duration(i*3) * time.Minute)
		a.Sessions[0].Updated = at
		want := 1
		if i >= 4 {
			want = 0 // hint/warning/correct×2 后同因抑制
		}
		if got := a.scanBotSessions(at, cfg); got != want {
			t.Fatalf("第 %d 次扫描应干预 %d 次,实际 %d", i, want, got)
		}
	}
	counts := map[string]int{}
	for _, ev := range a.Sessions[0].WatchEvents {
		counts[ev.Text]++
		if counts[ev.Text] > 2 {
			t.Fatalf("同文注入超过 2 次: %q x%d", ev.Text, counts[ev.Text])
		}
	}
	evs := a.Sessions[0].WatchEvents
	last := evs[len(evs)-1]
	if last.Level != "correct" || !a.Sessions[0].Running() {
		t.Fatalf("封顶 correct 且不停轮: %+v", last)
	}
	corrects := 0
	for _, ev := range evs {
		if ev.Level == "correct" {
			corrects++
		}
	}
	if corrects != 2 {
		t.Fatalf("同因 correct 应恰注入 2 次,实际 %d", corrects)
	}
}

// 批 R 慢路指定派单:探索超阈值升 correct 且本轮未派过 subagent,
// 强纠正指定立即派 explore(prompt 按 plan 第一步);本轮已派过则
// 不指定。hint/warning 不指定,只在强纠正指定。
func TestBotWatchCorrectDesignatesExploreDispatch(t *testing.T) {
	now := time.Now()
	sess := runningSession(1, 1, exploreTools(20))
	sess.Updated = now
	sess.Todo = &Todo{Title: "ftp 改 sftp", Updated: now, Steps: []TodoStep{
		{Content: "盘点 ftp 调用点", Status: "in_progress", Acceptance: "列出文件清单"},
		{Content: "落盘 sftp 实现"},
	}}
	a := &App{Bots: []*Bot{{ID: 1, Name: "kako"}}, Sessions: []*Session{sess}}
	cfg := DefaultWatchConfig()
	for _, at := range []time.Duration{0, 3 * time.Minute, 6 * time.Minute} {
		sess.Updated = now.Add(at)
		if got := a.scanBotSessions(now.Add(at), cfg); got != 1 {
			t.Fatalf("第 %v 应干预 1 次,实际 %d", at, got)
		}
	}
	evs := sess.WatchEvents
	if strings.Contains(evs[0].Text, "指定动作") || strings.Contains(evs[1].Text, "指定动作") {
		t.Fatal("hint/warning 不应指定派单")
	}
	last := evs[len(evs)-1]
	if last.Level != "correct" || !sess.Running() {
		t.Fatalf("应强纠正且不停轮: %+v", last)
	}
	for _, want := range []string{"指定动作", `agent="explore"`, "盘点 ftp 调用点", "列出文件清单"} {
		if !strings.Contains(last.Text, want) {
			t.Fatalf("强纠正应指定派单且 prompt 按 plan 第一步,缺 %q: %s", want, last.Text)
		}
	}
	// 本轮已派过 subagent:信号识别且不再指定。
	tools := append(exploreTools(20), &ToolCall{ID: "sub", Name: "subagent", State: ToolDone})
	sig := botWatchScanSignals(runningSession(2, 1, tools))
	if !sig.subagentDispatched {
		t.Fatal("本轮派过 subagent 应被信号识别")
	}
	text := botWatchText(&Bot{Name: "kako"}, sess, sig, []string{WatchReasonExploreOnly}, "correct")
	if strings.Contains(text, "指定动作") {
		t.Fatalf("已派过不应再指定派单: %s", text)
	}
	if !strings.Contains(text, "先 plan_update 同步当前步") {
		t.Fatalf("correct 应要求先 plan_update 同步再继续: %s", text)
	}
}

// 批 V 慢路同口径:草稿后只读 shell 算探索、plan_update 减半、
// 总量累计不清零、中性工具不计。
func TestBotWatchCumulativeV(t *testing.T) {
	tools := exploreTools(16)
	tools = append(tools,
		&ToolCall{ID: "w", Name: "write_file", State: ToolDone},
		&ToolCall{ID: "ro1", Name: "run_shell", Args: `{"command":"Select-String Quit tray.go"}`, State: ToolDone},
		&ToolCall{ID: "ro2", Name: "run_shell", Args: `{"command":"Get-Content tray.go"}`, State: ToolDone},
		&ToolCall{ID: "ask", Name: "ask_user", State: ToolDone},
	)
	sig := botWatchScanSignals(runningSession(1, 1, tools))
	if sig.exploreSinceWrite != 2 || sig.exploreTotal != 18 {
		t.Fatalf("草稿后只读 shell 应计探索且总量累计: since=%d total=%d", sig.exploreSinceWrite, sig.exploreTotal)
	}
	tools = append(tools, &ToolCall{ID: "pu", Name: "plan_update", State: ToolDone})
	sig = botWatchScanSignals(runningSession(1, 1, tools))
	if sig.exploreSinceWrite != 1 || sig.exploreTotal != 18 {
		t.Fatalf("plan_update 应减半不清总量: since=%d total=%d", sig.exploreSinceWrite, sig.exploreTotal)
	}
	if botWatchIsVerifyShell("run_shell", `{"command":"git log --oneline"}`, 3) {
		t.Fatal("写入后只读 shell 不算验证")
	}
}
