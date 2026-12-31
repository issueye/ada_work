package app

// Run 事件日志与断点恢复（批 B）。
//
// 盘点结论：机器人进程内的 session-jsonl（工作区 .ada/sessions/）已经是
// 模型可见历史的 append-only 事件日志（turn/step/tool），宿主不复制它。
// 宿主缺的是「一轮运行」的控制面事实：任务契约目标、plan 步 checkpoint、
// 工具副作用完成标记、审批/提问决定、产物、以及这一轮到底结束没有——
// 这些只在宿主出现（state.json 是整份快照，进程被杀时最后一轮只剩
// Streaming=true，重启只能收尾成「回答未完成」）。
//
// 本文件补最小增量：每会话一份 append-only JSONL，落在机器人家目录
// runs/session-<id>.jsonl，口径与 session-jsonl 对齐（一行一事件、
// seq 单调、半行容忍、fsync 后才算落盘）。只记控制面事件，不记正文
// 增量、不记工具原始参数（只记幂等键哈希与改动文件），避免与模型
// 历史重复、也避免把参数里的敏感内容再抄一份。
//
// 恢复口径：run/start 后没有 run/end 的一轮 = 被中断（杀机器人进程、
// 应用重启、连接断）。重启时跨存储对账（state_reconcile.go）把它挂回
// 原消息展示一键恢复；恢复是新开一轮带断点上下文续跑（沿用同一任务
// 契约），已完成写入以幂等键清单明示跳过。不可恢复（工作目录没了、
// 日志损坏缺开始事件）明示原因，会话与日志都保留。
// 全程不阻断任务、不停轮：日志写失败只记日志，不影响执行。
//
// 状态所有权定版（重构 2，详见 docs/state-ownership.md）：
//   - run 日志 = 控制面真相：一轮的开始/契约/模式、checkpoint、工具
//     副作用完成、审批决定、产物、汇报快照与结局都以它为准；
//   - state.json = 投影：会话/消息/汇报的展示快照，崩溃后可按 run
//     日志修复，修复明示、不静默；
//   - workbench 四文件 = 可丢弃重建的工作记忆：plan/deliverable 的
//     宿主段可按契约+plan+汇报重建，notes/errors 是模型过程笔记，
//     丢了只能重建空壳并明示；
//   - 记忆块 = 常驻：persona/user/project/task 文件本身是真相，
//     对账永不拿 state.json 覆盖它。

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Run 事件类型。域/动词小写，与 seam 会话事件同一命名口径。
const (
	RunEventStart       = "run/start"
	RunEventEnd         = "run/end"
	RunEventInterrupted = "run/interrupted"
	RunEventRecovered   = "run/recovered"
	RunEventDismissed   = "run/dismissed"
	RunEventCheckpoint  = "step/checkpoint"
	RunEventToolStart   = "tool/start"
	RunEventToolDone    = "tool/done"
	RunEventSubStart    = "subagent/start"
	RunEventSubDone     = "subagent/done"
	RunEventDecision    = "decision"
	RunEventArtifact    = "artifact"
	// RunEventReport 是收尾汇报快照（重构 2）：TurnFinalizer 拼好汇报后、
	// run/end 之前落盘。崩溃在 run/end 或 state.json 落盘之前，重启
	// 对账凭它恢复成功轮次的汇报与正文，不丢汇报。Status 记本轮结局
	// （done|failed|stopped|interrupted），有它即结局已定，哪怕 run/end
	// 没来得及写。
	RunEventReport = "run/report"
	// RunEventTombstone 是用户删除消息/会话/机器人时落的墓碑：run 日志
	// 保留不删，对账靠它区分「崩溃孤儿」与「用户已删」，不复活已删数据。
	RunEventTombstone = "run/tombstone"
	// RunEventBriefAmended 是契约修订事件（批 G）：brief_amend 的
	// 每条记录（成功/被拒）落一条，Amendment 带宿主分配 id 与
	// 取代关系。重放时折进 RunState.Brief，崩溃后对账凭它恢复
	// 修订后的契约，不靠 state.json 投影是否来得及落盘。
	RunEventBriefAmended = "brief/amended"
)

// Run 状态。running 是「开始了但没结束」；应用重启后仍是 running 的
// 一轮即中断，attach 时补一条 run/interrupted 转 interrupted。
const (
	RunRunning     = "running"
	RunDone        = "done"
	RunFailed      = "failed"
	RunStopped     = "stopped"
	RunInterrupted = "interrupted"
	RunRecovered   = "recovered"
	RunDismissed   = "dismissed"
)

// RunEvent 是运行日志里的一条事实。RunID 是宿主本轮 assistant 消息 id，
// 与界面轮次一一对应；FromRun 非零表示本轮是恢复续跑的。
type RunEvent struct {
	Seq       int64     `json:"seq"`
	TS        time.Time `json:"ts"`
	Type      string    `json:"type"`
	SessionID int       `json:"sessionId"`
	BotID     int       `json:"botId"`
	RunID     int       `json:"runId"`
	FromRun   int       `json:"fromRun,omitempty"`
	// Goal/UserText 只在 run/start 出现（限长）：断点恢复时拼续跑
	// 上下文，state.json 丢了这一轮也能知道原任务是什么。
	Goal     string `json:"goal,omitempty"`
	UserText string `json:"userText,omitempty"`
	ToolID   string `json:"toolId,omitempty"`
	Tool     string `json:"tool,omitempty"`
	// Tags 是工具语义 tag 快照(批 4):对账判定写入副作用认声明,
	// 旧日志无此字段按内置默认名单兜底。
	Tags []string `json:"tags,omitempty"`
	// ReadOnly/Source 是工具声明快照(评审修复):指针区分已声明
	// false 与旧日志未知。声明非 write 但非只读时保守按有副作
	// 用记(SideEffect),中断未等到结果进 UnknownWrites 先核对
	// 现状,不因 tag 声明豁免。Source 供自报验证标来源对账。
	ReadOnly *bool  `json:"readOnly,omitempty"`
	Source   string `json:"source,omitempty"`
	// Key 是副作用幂等键（工具名+参数哈希），只在 tool/done 的
	// 写入类工具上出现；恢复时靠它明示「这笔写入已完成，跳过」。
	Key        string   `json:"key,omitempty"`
	SideEffect bool     `json:"sideEffect,omitempty"`
	Status     string   `json:"status,omitempty"` // done|failed|stopped|interrupted…
	Label      string   `json:"label,omitempty"`
	Files      []string `json:"files,omitempty"`
	PlanDone   int      `json:"planDone,omitempty"`
	PlanTotal  int      `json:"planTotal,omitempty"`
	Reason     string   `json:"reason,omitempty"`
	// Mode/Compact/Brief 只在 run/start 出现（重构 2）：投影（state.json）
	// 还没落盘就崩溃时，对账凭它们把孤儿轮次物化回会话——模式、是否
	// 摘要轮、任务契约都不能靠猜。旧日志没有这些字段，对账按旧口径
	// 退化（有目标按机器人模式、无契约明示）。
	Mode    string     `json:"mode,omitempty"`
	Compact bool       `json:"compact,omitempty"`
	Brief   *TaskBrief `json:"brief,omitempty"`
	// Report/FinalText 只在 run/report 出现：汇报全文与最终正文
	// （正文限长，超限截断明示）。这是控制面真相的一部分——汇报是
	// 宿主拼装的产物，投影丢了它就没了，所以进日志不只进 state。
	Report    *ExecReport `json:"report,omitempty"`
	FinalText string      `json:"finalText,omitempty"`
	// Amendment 只在 brief/amended 出现（批 G）：一条契约修订记录。
	Amendment *BriefAmendment `json:"amendment,omitempty"`
}

// CompletedWrite 是一笔已完成的写入副作用：幂等键 + 改动文件。
type CompletedWrite struct {
	Key   string    `json:"key"`
	Tool  string    `json:"tool"`
	Files []string  `json:"files,omitempty"`
	At    time.Time `json:"at,omitempty"`
}

// RunState 是从事件日志重放出的本轮状态。后台执行弹窗与会话内
// 恢复提示读同一份（RunStateFor），不存在两套口径。
type RunState struct {
	SessionID int
	BotID     int
	RunID     int
	FromRun   int
	Status    string
	Goal      string
	UserText  string
	Started   time.Time
	Updated   time.Time
	Events    int
	// Checkpoints/LastCheckpoint/LastStep 是最近完成步：恢复从这里续。
	Checkpoints    int
	LastCheckpoint time.Time
	LastStep       string
	PlanDone       int
	PlanTotal      int
	ToolsDone      int
	ToolsFailed    int
	RunningTools   []string
	// UnknownWrites 是开始了但没等到结果的写入/保守副作用工具
	// (写入类,或声明非 write 但 readOnly=false):中断时它可能
	// 已经落盘也可能没有，恢复时必须先核对现状，不能假设。
	UnknownWrites   []string
	CompletedWrites []CompletedWrite
	SubagentsDone   int
	SubagentsFailed int
	// SubagentTools 是子代理终态明细（toolId -> done|failed），
	// SubagentLabels 是其标签：信箱对账据此核对「run 日志有
	// subagent done 而信箱无对应消息」并合成补发（批 1）。
	SubagentTools  map[string]string
	SubagentLabels map[string]string
	Decisions      []string
	Artifacts      []string
	Reason         string
	// Mode/Compact/Brief 来自 run/start；Report/FinalText/ReportStatus
	// 来自 run/report 快照；Tombstoned 表示用户已删这一轮（墓碑事件），
	// 对账不复活。旧日志缺这些字段时为零值，按旧口径退化。
	Mode         string
	Compact      bool
	Brief        *TaskBrief
	Report       *ExecReport
	FinalText    string
	ReportStatus string
	Tombstoned   bool
	// Corrupt 是日志里读不出的行数（半行尾巴不算，见 loadRunLog）。
	Corrupt int

	seenTools map[string]bool
	toolState map[string]string // toolId -> running|done|failed
	toolWrite map[string]bool   // toolId -> 是否写入类
}

// RunRecovery 挂在被中断的 assistant 消息上（随 state.json 落盘），
// 界面据此展示恢复提示。它只是 RunState 的展示快照，真相在日志里：
// 每次重启 attach 时按日志重算，旧快照不作数。
type RunRecovery struct {
	// State: recoverable 可一键恢复 / unrecoverable 明示原因。
	State        string    `json:"state"`
	Reason       string    `json:"reason,omitempty"`
	LastStep     string    `json:"lastStep,omitempty"`
	PlanDone     int       `json:"planDone,omitempty"`
	PlanTotal    int       `json:"planTotal,omitempty"`
	ToolsDone    int       `json:"toolsDone,omitempty"`
	WritesDone   int       `json:"writesDone,omitempty"`
	UnknownWrite bool      `json:"unknownWrite,omitempty"`
	CheckpointAt time.Time `json:"checkpointAt,omitempty"`
}

// runLogPath 是某会话运行日志的位置：机器人家目录 runs/ 下。
// 家目录不可用（无机器人）时返回空，日志静默跳过、执行照常。
func (a *App) runLogPath(botID, sessionID int) string {
	home := a.BotHome(botID)
	if home == "" || sessionID <= 0 {
		return ""
	}
	return filepath.Join(home, "runs", "session-"+strconv.Itoa(sessionID)+".jsonl")
}

// RunLogPath 返回会话运行日志路径（诊断/界面展示用）；没有返回空。
func (a *App) RunLogPath(sessionID int) string {
	if s := a.SessionByID(sessionID); s != nil {
		return a.runLogPath(s.BotID, sessionID)
	}
	return ""
}

// appendRunEvent 追加一条事件并 fsync，再更新内存重放状态。
// 写失败只记日志不返回错误：日志是恢复辅助，不能反过来阻断任务。
func (a *App) appendRunEvent(ev RunEvent) {
	a.appendRunEvents([]RunEvent{ev})
}

// appendRunEvents 追加一组同会话事件:一次 write + 一次
// fsync 后再更新内存重放状态(批4 批量化)。checkpoint
// 的意义就是进程被杀后还在——fsync 时机不延后(返回前
// 整组已落盘),只是同批事件共用一次 fsync:工具完成
// event+checkpoint、收尾 report+artifact+end 不再逐条
// fsync 卡 UI 线程。崩溃在 write 中途至多半行尾巴,
// 重放半行容忍口径不变;整组要么全在要么尾巴被忽略,
// 对账按已落盘的最靠后事实修复(同旧逐条口径)。
func (a *App) appendRunEvents(evs []RunEvent) {
	// 过滤无效事件;整组须同会话(同文件),调用方保证。
	valid := evs[:0]
	for _, ev := range evs {
		if ev.SessionID > 0 && ev.RunID > 0 && ev.Type != "" {
			valid = append(valid, ev)
		}
	}
	if len(valid) == 0 {
		return
	}
	path := a.runLogPath(valid[0].BotID, valid[0].SessionID)
	if path == "" {
		return
	}
	a.runMu.Lock()
	defer a.runMu.Unlock()
	a.ensureRunLoadedLocked(valid[0].BotID, valid[0].SessionID)
	var buf []byte
	for i := range valid {
		if valid[i].TS.IsZero() {
			valid[i].TS = a.now()
		}
		valid[i].Seq = a.runSeq[valid[i].SessionID] + 1 + int64(i)
		data, err := json.Marshal(valid[i])
		if err != nil {
			return
		}
		buf = append(buf, data...)
		buf = append(buf, '\n')
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		log.Printf("运行日志建目录失败（不影响执行）: %v", err)
		return
	}
	_, statErr := os.Stat(path)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		log.Printf("运行日志打开失败（不影响执行）: %v", err)
		return
	}
	if _, err := f.Write(buf); err != nil {
		_ = f.Close()
		log.Printf("运行日志写入失败（不影响执行）: %v", err)
		return
	}
	if err := syncFile(f); err != nil {
		log.Printf("运行日志 fsync 失败（不影响执行）: %v", err)
	}
	_ = f.Close()
	if os.IsNotExist(statErr) {
		// 新建日志文件：目录项也要落盘，否则断电后文件本身可能消失，
		// fsync 文件内容救不回一个不存在的目录项。尽力而为。
		syncDirBestEffort(filepath.Dir(path))
	}
	for _, ev := range valid {
		a.runSeq[ev.SessionID] = ev.Seq
		a.applyRunEventLocked(ev)
	}
}

// ensureRunLoadedLocked 首次触及某会话日志时从盘重放（seq 与状态），
// 之后内存状态随 append 增量更新。调用方持 runMu。
func (a *App) ensureRunLoadedLocked(botID, sessionID int) {
	if a.runLoaded == nil {
		a.runLoaded = map[int]bool{}
		a.runStates = map[int]map[int]*RunState{}
		a.runSeq = map[int]int64{}
	}
	if a.runLoaded[sessionID] {
		return
	}
	a.runLoaded[sessionID] = true
	states, seq, corrupt := loadRunLog(a.runLogPath(botID, sessionID))
	a.runStates[sessionID] = states
	a.runSeq[sessionID] = seq
	for _, st := range states {
		st.Corrupt = corrupt
	}
}

// loadRunLog 重放一份日志。最后一行半截（写入中被杀）直接忽略，
// 与 session-jsonl 半行恢复同一口径；中间坏行计数并跳过，
// 由恢复判定决定是否明示不可恢复，不静默当没事。
func loadRunLog(path string) (map[int]*RunState, int64, int) {
	states := map[int]*RunState{}
	if path == "" {
		return states, 0, 0
	}
	f, err := os.Open(path)
	if err != nil {
		return states, 0, 0
	}
	defer f.Close()
	var lines []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		if line := strings.TrimSpace(sc.Text()); line != "" {
			lines = append(lines, line)
		}
	}
	var seq int64
	corrupt := 0
	for i, line := range lines {
		var ev RunEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil || ev.Type == "" {
			if i == len(lines)-1 {
				continue // 半行尾巴：写入中被杀，忽略
			}
			corrupt++
			continue
		}
		if ev.Seq > seq {
			seq = ev.Seq
		}
		applyRunEvent(states, ev)
	}
	return states, seq, corrupt
}

func (a *App) applyRunEventLocked(ev RunEvent) {
	if a.runStates[ev.SessionID] == nil {
		a.runStates[ev.SessionID] = map[int]*RunState{}
	}
	applyRunEvent(a.runStates[ev.SessionID], ev)
}

// applyRunEvent 把一条事件折进重放状态。未知事件类型忽略（旧版本
// 读新日志不崩），与会话事件 Ignorable 口径一致。
func applyRunEvent(states map[int]*RunState, ev RunEvent) {
	st := states[ev.RunID]
	if st == nil {
		st = &RunState{SessionID: ev.SessionID, BotID: ev.BotID, RunID: ev.RunID,
			seenTools: map[string]bool{}, toolState: map[string]string{}, toolWrite: map[string]bool{}}
		states[ev.RunID] = st
	}
	st.Events++
	st.Updated = ev.TS
	switch ev.Type {
	case RunEventStart:
		st.Status = RunRunning
		st.Goal, st.UserText, st.FromRun = ev.Goal, ev.UserText, ev.FromRun
		st.Mode, st.Compact, st.Brief = ev.Mode, ev.Compact, ev.Brief
		st.Started = ev.TS
	case RunEventReport:
		// 汇报快照：结局已定。重复快照（收尾重入/对账补记）以后到为准，
		// 内容相同不重复计数——Events 计数照常，汇报只留一份。
		st.Report, st.FinalText, st.ReportStatus = ev.Report, ev.FinalText, ev.Status
		if ev.Reason != "" {
			st.Reason = ev.Reason
		}
	case RunEventBriefAmended:
		// 修订折进契约真相：run/start 的契约是修订前版本，本事件
		// 按序追加条目/取代标注/被拒留痕（recordBriefAmendment
		// 幂等）。无契约（旧日志/AGENT 轮）不折，不伪造契约。
		if ev.Amendment != nil {
			recordBriefAmendment(st.Brief, *ev.Amendment)
		}
	case RunEventTombstone:
		st.Tombstoned = true
	case RunEventEnd:
		st.Status = ev.Status
		if st.Status == "" {
			st.Status = RunDone
		}
		st.Reason = ev.Reason
	case RunEventInterrupted:
		st.Status = RunInterrupted
		st.Reason = ev.Reason
	case RunEventRecovered:
		st.Status = RunRecovered
	case RunEventDismissed:
		st.Status = RunDismissed
	case RunEventCheckpoint:
		st.Checkpoints++
		st.LastCheckpoint = ev.TS
		if ev.Label != "" {
			st.LastStep = ev.Label
		}
		if ev.PlanTotal > 0 {
			st.PlanDone, st.PlanTotal = ev.PlanDone, ev.PlanTotal
		}
	case RunEventToolStart, RunEventSubStart:
		if ev.ToolID != "" && !st.seenTools[ev.ToolID] {
			st.seenTools[ev.ToolID] = true
			st.toolState[ev.ToolID] = "running"
			st.toolWrite[ev.ToolID] = ev.SideEffect && unknownSideEffectTool(
				&ToolCall{Name: ev.Tool, Tags: ev.Tags, ReadOnly: ev.ReadOnly, Source: ev.Source})
		}
	case RunEventToolDone, RunEventSubDone:
		if ev.ToolID != "" {
			if st.toolState[ev.ToolID] == "done" || st.toolState[ev.ToolID] == "failed" {
				break // 重复结果事件不重复计数
			}
			st.seenTools[ev.ToolID] = true
			st.toolState[ev.ToolID] = ev.Status
		}
		if ev.Type == RunEventSubDone {
			if ev.Status == "failed" {
				st.SubagentsFailed++
			} else {
				st.SubagentsDone++
			}
			if ev.ToolID != "" {
				if st.SubagentTools == nil {
					st.SubagentTools = map[string]string{}
					st.SubagentLabels = map[string]string{}
				}
				status := ev.Status
				if status == "" {
					status = "done"
				}
				st.SubagentTools[ev.ToolID] = status
				if ev.Label != "" {
					st.SubagentLabels[ev.ToolID] = ev.Label
				}
			}
		}
		if ev.Status == "failed" {
			st.ToolsFailed++
		} else {
			st.ToolsDone++
			if ev.Key != "" {
				st.CompletedWrites = append(st.CompletedWrites, CompletedWrite{
					Key: ev.Key, Tool: ev.Tool, Files: ev.Files, At: ev.TS,
				})
			}
		}
	case RunEventDecision:
		if ev.Label != "" && !containsString(st.Decisions, ev.Label) {
			st.Decisions = append(st.Decisions, ev.Label)
		}
	case RunEventArtifact:
		// 产物事件在 run/end 前逐条落，崩溃后对账/重放可能重复遇到：
		// 按标签去重，同一产物只记一次。
		if ev.Label != "" && !containsString(st.Artifacts, ev.Label) {
			st.Artifacts = append(st.Artifacts, ev.Label)
		}
	}
	// RunningTools/UnknownWrites 由 toolState 现算，不另存事实。
	st.RunningTools = st.RunningTools[:0]
	st.UnknownWrites = st.UnknownWrites[:0]
	ids := make([]string, 0, len(st.toolState))
	for id := range st.toolState {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if st.toolState[id] != "running" {
			continue
		}
		st.RunningTools = append(st.RunningTools, id)
		if st.toolWrite[id] {
			st.UnknownWrites = append(st.UnknownWrites, id)
		}
	}
}

// RunStateFor 返回某轮的重放状态副本（弹窗与恢复提示同一事件源）。
// 日志里没有这一轮（旧会话/日志不可用）时 ok=false，界面退回
// 消息本身的展示，不编造状态。
func (a *App) RunStateFor(sessionID, runID int) (*RunState, bool) {
	s := a.SessionByID(sessionID)
	if s == nil {
		return nil, false
	}
	a.runMu.Lock()
	defer a.runMu.Unlock()
	a.ensureRunLoadedLocked(s.BotID, sessionID)
	st := a.runStates[sessionID][runID]
	if st == nil || st.Events == 0 {
		return nil, false
	}
	cp := *st
	cp.RunningTools = append([]string(nil), st.RunningTools...)
	cp.UnknownWrites = append([]string(nil), st.UnknownWrites...)
	cp.CompletedWrites = append([]CompletedWrite(nil), st.CompletedWrites...)
	cp.Decisions = append([]string(nil), st.Decisions...)
	cp.Artifacts = append([]string(nil), st.Artifacts...)
	if st.SubagentTools != nil {
		cp.SubagentTools = make(map[string]string, len(st.SubagentTools))
		for k, v := range st.SubagentTools {
			cp.SubagentTools[k] = v
		}
		cp.SubagentLabels = make(map[string]string, len(st.SubagentLabels))
		for k, v := range st.SubagentLabels {
			cp.SubagentLabels[k] = v
		}
	}
	cp.Brief = cloneBrief(st.Brief)
	cp.Report = cloneReport(st.Report)
	cp.seenTools, cp.toolState, cp.toolWrite = nil, nil, nil
	return &cp, true
}

func containsString(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// cloneBrief 深拷贝任务契约（run 日志与投影各持一份，互不串改）。
func cloneBrief(b *TaskBrief) *TaskBrief {
	if b == nil {
		return nil
	}
	cp := *b
	cp.Deliverables = append([]BriefItem(nil), b.Deliverables...)
	cp.Acceptance = append([]BriefItem(nil), b.Acceptance...)
	cp.Boundaries = append([]string(nil), b.Boundaries...)
	cp.Decisions = append([]string(nil), b.Decisions...)
	cp.Amendments = append([]BriefAmendment(nil), b.Amendments...)
	return &cp
}

// cloneReport 深拷贝汇报（同 cloneBrief 口径）。
func cloneReport(r *ExecReport) *ExecReport {
	if r == nil {
		return nil
	}
	cp := *r
	cp.Todos = append([]string(nil), r.Todos...)
	cp.Checks = append([]BriefCheck(nil), r.Checks...)
	cp.Changes = append([]string(nil), r.Changes...)
	cp.Artifacts = append([]string(nil), r.Artifacts...)
	cp.Validation = append([]string(nil), r.Validation...)
	cp.Unfinished = append([]string(nil), r.Unfinished...)
	cp.Risks = append([]string(nil), r.Risks...)
	cp.Models = append([]string(nil), r.Models...)
	if r.Extra != nil {
		cp.Extra = make([]ReportSection, len(r.Extra))
		for i, sec := range r.Extra {
			cp.Extra[i] = ReportSection{PluginID: sec.PluginID, Title: sec.Title,
				Lines: append([]string(nil), sec.Lines...)}
		}
	}
	return &cp
}

// recordRunTombstone 给被用户删除的一轮落墓碑。日志保留不删（审计与
// 误恢复都靠它），对账见到墓碑不复活。label 区分 message/session/bot。
func (a *App) recordRunTombstone(botID, sessionID, runID int, label string) {
	if botID <= 0 || sessionID <= 0 || runID <= 0 {
		return
	}
	a.appendRunEvent(RunEvent{
		Type: RunEventTombstone, SessionID: sessionID, BotID: botID,
		RunID: runID, Label: label,
	})
}

// tombstoneSessionRuns 给一个会话的全部轮次落墓碑（删会话/删机器人）。
// 没有轮次时用会话 id 本身作墓碑键，对账据此知道整会话是用户删的。
func (a *App) tombstoneSessionRuns(s *Session, label string) {
	if s == nil {
		return
	}
	any := false
	for _, m := range s.Messages {
		if m != nil && m.Role == RoleAssistant {
			a.recordRunTombstone(s.BotID, s.ID, m.ID, label)
			any = true
		}
	}
	if !any {
		a.recordRunTombstone(s.BotID, s.ID, s.ID, label)
	}
}

// sideEffectTool 判断工具是否有副作用（写入/shell/子任务/非只读）。
// shell 无法预知写了什么，按有副作用记；恢复时只明示写入类幂等键，
// shell 完成数进断点摘要，由模型核对现状。写入判定认 tag 声明
// (批 4),未声明按内置默认名单兜底。声明非 write 不能豁免:
// 已知 readOnly=false 的工具保守按有副作用记 run 日志(评审修
// 复)——插件声明 validation 却实际落盘时,日志里仍有副作用事实。
// readOnly 未知(旧记录/旧 agent)不猜,按旧口径。
func sideEffectTool(c *ToolCall) bool {
	if c == nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(c.Name)) {
	case "run_shell", "shell", "exec", "subagent":
		return true
	}
	if isWriteTool(c) {
		return true
	}
	return c.ReadOnly != nil && !*c.ReadOnly
}

// unknownSideEffectTool 判断中断未等到结果时是否进 UnknownWrites
// (恢复先核对现状):写入类恒进;声明了非 write tag 但
// readOnly=false 的保守进——tag 声明不能把可能的落盘藏起来。
// shell/subagent/未声明 tag 的非只读工具不进:前两者另有断点
// 口径,后者面太宽(ask/plan 等非落盘副作用会刷屏误报)。
func unknownSideEffectTool(c *ToolCall) bool {
	if c == nil {
		return false
	}
	if isWriteTool(c) {
		return true
	}
	return len(c.Tags) > 0 && !toolHasTag(c, toolTagWrite) &&
		!toolHasTag(c, toolTagPlan) && !toolHasTag(c, toolTagShell) &&
		!toolHasTag(c, toolTagSubagent) &&
		c.ReadOnly != nil && !*c.ReadOnly
}

// toolIdempotencyKey 是写入工具的完成标记：工具名+参数的哈希。
// 同一笔写入重发参数相同则键相同；参数不同是另一笔，不误拦。
// 只存哈希不存参数原文，日志不抄敏感内容。
func toolIdempotencyKey(c *ToolCall) string {
	if c == nil || !isWriteTool(c) {
		return ""
	}
	sum := sha256.Sum256([]byte(strings.ToLower(c.Name) + "\x00" + strings.TrimSpace(c.Args)))
	return "w-" + hex.EncodeToString(sum[:8])
}

// recordRunStart 在一轮真正交给机器人前落 run/start（含契约目标与
// 用户原话限长版）。fromRun 非零表示恢复续跑。
func (a *App) recordRunStart(s *Session, m *Message, userText string, fromRun int) {
	if s == nil || m == nil {
		return
	}
	goal := ""
	if m.Brief != nil {
		goal = m.Brief.Goal
	}
	a.appendRunEvent(RunEvent{
		Type: RunEventStart, SessionID: s.ID, BotID: s.BotID, RunID: m.ID,
		FromRun: fromRun, Goal: Clip(goal, 200), UserText: Clip(userText, 500),
		Mode: NormalizeExecMode(m.ExecMode), Compact: m.Compact != nil,
		Brief: cloneBrief(m.Brief),
	})
}

// maxRunFinalTextRunes 是 run/report 快照里最终正文的上限：汇报全文
// 进日志，正文只留足够恢复展示的一段；超限截断并在文末明示，完整
// 正文的正本仍是 state.json 投影（没崩溃时它一直在）。
const maxRunFinalTextRunes = 32 << 10

func clipRunFinalText(text string) string {
	r := []rune(text)
	if len(r) <= maxRunFinalTextRunes {
		return text
	}
	return string(r[:maxRunFinalTextRunes]) + "\n…（正文超长，运行日志快照已截断；完整正文见会话记录）"
}

// recordRunReport 落汇报快照（run/report）：汇报全文 + 最终正文 +
// 结局。必须在 run/end（或 run/interrupted）之前调用——崩溃在两者
// 之间时，对账凭快照判定结局已定、恢复汇报，不把成功轮次误判成
// 中断。AGENT 轮次没有汇报也落快照（正文恢复靠它），摘要轮同理
// （摘要正文靠它在重启后补应用压缩）。
func (a *App) recordRunReport(s *Session, m *Message, status, reason string) {
	if s == nil || m == nil {
		return
	}
	a.appendRunEvent(runReportEvent(s, m, status, reason))
}

// runReportEvent 组汇报快照事件(recordRunEnd 批量落盘用)。
func runReportEvent(s *Session, m *Message, status, reason string) RunEvent {
	return RunEvent{
		Type: RunEventReport, SessionID: s.ID, BotID: s.BotID, RunID: m.ID,
		Status: status, Reason: Clip(reason, 300),
		Report: cloneReport(m.Report), FinalText: clipRunFinalText(m.Text),
	}
}

// recordRunEnd 落汇报快照、产物事件与 run/end。status: done|failed|stopped。
// 顺序即崩溃语义：快照先行（结局已定），产物次之，end 最后；任一
// 写入点崩溃，对账都能按已落盘的最靠后事实修复投影。
func (a *App) recordRunEnd(s *Session, m *Message, status, reason string) {
	if s == nil || m == nil {
		return
	}
	// 整组一次 write+fsync(批4):顺序不变(快照→产物→end)。
	evs := []RunEvent{runReportEvent(s, m, status, reason)}
	if m.Report != nil {
		for _, art := range m.Report.Artifacts {
			evs = append(evs, RunEvent{
				Type: RunEventArtifact, SessionID: s.ID, BotID: s.BotID, RunID: m.ID,
				Label: Clip(art, 240),
			})
		}
	}
	evs = append(evs, RunEvent{
		Type: RunEventEnd, SessionID: s.ID, BotID: s.BotID, RunID: m.ID,
		Status: status, Reason: Clip(reason, 300),
	})
	a.appendRunEvents(evs)
}

// recordRunCheckpoint 落一步 checkpoint：plan 更新与每个工具完成都
// 是一步，恢复点 = 最近一条 checkpoint。
func (a *App) recordRunCheckpoint(s *Session, m *Message, label string) {
	if s == nil || m == nil {
		return
	}
	a.appendRunEvent(runCheckpointEvent(s, m, label))
}

// runCheckpointEvent 组 checkpoint 事件(工具完成批量落盘用)。
func runCheckpointEvent(s *Session, m *Message, label string) RunEvent {
	ev := RunEvent{
		Type: RunEventCheckpoint, SessionID: s.ID, BotID: s.BotID, RunID: m.ID,
		Label: Clip(label, 160),
	}
	if s.Todo != nil {
		ev.PlanDone, ev.PlanTotal = s.Todo.Counts()
	}
	return ev
}

// runToolPhase 返回某工具在日志重放中的阶段（"" 未见过）。
// 工具进度更新会反复发 running、结果可能重发，落日志前先去重，
// 避免日志被进度事件刷屏、checkpoint 计数失真。
func (a *App) runToolPhase(s *Session, m *Message, toolID string) string {
	a.runMu.Lock()
	defer a.runMu.Unlock()
	a.ensureRunLoadedLocked(s.BotID, s.ID)
	if st := a.runStates[s.ID][m.ID]; st != nil {
		return st.toolState[toolID]
	}
	return ""
}

// recordRunTool 把工具状态变化折进日志：running 记 start（去重），
// 完成/失败记 done（写入类带幂等键与改动文件）并落 checkpoint。
func (a *App) recordRunTool(s *Session, m *Message, call *ToolCall) {
	if s == nil || m == nil || call == nil || call.ID == "" {
		return
	}
	phase := a.runToolPhase(s, m, call.ID)
	if phase == "done" || phase == "failed" {
		return // 结果已落日志，重复事件不重复记
	}
	if call.State == ToolRunning && phase == "running" {
		return // 进度更新不重复记 start
	}
	base := RunEvent{SessionID: s.ID, BotID: s.BotID, RunID: m.ID,
		ToolID: call.ID, Tool: call.Name, Tags: append([]string(nil), call.Tags...),
		Source: call.Source, SideEffect: sideEffectTool(call)}
	if call.ReadOnly != nil {
		ro := *call.ReadOnly
		base.ReadOnly = &ro
	}
	if call.Name == "subagent" {
		if call.State == ToolRunning {
			base.Type = RunEventSubStart
			a.appendRunEvent(base)
			return
		}
		base.Type = RunEventSubDone
		base.Status = "done"
		if call.State == ToolFailed {
			base.Status = "failed"
		}
		base.Label = subagentLabel(call)
		a.appendRunEvents([]RunEvent{base,
			runCheckpointEvent(s, m, "子任务"+map[string]string{"done": "完成", "failed": "失败"}[base.Status]+"："+base.Label)})
		return
	}
	switch call.State {
	case ToolRunning:
		base.Type = RunEventToolStart
		a.appendRunEvent(base)
	case ToolDone, ToolFailed:
		base.Type = RunEventToolDone
		base.Status = "done"
		if call.State == ToolFailed {
			base.Status = "failed"
		}
		if call.State == ToolDone {
			base.Key = toolIdempotencyKey(call)
			base.Files = toolChangedFiles(call)
		}
		a.appendRunEvents([]RunEvent{base,
			runCheckpointEvent(s, m, "工具 "+call.Name+" "+base.Status)})
	}
}

// recordRunDecision 记审批/提问的等待与决定：恢复时能看到断点处
// 在等谁拍板，而不是只看到「中断」。
func (a *App) recordRunDecision(botID, turn int, label string) {
	m, s := a.botTurn(botID, turn)
	if s == nil || m == nil {
		return
	}
	a.appendRunEvent(RunEvent{
		Type: RunEventDecision, SessionID: s.ID, BotID: s.BotID, RunID: m.ID,
		Label: Clip(label, 200),
	})
}

// interruptedReason 判断一轮失败是不是「进程/连接中断」这类可恢复
// 中断，而不是模型/参数层面的普通失败。普通失败走 run/end failed
// + 汇报未完成一键继续，不冒充断点恢复。
func interruptedReason(reason string) bool {
	upper := strings.ToUpper(reason)
	for _, kw := range []string{"进程已退出", "进程已经停止", "连接中断", "EUNAVAILABLE", "CONNECTION RESET", "CONNECTION REFUSED"} {
		if strings.Contains(reason, kw) || strings.Contains(upper, kw) {
			return true
		}
	}
	return false
}

// recoveryFor 按重放状态 + 当前环境判定可否恢复。判定现算不落盘：
// 工作目录修好后下次启动自动变回可恢复，不被旧结论钉死。
func (a *App) recoveryFor(s *Session, st *RunState) *RunRecovery {
	if s == nil || st == nil {
		return nil
	}
	if st.Status != RunRunning && st.Status != RunInterrupted {
		return nil
	}
	rec := &RunRecovery{
		State: "recoverable", LastStep: st.LastStep,
		PlanDone: st.PlanDone, PlanTotal: st.PlanTotal,
		ToolsDone: st.ToolsDone, WritesDone: len(st.CompletedWrites),
		UnknownWrite: len(st.UnknownWrites) > 0, CheckpointAt: st.LastCheckpoint,
	}
	switch {
	case st.Goal == "" && st.UserText == "":
		// 有事件却没有 run/start 的目标/原话：日志缺开始段，
		// 断点不可信，明示不可恢复而不是猜原任务。
		rec.State = "unrecoverable"
		rec.Reason = "运行日志缺开始事件，无法确认原任务与断点；会话与记录保留，可手动重新发一轮。"
	case st.Corrupt > 0:
		rec.State = "unrecoverable"
		rec.Reason = fmt.Sprintf("运行日志有 %d 行损坏，断点不可信；会话与记录保留，可手动重新发一轮。", st.Corrupt)
	default:
		if bot := a.BotByID(s.BotID); bot == nil {
			rec.State = "unrecoverable"
			rec.Reason = "机器人已不存在，无法恢复执行；会话与记录保留。"
		} else if ws := a.EffectiveWorkspace(bot); ws != "" {
			if _, err := os.Stat(ws); err != nil {
				rec.State = "unrecoverable"
				rec.Reason = "工作目录不存在（" + ws + "），恢复后也无法继续；会话与记录保留，修复目录后重启即可恢复。"
			}
		}
	}
	if rec.State == "recoverable" && rec.Reason == "" {
		rec.Reason = st.Reason
	}
	return rec
}

// markRunInterrupted 是应用活着时机器人进程被杀/连接断的入口：
// 本轮转 interrupted 并挂恢复提示，不等重启。
func (a *App) markRunInterrupted(s *Session, m *Message, reason string) {
	if s == nil || m == nil {
		return
	}
	// 汇报快照先行：进程被杀这一轮的汇报（已收集+未完成）同样不能
	// 因随后崩溃丢掉；快照结局记 interrupted，对账不误判成成功。
	a.recordRunReport(s, m, RunInterrupted, reason)
	a.appendRunEvent(RunEvent{
		Type: RunEventInterrupted, SessionID: s.ID, BotID: s.BotID, RunID: m.ID,
		Status: RunInterrupted, Reason: Clip(reason, 300),
	})
	if st, ok := a.RunStateFor(s.ID, m.ID); ok {
		m.Recovery = a.recoveryFor(s, st)
	}
}

// RecoverRun 一键恢复被中断的一轮：带断点上下文新开一轮续跑。
// 已完成写入以幂等键清单明示跳过。shared 任务互斥期间明示
// 拒绝不绕过（评审中 7）；派发成功后才记 recovered 并摘入口
// ——启动/发送失败时 checkpoint 入口保留，可修复后重试，
// 不先清入口再丢断点。
func (a *App) RecoverRun(sessionID, runID int) error {
	s := a.SessionByID(sessionID)
	if s == nil {
		return fmt.Errorf("会话不存在")
	}
	if s.Running() {
		return fmt.Errorf("本会话正在执行，先等它结束或停止本轮")
	}
	st, ok := a.RunStateFor(sessionID, runID)
	if !ok {
		return fmt.Errorf("没有这一轮的运行日志，无法恢复")
	}
	rec := a.recoveryFor(s, st)
	if rec == nil {
		return fmt.Errorf("这一轮已结束，不需要恢复")
	}
	var msg *Message
	for _, m := range s.Messages {
		if m != nil && m.ID == runID {
			msg = m
		}
	}
	if rec.State != "recoverable" {
		if msg != nil {
			msg.Recovery = rec
			a.persist()
		}
		return fmt.Errorf("%s", rec.Reason)
	}
	if msg != nil && (msg.ContinueConsumed || continueSuperseded(s, msg)) {
		return fmt.Errorf("这一轮的恢复入口已被后续轮次取代，不再按旧断点续跑")
	}
	prompt := recoveryPrompt(s, msg, st)
	// 续跑与桌面发送同一生命周期,差异只剩显式参数:来源标注
	// RecoverFrom 直传 run/start,不再靠全局瞬时字段传递。
	// 先派发核对结果，成功后才记 recovered/摘入口/消费入口。
	snapshot := len(s.Messages)
	if err := a.sendTextWith(s, prompt, nil, turnStartOptions{Source: TurnSourceRecover, RecoverFrom: runID}); err != nil {
		a.rollbackFailedContinueSend(s, snapshot)
		return fmt.Errorf("恢复没有发出去：%w（断点入口保留，可修复后重试）", err)
	}
	// 派发成功≠真恢复(批3):BotStarting 异步初始化失败会在
	// 摘提示消费之后才报。先摘提示防重复点击并登记待确认
	// 快照,recovered 事件等新轮真进展才落;无进展失败/停止
	// 回滚失败轮并恢复 checkpoint 入口,不报假成功。
	if msg != nil {
		a.registerPendingContinue(s, msg, snapshot, false, true)
	}
	a.persist()
	return nil
}

// DismissRunRecovery 关闭恢复提示（用户决定不恢复/已知不可恢复）。
// 追加 dismissed 事件并摘提示横幅，会话与日志保留；但降级
// 警告不可绕（批3）：原因转存 ContinueWarning——之后统一
// 继续文本与手动下一轮 preamble 都仍带「不按断点跳过已
// 完成写入、先核对现状」，直到一轮真完成才清。无降级内容
// 时同样转存，防手动普通继续绕过核对。
func (a *App) DismissRunRecovery(sessionID, runID int) {
	s := a.SessionByID(sessionID)
	if s == nil {
		return
	}
	a.appendRunEvent(RunEvent{
		Type: RunEventDismissed, SessionID: s.ID, BotID: s.BotID, RunID: runID,
		Status: RunDismissed,
	})
	for _, m := range s.Messages {
		if m != nil && m.ID == runID {
			if m.Recovery != nil {
				reason := m.Recovery.Reason
				if m.Recovery.State == "recoverable" {
					reason = "已放弃断点恢复（用户选择不恢复）"
					if m.Recovery.UnknownWrite {
						reason += "；有写入结果未知"
					}
				}
				if reason == "" {
					reason = "断点不可恢复"
				}
				m.ContinueWarning = reason
			}
			m.Recovery = nil
		}
	}
	a.persist()
}

// recoveryPrompt 拼续跑上下文：原任务、最近 checkpoint、plan 未完成
// 步、已完成写入幂等键清单（跳过不重复）、结果未知的写入（先核对）。
// 以「继续上一轮未完成」开头，沿用同一任务契约（inheritBrief）。
func recoveryPrompt(s *Session, msg *Message, st *RunState) string {
	var b strings.Builder
	// 首句带原目标：无契约可继承时新契约目标也不被提示语污染。
	goal := st.Goal
	if goal == "" {
		goal = st.UserText
	}
	if goal != "" {
		b.WriteString("继续上一轮未完成的部分（原目标：" + goal + "）。")
	} else {
		b.WriteString("继续上一轮未完成的部分。")
	}
	b.WriteString("上一轮执行中断（进程被杀/重启），已停在最近 checkpoint，从断点继续，不要从头重做。\n")
	if st.LastStep != "" {
		b.WriteString(fmt.Sprintf("最近完成步：%s（共 %d 个 checkpoint、%d 个工具完成）\n",
			st.LastStep, st.Checkpoints, st.ToolsDone))
	}
	if s != nil && s.Todo != nil && len(s.Todo.Steps) > 0 {
		done, total := s.Todo.Counts()
		b.WriteString(fmt.Sprintf("计划进度 %d/%d，未完成步：\n", done, total))
		for _, step := range s.Todo.Steps {
			if step.Status != "completed" {
				b.WriteString("- " + step.Content + "（" + step.Status + "）\n")
			}
		}
	}
	if len(st.CompletedWrites) > 0 {
		b.WriteString("以下写入已完成（幂等键标记），不要重复执行；先核对文件现状，现状已符合就跳过：\n")
		for _, w := range st.CompletedWrites {
			line := "- " + w.Key + " " + w.Tool
			if len(w.Files) > 0 {
				line += "：" + strings.Join(w.Files, "、")
			}
			b.WriteString(line + "\n")
		}
	}
	if len(st.UnknownWrites) > 0 {
		b.WriteString("有写入/副作用工具在中断时未等到结果，是否落盘未知：先核对相关文件现状再决定是否重做，不要假设已成功或未成功。\n")
	}
	if msg != nil {
		var children []string
		for _, c := range msg.Tools {
			if c != nil && strings.ToLower(c.Name) == "subagent" && c.State == ToolFailed {
				if id := subagentChildID(c); id != "" {
					children = append(children, subagentLabel(c)+"（childSessionId="+id+"）")
				}
			}
		}
		if len(children) > 0 {
			b.WriteString("中断的子任务用 childSessionId 续派同一子会话带上下文继续：" +
				strings.Join(children, "；") + "。\n")
		}
	}
	b.WriteString("做完按契约逐项核对汇报，未完成与风险明示。")
	// 断点续跑同样带会话任务图调度建议(批 E,与统一继续同口径)。
	return appendTaskGraphAdvice(s, msg, b.String())
}
