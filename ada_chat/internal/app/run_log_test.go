package app

// 批 B 验收构造：执行中模拟杀进程（丢弃 App 实例、只留落盘文件）
// → 重启恢复继续；已完成写入带幂等键明示跳过不重复；不可恢复
// 明示原因且会话不丢。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type captureEngine struct {
	sent []string
}

func (e *captureEngine) Start(*Bot) error { return nil }
func (e *captureEngine) Stop(int) error   { return nil }
func (e *captureEngine) Send(_ *Bot, _ int, text string, _ int) error {
	e.sent = append(e.sent, text)
	return nil
}
func (e *captureEngine) Cancel(int, int) error                   { return nil }
func (e *captureEngine) Close() error                            { return nil }
func (e *captureEngine) Approve(int, string, bool, string) error { return nil }

// runTestApp 建一个机器人+主会话并发出一轮，停在执行中途：
// plan 1/2、write_file 已完成、read_file 已完成、审批已通过。
// 返回 app、会话、turn id。调用方丢弃 app 即模拟杀进程。
func runTestApp(t *testing.T) (*App, *Session, int) {
	t.Helper()
	ws := t.TempDir()
	a := New()
	eng := &captureEngine{}
	a.Engine = eng
	a.Bots = []*Bot{{ID: 1, Name: "程序员", Workspace: ws, State: BotRunning}}
	s := &Session{ID: 10, BotID: 1, Title: "修登录", Kind: SessionKindMain, ExecMode: ExecModeRobot}
	a.Sessions = []*Session{s}
	a.ActiveID = s.ID
	a.nextID = 100
	a.Draft = "修好登录并写文件"
	a.Send()
	if len(s.Messages) != 2 || !s.Messages[1].Streaming {
		t.Fatalf("发送后应有流式中的 assistant 轮次: %+v", s.Messages)
	}
	turn := s.Messages[1].ID
	a.BotTodo(1, turn, Todo{Title: "修登录", Steps: []TodoStep{
		{Content: "定位问题", Status: "completed", Evidence: "go test 复现", BriefRefs: []string{"A1"}},
		{Content: "写修复并验证", Status: "in_progress", BriefRefs: []string{"D1"}},
	}})
	a.BotTool(1, turn, ToolEvent{ID: "t1", Name: "write_file", Status: "running",
		Args: `{"path":"login.go","content":"package login\n"}`})
	a.BotTool(1, turn, ToolEvent{ID: "t1", Name: "write_file", Status: "ok",
		Args: `{"path":"login.go","content":"package login\n"}`, Text: "written"})
	a.BotTool(1, turn, ToolEvent{ID: "t2", Name: "read_file", Status: "ok",
		Args: `{"path":"main.go"}`, Text: "package main"})
	a.BotApproval(1, turn, Approval{ID: "ap-1", Op: "shell", Target: "go test ./..."})
	if err := a.DecideApproval("ap-1", true, ""); err != nil {
		t.Fatal(err)
	}
	return a, s, turn
}

func TestRunRecoveryAfterKillAndRestart(t *testing.T) {
	dir := t.TempDir()
	withStatePath(t, filepath.Join(dir, "state.json"))
	a, s, turn := runTestApp(t)

	// 执行中日志已落盘：run/start、checkpoint、tool、decision 都在。
	st, ok := a.RunStateFor(s.ID, turn)
	if !ok || st.Status != RunRunning {
		t.Fatalf("执行中 RunState 应为 running: %+v ok=%v", st, ok)
	}
	if st.Checkpoints < 3 || st.PlanDone != 1 || st.PlanTotal != 2 || st.ToolsDone != 2 {
		t.Fatalf("checkpoint/plan/工具计数不对: %+v", st)
	}
	if len(st.CompletedWrites) != 1 || st.CompletedWrites[0].Key == "" ||
		len(st.CompletedWrites[0].Files) != 1 || st.CompletedWrites[0].Files[0] != "login.go" {
		t.Fatalf("已完成写入应带幂等键与文件: %+v", st.CompletedWrites)
	}
	if len(st.Decisions) != 2 {
		t.Fatalf("审批等待+决定应记 decision 事件: %v", st.Decisions)
	}
	writeKey := st.CompletedWrites[0].Key
	if _, err := os.Stat(a.RunLogPath(s.ID)); err != nil {
		t.Fatalf("运行日志应落在机器人家目录: %v", err)
	}

	// 模拟杀进程+应用重启：丢弃实例，只从 state.json + 运行日志恢复。
	a2 := New()
	s2 := a2.SessionByID(s.ID)
	if s2 == nil || len(s2.Messages) != 2 {
		t.Fatalf("重启后会话不应丢: %+v", s2)
	}
	m2 := s2.Messages[1]
	if m2.Recovery == nil || m2.Recovery.State != "recoverable" {
		t.Fatalf("重启后应挂可恢复提示: %+v", m2.Recovery)
	}
	if m2.Recovery.WritesDone != 1 || m2.Recovery.PlanDone != 1 || m2.Recovery.PlanTotal != 2 {
		t.Fatalf("恢复提示应带断点摘要: %+v", m2.Recovery)
	}
	st2, ok := a2.RunStateFor(s.ID, turn)
	if !ok || st2.Status != RunInterrupted {
		t.Fatalf("重启后 RunState 应为 interrupted: %+v", st2)
	}

	// 一键恢复：新一轮带断点上下文，已完成写入明示跳过。
	eng2 := &captureEngine{}
	a2.Engine = eng2
	if err := a2.RecoverRun(s.ID, turn); err != nil {
		t.Fatalf("RecoverRun: %v", err)
	}
	if len(eng2.sent) != 1 {
		t.Fatalf("恢复应发出一轮续跑: %v", eng2.sent)
	}
	prompt := eng2.sent[0]
	for _, want := range []string{
		"继续上一轮未完成", "最近 checkpoint", "写修复并验证",
		writeKey, "login.go", "不要重复执行",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("恢复提示应含 %q,实际: %s", want, prompt)
		}
	}
	if m2.Recovery != nil {
		t.Fatal("恢复后旧轮次提示应摘掉")
	}
	// recovered 事件等新轮真进展才落(批3:异步初始化失败
	// 要能恢复 checkpoint 入口,不先报假成功)。
	if stOld, _ := a2.RunStateFor(s.ID, turn); stOld.Status == RunRecovered {
		t.Fatal("真进展前旧轮次不应记 recovered")
	}
	// 新一轮标注来源且沿用同一契约。
	last := s2.Messages[len(s2.Messages)-1]
	a2.BotDelta(1, last.ID, "从断点继续")
	if stOld, _ := a2.RunStateFor(s.ID, turn); stOld.Status != RunRecovered {
		t.Fatalf("真进展后旧轮次状态应为 recovered: %+v", stOld)
	}
	if !last.Streaming || last.Brief == nil {
		t.Fatalf("续跑轮次应流式中且带契约: %+v", last)
	}
	if stNew, ok := a2.RunStateFor(s.ID, last.ID); !ok || stNew.FromRun != turn || stNew.Status != RunRunning {
		t.Fatalf("续跑轮次应标注 FromRun: %+v", stNew)
	}
	a2.BotTurnDone(1, last.ID, "已修复并验证")
	if stNew, _ := a2.RunStateFor(s.ID, last.ID); stNew.Status != RunDone {
		t.Fatalf("续跑完成应落 run/end done: %+v", stNew)
	}
}

func TestRunCompletedWriteIdempotentKey(t *testing.T) {
	dir := t.TempDir()
	withStatePath(t, filepath.Join(dir, "state.json"))
	a, s, turn := runTestApp(t)
	st, _ := a.RunStateFor(s.ID, turn)
	key := st.CompletedWrites[0].Key

	// 同一笔写入同键、参数不同是另一笔；重复结果事件不重复计数。
	same := &ToolCall{Name: "write_file", Args: `{"path":"login.go","content":"package login\n"}`}
	if toolIdempotencyKey(same) != key {
		t.Fatal("同工具同参数幂等键应稳定")
	}
	other := &ToolCall{Name: "write_file", Args: `{"path":"login.go","content":"other"}`}
	if toolIdempotencyKey(other) == key {
		t.Fatal("参数不同不应同键")
	}
	a.BotTool(1, turn, ToolEvent{ID: "t1", Name: "write_file", Status: "ok",
		Args: `{"path":"login.go","content":"package login\n"}`, Text: "written"})
	st2, _ := a.RunStateFor(s.ID, turn)
	if len(st2.CompletedWrites) != 1 || st2.ToolsDone != 2 {
		t.Fatalf("重复结果事件不应重复记完成写入: %+v", st2)
	}
	// 恢复提示里这笔写入只列一次。
	prompt := recoveryPrompt(s, s.Messages[1], st2)
	if strings.Count(prompt, key) != 1 {
		t.Fatalf("恢复提示幂等键应只出现一次: %s", prompt)
	}
}

func TestRunUnrecoverableExplicit(t *testing.T) {
	t.Run("工作目录不存在", func(t *testing.T) {
		dir := t.TempDir()
		withStatePath(t, filepath.Join(dir, "state.json"))
		a, s, turn := runTestApp(t)
		ws := a.Bots[0].Workspace
		a.persist()
		if err := os.RemoveAll(ws); err != nil {
			t.Fatal(err)
		}
		a2 := New()
		s2 := a2.SessionByID(s.ID)
		if s2 == nil || len(s2.Messages) != 2 {
			t.Fatal("不可恢复也不能丢会话")
		}
		rec := s2.Messages[1].Recovery
		if rec == nil || rec.State != "unrecoverable" || !strings.Contains(rec.Reason, "工作目录不存在") {
			t.Fatalf("应明示不可恢复原因: %+v", rec)
		}
		if err := a2.RecoverRun(s.ID, turn); err == nil || !strings.Contains(err.Error(), "工作目录不存在") {
			t.Fatalf("RecoverRun 应明示拒绝原因: %v", err)
		}
		if len(s2.Messages) != 2 {
			t.Fatal("恢复失败不应丢消息")
		}
	})

	t.Run("日志中间损坏", func(t *testing.T) {
		dir := t.TempDir()
		withStatePath(t, filepath.Join(dir, "state.json"))
		a, s, _ := runTestApp(t)
		a.persist()
		path := a.RunLogPath(s.ID)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSpace(string(data)), "\n")
		lines = append(lines[:1], append([]string{"{坏行"}, lines[1:]...)...)
		if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		a2 := New()
		rec := a2.SessionByID(s.ID).Messages[1].Recovery
		if rec == nil || rec.State != "unrecoverable" || !strings.Contains(rec.Reason, "损坏") {
			t.Fatalf("日志损坏应明示不可恢复: %+v", rec)
		}
	})

	t.Run("半行尾巴容忍", func(t *testing.T) {
		dir := t.TempDir()
		withStatePath(t, filepath.Join(dir, "state.json"))
		a, s, _ := runTestApp(t)
		a.persist()
		f, err := os.OpenFile(a.RunLogPath(s.ID), os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		// 写入中被杀的半行。
		if _, err := f.WriteString(`{"seq":99,"type":"tool/do`); err != nil {
			t.Fatal(err)
		}
		_ = f.Close()
		a2 := New()
		rec := a2.SessionByID(s.ID).Messages[1].Recovery
		if rec == nil || rec.State != "recoverable" {
			t.Fatalf("半行尾巴应容忍并可恢复: %+v", rec)
		}
	})
}

func TestRunBotKilledWhileAppAlive(t *testing.T) {
	dir := t.TempDir()
	withStatePath(t, filepath.Join(dir, "state.json"))
	a, s, turn := runTestApp(t)
	// 机器人进程被杀，应用还活着：立即挂恢复提示，不等重启。
	a.BotTurnFailed(1, turn, "机器人进程已退出（signal: killed）")
	m := s.Messages[1]
	if m.Recovery == nil || m.Recovery.State != "recoverable" {
		t.Fatalf("进程被杀应立即给恢复提示: %+v", m.Recovery)
	}
	if st, _ := a.RunStateFor(s.ID, turn); st.Status != RunInterrupted {
		t.Fatalf("状态应为 interrupted: %+v", st)
	}
}

func TestRunOrdinaryFailureNoRecovery(t *testing.T) {
	dir := t.TempDir()
	withStatePath(t, filepath.Join(dir, "state.json"))
	a, s, turn := runTestApp(t)
	a.BotTurnFailed(1, turn, "400 参数错误")
	m := s.Messages[1]
	if m.Recovery != nil {
		t.Fatalf("普通失败不应冒充断点恢复: %+v", m.Recovery)
	}
	if st, _ := a.RunStateFor(s.ID, turn); st.Status != RunFailed {
		t.Fatalf("状态应为 failed: %+v", st)
	}
	// 已结束轮次重启后也不挂提示。
	a2 := New()
	if rec := a2.SessionByID(s.ID).Messages[1].Recovery; rec != nil {
		t.Fatalf("已失败轮次重启不应挂恢复提示: %+v", rec)
	}
}
