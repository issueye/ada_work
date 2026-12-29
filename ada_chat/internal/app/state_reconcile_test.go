package app

// 崩溃注入矩阵（重构 2 验收）：在每个写入点模拟杀进程——丢弃 App
// 实例、只留落盘文件（必要时把 state.json 回滚到崩溃前版本）——
// 重启后跨存储对账必须：孤儿 run 可见/可恢复、成功轮次不丢汇报、
// state 与 run 日志不一致以 run 日志为准修复投影、修复明示、
// 不复活用户已删数据、二次重启幂等无事。
//
// 写入点顺序（beginTurn→TurnFinalizer）：
//   W1 投影落盘（用户+占位+契约） → W2 preamble 副作用
//      （workbench 建文件/记忆块 current-task） → W3 run/start
//   W4 checkpoint/tool/done/decision → W5 汇报拼装+deliverable 追加
//      +task 块刷新 → W6 run/report 快照 → W7 artifact → W8 run/end
//   W9 投影落盘（收尾） → W10 任务收尾/收件箱
// 另含存储层写入点：state.json .bak/tmp/rename、workbench 整目录
// 删除、记忆块落盘、state 主+备双损坏。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// reconcileFixture 建机器人+主会话并落投影，nextID 高水位=100。
func reconcileFixture(t *testing.T) (*App, *Session, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	withStatePath(t, path)
	a := New()
	a.Engine = &captureEngine{}
	a.Bots = []*Bot{{ID: 1, Name: "程序员", Workspace: t.TempDir(), State: BotRunning}}
	s := &Session{ID: 10, BotID: 1, Title: "修登录", Kind: SessionKindMain, ExecMode: ExecModeRobot}
	a.Sessions = []*Session{s}
	a.ActiveID = s.ID
	a.nextID = 100
	a.persist()
	return a, s, path
}

func readStateFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func writeStateFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// W1 后、W3 前崩溃：投影有流式占位，run 日志缺席。
func TestCrashMatrixProjectionOnlyNoRunLog(t *testing.T) {
	dir := t.TempDir()
	withStatePath(t, filepath.Join(dir, "state.json"))
	a, s, turn := runTestApp(t)
	a.persist()
	if err := os.Remove(a.RunLogPath(s.ID)); err != nil {
		t.Fatal(err)
	}
	a2 := New()
	m := a2.SessionByID(s.ID).Messages[1]
	if m.Recovery == nil || m.Recovery.State != "recoverable" {
		t.Fatalf("投影在而日志缺席应合成中断断点挂恢复: %+v", m.Recovery)
	}
	if m.Report == nil {
		t.Fatal("中断轮次应补汇报")
	}
	if st, ok := a2.RunStateFor(s.ID, turn); !ok || st.Status != RunInterrupted {
		t.Fatalf("应合成 run/start+interrupted: %+v ok=%v", st, ok)
	}
	if notice := a2.TakeReconcileNotice(); !strings.Contains(notice, "合成中断断点") {
		t.Fatalf("对账修复应明示: %q", notice)
	}
	a2.Engine = &captureEngine{}
	if err := a2.RecoverRun(s.ID, turn); err != nil {
		t.Fatalf("合成断点应可一键恢复: %v", err)
	}
}

// W3 后、投影回滚（.bak/旧投影）:孤儿 run 物化回已有会话。
func TestCrashMatrixOrphanRunInExistingSession(t *testing.T) {
	a, s, _ := reconcileFixture(t)
	brief := &TaskBrief{Goal: "修登录", Kind: "change",
		Deliverables: []BriefItem{{ID: "D1", Text: "修复"}}}
	a.appendRunEvent(RunEvent{
		Type: RunEventStart, SessionID: s.ID, BotID: 1, RunID: 102,
		Goal: "修登录", UserText: "修好登录", Mode: ExecModeRobot, Brief: brief,
	})
	a.appendRunEvent(RunEvent{
		Type: RunEventCheckpoint, SessionID: s.ID, BotID: 1, RunID: 102,
		Label: "计划 1/2", PlanDone: 1, PlanTotal: 2,
	})
	// 杀进程重启：投影里没有这一轮（高水位 100 < runID 102）。
	a2 := New()
	s2 := a2.SessionByID(s.ID)
	if s2 == nil || len(s2.Messages) != 2 {
		t.Fatalf("孤儿轮次应物化用户+助手消息: %+v", s2)
	}
	if s2.Messages[0].Role != RoleUser || s2.Messages[0].Text != "修好登录" {
		t.Fatalf("用户原话应从 run/start 恢复: %+v", s2.Messages[0])
	}
	m := s2.Messages[1]
	if m.ID != 102 || m.Brief == nil || m.Brief.Goal != "修登录" {
		t.Fatalf("孤儿助手消息应带契约快照: %+v", m)
	}
	if m.Recovery == nil || m.Recovery.State != "recoverable" || m.Recovery.PlanDone != 1 {
		t.Fatalf("孤儿中断轮次应可恢复且带断点: %+v", m.Recovery)
	}
	if rep := a2.LastReconcile(); rep == nil || rep.Orphans != 1 {
		t.Fatalf("对账报告应记孤儿数: %+v", rep)
	}
	if a2.nextID < 102 {
		t.Fatalf("nextID 高水位应越过孤儿 id: %d", a2.nextID)
	}
	a2.Engine = &captureEngine{}
	if err := a2.RecoverRun(s.ID, 102); err != nil {
		t.Fatalf("孤儿轮次应可一键恢复: %v", err)
	}
}

// 孤儿会话（会话也不在投影）+ 孤儿机器人（无法物化，明示）。
func TestCrashMatrixOrphanSessionAndUnknownBot(t *testing.T) {
	a, _, _ := reconcileFixture(t)
	a.appendRunEvent(RunEvent{
		Type: RunEventStart, SessionID: 50, BotID: 1, RunID: 102,
		Goal: "孤儿会话任务", UserText: "做孤儿会话任务", Mode: ExecModeRobot,
		Brief: &TaskBrief{Goal: "孤儿会话任务", Kind: "change"},
	})
	a.appendRunEvent(RunEvent{
		Type: RunEventStart, SessionID: 60, BotID: 9, RunID: 202,
		Goal: "无主任务", UserText: "做无主任务", Mode: ExecModeRobot,
	})
	a2 := New()
	s50 := a2.SessionByID(50)
	if s50 == nil || len(s50.Messages) != 2 || s50.Messages[1].Recovery == nil {
		t.Fatalf("孤儿会话应物化并挂恢复: %+v", s50)
	}
	if a2.SessionByID(60) != nil {
		t.Fatal("机器人不在投影的孤儿不应编造会话")
	}
	notice := a2.TakeReconcileNotice()
	if !strings.Contains(notice, "孤儿轮次") || !strings.Contains(notice, "无主任务") ||
		!strings.Contains(notice, "session-60.jsonl") {
		t.Fatalf("无主孤儿应明示目标与日志位置: %q", notice)
	}
	if a2.nextID < 202 {
		t.Fatalf("nextID 应越过无主孤儿 id: %d", a2.nextID)
	}
}

// W4 中途崩溃（checkpoint/tool 已落、投影陈旧）+ 二次重启幂等。
func TestCrashMatrixInterruptedCheckpointIdempotent(t *testing.T) {
	dir := t.TempDir()
	withStatePath(t, filepath.Join(dir, "state.json"))
	a, s, turn := runTestApp(t)
	a.persist()
	a2 := New()
	m := a2.SessionByID(s.ID).Messages[1]
	if m.Recovery == nil || m.Recovery.State != "recoverable" || m.Report == nil {
		t.Fatalf("中断轮次应挂恢复+补汇报: rec=%+v report=%+v", m.Recovery, m.Report)
	}
	deliverable := filepath.Join(a2.TaskWorkbenchDir(1, s.ID), "deliverable.md")
	if n := strings.Count(string(readStateFile(t, deliverable)), "<!-- turn:"); n != 1 {
		t.Fatalf("deliverable 核对段应只一份，实际 %d", n)
	}
	// 二次重启：对账无事可做，不重复明示、不重复追加。
	a3 := New()
	if notice := a3.TakeReconcileNotice(); notice != "" {
		t.Fatalf("二次重启对账应幂等无明示，实际: %q", notice)
	}
	if n := strings.Count(string(readStateFile(t, deliverable)), "<!-- turn:"); n != 1 {
		t.Fatalf("二次重启不应重复追加 deliverable，实际 %d 份", n)
	}
	if st, _ := a3.RunStateFor(s.ID, turn); st.Status != RunInterrupted {
		t.Fatalf("状态应保持 interrupted: %+v", st)
	}
}

// W5 后、W6 前崩溃：deliverable/task 块已写，汇报快照与 end 未落。
func TestCrashMatrixDeliverableWrittenNoSnapshot(t *testing.T) {
	dir := t.TempDir()
	withStatePath(t, filepath.Join(dir, "state.json"))
	a, s, _ := runTestApp(t)
	stale := readStateFile(t, filepath.Join(dir, "state.json"))
	a.BotDelta(1, s.Messages[1].ID, "已定位问题，正在修。")
	a.finalizeExecReport(s, s.Messages[1], "进程中断")
	// 崩溃：投影回滚到 finalize 前，deliverable 已落盘保留。
	writeStateFile(t, filepath.Join(dir, "state.json"), stale)
	a2 := New()
	m := a2.SessionByID(s.ID).Messages[1]
	if m.Recovery == nil || m.Report == nil {
		t.Fatalf("应挂恢复并重建汇报: rec=%+v report=%+v", m.Recovery, m.Report)
	}
	deliverable := filepath.Join(a2.TaskWorkbenchDir(1, s.ID), "deliverable.md")
	if n := strings.Count(string(readStateFile(t, deliverable)), "<!-- turn:"); n != 1 {
		t.Fatalf("deliverable 已有核对段不应重复追加，实际 %d 份", n)
	}
}

// W6 后、W8 前崩溃：汇报快照在、run/end 缺席，结局以快照为准。
func TestCrashMatrixReportSnapshotNoEnd(t *testing.T) {
	dir := t.TempDir()
	withStatePath(t, filepath.Join(dir, "state.json"))
	a, s, turn := runTestApp(t)
	stale := readStateFile(t, filepath.Join(dir, "state.json"))
	a.BotDelta(1, turn, "登录已修复并验证通过。")
	m := s.Messages[1]
	a.finalizeExecReport(s, m, "")
	a.recordRunReport(s, m, RunDone, "")
	writeStateFile(t, filepath.Join(dir, "state.json"), stale)
	a2 := New()
	m2 := a2.SessionByID(s.ID).Messages[1]
	if m2.Recovery != nil || m2.Failed {
		t.Fatalf("快照结局 done 不应挂恢复/标失败: rec=%+v failed=%v", m2.Recovery, m2.Failed)
	}
	if m2.Report == nil || !strings.Contains(m2.Report.Conclusion, "登录已修复") {
		t.Fatalf("汇报应按快照恢复: %+v", m2.Report)
	}
	if !strings.Contains(m2.Text, "登录已修复并验证通过") {
		t.Fatalf("正文应按快照恢复: %q", m2.Text)
	}
	if st, _ := a2.RunStateFor(s.ID, turn); st.Status != RunDone {
		t.Fatalf("对账应补记 run/end: %+v", st)
	}
	if notice := a2.TakeReconcileNotice(); !strings.Contains(notice, "汇报快照") {
		t.Fatalf("补记应明示: %q", notice)
	}
}

// W8 后、W9 前崩溃：run/end 已落、投影陈旧。成功不丢汇报，
// 失败/停止同样以日志为准。
func TestCrashMatrixTerminalEndStaleProjection(t *testing.T) {
	t.Run("done", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "state.json")
		withStatePath(t, path)
		a, s, turn := runTestApp(t)
		stale := readStateFile(t, path)
		a.BotDelta(1, turn, "登录已修复，go test 全绿。")
		a.BotTurnDone(1, turn, "")
		writeStateFile(t, path, stale) // 崩溃在收尾投影落盘前
		a2 := New()
		m := a2.SessionByID(s.ID).Messages[1]
		if m.Recovery != nil || m.Failed || m.Streaming {
			t.Fatalf("成功轮次不应变中断: rec=%+v failed=%v streaming=%v", m.Recovery, m.Failed, m.Streaming)
		}
		if m.Report == nil || !strings.Contains(m.Report.Conclusion, "登录已修复") {
			t.Fatalf("成功轮次重启不丢汇报: %+v", m.Report)
		}
		if !strings.Contains(m.Text, "go test 全绿") {
			t.Fatalf("正文应恢复: %q", m.Text)
		}
	})
	t.Run("failed", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "state.json")
		withStatePath(t, path)
		a, s, turn := runTestApp(t)
		stale := readStateFile(t, path)
		a.BotTurnFailed(1, turn, "400 参数错误")
		writeStateFile(t, path, stale)
		a2 := New()
		m := a2.SessionByID(s.ID).Messages[1]
		if !m.Failed || m.Recovery != nil || m.Report == nil {
			t.Fatalf("失败轮次应按日志修复: failed=%v rec=%+v report=%+v", m.Failed, m.Recovery, m.Report)
		}
	})
	t.Run("stopped", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "state.json")
		withStatePath(t, path)
		a, s, _ := runTestApp(t)
		stale := readStateFile(t, path)
		if !a.StopTurn() {
			t.Fatal("StopTurn 应成功")
		}
		writeStateFile(t, path, stale)
		a2 := New()
		m := a2.SessionByID(s.ID).Messages[1]
		if m.Recovery != nil || m.Report == nil || !strings.Contains(m.Text, "已停止") {
			t.Fatalf("停止轮次应按日志修复: rec=%+v report=%+v text=%q", m.Recovery, m.Report, m.Text)
		}
	})
}

// W9 后崩溃：投影已是收尾版，对账无事、汇报原样。
func TestCrashMatrixFinalPersistedNoRepair(t *testing.T) {
	dir := t.TempDir()
	withStatePath(t, filepath.Join(dir, "state.json"))
	a, s, turn := runTestApp(t)
	a.BotDelta(1, turn, "完成。")
	a.BotTurnDone(1, turn, "")
	a2 := New()
	if notice := a2.TakeReconcileNotice(); notice != "" {
		t.Fatalf("正常收尾重启对账应无明示: %q", notice)
	}
	m := a2.SessionByID(s.ID).Messages[1]
	if m.Report == nil || m.Text != "完成。" {
		t.Fatalf("汇报/正文应原样: text=%q report=%+v", m.Text, m.Report)
	}
}

// 存储层：主文件损坏、.bak 是旧投影，备份之后的孤儿轮次补齐。
func TestCrashMatrixCorruptMainBakOlder(t *testing.T) {
	a, s, path := reconcileFixture(t)
	bak := readStateFile(t, path)
	a.appendRunEvent(RunEvent{
		Type: RunEventStart, SessionID: s.ID, BotID: 1, RunID: 102,
		Goal: "备份后任务", UserText: "做备份后任务", Mode: ExecModeRobot,
		Brief: &TaskBrief{Goal: "备份后任务", Kind: "change"},
	})
	rep := &ExecReport{Conclusion: "备份后任务已完成"}
	a.appendRunEvent(RunEvent{
		Type: RunEventReport, SessionID: s.ID, BotID: 1, RunID: 102,
		Status: RunDone, Report: rep, FinalText: "备份后任务已完成。",
	})
	a.appendRunEvent(RunEvent{
		Type: RunEventEnd, SessionID: s.ID, BotID: 1, RunID: 102, Status: RunDone,
	})
	writeStateFile(t, path, []byte("{损坏"))
	writeStateFile(t, path+".bak", bak)
	a2 := New()
	s2 := a2.SessionByID(s.ID)
	if s2 == nil || len(s2.Messages) != 2 {
		t.Fatalf("备份投影+孤儿物化应补齐: %+v", s2)
	}
	m := s2.Messages[1]
	if m.Report == nil || m.Report.Conclusion != "备份后任务已完成" || m.Recovery != nil {
		t.Fatalf("孤儿成功轮次汇报应恢复: %+v rec=%+v", m.Report, m.Recovery)
	}
	if notice := a2.TakeReconcileNotice(); !strings.Contains(notice, "备份投影") {
		t.Fatalf("应明示从备份恢复: %q", notice)
	}
}

// 存储层：主+备双损坏，孤儿可见明示、nextID 不撞号。
func TestCrashMatrixCorruptMainAndBak(t *testing.T) {
	a, _, path := reconcileFixture(t)
	a.appendRunEvent(RunEvent{
		Type: RunEventStart, SessionID: 60, BotID: 9, RunID: 202,
		Goal: "双损坏孤儿", UserText: "做双损坏孤儿", Mode: ExecModeRobot,
	})
	writeStateFile(t, path, []byte("{损坏"))
	writeStateFile(t, path+".bak", []byte("{也损坏"))
	a2 := New()
	if len(a2.Bots) != 0 || len(a2.Sessions) != 0 {
		t.Fatalf("投影双损坏不应编造机器人/会话: bots=%d sessions=%d", len(a2.Bots), len(a2.Sessions))
	}
	notice := a2.TakeReconcileNotice()
	if !strings.Contains(notice, "投影缺失或损坏") || !strings.Contains(notice, "双损坏孤儿") {
		t.Fatalf("双损坏应明示投影丢失与孤儿位置: %q", notice)
	}
	if a2.nextID < 202 {
		t.Fatalf("nextID 应越过孤儿: %d", a2.nextID)
	}
}

// 存储层：.tmp 半截残留不参与读取，正常启动无明示。
func TestCrashMatrixTmpHalfWrittenIgnored(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	withStatePath(t, path)
	a, s, turn := runTestApp(t)
	a.BotTurnDone(1, turn, "完成")
	writeStateFile(t, path+".tmp", []byte("{半截"))
	writeStateFile(t, path+".bak.tmp", []byte("{半截"))
	a2 := New()
	if a2.SessionByID(s.ID) == nil {
		t.Fatal("tmp 残留不应影响恢复")
	}
	if notice := a2.TakeReconcileNotice(); notice != "" {
		t.Fatalf("tmp 残留不应触发对账明示: %q", notice)
	}
}

// workbench 整目录被删：按记忆块指针重建宿主段，笔记空壳明示，
// 常驻记忆块内容不被覆盖。
func TestCrashMatrixWorkbenchDeletedRebuild(t *testing.T) {
	dir := t.TempDir()
	withStatePath(t, filepath.Join(dir, "state.json"))
	a, s, turn := runTestApp(t)
	if _, err := a.AppendMemoryBlock(1, BlockUser, "偏好简洁汇报", "用户", 5, ""); err != nil {
		t.Fatal(err)
	}
	a.BotDelta(1, turn, "已修复。")
	a.BotTurnDone(1, turn, "")
	wb := a.TaskWorkbenchDir(1, s.ID)
	if err := os.RemoveAll(wb); err != nil {
		t.Fatal(err)
	}
	a2 := New()
	for _, name := range TaskWorkbenchFiles {
		if _, err := os.Stat(filepath.Join(wb, name)); err != nil {
			t.Fatalf("workbench %s 应重建: %v", name, err)
		}
	}
	plan := string(readStateFile(t, filepath.Join(wb, "plan.md")))
	if !strings.Contains(plan, "修") {
		t.Fatalf("plan.md 应含契约目标: %s", plan)
	}
	deliverable := string(readStateFile(t, filepath.Join(wb, "deliverable.md")))
	if !strings.Contains(deliverable, "<!-- turn:") {
		t.Fatalf("deliverable 应回填汇报核对: %s", deliverable)
	}
	notice := a2.TakeReconcileNotice()
	if !strings.Contains(notice, "工作台") || !strings.Contains(notice, "notes.md") {
		t.Fatalf("workbench 重建与笔记丢失应明示: %q", notice)
	}
	blocks, err := a2.MemoryBlocks(1)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, b := range blocks {
		for _, e := range b.Entries {
			if strings.Contains(e.Text, "偏好简洁汇报") {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("常驻记忆块不应被对账覆盖")
	}
}

// 记忆块常驻：块文件是真相，重启首轮注入，state.json 里没有它。
func TestCrashMatrixMemoryBlockResident(t *testing.T) {
	a, s, path := reconcileFixture(t)
	if _, err := a.AppendMemoryBlock(1, BlockUser, "用户偏好甲", "用户", 5, ""); err != nil {
		t.Fatal(err)
	}
	a.persist()
	if strings.Contains(string(readStateFile(t, path)), "用户偏好甲") {
		t.Fatal("记忆块不应进 state.json 投影")
	}
	a2 := New()
	pre := a2.memoryRecoveryPreamble(a2.SessionByID(s.ID))
	if !strings.Contains(pre, "用户偏好甲") {
		t.Fatalf("重启首轮应注入常驻记忆块: %q", pre)
	}
}

// 用户已删不复活：墓碑（新）与高水位（旧删除无墓碑）两条路。
func TestCrashMatrixDeletedNotResurrected(t *testing.T) {
	t.Run("删会话墓碑", func(t *testing.T) {
		dir := t.TempDir()
		withStatePath(t, filepath.Join(dir, "state.json"))
		a, s, turn := runTestApp(t)
		a.BotTurnDone(1, turn, "完成")
		if _, ok := a.DeleteSession(s.ID); !ok {
			t.Fatal("DeleteSession 应成功")
		}
		a2 := New()
		if a2.SessionByID(s.ID) != nil {
			t.Fatal("已删会话不应被对账复活")
		}
		if notice := a2.TakeReconcileNotice(); notice != "" {
			t.Fatalf("正常删除不应触发对账明示: %q", notice)
		}
	})
	t.Run("删消息墓碑", func(t *testing.T) {
		dir := t.TempDir()
		withStatePath(t, filepath.Join(dir, "state.json"))
		a, s, turn := runTestApp(t)
		a.BotTurnDone(1, turn, "完成")
		a.DeleteMessage(s, turn)
		a2 := New()
		for _, m := range a2.SessionByID(s.ID).Messages {
			if m.ID == turn {
				t.Fatal("已删消息不应被对账复活")
			}
		}
	})
	t.Run("旧删除无墓碑靠高水位", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "state.json")
		withStatePath(t, path)
		a, s, turn := runTestApp(t)
		a.BotTurnDone(1, turn, "完成")
		// 模拟旧版本删除：直接从投影摘消息、落盘（高水位已越过 turn），
		// run 日志无墓碑。
		s.Messages = s.Messages[:1]
		a.persist()
		a2 := New()
		if len(a2.SessionByID(s.ID).Messages) != 1 {
			t.Fatal("旧删除（无墓碑）不应被对账复活")
		}
		if rep := a2.LastReconcile(); rep == nil || rep.Suppressed < 1 {
			t.Fatalf("应计数 suppressed: %+v", rep)
		}
	})
	t.Run("id高水位不回退", func(t *testing.T) {
		dir := t.TempDir()
		withStatePath(t, filepath.Join(dir, "state.json"))
		a, s, turn := runTestApp(t)
		a.BotTurnDone(1, turn, "完成")
		a.DeleteMessage(s, turn)
		a2 := New()
		if a2.id() <= turn {
			t.Fatalf("新 id 不应复用已删轮次 id %d", turn)
		}
	})
}

// 摘要轮：done 快照补应用压缩；中断落失败卡不挂恢复。
func TestCrashMatrixCompact(t *testing.T) {
	t.Run("done补应用", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "state.json")
		withStatePath(t, path)
		a, s, _ := compactFixture(t)
		a.Prefs.HomeRoot = filepath.Join(dir, HomeDirName)
		a.persist()
		card, err := a.RunCompactCommand(1)
		if err != nil {
			t.Fatal(err)
		}
		stale := readStateFile(t, path)
		a.BotTurnDone(1, card.ID, "摘要：mygo 迁移完成，真机验证未完成。")
		writeStateFile(t, path, stale)
		a2 := New()
		s2 := a2.SessionByID(1)
		if s2 == nil || len(s2.Messages) == 0 {
			t.Fatal("会话不应丢")
		}
		first := s2.Messages[0]
		if first.Compact == nil || first.Compact.State != CompactDone ||
			!strings.Contains(first.Text, "摘要：mygo") {
			t.Fatalf("摘要应按快照补应用: %+v text=%q", first.Compact, first.Text)
		}
		if first.Recovery != nil {
			t.Fatal("摘要轮不应挂断点恢复")
		}
		_ = s
	})
	t.Run("中断失败卡", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "state.json")
		withStatePath(t, path)
		a, _, _ := compactFixture(t)
		a.persist()
		card, err := a.RunCompactCommand(1)
		if err != nil {
			t.Fatal(err)
		}
		a2 := New()
		s2 := a2.SessionByID(1)
		var found *Message
		for _, m := range s2.Messages {
			if m.ID == card.ID {
				found = m
			}
		}
		if found == nil || found.Compact == nil || found.Compact.State != CompactFailed {
			t.Fatalf("摘要中断应落失败卡: %+v", found)
		}
		if found.Recovery != nil {
			t.Fatal("摘要轮中断不应挂断点恢复")
		}
		if len(s2.Messages) < 9 {
			t.Fatalf("原文不应丢: %d 条", len(s2.Messages))
		}
	})
}

// W10 前崩溃：编排任务投影还是 running、run 已 done，任务状态
// 以日志为准修复；copy 副本应用不自动重做、明示人工核对。
func TestCrashMatrixBotTaskRepair(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	withStatePath(t, path)
	ws := t.TempDir()
	a := New()
	a.Bots = []*Bot{
		{ID: 1, Name: "leader", Workspace: ws, Orchestration: &Orchestration{
			Workspace: ws, Members: []OrchMember{{BotID: 1, Role: "leader"}, {BotID: 2}},
		}},
		{ID: 2, Name: "成员", Workspace: ws},
	}
	s := &Session{ID: 10, BotID: 2, Title: "任务会话", TaskID: 20, ExecMode: ExecModeAgent,
		Messages: []*Message{
			{ID: 29, Role: RoleUser, Text: "做任务"},
			{ID: 30, Role: RoleAssistant, Text: "", Streaming: true, ExecMode: ExecModeAgent},
		}}
	a.Sessions = []*Session{s}
	a.Tasks = []*BotTask{{
		ID: 20, LeaderID: 1, BotID: 2, SessionID: 10, Turn: 30,
		Title: "任务", Status: BotTaskRunning, CopyPath: filepath.Join(dir, "copy"),
	}}
	a.nextID = 100
	a.persist()
	a.appendRunEvent(RunEvent{
		Type: RunEventStart, SessionID: 10, BotID: 2, RunID: 30,
		UserText: "做任务", Mode: ExecModeAgent,
	})
	a.appendRunEvent(RunEvent{
		Type: RunEventReport, SessionID: 10, BotID: 2, RunID: 30,
		Status: RunDone, FinalText: "任务结果正文",
	})
	a.appendRunEvent(RunEvent{
		Type: RunEventEnd, SessionID: 10, BotID: 2, RunID: 30, Status: RunDone,
	})
	a2 := New()
	task := a2.BotTaskByID(20)
	if task == nil || task.Status != BotTaskDone || task.Result != "任务结果正文" {
		t.Fatalf("任务状态应按 run 日志修复: %+v", task)
	}
	if notice := a2.TakeReconcileNotice(); !strings.Contains(notice, "copy 副本应用未确认") {
		t.Fatalf("副本应用待核对应明示: %q", notice)
	}
}

// 旧日志无快照/无契约字段：汇报按残存投影+日志产物重建并明示。
func TestCrashMatrixLegacyLogNoSnapshot(t *testing.T) {
	a, s, _ := reconcileFixture(t)
	// 投影：流式占位带契约（旧版落盘形状）。
	m := &Message{ID: 102, Role: RoleAssistant, Streaming: true, ExecMode: ExecModeRobot,
		Brief: &TaskBrief{Goal: "旧任务", Kind: "change",
			Deliverables: []BriefItem{{ID: "D1", Text: "产物"}}}}
	s.Messages = append(s.Messages,
		&Message{ID: 101, Role: RoleUser, Text: "做旧任务"}, m)
	a.nextID = 102
	a.persist()
	// 旧日志：只有 start（无 mode/brief）+ artifact + end。
	a.appendRunEvent(RunEvent{Type: RunEventStart, SessionID: s.ID, BotID: 1, RunID: 102,
		Goal: "旧任务", UserText: "做旧任务"})
	a.appendRunEvent(RunEvent{Type: RunEventArtifact, SessionID: s.ID, BotID: 1, RunID: 102,
		Label: "out/report.md"})
	a.appendRunEvent(RunEvent{Type: RunEventEnd, SessionID: s.ID, BotID: 1, RunID: 102,
		Status: RunDone})
	a2 := New()
	m2 := a2.SessionByID(s.ID).Messages[1]
	if m2.Report == nil {
		t.Fatal("旧日志成功轮次应重建汇报")
	}
	if !containsString(m2.Report.Artifacts, "out/report.md") {
		t.Fatalf("日志产物应进重建汇报: %+v", m2.Report.Artifacts)
	}
	joined := strings.Join(m2.Report.Risks, "；")
	if !strings.Contains(joined, "对账按运行日志重建") {
		t.Fatalf("重建汇报应明示可能不完整: %q", joined)
	}
	if m2.Recovery != nil {
		t.Fatal("已完成轮次不应挂恢复")
	}
}

// 首次运行（无 state、无家目录日志）对账静默，不误报损坏。
func TestCrashMatrixFirstLaunchSilent(t *testing.T) {
	dir := t.TempDir()
	withStatePath(t, filepath.Join(dir, "state.json"))
	a := New()
	if notice := a.TakeReconcileNotice(); notice != "" {
		t.Fatalf("首启不应有对账明示: %q", notice)
	}
}

// task 块指针指向已删会话：对账清指针只明示一次，二次重启静默。
func TestCrashMatrixStaleTaskPointerClearedOnce(t *testing.T) {
	a, s, _ := reconcileFixture(t)
	if _, err := a.AppendMemoryBlock(1, BlockTask,
		"当前任务：旧任务；工作台 data/tasks/session-10（plan/notes/errors/deliverable）",
		"宿主", 4, "current-task"); err != nil {
		t.Fatal(err)
	}
	// 模拟旧版本删会话：投影摘会话、指针残留。
	a.Sessions = nil
	a.ActiveID = 0
	a.persist()
	_ = s
	a2 := New()
	if notice := a2.TakeReconcileNotice(); !strings.Contains(notice, "已清指针条目") {
		t.Fatalf("指针失效应明示清掉: %q", notice)
	}
	a3 := New()
	if notice := a3.TakeReconcileNotice(); notice != "" {
		t.Fatalf("指针已清，二次重启应静默: %q", notice)
	}
}
