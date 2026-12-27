package app

// mode_projection.go 是模式感知只读投影（插件契合改造批 1）的宿主侧
// 单源：execMode（robot/agent）、kind（main/side/task）、brief（任务
// 契约限长投影）透出到 UI 插件快照、message.renderer props、总线 turn
// 事件 attrs 与 agent 侧 ada:session.current()，插件按模式分流不再
// 解析 preamble 文案嗅探。
//
// 原则：状态真相与呈现骨架留宿主，这里只给只读投影；无契约时 brief
// 为 nil（JSON 缺省），不伪造。投影形状与限长口径与 seam/session、
// seam/control 的 BriefInfo 一致，改一处须三处同步（文档单源：技能
// ui-plugin.md §3.1）。

// SessionKindTask 是编排托管任务会话的投影 kind：它既不是主会话也
// 不是旁聊（Session.Kind 为空、TaskID 非零），投影时明示为 task，
// 不冒充 main/side。
const SessionKindTask = "task"

// BriefInfo 是任务契约的只读投影：目标/分类/交付/验收/边界/需拍板，
// 条目 id 与 plan briefRefs、汇报核对同源。限长见 BriefInfoOf。
type BriefInfo struct {
	Goal         string      `json:"goal"`
	Kind         string      `json:"kind,omitempty"`
	Deliverables []BriefItem `json:"deliverables,omitempty"`
	Acceptance   []BriefItem `json:"acceptance,omitempty"`
	Boundaries   []string    `json:"boundaries,omitempty"`
	Decisions    []string    `json:"decisions,omitempty"`
}

// 投影限长：goal 与条目文本按 rune 截断（Clip 带省略号），列表截条数。
// 契约原文随消息落盘不受影响，投影只是给插件分流/展示的摘要面。
const (
	briefGoalMaxRunes  = 200
	briefItemMaxRunes  = 120
	briefItemsMax      = 8
	briefStringsMax    = 4
	briefStringMaxRune = 120
)

// BriefInfoOf 把契约折成只读投影；nil 契约返回 nil（缺省，不伪造）。
func BriefInfoOf(b *TaskBrief) *BriefInfo {
	if b == nil {
		return nil
	}
	out := &BriefInfo{Goal: Clip(b.Goal, briefGoalMaxRunes), Kind: b.Kind}
	out.Deliverables = clipBriefItems(b.Deliverables)
	out.Acceptance = clipBriefItems(b.Acceptance)
	out.Boundaries = clipBriefStrings(b.Boundaries)
	out.Decisions = clipBriefStrings(b.Decisions)
	return out
}

func clipBriefItems(items []BriefItem) []BriefItem {
	if len(items) == 0 {
		return nil
	}
	if len(items) > briefItemsMax {
		items = items[:briefItemsMax]
	}
	out := make([]BriefItem, 0, len(items))
	for _, it := range items {
		out = append(out, BriefItem{ID: it.ID, Text: Clip(it.Text, briefItemMaxRunes), Kind: briefItemKind(it)})
	}
	return out
}

func clipBriefStrings(list []string) []string {
	if len(list) == 0 {
		return nil
	}
	if len(list) > briefStringsMax {
		list = list[:briefStringsMax]
	}
	out := make([]string, 0, len(list))
	for _, s := range list {
		out = append(out, Clip(s, briefStringMaxRune))
	}
	return out
}

// SessionKindOf 折算投影 kind：任务会话为 task，其余用会话定性
// （main/side；旧数据未归一时可能为空，原样透出不猜）。
func SessionKindOf(s *Session) string {
	if s == nil {
		return ""
	}
	if s.TaskID != 0 {
		return SessionKindTask
	}
	return s.Kind
}

// ModeProjection 是一条会话（或一轮）的模式感知只读投影。
type ModeProjection struct {
	ExecMode string
	Kind     string
	// Brief 为契约投影；无契约时 nil。
	Brief *BriefInfo
}

// SessionModeProjection 折算会话级投影：有效模式、类型、最近一轮
// 契约（从最后一条消息往前找第一份 Brief）。AGENT 会话没有契约，
// Brief 为 nil。s 为 nil 时返回零值。
func (a *App) SessionModeProjection(s *Session) ModeProjection {
	if s == nil {
		return ModeProjection{}
	}
	p := ModeProjection{ExecMode: a.EffectiveExecMode(s), Kind: SessionKindOf(s)}
	if p.ExecMode != ExecModeRobot {
		// 契约只在机器人模式生成;AGENT 会话不扫消息找 brief
		// (Publish 每帧折算,长会话全扫是白费)。
		return p
	}
	for i := len(s.Messages) - 1; i >= 0; i-- {
		if m := s.Messages[i]; m != nil && m.Brief != nil {
			p.Brief = BriefInfoOf(m.Brief)
			break
		}
	}
	return p
}

// TurnModeProjection 折算一轮的投影：模式取该轮消息的快照（旧消息
// 无快照时回退会话有效模式），brief 取该轮契约。会话不存在返回零值；
// 轮次消息找不到时退回会话级投影（brief 为最近一轮契约），不伪造
// 本轮契约的场景只发生在调用方传错 turn id，投影仍是该会话真实状态。
func (a *App) TurnModeProjection(sessionID, turnID int) ModeProjection {
	s := a.SessionByID(sessionID)
	if s == nil {
		return ModeProjection{}
	}
	for _, m := range s.Messages {
		if m != nil && m.ID == turnID {
			mode := NormalizeExecMode(m.ExecMode)
			if mode == "" {
				mode = a.EffectiveExecMode(s)
			}
			return ModeProjection{
				ExecMode: mode, Kind: SessionKindOf(s), Brief: BriefInfoOf(m.Brief),
			}
		}
	}
	return a.SessionModeProjection(s)
}

// turnModeAttrs 把一轮投影折成总线 attrs：execMode/kind 恒带（可
// where 过滤分流），有契约时另带 briefGoal/briefKind 摘要。attrs 有
// 项数与字节上限，完整契约不进 attrs，走 ada:session.current /
// host.sessions.current。会话不存在时返回 nil（调用方不加字段）。
func (a *App) turnModeAttrs(sessionID, turnID int) map[string]string {
	if a.SessionByID(sessionID) == nil {
		return nil
	}
	p := a.TurnModeProjection(sessionID, turnID)
	attrs := map[string]string{"execMode": p.ExecMode, "kind": p.Kind}
	if p.Brief != nil {
		attrs["briefGoal"] = p.Brief.Goal
		if p.Brief.Kind != "" {
			attrs["briefKind"] = p.Brief.Kind
		}
	}
	return attrs
}
