package app

// 跨存储对账（重构 2：状态所有权定版 + 崩溃对账）。
//
// 定版口径（详见 docs/state-ownership.md）：
//   - run 日志（家目录 runs/session-<id>.jsonl）= 控制面真相：一轮的
//     开始/模式/契约、checkpoint、工具副作用、决定、产物、汇报快照、
//     结局，以它为准；
//   - state.json = 投影：机器人/会话/消息/汇报的展示快照，整份原子写，
//     崩溃后可按 run 日志修复，修复明示、不静默丢数据；
//   - workbench 四文件 = 可丢弃重建的工作记忆：plan/deliverable 宿主
//     段按契约+plan+汇报重建，notes/errors 丢了只重建空壳并明示；
//   - 记忆块（persona/user/project/task）= 常驻真相：文件本身为准，
//     对账永不拿投影覆盖它，只核对 task 块指针指向的 workbench。
//
// 对账在启动 restore 末尾跑一次（reconcileState），输入是投影的 id
// 高水位（savedNextID）与「落盘时还在流式」的消息集：
//   - 孤儿 run（日志有、投影没有，且 runID 高于高水位=投影没来得及
//     落盘）：物化回会话（会话也不在就新建旁聊/主会话），中断的可
//     一键恢复、已结束的带汇报可见；用户已删的（墓碑事件，或 runID
//     不高于高水位）不复活；机器人不在投影里的孤儿无法物化，明示
//     日志位置与目标，不编造机器人；
//   - 成功/失败/停止轮次投影陈旧（落盘时还流式、汇报没进投影）：
//     以 run/report 快照 + run/end 为准恢复正文与汇报，不丢汇报；
//     旧日志无快照时按投影残存记录重建汇报并明示可能不完整；
//   - 中断轮次（有 start 无 end，或投影流式而日志缺席）：补
//     run/interrupted、挂恢复提示、补汇报；
//   - 编排任务状态与 run 结局不一致：以 run 为准修复任务状态/结果，
//     copy 副本应用不自动重做（副作用不明），明示人工核对；
//   - workbench 缺失（被删/崩溃没建完）：对受影响会话与 task 记忆块
//     指针指向的会话重建宿主段，notes/errors 空壳明示；
//   - nextID 高水位越过全部孤儿 id，永不撞号。
//
// 全程不恢复硬闸、不停轮：对账只修投影与挂提示，不阻断启动；
// 任一步失败记进报告明示，会话与日志都保留。

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// ReconcileReport 是一次启动对账的结果：修了什么、孤儿在哪、什么
// 没能修。界面经 TakeReconcileNotice 弹一次，日志留一份。
type ReconcileReport struct {
	// Source 是投影来源：main/bak/legacy/none。
	Source string
	// Repairs 是已执行的投影修复（逐条人话）。
	Repairs []string
	// Orphans 是物化回会话的孤儿轮次数。
	Orphans int
	// Unresolved 是没能自动修、需要用户知道的项（孤儿机器人不在、
	// 日志损坏、副本应用待核对等）。
	Unresolved []string
	// Suppressed 是判定为用户已删/已压缩而未复活的旧轮次数（正常
	// 删除不打扰用户，只计数留档）。
	Suppressed int
}

func (r *ReconcileReport) repair(format string, args ...any) {
	r.Repairs = append(r.Repairs, fmt.Sprintf(format, args...))
}

func (r *ReconcileReport) unresolved(format string, args ...any) {
	r.Unresolved = append(r.Unresolved, fmt.Sprintf(format, args...))
}

// TakeReconcileNotice 取走启动对账明示（界面弹一次）；没有修复与
// 未决项时返回空串，不打扰正常启动。
func (a *App) TakeReconcileNotice() string {
	if a == nil {
		return ""
	}
	msg := a.reconcileNotice
	a.reconcileNotice = ""
	return msg
}

// LastReconcile 返回最近一次启动对账报告（诊断/测试用）。
func (a *App) LastReconcile() *ReconcileReport {
	if a == nil {
		return nil
	}
	return a.lastReconcile
}

// runLogFile 是扫描到的一份 run 日志（机器人家目录下）。
type runLogFile struct {
	BotID     int
	SessionID int
	Path      string
	States    map[int]*RunState
	Seq       int64
	Corrupt   int
}

// scanRunLogs 枚举家目录下全部机器人的 run 日志。家目录不可用或
// 没有日志时返回空——对账退化为只看投影，不报错阻断启动。
func (a *App) scanRunLogs() []runLogFile {
	root := a.HomeRoot()
	if root == "" {
		return nil
	}
	botsDir := filepath.Join(root, "bots")
	botEntries, err := os.ReadDir(botsDir)
	if err != nil {
		return nil
	}
	var out []runLogFile
	for _, be := range botEntries {
		if !be.IsDir() {
			continue
		}
		botID, err := strconv.Atoi(be.Name())
		if err != nil || botID <= 0 {
			continue
		}
		runsDir := filepath.Join(botsDir, be.Name(), "runs")
		entries, err := os.ReadDir(runsDir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			name := e.Name()
			if e.IsDir() || !strings.HasPrefix(name, "session-") || !strings.HasSuffix(name, ".jsonl") {
				continue
			}
			sid, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(name, "session-"), ".jsonl"))
			if err != nil || sid <= 0 {
				continue
			}
			path := filepath.Join(runsDir, name)
			states, seq, corrupt := loadRunLog(path)
			for _, st := range states {
				st.Corrupt = corrupt
			}
			out = append(out, runLogFile{
				BotID: botID, SessionID: sid, Path: path,
				States: states, Seq: seq, Corrupt: corrupt,
			})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].BotID != out[j].BotID {
			return out[i].BotID < out[j].BotID
		}
		return out[i].SessionID < out[j].SessionID
	})
	return out
}

// reconcileState 是启动对账入口。savedNextID 是投影 id 高水位，
// wasStreaming 是投影落盘时还在流式的消息 id 集，source 是投影来源。
func (a *App) reconcileState(savedNextID int, wasStreaming map[int]bool, source string) {
	rep := &ReconcileReport{Source: source}
	a.lastReconcile = rep
	if source == "bak" {
		rep.repair("state.json 不可用，已从备份投影恢复，再按 run 日志对账补齐备份之后轮次")
	} else if source == "legacy" {
		rep.repair("已从旧位置恢复 state 投影，再按 run 日志对账")
	} else if source == "none" {
		rep.unresolved("state.json 投影缺失或损坏且无可用备份：机器人/会话清单无法恢复，家目录 run 日志与记忆块仍在（见下）")
	}
	// source=fresh（首次运行、主文件不存在）：有孤儿日志才明示（投影
	// 被删而家目录还在），无孤儿静默，不把首启误报成损坏。

	files := a.scanRunLogs()
	if source == "fresh" {
		for _, f := range files {
			if len(f.States) > 0 {
				rep.unresolved("state.json 投影不存在但家目录有 run 日志：机器人/会话清单无法恢复，孤儿轮次见下，日志与记忆块保留")
				break
			}
		}
	}
	// 先把扫描结果装进内存重放表：后续 appendRunEvent（补 interrupted/
	// end）与 RunStateFor 都读同一份，不重复读盘、不串 seq。
	a.runMu.Lock()
	if a.runLoaded == nil {
		a.runLoaded = map[int]bool{}
		a.runStates = map[int]map[int]*RunState{}
		a.runSeq = map[int]int64{}
	}
	for _, f := range files {
		if a.runLoaded[f.SessionID] {
			continue
		}
		a.runLoaded[f.SessionID] = true
		a.runStates[f.SessionID] = f.States
		a.runSeq[f.SessionID] = f.Seq
	}
	a.runMu.Unlock()

	// nextID 高水位越过全部日志 id（孤儿/已删都算）：id 永不复用。
	for _, f := range files {
		a.bumpNextID(f.BotID)
		a.bumpNextID(f.SessionID)
		for runID, st := range f.States {
			a.bumpNextID(runID)
			if st != nil {
				a.bumpNextID(st.FromRun)
			}
		}
	}

	touched := map[int]bool{} // 需要重建 workbench 的会话
	seenRun := map[int]bool{} // 已对账的 runID（投影流式无日志判定用）

	for _, f := range files {
		runs := make([]*RunState, 0, len(f.States))
		for _, st := range f.States {
			if st != nil && st.Events > 0 {
				runs = append(runs, st)
			}
		}
		sort.Slice(runs, func(i, j int) bool {
			if !runs[i].Started.Equal(runs[j].Started) {
				return runs[i].Started.Before(runs[j].Started)
			}
			return runs[i].RunID < runs[j].RunID
		})
		for _, st := range runs {
			seenRun[st.RunID] = true
			a.reconcileRun(rep, f, st, savedNextID, wasStreaming, touched)
		}
		if f.Corrupt > 0 {
			rep.unresolved("会话 %d 的 run 日志有 %d 行损坏（%s）：损坏段之后的断点不可信，记录保留", f.SessionID, f.Corrupt, f.Path)
		}
	}

	// 投影流式但日志里没有这一轮：崩溃在 run/start 之前（投影先落盘
	// 的新顺序下是 preamble 阶段），或日志文件被删。合成中断轮次：
	// 按投影里的契约/原话补 run/start+interrupted，挂恢复提示。
	for _, s := range a.Sessions {
		if s == nil {
			continue
		}
		for _, m := range s.Messages {
			if m == nil || m.Role != RoleAssistant || !wasStreaming[m.ID] || seenRun[m.ID] {
				continue
			}
			if m.Compact != nil {
				continue // 摘要轮已由 normalizeMessage 标失败卡，原文不动
			}
			userText := ""
			for i := len(s.Messages) - 1; i >= 0; i-- {
				if s.Messages[i] != nil && s.Messages[i].ID < m.ID && s.Messages[i].Role == RoleUser {
					userText = s.Messages[i].Text
					break
				}
			}
			a.recordRunStart(s, m, userText, 0)
			a.appendRunEvent(RunEvent{
				Type: RunEventInterrupted, SessionID: s.ID, BotID: s.BotID, RunID: m.ID,
				Status: RunInterrupted, Reason: "进程中断（投影已落盘、运行日志未及写入），已按投影合成断点",
			})
			if st, ok := a.RunStateFor(s.ID, m.ID); ok {
				m.Recovery = a.recoveryFor(s, st)
			}
			m.Failed = true
			if NormalizeExecMode(m.ExecMode) == ExecModeRobot && m.Report == nil {
				a.finalizeExecReport(s, m, "进程中断")
			}
			touched[s.ID] = true
			rep.repair("会话 %d 轮次 %d 投影在而运行日志缺席：已合成中断断点并挂恢复提示", s.ID, m.ID)
		}
	}

	// 统一信箱对账（批 1）：claimed 回收、投影重放、run
	// 日志子代理终态合成补发、已删会话标 dead。放在 run
	// 对账之后（卡片/会话物化已定），workbench 重建之前。
	a.reconcileMailbox(rep, files, savedNextID)

	// workbench 重建：受对账触及的会话 + task 记忆块指针指向的会话。
	a.reconcileWorkbenches(rep, touched)
	// 常驻记忆块核对：只读不写，指针失效明示。
	a.reconcileMemoryPointers(rep)

	if len(rep.Repairs) > 0 || len(rep.Unresolved) > 0 {
		// 修复后的投影落盘：下次启动对账应无事可做（幂等）。
		if err := a.SaveState(); err != nil {
			rep.unresolved("对账修复后投影落盘失败（下次启动会再次对账）: %v", err)
		}
		var lines []string
		lines = append(lines, rep.Repairs...)
		lines = append(lines, rep.Unresolved...)
		a.reconcileNotice = strings.Join(lines, "\n")
		log.Printf("启动对账（投影来源 %s）: %s", source, a.reconcileNotice)
	}
}

func (a *App) bumpNextID(id int) {
	if id > a.nextID {
		a.nextID = id
	}
}

// reconcileRun 对账一轮：物化孤儿或按日志修复投影消息。
func (a *App) reconcileRun(rep *ReconcileReport, f runLogFile, st *RunState, savedNextID int, wasStreaming map[int]bool, touched map[int]bool) {
	s := a.SessionByID(f.SessionID)
	var m *Message
	if s != nil {
		if s.BotID != f.BotID {
			rep.unresolved("会话 %d 投影归机器人 %d、run 日志在机器人 %d 家目录：归属不一致，未自动改动（日志 %s）",
				f.SessionID, s.BotID, f.BotID, f.Path)
			return
		}
		for _, x := range s.Messages {
			if x != nil && x.ID == st.RunID {
				m = x
				break
			}
		}
	}
	if m == nil {
		// 孤儿判定：墓碑或 runID 不高于投影高水位 = 用户已删/已压缩/
		// 已重新生成，不复活；高于高水位 = 投影没来得及落盘的崩溃孤儿。
		if st.Tombstoned || st.RunID <= savedNextID {
			rep.Suppressed++
			return
		}
		if a.BotByID(f.BotID) == nil {
			goal := st.Goal
			if goal == "" {
				goal = st.UserText
			}
			rep.unresolved("孤儿轮次（机器人 %d 不在投影里，无法物化会话）：会话 %d 轮次 %d 状态 %s，目标「%s」，日志保留在 %s",
				f.BotID, f.SessionID, st.RunID, runStatusLabel(st), Clip(goal, 80), f.Path)
			return
		}
		s, m = a.materializeOrphanRun(f, st)
		touched[s.ID] = true
		rep.Orphans++
		rep.repair("孤儿轮次已物化回会话 %d（轮次 %d，状态 %s）：投影崩溃前未落盘，按 run 日志恢复",
			f.SessionID, st.RunID, runStatusLabel(st))
		wasStreaming = cloneBoolMap(wasStreaming)
		wasStreaming[m.ID] = true // 物化消息按陈旧投影处理，日志为准
	}
	a.repairMessageFromRun(rep, s, m, st, wasStreaming[m.ID], touched)
	a.repairTaskFromRun(rep, s, m, st)
}

// materializeOrphanRun 把孤儿轮次物化成会话+消息投影。会话不存在时
// 新建（无主会话则为主会话，否则旁聊）；用户原话有则补用户消息
// （id 用 runID-1 的惯例位置，撞号则新分配，不覆盖已有消息）。
func (a *App) materializeOrphanRun(f runLogFile, st *RunState) (*Session, *Message) {
	s := a.SessionByID(f.SessionID)
	if s == nil {
		title := st.Goal
		if title == "" {
			title = st.UserText
		}
		if title == "" {
			title = "恢复的会话"
		}
		s = &Session{
			ID: f.SessionID, BotID: f.BotID, Title: Clip(title, 48),
			Updated: st.Updated, Preview: Clip(title, 88),
		}
		if a.MainSession(f.BotID) == nil {
			s.Kind = SessionKindMain
		} else {
			s.Kind = SessionKindSide
		}
		if mode := NormalizeExecMode(st.Mode); mode != "" {
			s.ExecMode = mode
		}
		a.Sessions = append(a.Sessions, s)
		if a.ActiveID == 0 {
			a.ActiveID = s.ID
		}
	}
	if st.UserText != "" && !st.Compact {
		hasUser := false
		for _, x := range s.Messages {
			if x != nil && x.Role == RoleUser && strings.HasPrefix(x.Text, strings.TrimSuffix(st.UserText, "…")) {
				hasUser = true
				break
			}
		}
		if !hasUser {
			uid := st.RunID - 1
			if uid <= 0 || a.messageIDTaken(uid) {
				uid = a.id()
			}
			s.Messages = append(s.Messages, &Message{
				ID: uid, Role: RoleUser, Text: st.UserText, At: st.Started,
			})
		}
	}
	mode := NormalizeExecMode(st.Mode)
	if mode == "" {
		// 旧日志无模式字段：有契约/目标按机器人模式，无则 AGENT。
		if st.Brief != nil || st.Goal != "" {
			mode = ExecModeRobot
		} else {
			mode = ExecModeAgent
		}
	}
	m := &Message{
		ID: st.RunID, Role: RoleAssistant, At: st.Started,
		ExecMode: mode, Brief: cloneBrief(st.Brief), Text: "（回答未完成）",
	}
	if m.Brief != nil {
		m.Ack = briefAck(m.Brief)
		m.AckFallback = true
	}
	if st.Compact {
		m.Compact = &CompactInfo{State: CompactRunning, At: st.Started}
	}
	s.Messages = append(s.Messages, m)
	if st.Updated.After(s.Updated) {
		s.Updated = st.Updated
	}
	return s, m
}

func (a *App) messageIDTaken(id int) bool {
	for _, s := range a.Sessions {
		if s == nil {
			continue
		}
		for _, m := range s.Messages {
			if m != nil && m.ID == id {
				return true
			}
		}
	}
	return false
}

func cloneBoolMap(in map[int]bool) map[int]bool {
	out := make(map[int]bool, len(in)+1)
	for k, v := range in {
		out[k] = v
	}
	return out
}

// runStatusLabel 是轮次状态的人话标签（对账明示用）。
func runStatusLabel(st *RunState) string {
	status := st.Status
	if status == RunRunning && st.ReportStatus != "" {
		status = st.ReportStatus
	}
	switch status {
	case RunDone:
		return "已完成"
	case RunFailed:
		return "已失败"
	case RunStopped:
		return "已停止"
	case RunInterrupted, RunRunning:
		return "已中断"
	case RunRecovered:
		return "已恢复续跑"
	case RunDismissed:
		return "已关闭恢复提示"
	}
	return status
}

// briefAmendmentsEqual 深比较两份契约的全部内容:目标/分类/
// 边界/拍板项、修订留痕与条目(含所属段)——只比修订与条目
// 会漏 Goal/Kind/Boundaries/Decisions 被改的陈旧/损坏投影,
// 条目挪段(D↔A)也看不见(赵云复核残余批5)。
func briefAmendmentsEqual(a, b *TaskBrief) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.Goal != b.Goal || a.Kind != b.Kind ||
		!slices.Equal(a.Boundaries, b.Boundaries) ||
		!slices.Equal(a.Decisions, b.Decisions) {
		return false
	}
	if len(a.Amendments) != len(b.Amendments) {
		return false
	}
	for i := range a.Amendments {
		if a.Amendments[i] != b.Amendments[i] {
			return false
		}
	}
	itemsOf := func(br *TaskBrief) map[string]BriefItem {
		out := map[string]BriefItem{}
		for _, it := range br.Deliverables {
			out["deliverable/"+it.ID] = it
		}
		for _, it := range br.Acceptance {
			out["acceptance/"+it.ID] = it
		}
		return out
	}
	ai, bi := itemsOf(a), itemsOf(b)
	if len(ai) != len(bi) {
		return false
	}
	for id, it := range ai {
		if bi[id] != it {
			return false
		}
	}
	return true
}

// repairMessageFromRun 按 run 日志真相修复一条投影消息。
// stale 表示投影落盘时这一轮还在流式（或刚物化的孤儿）：投影内容
// 陈旧，日志为准；不 stale 表示投影已是收尾后版本，只补缺失项。
func (a *App) repairMessageFromRun(rep *ReconcileReport, s *Session, m *Message, st *RunState, stale bool, touched map[int]bool) {
	if s == nil || m == nil || st == nil {
		return
	}
	changed := false
	if st.Brief != nil && (m.Brief == nil ||
		(len(st.Brief.Amendments) >= len(m.Brief.Amendments) &&
			!briefAmendmentsEqual(st.Brief, m.Brief))) {
		// run 日志是契约真相（批 G）：brief/amended 事件比投影
		// 多、或条数相同但内容不一致（评审低 13:只比条数会漏
		// 同数异文的陈旧/损坏投影）都按日志恢复修订口径并
		// 明示；投影修订更多（日志写失败）时不降级。
		had := 0
		if m.Brief != nil {
			had = len(m.Brief.Amendments)
		}
		m.Brief = cloneBrief(st.Brief)
		changed = true
		if had > 0 || len(st.Brief.Amendments) > 0 {
			rep.repair("会话 %d 轮次 %d 契约修订以 run 日志为准恢复（投影 %d 条修订→日志 %d 条）",
				s.ID, m.ID, had, len(st.Brief.Amendments))
		}
	}
	if NormalizeExecMode(m.ExecMode) == "" && NormalizeExecMode(st.Mode) != "" {
		m.ExecMode = NormalizeExecMode(st.Mode)
		changed = true
	}
	// 结局判定：run/end 优先；只有汇报快照没有 end（崩溃在两者之间）
	// 时快照结局即真相，并补记 run/end 让日志自洽。
	status := st.Status
	if status == RunRunning && st.ReportStatus != "" && st.ReportStatus != RunInterrupted {
		status = st.ReportStatus
		a.appendRunEvent(RunEvent{
			Type: RunEventEnd, SessionID: s.ID, BotID: s.BotID, RunID: m.ID,
			Status: status, Reason: "对账补记：汇报快照已落盘、run/end 未及写入",
		})
		rep.repair("会话 %d 轮次 %d 汇报快照在而 run/end 缺席：按快照结局（%s）修复并补记日志",
			s.ID, m.ID, runStatusLabel(st))
		changed = true
	}

	switch status {
	case RunDone, RunFailed, RunStopped:
		a.repairTerminalMessage(rep, s, m, st, status, stale, &changed, touched)
	case RunRunning, RunInterrupted:
		if status == RunRunning {
			a.appendRunEvent(RunEvent{
				Type: RunEventInterrupted, SessionID: s.ID, BotID: s.BotID, RunID: m.ID,
				Status: RunInterrupted, Reason: "进程中断（应用重启或机器人进程被杀），已停在最近 checkpoint",
			})
			if fresh, ok := a.RunStateFor(s.ID, m.ID); ok {
				st = fresh
			}
			changed = true
		}
		if m.Compact != nil {
			// 摘要轮中断：失败卡、原文不动，不挂断点恢复（可原地重压）。
			if m.Compact.State == CompactRunning {
				a.failCompact(s, m, "进程重启，压缩未完成")
				changed = true
			}
			break
		}
		if st.FinalText != "" && stale {
			restoreFinalText(m, st.FinalText)
			changed = true
		}
		if st.Report != nil && (m.Report == nil || stale) {
			m.Report = cloneReport(st.Report)
			changed = true
		}
		m.Failed = true
		m.Streaming = false
		// 中断轮次的需拍板条目已过期（审批/提问不跨重启），摘掉；
		// 子任务里程碑保留待汇报，不被中断汇报吞掉。
		if a.expireInboxDecisions(s, m.ID) {
			changed = true
		}
		if rec := a.recoveryFor(s, st); rec != nil {
			if m.Recovery == nil || m.Recovery.State != rec.State || m.Recovery.Reason != rec.Reason {
				changed = true
			}
			m.Recovery = rec
		}
		if NormalizeExecMode(m.ExecMode) == ExecModeRobot && m.Report == nil {
			a.finalizeExecReport(s, m, "进程中断")
			changed = true
		}
		touched[s.ID] = true
	case RunRecovered, RunDismissed:
		if m.Recovery != nil {
			m.Recovery = nil
			changed = true
		}
		m.Streaming = false
	}
	if m.Elapsed == 0 && !st.Started.IsZero() && st.Updated.After(st.Started) {
		m.Elapsed = st.Updated.Sub(st.Started)
	}
	// 会话预览/更新时间跟随最后一轮的修复结果。
	if n := len(s.Messages); n > 0 && s.Messages[n-1] == m && changed {
		if strings.TrimSpace(m.Text) != "" {
			s.Preview = Clip(m.Text, 88)
		}
		if st.Updated.After(s.Updated) {
			s.Updated = st.Updated
		}
	}
	_ = changed
}

// repairTerminalMessage 修复已结束轮次：正文/汇报以快照为准，
// 无快照的旧日志按残存投影重建汇报并明示。
func (a *App) repairTerminalMessage(rep *ReconcileReport, s *Session, m *Message, st *RunState, status string, stale bool, changed *bool, touched map[int]bool) {
	m.Streaming = false
	// 本轮里程碑已被汇报覆盖/需拍板已过期：崩溃在收件箱收尾前时
	// 条目还挂着待汇报，对账标掉免得重启后重复消费轮汇报。
	if a.markInboxTurnCovered(s, m.ID) {
		*changed = true
	}
	if m.Recovery != nil {
		m.Recovery = nil
		*changed = true
	}
	if m.Compact != nil {
		// 摘要轮结局：done 且快照正文在、投影还没应用压缩时补应用；
		// failed/stopped 落失败卡。原文在投影里，补应用不丢数据。
		switch status {
		case RunDone:
			if m.Compact.State != CompactDone && st.FinalText != "" {
				m.Text = st.FinalText
				m.Compact.State = CompactRunning
				if a.applyCompact(s, m) {
					rep.repair("会话 %d 摘要轮 %d 已生成但投影未及应用压缩：已按运行日志快照补应用，原文可在摘要卡查看", s.ID, m.ID)
				} else {
					a.failCompact(s, m, "摘要已生成但分界消息不在投影里，原文未改动，可重新压缩")
					rep.unresolved("会话 %d 摘要轮 %d 快照在但无法补应用压缩：原文保留，可重新压缩", s.ID, m.ID)
				}
				*changed = true
			}
		case RunFailed, RunStopped:
			if m.Compact.State == CompactRunning {
				reason := st.Reason
				if reason == "" {
					reason = "摘要压缩未完成"
				}
				a.failCompact(s, m, reason)
				*changed = true
			}
		}
		return
	}
	wantFailed := status == RunFailed
	if m.Failed != wantFailed && stale {
		m.Failed = wantFailed
		*changed = true
	}
	if st.FinalText != "" && (stale || isPlaceholderText(m.Text)) {
		if m.Text != st.FinalText {
			restoreFinalText(m, st.FinalText)
			*changed = true
			rep.repair("会话 %d 轮次 %d 正文按运行日志快照恢复（投影崩溃前未落盘）", s.ID, m.ID)
		}
	}
	if st.Report != nil && (m.Report == nil || stale) {
		if m.Report == nil {
			rep.repair("会话 %d 轮次 %d 汇报按运行日志快照恢复（成功轮次重启不丢汇报）", s.ID, m.ID)
		}
		m.Report = cloneReport(st.Report)
		*changed = true
	}
	if NormalizeExecMode(m.ExecMode) == ExecModeRobot && m.Report == nil {
		// 旧日志无汇报快照：按残存投影（正文/工具/plan）+日志产物重建。
		reason := ""
		if status == RunFailed {
			reason = st.Reason
		} else if status == RunStopped {
			reason = "用户停止生成"
		}
		a.finalizeExecReport(s, m, reason)
		if m.Report != nil {
			for _, art := range st.Artifacts {
				if !containsString(m.Report.Artifacts, art) {
					m.Report.Artifacts = append(m.Report.Artifacts, art)
				}
			}
			for _, w := range st.CompletedWrites {
				for _, f := range w.Files {
					if !containsString(m.Report.Changes, f) {
						m.Report.Changes = append(m.Report.Changes, f)
					}
				}
			}
			if stale {
				m.Report.Risks = append(m.Report.Risks,
					"汇报由对账按运行日志重建（旧日志无汇报快照）：正文/工具记录以崩溃前投影为准，可能不完整")
			}
		}
		*changed = true
		touched[s.ID] = true
		rep.repair("会话 %d 轮次 %d 汇报缺失：已按运行日志与残存投影重建", s.ID, m.ID)
	}
	if isPlaceholderText(m.Text) && status == RunDone {
		// 成功轮次但正文与快照都没有（旧日志+投影陈旧）：明示不编造。
		m.Text = "（这一轮已完成，但正文在崩溃前未落盘；汇报与运行记录保留，可在汇报里看结论与产物）"
		*changed = true
		rep.unresolved("会话 %d 轮次 %d 已完成但正文未落盘（旧日志无快照）：汇报保留，正文无法恢复", s.ID, m.ID)
	}
}

// restoreFinalText 把快照正文写回投影消息，Parts 同步为单文本段
// （旧 Parts 是陈旧投影的过程记录，与快照正文对不上时以正文为准；
// 工具卡片保留在 Tools 里回看）。
func restoreFinalText(m *Message, text string) {
	m.Text = text
	if len(m.Parts) > 0 {
		parts := make([]Part, 0, len(m.Parts)+1)
		for _, p := range m.Parts {
			if p.Kind != PartText {
				parts = append(parts, p)
			}
		}
		m.Parts = append(parts, Part{Kind: PartText, Text: text})
	}
}

func isPlaceholderText(text string) bool {
	t := strings.TrimSpace(text)
	return t == "" || t == "（回答未完成）"
}

// repairTaskFromRun 把编排任务状态与 run 结局对齐。normalizeRestored
// 先把 running/queued 任务标成「宿主重启中断」；日志说这一轮其实
// 已结束时以日志为准改回 done/failed 与结果。copy 副本应用是副作用，
// 对账不自动重做，明示人工核对。
func (a *App) repairTaskFromRun(rep *ReconcileReport, s *Session, m *Message, st *RunState) {
	status := st.Status
	if status == RunRunning && st.ReportStatus != "" {
		status = st.ReportStatus
	}
	if status != RunDone && status != RunFailed && status != RunStopped {
		return
	}
	for _, task := range a.Tasks {
		if task == nil || task.SessionID != s.ID || task.BotID != s.BotID {
			continue
		}
		if task.Turn != 0 && task.Turn != st.RunID {
			continue
		}
		restartFailed := task.Status == BotTaskFailed && strings.Contains(task.Error, "宿主已重启")
		if task.Status != BotTaskRunning && !restartFailed {
			continue
		}
		task.Turn = st.RunID
		task.Result = clipTaskResult(strings.TrimSpace(m.Text))
		if !st.Updated.IsZero() {
			task.EndedAt = st.Updated
		}
		if task.StartedAt.IsZero() {
			task.StartedAt = st.Started
		}
		if !task.EndedAt.IsZero() && !task.StartedAt.IsZero() {
			task.Elapsed = task.EndedAt.Sub(task.StartedAt)
		}
		switch {
		case status == RunDone && strings.TrimSpace(task.Result) != "":
			task.Status = BotTaskDone
			task.Error = ""
		case status == RunDone:
			task.Status = BotTaskFailed
			task.Error = "empty-result: 模型没有输出正文"
		default:
			task.Status = BotTaskFailed
			task.Error = st.Reason
			if task.Error == "" && status == RunStopped {
				task.Error = "用户停止生成"
			}
		}
		rep.repair("编排任务 %d 状态按 run 日志修复为 %s（投影原为重启中断）", task.ID, task.Status)
		if task.CopyPath != "" && task.MergeStatus == "" && task.Status == BotTaskDone {
			rep.unresolved("编排任务 %d 已完成但 copy 副本应用未确认（对账不自动重做副作用）：副本在 %s，请人工核对后应用或丢弃",
				task.ID, task.CopyPath)
		}
		// 本轮里程碑已被汇报覆盖：收件箱条目标记已汇报/过期，不重复通知。
		a.markInboxTurnCovered(s, st.RunID)
	}
}

// markInboxTurnCovered 是 inboxTurnEnded 的对账版：只改条目状态，
// 不唤醒消费轮、不落盘（对账末尾统一落盘，启动期不发消费轮汇报）。
func (a *App) markInboxTurnCovered(s *Session, turn int) bool {
	changed := false
	kept := a.Inbox[:0]
	for _, e := range a.Inbox {
		if e != nil && !e.Reported && e.SessionID == s.ID && e.Turn == turn {
			if e.Kind == InboxDecision {
				a.mailboxDropInbox(e, "dead", "expired:需拍板随轮次结束过期")
				changed = true
				continue
			}
			if s.TaskID == 0 {
				e.Reported = true
				a.mailboxAckInbox(e, "本轮汇报已覆盖（对账）")
				// 不标已读:对账时用户还没看到,徽标保留。
				changed = true
			}
		}
		kept = append(kept, e)
	}
	a.Inbox = kept
	return changed
}

// expireInboxDecisions 摘掉某轮已过期的需拍板收件箱条目。
func (a *App) expireInboxDecisions(s *Session, turn int) bool {
	changed := false
	kept := a.Inbox[:0]
	for _, e := range a.Inbox {
		if e != nil && !e.Reported && e.SessionID == s.ID && e.Turn == turn && e.Kind == InboxDecision {
			a.mailboxDropInbox(e, "dead", "expired:需拍板随轮次结束过期")
			changed = true
			continue
		}
		kept = append(kept, e)
	}
	a.Inbox = kept
	return changed
}

// noteWorkbenchRebuild 把一次 workbench 重建写进对账报告：目录本
// 不存在是新建（笔记无丢失），目录在而 notes/errors 缺失才是笔记已丢。
func noteWorkbenchRebuild(rep *ReconcileReport, sessionID int, created []string, dirExisted bool, via string) {
	if len(created) == 0 {
		return
	}
	if dirExisted {
		rep.repair("会话 %d 任务工作台%s已重建宿主段（新建 %s）：plan/汇报核对按契约与汇报恢复",
			sessionID, via, strings.Join(created, "、"))
		for _, name := range created {
			if name == "notes.md" || name == "errors.md" {
				rep.unresolved("会话 %d 工作台 %s 原文件缺失：已重建空壳，原过程笔记不在其它真相存储里，无法恢复", sessionID, name)
			}
		}
	} else {
		rep.repair("会话 %d 任务工作台%s已新建（%s）：plan/汇报核对按契约与汇报生成",
			sessionID, via, strings.Join(created, "、"))
		if strings.Contains(via, "指针") {
			// 记忆块指针证明工作台曾经存在：整目录没了，笔记随之丢失。
			rep.unresolved("会话 %d 工作台目录原已缺失（记忆块指针仍在）：notes/errors 原过程笔记无法恢复，已重建空壳", sessionID)
		}
	}
}

// reconcileWorkbenches 重建受触及会话的 workbench 宿主段。
// 只动有契约长任务的会话；新建的 notes/errors 是空壳，明示笔记已丢。
func (a *App) reconcileWorkbenches(rep *ReconcileReport, touched map[int]bool) {
	for _, s := range a.Sessions {
		if s == nil || !touched[s.ID] {
			continue
		}
		created, dirExisted := a.rebuildWorkbench(s)
		noteWorkbenchRebuild(rep, s.ID, created, dirExisted, "")
	}
}

// reconcileMemoryPointers 核对常驻记忆块：文件是真相，只读不写。
// task 块 current-task 指针指向的会话若在投影里，重建其 workbench；
// 指向不存在的会话或块文件读不出时明示，不删条目、不覆盖块内容。
func (a *App) reconcileMemoryPointers(rep *ReconcileReport) {
	for _, b := range a.Bots {
		if b == nil {
			continue
		}
		ws := a.EffectiveWorkspace(b)
		for _, kind := range []MemoryBlockKind{BlockUser, BlockProject, BlockTask} {
			if _, err := a.readBlock(b.ID, kind, ws); err != nil {
				rep.unresolved("机器人 %d 记忆块 %s 读取失败（文件保留未动）: %v", b.ID, kind, err)
			}
		}
		v, err := a.readBlock(b.ID, BlockTask, ws)
		if err != nil {
			continue
		}
		for _, e := range v.Entries {
			if e.Key != "current-task" {
				continue
			}
			sid := parseWorkbenchSessionID(e.Text)
			if sid <= 0 {
				continue
			}
			s := a.SessionByID(sid)
			if s == nil {
				// 指针指向已不在投影的会话（用户删了会话/投影回滚）：
				// current-task 是宿主维护的指针条目，清掉它免得每轮注入
				// 一个不存在的任务；工作台目录与其它记忆条目保留。
				if a.clearTaskBlockPointer(b.ID, sid) {
					rep.repair("机器人 %d 任务记忆块指针指向已不在投影的会话 %d：已清指针条目，工作台目录保留在 %s",
						b.ID, sid, a.TaskWorkbenchDir(b.ID, sid))
				}
				continue
			}
			if s.BotID != b.ID {
				continue
			}
			created, dirExisted := a.rebuildWorkbench(s)
			noteWorkbenchRebuild(rep, sid, created, dirExisted, "（按记忆块指针）")
		}
	}
}

// clearTaskBlockPointer 清掉 task 块里指向某会话的 current-task
// 指针条目（删会话/对账发现指针失效时）。只动宿主指针条目，
// 用户/回顾写的其它条目原样保留。返回是否真的清了。
func (a *App) clearTaskBlockPointer(botID, sessionID int) bool {
	bot := a.BotByID(botID)
	if bot == nil {
		return false
	}
	ws := a.EffectiveWorkspace(bot)
	v, err := a.readBlock(botID, BlockTask, ws)
	if err != nil {
		return false
	}
	kept := make([]MemoryBlockEntry, 0, len(v.Entries))
	removed := false
	for _, e := range v.Entries {
		if e.Key == "current-task" && parseWorkbenchSessionID(e.Text) == sessionID {
			removed = true
			continue
		}
		kept = append(kept, e)
	}
	if !removed {
		return false
	}
	return a.writeBlockEntries(botID, BlockTask, ws, kept, v.Evicted) == nil
}

// parseWorkbenchSessionID 从 task 块条目文本里取 session-<id>。
func parseWorkbenchSessionID(text string) int {
	i := strings.Index(text, "session-")
	if i < 0 {
		return 0
	}
	rest := text[i+len("session-"):]
	n := 0
	for n < len(rest) && rest[n] >= '0' && rest[n] <= '9' {
		n++
	}
	if n == 0 {
		return 0
	}
	id, err := strconv.Atoi(rest[:n])
	if err != nil {
		return 0
	}
	return id
}

// attachRunRecovery 保留旧入口名（批 B）：现由跨存储对账统一处理，
// 这里只做无投影上下文的兜底扫描（测试/工具直接调用时）。
func (a *App) attachRunRecovery() {
	a.reconcileState(a.savedNextID, nil, "main")
}
