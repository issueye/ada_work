package app

// 评审中 7 回归：继续文本层核对真发出（无机器人/待发图片/
// 派发失败不报成功不摘提示不污染草稿）、断点恢复守 shared
// 且启动失败保留 checkpoint 入口、弹窗续聊与主轮续派互斥、
// AGENT 轻核对 plan 判定带时间上界。

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// failSendEngine 是派发必失败的引擎（进程没起来类）。
type failSendEngine struct{ captureEngine }

func (e *failSendEngine) Send(*Bot, int, string, int) error {
	return errors.New("进程还没有运行")
}

func continueTestApp(t *testing.T) (*App, *Session, *Message) {
	t.Helper()
	a := New()
	a.Bots = []*Bot{{ID: 1, Name: "程序员", Workspace: t.TempDir(), State: BotRunning}}
	m := &Message{ID: 3, Role: RoleAssistant, ExecMode: ExecModeRobot,
		Recovery: &RunRecovery{State: "unrecoverable", Reason: "日志损坏"},
		Report:   &ExecReport{Unfinished: []string{"写修复"}}}
	s := &Session{ID: 10, BotID: 1, Kind: SessionKindMain, ExecMode: ExecModeRobot,
		Messages: []*Message{m}}
	a.Sessions = []*Session{s}
	a.ActiveID = s.ID
	a.nextID = 100
	// New() 会恢复共享沙箱里先前夹具落盘的收件箱;本夹具
	// 自带机器人/会话,继承的未汇报条目会在收尾时 idle
	// 开消费轮污染消息数,隔离掉。
	a.Inbox = nil
	return a, s, m
}

func TestExecuteContinueVerifiesSend(t *testing.T) {
	// 无机器人：明示拒绝，不摘提示、不消费、不追加消息。
	a, s, m := continueTestApp(t)
	a.Engine = &captureEngine{}
	s.BotID = 0
	if err := a.ExecuteContinue(10, 3); err == nil || !strings.Contains(err.Error(), "没有可用的机器人") {
		t.Fatalf("无机器人应明示拒绝: %v", err)
	}
	if m.Recovery == nil || m.ContinueConsumed || len(s.Messages) != 1 {
		t.Fatalf("无机器人拒绝不应摘提示/消费/追加: %+v msgs=%d", m, len(s.Messages))
	}
	s.BotID = 1
	// 待发图片：拒绝且图片不被继续带走、草稿不被污染。
	a.DraftImages = []ImageAttachment{{Path: "x.png"}}
	if err := a.ExecuteContinue(10, 3); err == nil || !strings.Contains(err.Error(), "待发图片") {
		t.Fatalf("有待发图片应明示拒绝: %v", err)
	}
	if len(a.DraftImages) != 1 || a.Draft != "" || m.Recovery == nil {
		t.Fatalf("拒绝不应带走图片/污染草稿/摘提示: images=%v draft=%q", a.DraftImages, a.Draft)
	}
	a.DraftImages = nil
	// 派发失败：明示返回、回滚追加消息、提示与入口保留可重试。
	a.Engine = &failSendEngine{}
	if err := a.ExecuteContinue(10, 3); err == nil || !strings.Contains(err.Error(), "没有发出去") {
		t.Fatalf("派发失败应明示返回: %v", err)
	}
	if m.Recovery == nil || m.ContinueConsumed || len(s.Messages) != 1 || a.Draft != "" {
		t.Fatalf("派发失败应保留提示/入口且回滚消息: msgs=%d draft=%q", len(s.Messages), a.Draft)
	}
	// 修复后重试成功：真发出才摘提示并消费入口。
	eng := &captureEngine{}
	a.Engine = eng
	if err := a.ExecuteContinue(10, 3); err != nil {
		t.Fatal(err)
	}
	if len(eng.sent) != 1 || m.Recovery != nil || !m.ContinueConsumed {
		t.Fatalf("重试成功应发出并摘提示消费入口: sent=%v", eng.sent)
	}
	// 已消费入口再执行拒绝，不重复派发。
	if err := a.ExecuteContinue(10, 3); err == nil || len(eng.sent) != 1 {
		t.Fatalf("消费后不应重复派发: err=%v sent=%v", err, eng.sent)
	}
}

func TestRecoverRunSharedAndDispatchFailureKeepsCheckpoint(t *testing.T) {
	dir := t.TempDir()
	withStatePath(t, filepath.Join(dir, "state.json"))
	_, s, turn := runTestApp(t)
	a2 := New()
	s2 := a2.SessionByID(s.ID)
	m2 := s2.Messages[1]
	if m2.Recovery == nil || m2.Recovery.State != "recoverable" {
		t.Fatalf("前置应可恢复: %+v", m2.Recovery)
	}
	// shared 互斥：明示拒绝，入口保留，不派发。
	a2.Engine = &captureEngine{}
	a2.Tasks = []*BotTask{{ID: 9, BotID: 1, Status: BotTaskRunning, Isolation: IsolationShared}}
	if err := a2.RecoverRun(s.ID, turn); err == nil || !strings.Contains(err.Error(), "shared") {
		t.Fatalf("shared 期间恢复应明示拒绝: %v", err)
	}
	if m2.Recovery == nil || len(s2.Messages) != 2 {
		t.Fatal("shared 拒绝不应清入口/追加消息")
	}
	a2.Tasks = nil
	// 派发失败：checkpoint 入口保留、状态不记 recovered、可重试。
	a2.Engine = &failSendEngine{}
	if err := a2.RecoverRun(s.ID, turn); err == nil || !strings.Contains(err.Error(), "没有发出去") {
		t.Fatalf("派发失败应明示返回: %v", err)
	}
	if m2.Recovery == nil || m2.ContinueConsumed {
		t.Fatalf("派发失败应保留断点入口: %+v", m2.Recovery)
	}
	// 本次追加的用户+失败助手已回滚（收尾的收件箱汇报可保留，
	// 它不 supersede 入口），计划层仍给一键恢复可重试。
	for _, msg := range s2.Messages {
		if strings.Contains(msg.Text, "机器人没有回答：进程还没有运行") {
			t.Fatalf("派发失败的助手消息应回滚: %+v", msg)
		}
	}
	if plan := a2.ContinuePlanFor(s2, m2); plan.Kind != ContinueRecover {
		t.Fatalf("派发失败后恢复入口应仍在: %+v", plan)
	}
	if st, _ := a2.RunStateFor(s.ID, turn); st.Status == RunRecovered {
		t.Fatal("派发失败不应记 recovered")
	}
	// 修复后重试成功。
	eng := &captureEngine{}
	a2.Engine = eng
	if err := a2.RecoverRun(s.ID, turn); err != nil {
		t.Fatal(err)
	}
	if len(eng.sent) != 1 || m2.Recovery != nil || !m2.ContinueConsumed {
		t.Fatalf("重试恢复应发出并清入口: sent=%v", eng.sent)
	}
}

// 批 4：任务弹窗续聊互斥整删——续聊真运行不阻塞主轮继
// 续入口，主轮运行中弹窗续聊受理入队消费，同子会话另一
// 处运行时续聊转 steer/延后串行，不再拒绝。
func TestDrawerContinueNoMutexWithMainTurn(t *testing.T) {
	eng := &fakeSubagentEngine{}
	a := &App{Engine: eng, Bots: []*Bot{{ID: 1, Name: "程序员"}}}
	card := &ToolCall{ID: "tool-1", Name: "subagent", State: ToolFailed,
		Args:    `{"agent":"explore","description":"安全护栏"}`,
		Details: `{"subagent":{"childSessionId":"child-9","status":"error","transcript":[]}}`}
	m := &Message{ID: 3, Role: RoleAssistant, ExecMode: ExecModeRobot,
		Report: &ExecReport{Unfinished: []string{"子任务未完成"}},
		Tools:  []*ToolCall{card}}
	s := &Session{ID: 7, BotID: 1, ExecMode: ExecModeRobot, Messages: []*Message{m}}
	a.Sessions = []*Session{s}
	// 永久 running 残留（无 LiveSubagent,批3）不挡继续。
	card.State = ToolRunning
	if plan := a.ContinuePlanFor(s, m); plan.Kind == ContinueBlocked {
		t.Fatalf("永久 running 残留不应阻塞继续: %+v", plan)
	}
	// 弹窗续聊真运行（LiveSubagent）：主轮继续入口不阻塞。
	card.LiveSubagent = true
	if plan := a.ContinuePlanFor(s, m); plan.Kind == ContinueBlocked || plan.Label == "" {
		t.Fatalf("弹窗续聊中主轮继续不应阻塞: %+v", plan)
	}
	card.LiveSubagent = false
	// 主轮正在生成：弹窗续聊受理入队并消费续派，不拒绝。
	card.State = ToolFailed
	s.Messages = append(s.Messages,
		&Message{ID: 4, Role: RoleUser, Text: "继续"},
		&Message{ID: 5, Role: RoleAssistant, Streaming: true})
	if err := a.ContinueSubagent(7, 3, "tool-1", "继续查"); err != nil {
		t.Fatalf("主轮运行中弹窗续聊应受理: %v", err)
	}
	if eng.child != "child-9" || eng.text != "继续查" {
		t.Fatalf("续聊应消费投递同一子会话: %+v", eng)
	}
	// 同一子会话已在新一轮卡片运行：续聊不拒绝，消费时寻
	// 址运行中转 steer；本引擎无 steer 通道则延后排队明示，
	// 不并发直写、不 dead 丢消息。
	s.Messages[2].Streaming = false
	s.Messages[2].Tools = []*ToolCall{{ID: "tool-2", Name: "subagent", State: ToolRunning, LiveSubagent: true,
		Details: `{"subagent":{"childSessionId":"child-9","status":"running"}}`}}
	card.State, card.LiveSubagent = ToolRunning, true
	if err := a.ContinueSubagent(7, 3, "tool-1", "再继续查"); err != nil {
		t.Fatalf("同子会话运行中弹窗续聊应受理排队: %v", err)
	}
	found := false
	for _, rec := range s.UserSent {
		if rec.Text == "再继续查" && strings.Contains(rec.Route, "已排入") {
			found = true
		}
	}
	if !found {
		t.Fatalf("延后续聊气泡应明示已排入: %+v", s.UserSent)
	}
}

func TestAgentCheckPlanWindowUpperBound(t *testing.T) {
	a := &App{}
	now := time.Now()
	// 本轮未完步在窗内、下一轮更新的未完步在窗外：旧轮核对
	// 只报本轮，不误报下一轮（无上界时会报 2 步）。
	s := &Session{ID: 1, ExecMode: ExecModeAgent, Todo: &Todo{Steps: []TodoStep{
		{Content: "本轮未完", Status: "in_progress", UpdatedAt: now.Add(-30 * time.Minute)},
		{Content: "下一轮未完", Status: "pending", UpdatedAt: now.Add(-5 * time.Minute)},
	}}}
	m := &Message{ID: 3, Role: RoleAssistant, ExecMode: ExecModeAgent,
		At: now.Add(-time.Hour), Elapsed: 40 * time.Minute}
	s.Messages = []*Message{m,
		{ID: 4, Role: RoleUser, At: now.Add(-10 * time.Minute)},
		{ID: 5, Role: RoleAssistant, ExecMode: ExecModeAgent, At: now.Add(-10 * time.Minute)}}
	got := a.AgentTurnCheck(s, m)
	if got == nil || !strings.Contains(got.Summary, "plan 未完 1 步") ||
		!strings.Contains(strings.Join(got.Lines, "\n"), "本轮未完") ||
		strings.Contains(strings.Join(got.Lines, "\n"), "下一轮未完") {
		t.Fatalf("plan 核对应带时间上界只认本轮: %+v", got)
	}
	// 本轮步被下一轮完成（UpdatedAt 移到窗外）：不再归本轮，
	// 核对不拿后续状态冒充本轮判定（步归完成它的那一轮）。
	s.Todo.Steps[0].Status = "completed"
	s.Todo.Steps[0].UpdatedAt = now.Add(-5 * time.Minute)
	s.Todo.Steps = s.Todo.Steps[:1]
	if got = a.AgentTurnCheck(s, m); got != nil {
		t.Fatalf("窗外更新的步不应进本轮核对: %+v", got)
	}
}
