package app

import (
	"fmt"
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

// 只探索场景:慢路在熔断前注入 hint,阶梯 hint→warning→paused,事件落盘。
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
		t.Fatalf("第三级应 paused,实际 %d", got)
	}
	evs = a.Sessions[0].WatchEvents
	if evs[len(evs)-1].Level != "paused" {
		t.Fatalf("第三级应是 paused: %+v", evs)
	}
	if a.Sessions[0].Running() {
		t.Fatal("paused 应停掉本轮")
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
	for _, want := range []string{"12 步", "16 步", "paused"} {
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
