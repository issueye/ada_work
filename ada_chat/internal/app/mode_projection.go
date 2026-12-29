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
	// Amendments 是契约修订留痕投影（批 G）：条目带 SupersededBy
	// 标注，修订记录带取代关系与原因（含被拒尝试），插件/移动
	// 端看到的口径与宿主核对一致，不拿旧条目当现行验收。
	Amendments []BriefAmendment `json:"amendments,omitempty"`
}

// 投影限长：goal 与条目文本按 rune 截断（Clip 带省略号），列表截条数。
// 契约原文随消息落盘不受影响，投影只是给插件分流/展示的摘要面。
const (
	briefGoalMaxRunes  = 200
	briefItemMaxRunes  = 200 // 与 brief_amend 文本上限同数（评审中 8），投影不截现行条目原文
	briefItemsMax      = 16  // 与契约每段条目上限同数（批 G），投影不截掉最新修订
	briefStringsMax    = 4
	briefStringMaxRune = 120
)

// briefKindOf 净化契约分类:只透出 change/analysis/answer,
// 旧数据空/非法值丢弃不透出(投影面不带任意长字符串)。
func briefKindOf(kind string) string {
	switch kind {
	case "change", "analysis", "answer":
		return kind
	}
	return ""
}

// briefItemKindOf 净化条目类别:只透出结构化类别全集,非法值
// 按 custom(只认 plan 关联,不猜)不原样透出。
func briefItemKindOf(kind string) string {
	switch kind {
	case BriefItemChange, BriefItemValidation, BriefItemConclusion,
		BriefItemDisclosure, BriefItemCustom:
		return kind
	}
	return BriefItemCustom
}

// BriefInfoOf 把契约折成只读投影；nil 契约返回 nil（缺省，不伪造）。
// Kind/条目 Kind 枚举净化、条目 id 限长:非法值丢弃/归 custom,
// 不把任意字符串透出到插件投影面。
func BriefInfoOf(b *TaskBrief) *BriefInfo {
	if b == nil {
		return nil
	}
	out := &BriefInfo{Goal: Clip(b.Goal, briefGoalMaxRunes), Kind: briefKindOf(b.Kind)}
	out.Deliverables = clipBriefItems(b.Deliverables)
	out.Acceptance = clipBriefItems(b.Acceptance)
	out.Boundaries = clipBriefStrings(b.Boundaries)
	out.Decisions = clipBriefStrings(b.Decisions)
	out.Amendments = clipBriefAmendments(b.Amendments)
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
		out = append(out, BriefItem{ID: Clip(it.ID, 32), Text: Clip(it.Text, briefItemMaxRunes), Kind: briefItemKindOf(briefItemKind(it)), SupersededBy: Clip(it.SupersededBy, 32)})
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
	// TurnTokenBudget 是机器人单轮 token 预算投影(下沉批B):
	// 0=不限。两种模式都带(预算不分模式),逐轮刷新 agent
	// Meta 供 policy/turn-budget 分档;真相在 Bot 配置。
	TurnTokenBudget int
}

// SessionModeProjection 折算会话级投影：有效模式、类型、最近一轮
// 契约。只认最后一条 assistant 消息(最近一轮)带的契约:最近一
// 轮无契约(AGENT 轮/摘要轮/旧数据)时 Brief 为 nil,不回扫展示
// 更早轮次的过期契约。AGENT 会话 Brief 恒 nil。s 为 nil 返回零值。
func (a *App) SessionModeProjection(s *Session) ModeProjection {
	if s == nil {
		return ModeProjection{}
	}
	p := ModeProjection{ExecMode: a.EffectiveExecMode(s), Kind: SessionKindOf(s)}
	if bot := a.BotByID(s.BotID); bot != nil && bot.TurnTokenBudget > 0 {
		p.TurnTokenBudget = bot.TurnTokenBudget
	}
	if p.ExecMode != ExecModeRobot {
		// 契约只在机器人模式生成;AGENT 会话不扫消息找 brief
		// (Publish 每帧折算,长会话全扫是白费)。
		return p
	}
	for i := len(s.Messages) - 1; i >= 0; i-- {
		m := s.Messages[i]
		if m == nil || m.Role != RoleAssistant {
			continue
		}
		// 最近一轮定性:该轮模式快照非机器人(或无契约)即无
		// 投影,不借旧轮契约。旧消息无模式快照时按会话有效
		// 模式(上方已门控机器人)。
		if mode := NormalizeExecMode(m.ExecMode); mode != "" && mode != ExecModeRobot {
			return p
		}
		p.Brief = BriefInfoOf(m.Brief)
		return p
	}
	return p
}

// TurnModeProjection 折算一轮的投影：模式取该轮消息的快照（旧消息
// 无快照时回退会话有效模式），brief 取该轮契约（无契约轮 nil，
// 不借旧轮）。会话不存在返回零值；轮次消息找不到时只给会话级
// 模式/类型、brief 为 nil——不拿最近一轮契约冒充该轮,过期投影
// 不展示。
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
			p := ModeProjection{
				ExecMode: mode, Kind: SessionKindOf(s), Brief: BriefInfoOf(m.Brief),
			}
			if bot := a.BotByID(s.BotID); bot != nil && bot.TurnTokenBudget > 0 {
				p.TurnTokenBudget = bot.TurnTokenBudget
			}
			return p
		}
	}
	p := a.SessionModeProjection(s)
	p.Brief = nil
	return p
}

// turnModeAttrs 把一轮投影折成总线 attrs：execMode/kind 恒带（可
// where 过滤分流），有契约时另带 briefKind 分类。契约目标内容
// (briefGoal)不进总线广播:总线订阅者面宽,目标原文可能含敏感
// 内容,只走 ada:session.current / host.sessions.current 的定向
// 投影。attrs 有项数与字节上限。会话不存在时返回 nil。
func (a *App) turnModeAttrs(sessionID, turnID int) map[string]string {
	if a.SessionByID(sessionID) == nil {
		return nil
	}
	p := a.TurnModeProjection(sessionID, turnID)
	attrs := map[string]string{"execMode": p.ExecMode, "kind": p.Kind}
	if p.Brief != nil && p.Brief.Kind != "" {
		attrs["briefKind"] = p.Brief.Kind
	}
	return attrs
}

// clipBriefAmendments 限长修订留痕投影：最多 16 条（超了留最新
// 16 条，旧修订的取代关系仍在条目 SupersededBy 上可见），文本/
// 原因/被拒原因限长，段名只透出 deliverable/acceptance。
func clipBriefAmendments(list []BriefAmendment) []BriefAmendment {
	if len(list) == 0 {
		return nil
	}
	if len(list) > 16 {
		list = list[len(list)-16:]
	}
	out := make([]BriefAmendment, 0, len(list))
	for _, a := range list {
		section := a.Section
		if section != BriefSectionDeliverable && section != BriefSectionAcceptance {
			section = ""
		}
		out = append(out, BriefAmendment{
			ID: Clip(a.ID, 32), Section: section,
			Text: Clip(a.Text, briefItemMaxRunes), Supersedes: Clip(a.Supersedes, 32),
			Reason: Clip(a.Reason, briefItemMaxRunes), RunID: a.RunID,
			Rejected: Clip(a.Rejected, briefItemMaxRunes),
		})
	}
	return out
}
