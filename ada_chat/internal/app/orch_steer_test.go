package app

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func steerTestTask(t *testing.T) (*App, *Bot, *Bot, *Orchestration, *BotTask, *injectEngine) {
	t.Helper()
	a, leader, member, orch := botTaskFixture(t)
	eng := &injectEngine{}
	a.Engine = eng
	task, err := a.BotTaskAssign(leader.ID, member.ID, "修复登录错误码", "范围：错误码统一；验收：覆盖 4xxx 与 5xxx。", "steer-test", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	return a, leader, member, orch, task, eng
}

// TestBotTaskSteerInjectsLeaderWarning 守住 leader 的纠偏入口：注入进入正确任务会话
// 的当前回合、带明确的 leader 警告来源，并留下提示次数。
func TestBotTaskSteerInjectsLeaderWarning(t *testing.T) {
	a, leader, member, _, task, eng := steerTestTask(t)
	msg := "你正在改与本任务无关的登录页面布局。立即停止布局改动，只做错误码统一并补测试。"
	if err := a.BotTaskSteer(leader.ID, task.ID, SteerWarning, msg); err != nil {
		t.Fatalf("leader 警告注入失败: %v", err)
	}
	if eng.sessionID != task.SessionID || !strings.Contains(eng.text, msg) ||
		!strings.Contains(eng.text, "leader 警告") {
		t.Fatalf("没有把警告注入任务会话或正文不对: session=%d text=%q", eng.sessionID, eng.text)
	}
	s := a.SessionByID(task.SessionID)
	var got *Part
	for _, m := range s.Messages {
		for i := range m.Parts {
			if m.Parts[i].Kind == PartContext && m.Parts[i].Text == "leader 警告" {
				got = &m.Parts[i]
			}
		}
	}
	if got == nil || !strings.Contains(got.Detail, msg) {
		t.Fatalf("任务会话缺少可回看的 leader 警告上下文行: %+v", got)
	}
	after := a.BotTaskByID(task.ID)
	if after.SteerCount != 1 || after.LastSteerAt.IsZero() {
		t.Fatalf("纠偏次数/时间没有记录: %+v", after)
	}
	if err := a.BotTaskSteer(leader.ID, task.ID, "", "下次先跑测试再汇报。"); err != nil {
		t.Fatalf("level 缺省应等同 hint: %v", err)
	}
	after = a.BotTaskByID(task.ID)
	if after.SteerCount != 2 {
		t.Fatalf("第二次提示后计数应为 2: %+v", after)
	}
	if !strings.Contains(eng.text, "【leader 提示】") {
		t.Fatalf("缺省 level 的注入应为提示: %q", eng.text)
	}

	// 权限和状态错误都不能向引擎发注入。
	if err := a.BotTaskSteer(member.ID, task.ID, SteerHint, "越权"); err == nil {
		t.Fatal("非 leader 不能注入")
	}
	if err := a.BotTaskSteer(leader.ID, task.ID, "fatal", "x"); err == nil {
		t.Fatal("非法 level 应报错")
	}
	if err := a.BotTaskSteer(leader.ID, task.ID, SteerHint, " "); err == nil {
		t.Fatal("空消息应报错")
	}
	if err := a.BotTaskSteer(leader.ID, 999999, SteerHint, "x"); err == nil {
		t.Fatal("不存在的任务应报错")
	}
	if after := a.BotTaskByID(task.ID); after.SteerCount != 2 {
		t.Fatalf("被拒绝的调用不应增加计数: %d", after.SteerCount)
	}
}

// TestBotTaskGroupEndedOrUnsupportedSteer 守住失败路径：任务结束后/尚未开始时不能
// 注入；插入上下文失败时返回错且不增加 SteerCount。
func TestBotTaskGroupEndedOrUnsupportedSteer(t *testing.T) {
	a, leader, member, _, task, eng := steerTestTask(t)
	// 已结束的任务。
	task.Status = BotTaskDone
	if err := a.BotTaskSteer(leader.ID, task.ID, SteerWarning, "太晚了"); err == nil ||
		!strings.Contains(err.Error(), "已结束") {
		t.Fatalf("已结束任务应拒绝纠偏: %v", err)
	}
	task.Status = BotTaskRunning
	// 模拟任务刚好收尾、session/inject 已无法送达。
	eng.err = errors.New("当前没有运行中的回合")
	if err := a.BotTaskSteer(leader.ID, task.ID, SteerHint, "重试"); err == nil ||
		!strings.Contains(err.Error(), "提示未送达") {
		t.Fatalf("注入失败应返回提示未送达: %v", err)
	}
	if task.SteerCount != 0 {
		t.Fatalf("失败的注入不应计数: %d", task.SteerCount)
	}
	// 另一个排队任务还没有会话，不能注入。机器人等换进程时派来的任务会排队。
	a.Bots[1].restartPending = true
	queued, err := a.BotTaskAssign(leader.ID, member.ID, "排队任务", "x", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if queued.Status != BotTaskQueued {
		t.Fatalf("等换进程时同成员的新任务应排队: %+v", queued)
	}
	if err := a.BotTaskSteer(leader.ID, queued.ID, SteerHint, "等会再改"); err == nil ||
		!strings.Contains(err.Error(), "还没有开始执行") {
		t.Fatalf("排队任务应拒绝纠偏: %v", err)
	}
}

// TestBotTaskProgressShowsLiveState 守住监控视角：状态、实时耗时、最新正文、
// 最近工具和空闲时间来自正在执行的任务会话，不是最终结果。
func TestBotTaskProgressShowsLiveState(t *testing.T) {
	a, leader, member, orch, task, _ := steerTestTask(t)
	s := a.SessionByID(task.SessionID)
	if s == nil {
		t.Fatal("任务会话不存在")
	}
	m := s.Messages[len(s.Messages)-1]
	if m.Role != RoleAssistant || !m.Streaming {
		t.Fatalf("任务开始后应有 streaming assistant 消息: %+v", m)
	}
	m.Text = "正在统一错误码，范围只限 src/login 的错误分支。"
	m.Parts = append(m.Parts, Part{Kind: PartText, Text: m.Text})
	m.Tools = []*ToolCall{
		{Name: "read_file", State: ToolDone, Args: `{"path":"src/login.tsx"}`, Result: "ok"},
		{Name: "run_shell", State: ToolRunning, Args: `{"command":"go test ./..."}`},
	}
	s.Updated = a.now().Add(-3 * time.Minute)
	p, err := a.BotTaskProgress(orch.LeaderID, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if p.TaskID != task.ID || p.Status != BotTaskRunning || p.BotID != member.ID ||
		p.BotName != member.Name || p.Title != task.Title {
		t.Fatalf("progress 基础字段不对: %+v", p)
	}
	if p.Progress != m.Text || !strings.Contains(p.Progress, "正在统一错误码") {
		t.Fatalf("应返回最新正文片段: %q", p.Progress)
	}
	if len(p.Tools) != 2 || p.Tools[1].Name != "run_shell" || p.Tools[1].State != "running" ||
		!strings.Contains(p.Tools[1].Detail, "go test") {
		t.Fatalf("最近工具不对: %+v", p.Tools)
	}
	if p.IdleSeconds < 170 {
		t.Fatalf("应反映长时间没有新活动: idle=%d", p.IdleSeconds)
	}
	if p.SteerCount != 0 {
		t.Fatalf("还没提醒时 SteerCount 应为 0: %+v", p)
	}
	if err := a.BotTaskSteer(leader.ID, task.ID, SteerWarning, "不要改路由表。"); err != nil {
		t.Fatal(err)
	}
	p, err = a.BotTaskProgress(orch.LeaderID, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if p.SteerCount != 1 || p.LastSteerAt.IsZero() {
		t.Fatalf("progress 应带纠偏计数: %+v", p)
	}
	// 完成后的任务仍可读快照；最终结果要用 bot_task_result 读取。
	a.BotDelta(member.ID, task.Turn, " 完成并补了测试。")
	a.BotTurnDone(member.ID, task.Turn, "")
	done, err := a.BotTaskProgress(orch.LeaderID, task.ID)
	if err != nil || done.Status != BotTaskDone || !strings.Contains(done.Progress, "完成并补了测试") {
		t.Fatalf("结束后 progress 只作状态快照: %+v %v", done, err)
	}
}
