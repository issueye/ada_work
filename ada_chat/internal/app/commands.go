package app

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// commands.go 是输入区「指令」的宿主侧实现。首个指令「摘要」是
// **当前会话压缩**(compact),不是新开旁聊：在当前会话里跑一轮摘要
// 生成，成功后把较早消息替换成一条摘要消息、保留最近几条原文，
// 并让 agent 侧会话在下一轮重建（摘要+最近消息经 HistoryPrompt
// 续接上下文）。生成成功前原文一概不动，失败/取消只留一张失败卡，
// 原文不丢；压缩后可撤销、也可展开查看被压缩的原文。

// CompactInfo 挂在摘要消息上，记录一次压缩的状态与撤销快照。
type CompactInfo struct {
	// State: running 生成中 / done 已压缩 / failed 失败（原文未改动）。
	State string `json:"state"`
	// OriginalCount 是被压缩（或将要被压缩）的较早消息条数。
	OriginalCount int `json:"originalCount,omitempty"`
	// KeptCount 是保留原文的最近消息条数。
	KeptCount int `json:"keptCount,omitempty"`
	// OlderIDs/KeptIDs 是生成开始时定下的分界（按消息 id):
	// 生成期间会话里多出的消息（注入/排队落地）不进分界，压缩后
	// 排在保留段之后，不丢。
	OlderIDs []int `json:"olderIds,omitempty"`
	KeptIDs  []int `json:"keptIds,omitempty"`
	// Original 是被压缩消息的原文快照，供「查看原文」与撤销；
	// 只保留最近一次压缩的快照（再次压缩时旧快照剥掉，防嵌套膨胀）。
	Original []*Message `json:"original,omitempty"`
	// GraphSkeleton 是 Original 被剥（二次压缩/分支克隆）后
	// 保留的任务图骨架（批3）：每条助手消息一个占位（保轮次
	// 标号）+ subagent 工具卡的最小字段，任务图节点不因剥
	// 原文丢失。只供 SessionTaskGraph 展开，不供查看/撤销。
	GraphSkeleton []*Message `json:"graphSkeleton,omitempty"`
	// Error 是失败原因（failed 时）。
	Error string    `json:"error,omitempty"`
	At    time.Time `json:"at,omitempty"`
}

const (
	CompactRunning = "running"
	CompactDone    = "done"
	CompactFailed  = "failed"
)

// compactKeepRecent 是压缩后保留原文的最近消息条数（约两轮）。
// 分界会往前对齐到一条用户消息开头，不把一轮拆成两半。
const compactKeepRecent = 4

// compactMinOlder 是值得压缩的最少较早消息条数：太少直接明示不压，
// 不为一两条消息跑一轮模型再把上下文搅乱。
const compactMinOlder = 2

// summaryTranscriptChars 是摘要请求里带过去的较早记录上限（runes)。
// 超限只带最近一段并在文首明示省略，不假装读了全文。
const summaryTranscriptChars = 48 << 10

// compactSummaryMaxRunes 是落盘摘要的上限：摘要本身不能比原文还占
// 上下文；模型写超了截断并明示。
const compactSummaryMaxRunes = 16 << 10

// compactRunning 报告会话当前是否在跑摘要压缩轮(最后
// 一条 assistant 是生成中的摘要卡)。
func compactRunning(s *Session) bool {
	if s == nil || len(s.Messages) == 0 {
		return false
	}
	last := s.Messages[len(s.Messages)-1]
	return last != nil && last.Streaming && last.Compact != nil &&
		last.Compact.State == CompactRunning
}

// RunCompactCommand 在 sessionID 的当前会话里启动摘要压缩：
// 追加一张「生成中」的摘要卡并把摘要请求交给该会话的机器人，
// 返回摘要消息。原文在生成成功前不动（见 applyCompact)。
// 会话不存在/无机器人/托管任务/正在生成/消息太少时报错，不留卡。
func (a *App) RunCompactCommand(sessionID int) (*Message, error) {
	s := a.SessionByID(sessionID)
	if s == nil {
		return nil, fmt.Errorf("会话不存在")
	}
	if s.BotID == 0 || a.BotByID(s.BotID) == nil {
		return nil, fmt.Errorf("这个会话没有绑定的机器人")
	}
	if s.TaskID != 0 {
		return nil, fmt.Errorf("托管任务会话不能压缩")
	}
	if s.Running() {
		return nil, fmt.Errorf("当前一轮还在生成，等它结束再压缩")
	}
	if a.Engine == nil {
		return nil, fmt.Errorf("机器人进程还没有接上")
	}
	// 上一次失败的摘要卡只是记录，不算对话内容：新一轮压缩前摘掉，
	// 免得它被算进分界或留在摘要与原文之间。
	msgs := make([]*Message, 0, len(s.Messages))
	for _, m := range s.Messages {
		if m != nil && m.Compact != nil && m.Compact.State == CompactFailed {
			continue
		}
		msgs = append(msgs, m)
	}
	split := len(msgs) - compactKeepRecent
	for split > 0 && split < len(msgs) && msgs[split].Role != RoleUser {
		split--
	}
	if split < compactMinOlder {
		return nil, fmt.Errorf("消息还太少，不需要压缩（保留最近 %d 条后没有可压缩的较早记录）", compactKeepRecent)
	}
	older, recent := msgs[:split], msgs[split:]
	transcript := summaryTranscript(older)
	if strings.TrimSpace(transcript) == "" {
		return nil, fmt.Errorf("这个会话还没有可摘要的内容")
	}
	s.Messages = msgs
	// 摘要轮走统一 Turn 生命周期,差异只剩显式参数:不带 preamble
	// (编排/记忆/待消费留给下一轮真消息,plan/契约状态以快照文本
	// 进摘要请求)、清历史、钉 AGENT(不走契约/先回复/汇报)、
	// run/start 记指令名不抄请求全文。启动/发送/收尾与桌面发送
	// 同一口径,不再自写一份。
	ctx := a.beginTurn(s, compactPrompt(s, transcript), turnStartOptions{
		Source:       TurnSourceCompact,
		SkipPreamble: true,
		History:      historyClear,
		Mode:         ExecModeAgent,
		RunLabel:     "指令 · 摘要（压缩当前会话）",
		Compact: &CompactInfo{
			State:         CompactRunning,
			OriginalCount: len(older),
			KeptCount:     len(recent),
			OlderIDs:      messageIDs(older),
			KeptIDs:       messageIDs(recent),
			At:            a.now(),
		},
	})
	s.Preview = "摘要生成中（压缩当前会话）…"
	s.Updated = a.now()
	a.dispatchTurn(ctx, nil)
	return ctx.Message, nil
}

func messageIDs(msgs []*Message) []int {
	ids := make([]int, 0, len(msgs))
	for _, m := range msgs {
		if m != nil {
			ids = append(ids, m.ID)
		}
	}
	return ids
}

// compactPrompt 是摘要请求的全文：指令 + 必须保住的状态快照 +
// 较早记录。最近几条原文压缩后仍在会话里，不进摘要请求。
func compactPrompt(s *Session, transcript string) string {
	var b strings.Builder
	b.WriteString("【指令 · 摘要（压缩当前会话）】请把下面这段较早的会话记录压缩成一份摘要，" +
		"它将替换原文成为本会话后续上下文的一部分（最近几条消息会保留原文，不在下面）。\n" +
		"要求：只依据记录与状态快照，不要调用工具、不要续做其中的任务、不要编造；" +
		"按「目标 / 进展 / 关键结论 / 文件与提交 / 未完成 / 下一步」组织；" +
		"契约条目 id、plan 步状态与验收证据、未完成项、用户明确的取舍与禁区必须原样保住；" +
		"尽量简洁，不要复述流水账。\n")
	if snap := compactStateSnapshot(s); snap != "" {
		b.WriteString("\n【当前状态快照（摘要必须保住）】\n")
		b.WriteString(snap)
	}
	b.WriteString("\n【较早的会话记录】\n\n")
	b.WriteString(transcript)
	return b.String()
}

// compactStateSnapshot 把 plan/契约/未完成拼成文本随摘要请求走：
// 压缩替换的是消息，任务状态本身留在会话里（Todo 不动）,但摘要
// 正文也要带上，agent 重建上下文后只读摘要+最近消息就能接上。
func compactStateSnapshot(s *Session) string {
	var b strings.Builder
	if s.Todo != nil && len(s.Todo.Steps) > 0 {
		done, total := s.Todo.Counts()
		fmt.Fprintf(&b, "plan(%d/%d):\n", done, total)
		for _, step := range s.Todo.Steps {
			b.WriteString("- [" + step.Status + "] ")
			if step.ID != "" {
				b.WriteString(step.ID + " ")
			}
			b.WriteString(step.Content)
			if len(step.BriefRefs) > 0 {
				b.WriteString(" (契约 " + strings.Join(step.BriefRefs, ",") + ")")
			}
			if strings.TrimSpace(step.Acceptance) != "" {
				b.WriteString(";验收：" + step.Acceptance)
			}
			if strings.TrimSpace(step.Evidence) != "" {
				b.WriteString(";证据：" + step.Evidence)
			}
			b.WriteString("\n")
		}
	}
	for i := len(s.Messages) - 1; i >= 0; i-- {
		m := s.Messages[i]
		if m == nil {
			continue
		}
		if m.Brief != nil {
			b.WriteString("任务契约：目标：" + m.Brief.Goal + "\n")
			for _, it := range m.Brief.Deliverables {
				b.WriteString("- 交付 " + it.ID + ":" + it.Text + briefSupersededNote(it) + "\n")
			}
			for _, it := range m.Brief.Acceptance {
				b.WriteString("- 验收 " + it.ID + ":" + it.Text + briefSupersededNote(it) + "\n")
			}
			for _, a := range m.Brief.Amendments {
				if a.Rejected != "" {
					b.WriteString("- 修订被拒（口径未变）:" + a.Rejected + "\n")
				} else if a.Supersedes != "" {
					b.WriteString("- 修订 " + a.ID + " 取代 " + a.Supersedes + "（原因:" + a.Reason + "）\n")
				} else {
					b.WriteString("- 修订新增 " + a.ID + "（原因:" + a.Reason + "）\n")
				}
			}
			for _, x := range m.Brief.Boundaries {
				b.WriteString("- 边界：" + x + "\n")
			}
			for _, x := range m.Brief.Decisions {
				b.WriteString("- 需拍板：" + x + "\n")
			}
			break
		}
	}
	for i := len(s.Messages) - 1; i >= 0; i-- {
		m := s.Messages[i]
		if m != nil && m.Report != nil && len(m.Report.Unfinished) > 0 {
			b.WriteString("最近汇报未完成：\n")
			for _, u := range m.Report.Unfinished {
				b.WriteString("- " + u + "\n")
			}
			break
		}
	}
	return b.String()
}

// applyCompact 在摘要生成成功后把较早消息替换为摘要消息：
// [摘要， 最近原文..., 生成期间多出的消息...]。Todo/队列/待消费
// 上下文一概不动；agent 侧旧会话作废，下一轮重建并经
// HistoryPrompt 喂「摘要+最近消息」,plan 靠 PreserveTodoOnRebuild
// 在重建时保住。摘要为空返回 false,调用方按失败处理、原文不动。
func (a *App) applyCompact(s *Session, m *Message) bool {
	summary := strings.TrimSpace(m.Text)
	if summary == "" || m.Compact == nil {
		return false
	}
	if r := []rune(summary); len(r) > compactSummaryMaxRunes {
		summary = string(r[:compactSummaryMaxRunes]) + "\n…(摘要超长，已截断；原文可在本卡展开查看）"
	}
	olderSet := map[int]bool{}
	for _, id := range m.Compact.OlderIDs {
		olderSet[id] = true
	}
	keptSet := map[int]bool{}
	for _, id := range m.Compact.KeptIDs {
		keptSet[id] = true
	}
	var older, kept, extra []*Message
	for _, x := range s.Messages {
		switch {
		case x == nil || x.ID == m.ID:
		case olderSet[x.ID]:
			older = append(older, x)
		case keptSet[x.ID]:
			kept = append(kept, x)
		default:
			extra = append(extra, x)
		}
	}
	if len(older) == 0 {
		return false
	}
	// 只留最近一次撤销快照：旧摘要消息进快照时剥掉它自己的快照，
	// 防反复压缩让 state.json 嵌套膨胀。剥前先留任务图骨架
	// (批3):二次压缩不再丢第一段的任务图节点。
	for _, x := range older {
		if x.Compact != nil {
			if len(x.Compact.GraphSkeleton) == 0 && len(x.Compact.Original) > 0 {
				x.Compact.GraphSkeleton = graphSkeleton(x.Compact.Original)
			}
			x.Compact.Original = nil
		}
	}
	m.Text = summary
	m.Parts = nil
	m.Tools = nil
	m.Compact.State = CompactDone
	m.Compact.Original = older
	m.Compact.OriginalCount = len(older)
	m.Compact.KeptCount = len(kept)
	m.Compact.Error = ""
	m.Compact.At = a.now()
	// 锚在被压缩段的已消费发送气泡随原文折叠进摘要：不
	// 折叠的话锚点成孤儿，投影会把旧气泡附到尾部重现。
	// 待投递/未送达不折叠，仍附尾部可见可操作。
	for i := range s.UserSent {
		if olderSet[s.UserSent[i].AnchorTurnID] &&
			a.UserSentConsumed(s, s.UserSent[i]) {
			s.UserSent[i].Folded = true
		}
	}
	s.Messages = append([]*Message{m}, kept...)
	s.Messages = append(s.Messages, extra...)
	// 早期记忆块随较早消息一起被折叠：清注入哈希，下一轮整块重注入。
	a.clearMemoryInjection(s.ID)
	a.resetAgentSession(s)
	s.Preview = Clip(fmt.Sprintf("已压缩 %d 条为摘要 · 保留最近 %d 条", len(older), len(kept)), 88)
	s.Updated = a.now()
	return true
}

// failCompact 把摘要卡标为失败：原文一条不动，只留卡说明原因，
// 用户可原地重新压缩。reason 为空按「没有生成摘要」。
func (a *App) failCompact(s *Session, m *Message, reason string) {
	if m.Compact == nil {
		return
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "没有生成摘要"
	}
	m.Compact.State = CompactFailed
	m.Compact.Error = reason
	m.Compact.At = a.now()
	// 失败卡正文不留半截摘要冒充结果；原因在卡上明示。
	m.Text = ""
	m.Parts = nil
	m.Tools = nil
	s.Preview = Clip("摘要压缩失败，原文未改动："+reason, 88)
	s.Updated = a.now()
}

// UndoCompact 撤销一次已完成的压缩：原文放回、摘要卡摘掉，
// 压缩之后新增的消息排在原文+保留段之后不丢。agent 侧会话
// 同样作废重建（下一轮经 HistoryPrompt 喂恢复后的记录，受其
// 上限约束，不是原 RPC 上下文的逐字恢复）。
func (a *App) UndoCompact(sessionID, messageID int) error {
	s := a.SessionByID(sessionID)
	if s == nil {
		return fmt.Errorf("会话不存在")
	}
	if s.Running() {
		return fmt.Errorf("当前一轮还在生成，不能撤销压缩")
	}
	var card *Message
	for _, m := range s.Messages {
		if m != nil && m.ID == messageID {
			card = m
			break
		}
	}
	if card == nil || card.Compact == nil || card.Compact.State != CompactDone ||
		len(card.Compact.Original) == 0 {
		return fmt.Errorf("这条摘要没有可撤销的原文")
	}
	keptSet := map[int]bool{}
	for _, id := range card.Compact.KeptIDs {
		keptSet[id] = true
	}
	var kept, extra []*Message
	for _, x := range s.Messages {
		switch {
		case x == nil || x.ID == card.ID:
		case keptSet[x.ID]:
			kept = append(kept, x)
		default:
			extra = append(extra, x)
		}
	}
	msgs := append([]*Message{}, card.Compact.Original...)
	msgs = append(msgs, kept...)
	msgs = append(msgs, extra...)
	s.Messages = msgs
	// 原文恢复，压缩时折叠的发送气泡按锚点一并恢复投影；
	// 更早一次压缩折叠的锚点不在本卡原文里，保持折叠。
	originalSet := map[int]bool{}
	for _, x := range card.Compact.Original {
		if x != nil {
			originalSet[x.ID] = true
		}
	}
	for i := range s.UserSent {
		if originalSet[s.UserSent[i].AnchorTurnID] {
			s.UserSent[i].Folded = false
		}
	}
	// 撤销后 agent 会话重建、上下文经 HistoryPrompt 续接，早期记忆
	// 块不在其中：同样清哈希，下一轮整块重注入。
	a.clearMemoryInjection(s.ID)
	a.resetAgentSession(s)
	s.Preview = "已撤销摘要压缩，原文恢复"
	s.Updated = a.now()
	a.persist()
	return nil
}

// resetAgentSession 作废 agent 侧旧会话：清落盘 RPC id 并通知引擎
// 丢掉进程内绑定，下一轮新建 agent 会话、经 HistoryPrompt 续接
// 宿主记录。Todo 靠 PreserveTodoOnRebuild 在重建时保住，用量
// 属于旧上下文一并清掉等下一轮重报。
func (a *App) resetAgentSession(s *Session) {
	s.RPCSessionID = ""
	s.Usage = nil
	s.PreserveTodoOnRebuild = true
	if eng, ok := a.Engine.(BotSessionResetEngine); ok {
		eng.ForgetSession(s.ID)
	}
}

// summaryTranscript 把较早消息拼成给摘要请求的记录：用户/助手正文
// 为主，汇报结论与工具名作佐证，工具结果只带截断摘要。
// 超限保留最近一段并明示。
func summaryTranscript(msgs []*Message) string {
	var parts []string
	for _, m := range msgs {
		if m == nil {
			continue
		}
		var b strings.Builder
		switch m.Role {
		case RoleUser:
			if strings.TrimSpace(m.Text) == "" {
				continue
			}
			b.WriteString("用户：")
			b.WriteString(strings.TrimSpace(m.Text))
		case RoleAssistant:
			text := strings.TrimSpace(m.Text)
			if m.Report != nil && strings.TrimSpace(m.Report.Conclusion) != "" {
				text = strings.TrimSpace(m.Report.Conclusion)
			}
			if text == "" && len(m.Tools) == 0 {
				continue
			}
			if m.Compact != nil && m.Compact.State == CompactDone {
				b.WriteString("助手（此前摘要）:")
			} else {
				b.WriteString("助手：")
			}
			b.WriteString(text)
			if m.Report != nil {
				for _, u := range m.Report.Unfinished {
					b.WriteString("\n- 未完成：" + u)
				}
			}
			for _, c := range m.Tools {
				if c == nil {
					continue
				}
				b.WriteString("\n  [工具 " + c.Name + " " + toolStateText(c.State) + "] " + clipRunes(c.Result, 240))
			}
		default:
			continue
		}
		parts = append(parts, b.String())
	}
	joined := strings.Join(parts, "\n\n")
	if r := []rune(joined); len(r) > summaryTranscriptChars {
		joined = "…(更早的对话已省略，以下是最近一段）\n\n" + string(r[len(r)-summaryTranscriptChars:])
	}
	return joined
}

// graphSkeleton 把一段消息压成任务图骨架(批3):递归展开旧
// 压缩卡(Original 优先,已剥则其骨架),每条助手消息留占位
// (id/模式,保会话图轮次标号与去重口径),subagent 工具卡
// 只留图重建需要的最小字段(参数含 taskId/依赖/契约引用,
// details 只留 childSessionId/status 供续派认领)。正文、
// 汇报、其它工具一概不带,骨架体积与节点数同阶不膨胀。
func graphSkeleton(msgs []*Message) []*Message {
	var out []*Message
	var walk func(ms []*Message)
	walk = func(ms []*Message) {
		for _, m := range ms {
			if m == nil {
				continue
			}
			if m.Compact != nil && m.Compact.State == CompactDone &&
				(len(m.Compact.Original) > 0 || len(m.Compact.GraphSkeleton) > 0) {
				if len(m.Compact.Original) > 0 {
					walk(m.Compact.Original)
				} else {
					walk(m.Compact.GraphSkeleton)
				}
				continue
			}
			if m.Role != RoleAssistant {
				continue
			}
			skel := &Message{ID: m.ID, Role: RoleAssistant, ExecMode: m.ExecMode}
			for _, c := range m.Tools {
				if c == nil || !strings.EqualFold(c.Name, "subagent") {
					continue
				}
				card := &ToolCall{ID: c.ID, Name: c.Name, Args: c.Args, State: c.State}
				if child := subagentChildID(c); child != "" {
					status := "ok"
					if c.State == ToolFailed {
						status = "error"
					} else if c.State == ToolRunning {
						status = "running"
					}
					card.Details = `{"subagent":{"childSessionId":` +
						strconv.Quote(child) + `,"status":"` + status + `"}}`
				}
				skel.Tools = append(skel.Tools, card)
			}
			out = append(out, skel)
		}
	}
	walk(msgs)
	return out
}

// CompactedAssistantTurns 是已被摘要压缩折叠的助手轮次数
// (原文快照/任务图骨架递归展开、按 id 去重,摘要卡本身
// 不计轮)。界面轮次编号以它为基数偏移:压缩后保留轮的
// 「第 N 轮」与压缩前一致,不因消息被摘要替换而重排为
// 第 1 轮起,与任务图 TurnSeq 同口径。
func CompactedAssistantTurns(s *Session) int {
	if s == nil {
		return 0
	}
	seen := map[int]bool{}
	count := 0
	var walkFolded func(msgs []*Message)
	walkFolded = func(msgs []*Message) {
		for _, m := range msgs {
			if m == nil {
				continue
			}
			if m.Compact != nil && m.Compact.State == CompactDone {
				if len(m.Compact.Original) > 0 {
					walkFolded(m.Compact.Original)
				} else {
					walkFolded(m.Compact.GraphSkeleton)
				}
				continue
			}
			if m.Role != RoleAssistant || m.Compact != nil {
				continue
			}
			if m.ID != 0 {
				if seen[m.ID] {
					continue
				}
				seen[m.ID] = true
			}
			count++
		}
	}
	for _, m := range s.Messages {
		if m != nil && m.Compact != nil && m.Compact.State == CompactDone {
			if len(m.Compact.Original) > 0 {
				walkFolded(m.Compact.Original)
			} else {
				walkFolded(m.Compact.GraphSkeleton)
			}
		}
	}
	return count
}
