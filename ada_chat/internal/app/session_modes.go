package app

import (
	"fmt"
	"strings"

	"github.com/issueye/ada_go_v2/plugins/seam/control"
)

// 会话类型与对话模式（单机器人方向）：
//   - 每机器人一条主会话承载主线/plan/记忆，其余普通会话是旁聊支线；
//   - 机器人模式：AI 先简单回复，再后台执行任务，最后汇报；
//   - AGENT 模式：延续全展开对话，思考/工具/正文逐步可见。
//
// 旧 state.json 没有 kind/execMode，或 execMode 还是旧值 detail/quiet：
// 恢复时归一迁移（见 normalizeSessionKinds），不丢任何会话或消息。
const (
	SessionKindMain = "main"
	SessionKindSide = "side"

	// ExecMode 枚举单源在 seam/control 词表(批 4):桌面/移动/agent
	// 三处同值,这里只留宿主侧短名别名。
	ExecModeAgent = control.ExecModeAgent
	ExecModeRobot = control.ExecModeRobot
)

// ExecReport 是机器人模式完成后的结构化汇报，宿主在回合收尾时从
// 最终正文、工具记录与 plan 证据拼出并落盘，不靠模型自觉排版。
// 批 A 产物化：Checks 逐项核对任务契约，Changes 是改动文件、
// DiffStat 是按写入工具参数计的增删行、Artifacts 是产物路径/链接、
// Risks 是未完成之外的风险；无改动时 Changes/DiffStat 为空，界面
// 不展示改动段，不伪造。旧汇报没有新字段，照常展示四段。
type ExecReport struct {
	Conclusion string `json:"conclusion,omitempty"`
	// Qualifier 是汇报头定性（未改文件/改动 N 个文件/未完成），
	// 宿主按真实改动记录拼，旧汇报无此字段时界面按 Changes 推导。
	Qualifier string `json:"qualifier,omitempty"`
	// Todos 是抽出的待办一行条目（正文未完成/待办段+宿主未完成
	// 去重合并），界面单独一行展示，不再与未完成段重复。旧汇报
	// 无此字段时界面退回 Unfinished。
	Todos   []string     `json:"todos,omitempty"`
	Checks  []BriefCheck `json:"checks,omitempty"`
	Changes []string     `json:"changes,omitempty"`
	// ShellWrites 表示本轮 shell 确认写了文件但目标识别不全
	// (脚本写文件等):定性明示经 shell 改动,不报未改文件。
	// 能识别目标的 shell 写入已逐个进 Changes。
	ShellWrites bool     `json:"shellWrites,omitempty"`
	DiffStat    string   `json:"diffStat,omitempty"`
	Artifacts   []string `json:"artifacts,omitempty"`
	Validation  []string `json:"validation,omitempty"`
	Unfinished  []string `json:"unfinished,omitempty"`
	Risks       []string `json:"risks,omitempty"`
	// Models 是按模型汇总的用量(主会话+子任务分工),无数据为空。
	Models []string `json:"models,omitempty"`
	// Cost 是本轮 token/缓存/费用估算一行(批:成本可见)。
	Cost string `json:"cost,omitempty"`
	// Extra 是插件贡献的汇报段(批 3,见 plugin_contrib.go):插件
	// turn-end 前提交、宿主按轮归集限长并标来源,排在宿主判定段
	// 之后渲染。判定字段不开放插件写入。旧汇报无此字段。
	Extra []ReportSection `json:"extra,omitempty"`
}

// NormalizeExecMode 把旧值迁移到现行对话模式：detail→agent、quiet→robot；
// 空与非法值归一为空（继承）。
func NormalizeExecMode(m string) string {
	return control.NormalizeExecMode(m)
}

// ValidExecMode 判断对话模式取值是否合法（空表示继承，旧值兼容）。
func ValidExecMode(m string) bool {
	return m == "" || NormalizeExecMode(m) != ""
}

// mainExecMode 是新建主会话的定性模式:创建时选定的机器人默认优先
// (新建 AGENT 的主会话就是 AGENT 模式),没选过按机器人模式。
func mainExecMode(b *Bot) string {
	if b != nil {
		if m := NormalizeExecMode(b.DefaultExecMode); m != "" {
			return m
		}
	}
	return ExecModeRobot
}

// EffectiveExecMode 折算会话实际对话模式：会话显式设置 > 机器人默认设置 >
// 按会话类型默认（主会话机器人模式、旁聊 AGENT 模式）。任务会话钉
// AGENT:它是编排派单的执行面,结果交回 leader,不走接活契约/先回复/
// 汇报,机器人默认模式不能把它带偏。
func (a *App) EffectiveExecMode(s *Session) string {
	if s != nil && s.TaskID != 0 {
		return ExecModeAgent
	}
	if s != nil {
		if m := NormalizeExecMode(s.ExecMode); m != "" {
			return m
		}
		if b := a.BotByID(s.BotID); b != nil {
			if m := NormalizeExecMode(b.DefaultExecMode); m != "" {
				return m
			}
		}
		if s.IsMainSession() {
			return ExecModeRobot
		}
	}
	return ExecModeAgent
}

// SetSessionExecMode 已废弃:对话模式在会话创建时选定、之后固定,
// 如需改模式新建会话。保留函数只为明确报错,不静默改模式。
func (a *App) SetSessionExecMode(sessionID int, mode string) error {
	return fmt.Errorf("对话模式在创建时选定,不能中途切换;如需改模式请新建会话")
}

// SetCreateExecMode 记住侧栏新建 switch 的待创建模式,落盘;重启后
// switch 恢复上次选择,不每次回落机器人模式。非法值报错不静默改。
func (a *App) SetCreateExecMode(mode string) error {
	if !ValidExecMode(mode) {
		return fmt.Errorf("对话模式不合法: %q", mode)
	}
	a.Prefs.CreateExecMode = NormalizeExecMode(mode)
	a.persist()
	return nil
}

// SetBotDefaultExecMode 设置机器人默认对话模式（空串=按会话类型默认），落盘。
func (a *App) SetBotDefaultExecMode(botID int, mode string) error {
	if !ValidExecMode(mode) {
		return fmt.Errorf("对话模式不合法: %q", mode)
	}
	b := a.BotByID(botID)
	if b == nil {
		return fmt.Errorf("机器人不存在")
	}
	b.DefaultExecMode = NormalizeExecMode(mode)
	a.persist()
	return nil
}

// IsMainSession 报告会话是不是其机器人的主会话。
func (s *Session) IsMainSession() bool { return s != nil && s.Kind == SessionKindMain }

// IsSideSession 报告会话是不是旁聊（任务会话不算旁聊）。
func (s *Session) IsSideSession() bool {
	return s != nil && s.TaskID == 0 && s.Kind == SessionKindSide
}

// MainSession 返回机器人的主会话；没有返回 nil。
func (a *App) MainSession(botID int) *Session {
	for _, s := range a.Sessions {
		if s != nil && s.BotID == botID && s.TaskID == 0 && s.Kind == SessionKindMain {
			return s
		}
	}
	return nil
}

// normalizeSessionKinds 把旧数据与异常数据归一成「每机器人恰好一条主会话」：
//   - 任务会话不参与（Kind 清空，仍由 TaskID 标识）；
//   - 已有主会话时保留最近更新的一条，其余降为旁聊；
//   - 没有主会话时（旧数据全空）取最近更新的未归档普通会话为主会话，
//     全归档时取最近更新的归档会话；其余全部旁聊。
//
// 只改 Kind 标记，不删会话、不动消息。
func (a *App) normalizeSessionKinds() {
	// 对话模式旧值迁移:detail/quiet → agent/robot(会话/机器人默认/消息快照)。
	for _, b := range a.Bots {
		if b != nil {
			b.DefaultExecMode = NormalizeExecMode(b.DefaultExecMode)
		}
	}
	a.Prefs.CreateExecMode = NormalizeExecMode(a.Prefs.CreateExecMode)
	for _, s := range a.Sessions {
		if s == nil {
			continue
		}
		s.ExecMode = NormalizeExecMode(s.ExecMode)
		if s.TaskID != 0 {
			// 任务会话钉 AGENT(见 EffectiveExecMode):旧数据里被
			// 机器人默认带成 robot 的一并归一,之后固定。
			s.ExecMode = ExecModeAgent
		}
		if len(s.PendingContextTaken) > 0 {
			// 上一进程取走了待注入上下文却没等到发送结局就退出:
			// 放回队列下一轮重注入,不静默丢;claimed 信封一并
			// release 回 pending（批 1）。
			a.mailboxReleaseTakenOnRestore(s)
			s.PendingContext = append(s.PendingContextTaken, s.PendingContext...)
			s.PendingContextTaken = nil
		}
		for _, m := range s.Messages {
			if m != nil {
				m.ExecMode = NormalizeExecMode(m.ExecMode)
			}
		}
	}
	for _, b := range a.Bots {
		if b == nil {
			continue
		}
		var chats []*Session
		for _, s := range a.Sessions {
			if s == nil || s.BotID != b.ID {
				continue
			}
			if s.TaskID != 0 {
				s.Kind = ""
				continue
			}
			chats = append(chats, s)
		}
		if len(chats) == 0 {
			continue
		}
		main := pickMainSession(chats)
		for _, s := range chats {
			if s == main {
				s.Kind = SessionKindMain
			} else {
				s.Kind = SessionKindSide
			}
		}
	}
	// 旧会话按迁移后的 ExecMode 定性;无模式的按类型补定并固定。
	for _, s := range a.Sessions {
		if s != nil && s.TaskID == 0 && s.Kind != "" && s.ExecMode == "" {
			if s.Kind == SessionKindMain {
				s.ExecMode = ExecModeRobot
			} else {
				s.ExecMode = ExecModeAgent
			}
		}
	}
	// 机器人已删的孤儿会话不归类，侧栏兜底展示。
	for _, s := range a.Sessions {
		if s != nil && s.TaskID == 0 && a.BotByID(s.BotID) == nil {
			s.Kind = ""
		}
	}
}

func pickMainSession(chats []*Session) *Session {
	var best *Session
	for _, s := range chats {
		if s.Kind != SessionKindMain {
			continue
		}
		if best == nil || s.Updated.After(best.Updated) {
			best = s
		}
	}
	if best != nil {
		return best
	}
	for _, archived := range []bool{false, true} {
		for _, s := range chats {
			if s.Archived != archived {
				continue
			}
			if best == nil || s.Updated.After(best.Updated) {
				best = s
			}
		}
		if best != nil {
			return best
		}
	}
	return chats[0]
}

// NewBotSessionMode 预测 NewBotSession 新建会话的定性模式,供
// 菜单文案在点之前明示(托盘「新建对话（机器人模式）」)。
func (a *App) NewBotSessionMode(botID int) string {
	bot := a.BotByID(botID)
	if bot == nil {
		return ExecModeAgent
	}
	if a.MainSession(botID) == nil {
		return mainExecMode(bot)
	}
	if m := NormalizeExecMode(bot.DefaultExecMode); m != "" {
		return m
	}
	return ExecModeAgent
}

// assignNewSessionKind 给新建普通会话定类型：机器人还没有主会话时新会话
// 就是主会话，否则是旁聊。任务会话由调用方在定 TaskID 后清空 Kind。
func (a *App) assignNewSessionKind(s *Session) {
	if s == nil || s.TaskID != 0 {
		return
	}
	if a.MainSession(s.BotID) == nil {
		s.Kind = SessionKindMain
	} else {
		s.Kind = SessionKindSide
	}
	a.assignCreationExecMode(s)
}

// assignCreationExecMode 在创建时定死对话模式:创建入口显式选的优先,
// 其次机器人默认设置,最后按类型(主会话机器人、旁聊 AGENT)。
func (a *App) assignCreationExecMode(s *Session) {
	if s == nil || NormalizeExecMode(s.ExecMode) != "" {
		if s != nil {
			s.ExecMode = NormalizeExecMode(s.ExecMode)
		}
		return
	}
	if b := a.BotByID(s.BotID); b != nil {
		if m := NormalizeExecMode(b.DefaultExecMode); m != "" {
			s.ExecMode = m
			return
		}
	}
	if s.Kind == SessionKindMain {
		s.ExecMode = ExecModeRobot
	} else {
		s.ExecMode = ExecModeAgent
	}
}

// NewSideSession 给机器人开一条旁聊并切过去。旁聊是独立 agent 会话，
// 不带主会话上下文、不动主会话 plan；机器人还没有主会话时先建主会话
// 再建旁聊，保证主线永远存在。
func (a *App) NewSideSession(botID int) (*Session, error) {
	return a.NewSideSessionMode(botID, "")
}

// NewSideSessionMode 按创建时选定的对话模式开旁聊:mode 为 robot/agent,
// 空表示机器人默认设置,再空 AGENT。模式创建后固定。
func (a *App) NewSideSessionMode(botID int, mode string) (*Session, error) {
	if !ValidExecMode(mode) {
		return nil, fmt.Errorf("对话模式不合法: %q", mode)
	}
	bot := a.BotByID(botID)
	if bot == nil {
		return nil, fmt.Errorf("机器人不存在")
	}
	if a.MainSession(botID) == nil {
		main := &Session{ID: a.id(), Title: bot.Name, BotID: botID, Kind: SessionKindMain,
			ExecMode: mainExecMode(bot), Updated: a.now(), Preview: "主会话"}
		a.Sessions = append([]*Session{main}, a.Sessions...)
	}
	s := &Session{ID: a.id(), Title: "旁聊", BotID: botID, Kind: SessionKindSide,
		ExecMode: NormalizeExecMode(mode), Updated: a.now(), Preview: "旁聊 · 不影响主会话"}
	a.assignCreationExecMode(s)
	a.Sessions = append([]*Session{s}, a.Sessions...)
	a.ActiveID = s.ID
	a.persist()
	a.notifySessionCreated(s)
	return s, nil
}

// PromoteSideSession 把旁聊转正为主会话：原主会话降为旁聊（消息与 plan
// 原样保留），转正的旁聊成为主线。正在生成的会话不能转正，避免主线
// 在一轮中途换人。
func (a *App) PromoteSideSession(sessionID int) error {
	s := a.SessionByID(sessionID)
	if s == nil {
		return fmt.Errorf("会话不存在")
	}
	if s.TaskID != 0 {
		return fmt.Errorf("任务会话不能转正")
	}
	if s.Kind == SessionKindMain {
		return nil
	}
	if s.Running() {
		return fmt.Errorf("旁聊正在生成，等它结束后再转正")
	}
	if main := a.MainSession(s.BotID); main != nil {
		if main.Running() {
			return fmt.Errorf("主会话正在生成，等它结束后再转正")
		}
		main.Kind = SessionKindSide
	}
	s.Kind = SessionKindMain
	s.Archived = false
	a.ActiveID = s.ID
	a.persist()
	return nil
}

// DiscardSideSession 丢弃一条旁聊（整条删除）。主会话与任务会话拒绝，
// 正在生成的旁聊先停止再丢弃由调用方决定，这里直接拒绝。
func (a *App) DiscardSideSession(sessionID int) error {
	s := a.SessionByID(sessionID)
	if s == nil {
		return fmt.Errorf("会话不存在")
	}
	if !s.IsSideSession() {
		return fmt.Errorf("只有旁聊可以丢弃")
	}
	if s.Running() {
		return fmt.Errorf("旁聊正在生成，先停止再丢弃")
	}
	if _, ok := a.DeleteSession(sessionID); !ok {
		return fmt.Errorf("丢弃旁聊失败")
	}
	return nil
}

// sideConclusion 从旁聊里提炼带回主会话的摘要：标题 + 最近一轮问答 +
// plan 未完成项。纯宿主拼装，不额外调模型。
func sideConclusion(s *Session) string {
	var b strings.Builder
	b.WriteString("【旁聊结论带回】旁聊「" + s.Title + "」的结论如下，请纳入主线判断，不要当作新任务直接执行：\n")
	var lastUser, lastAssistant *Message
	for _, m := range s.Messages {
		if m == nil {
			continue
		}
		switch m.Role {
		case RoleUser:
			lastUser = m
		case RoleAssistant:
			if strings.TrimSpace(m.Text) != "" {
				lastAssistant = m
			}
		}
	}
	if lastUser != nil && strings.TrimSpace(lastUser.Text) != "" {
		b.WriteString("- 旁聊问题：" + Clip(lastUser.Text, 300) + "\n")
	}
	if lastAssistant != nil {
		conclusion := strings.TrimSpace(lastAssistant.Text)
		if lastAssistant.Report != nil && strings.TrimSpace(lastAssistant.Report.Conclusion) != "" {
			conclusion = lastAssistant.Report.Conclusion
		}
		b.WriteString("- 结论：" + Clip(conclusion, 1200) + "\n")
		if lastAssistant.Report != nil {
			for _, u := range lastAssistant.Report.Unfinished {
				b.WriteString("- 未完成：" + Clip(u, 200) + "\n")
			}
		}
	}
	if s.Todo != nil {
		for _, step := range s.Todo.Steps {
			if step.Status != "completed" {
				b.WriteString("- 旁聊 plan 未完成：" + Clip(step.Content, 200) + "\n")
			}
		}
	}
	return strings.TrimSpace(b.String())
}

// BringSideConclusionToMain 把旁聊结论带回主会话：主会话正在生成时注入
// 当前回合；空闲时记为待注入上下文，下一轮发送前拼进模型上下文，
// 同时在主会话留一条可见记录。返回主会话。
func (a *App) BringSideConclusionToMain(sideID int) (*Session, error) {
	side := a.SessionByID(sideID)
	if side == nil {
		return nil, fmt.Errorf("会话不存在")
	}
	if !side.IsSideSession() {
		return nil, fmt.Errorf("只有旁聊的结论可以带回主会话")
	}
	if side.Running() {
		return nil, fmt.Errorf("旁聊正在生成，等它结束后再带回")
	}
	main := a.MainSession(side.BotID)
	if main == nil {
		return nil, fmt.Errorf("这个机器人还没有主会话")
	}
	summary := sideConclusion(side)
	if err := a.InsertContext(main.ID, summary, "旁聊结论"); err == nil {
		a.persist()
		return main, nil
	}
	a.appendPendingContext(main, MailboxEnvelope{
		Kind: MailboxSystemNotice,
		From: MailboxParty{Kind: "main", BotID: side.BotID, SessionID: side.ID, Label: side.Title},
	}, summary)
	main.Messages = append(main.Messages, &Message{
		ID: a.id(), Role: RoleAssistant, At: a.now(),
		Text: "已带回旁聊「" + side.Title + "」的结论，下一轮会纳入主线上下文。",
	})
	main.Preview = Clip("旁聊结论已带回："+side.Title, 88)
	main.Updated = a.now()
	if main.ID != a.ActiveID {
		main.Unread++
	}
	a.persist()
	return main, nil
}

// pendingContextText 把待注入上下文拼成发送前 preamble 的一段。
func (s *Session) pendingContextText() string {
	if s == nil || len(s.PendingContext) == 0 {
		return ""
	}
	return strings.Join(s.PendingContext, "\n\n")
}
