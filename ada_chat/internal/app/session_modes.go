package app

import (
	"fmt"
	"strings"
)

// 会话类型与执行模式（单机器人方向）：
//   - 每机器人一条主会话承载主线/plan/记忆，其余普通会话是旁聊支线；
//   - 详细执行全展开过程，静默执行先应答、后台跑、完成给结构化报告。
//
// 旧 state.json 没有 kind/execMode：恢复时归一（见 normalizeSessionKinds），
// 不丢任何会话或消息。
const (
	SessionKindMain = "main"
	SessionKindSide = "side"

	ExecModeDetail = "detail"
	ExecModeQuiet  = "quiet"
)

// ExecReport 是静默执行完成后的结构化报告，宿主在回合收尾时从
// 最终正文、工具记录与 plan 证据拼出并落盘，不靠模型自觉排版。
type ExecReport struct {
	Conclusion string   `json:"conclusion,omitempty"`
	Changes    []string `json:"changes,omitempty"`
	Validation []string `json:"validation,omitempty"`
	Unfinished []string `json:"unfinished,omitempty"`
}

// ValidExecMode 判断执行模式取值是否合法（空表示继承）。
func ValidExecMode(m string) bool {
	return m == "" || m == ExecModeDetail || m == ExecModeQuiet
}

// EffectiveExecMode 折算会话实际执行模式：会话显式设置 > 机器人默认 > 详细。
func (a *App) EffectiveExecMode(s *Session) string {
	if s != nil && ValidExecMode(s.ExecMode) && s.ExecMode != "" {
		return s.ExecMode
	}
	if s != nil {
		if b := a.BotByID(s.BotID); b != nil && ValidExecMode(b.DefaultExecMode) && b.DefaultExecMode != "" {
			return b.DefaultExecMode
		}
	}
	return ExecModeDetail
}

// SetSessionExecMode 设置会话执行模式（空串恢复继承机器人默认），落盘。
// 执行中切换立即生效：界面按当前模式渲染正在跑的那一轮。
func (a *App) SetSessionExecMode(sessionID int, mode string) error {
	if !ValidExecMode(mode) {
		return fmt.Errorf("执行模式不合法: %q", mode)
	}
	s := a.SessionByID(sessionID)
	if s == nil {
		return fmt.Errorf("会话不存在")
	}
	s.ExecMode = mode
	a.persist()
	return nil
}

// SetBotDefaultExecMode 设置机器人默认执行模式（空串=详细），落盘。
func (a *App) SetBotDefaultExecMode(botID int, mode string) error {
	if !ValidExecMode(mode) {
		return fmt.Errorf("执行模式不合法: %q", mode)
	}
	b := a.BotByID(botID)
	if b == nil {
		return fmt.Errorf("机器人不存在")
	}
	b.DefaultExecMode = mode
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
}

// NewSideSession 给机器人开一条旁聊并切过去。旁聊是独立 agent 会话，
// 不带主会话上下文、不动主会话 plan；机器人还没有主会话时先建主会话
// 再建旁聊，保证主线永远存在。
func (a *App) NewSideSession(botID int) (*Session, error) {
	bot := a.BotByID(botID)
	if bot == nil {
		return nil, fmt.Errorf("机器人不存在")
	}
	if a.MainSession(botID) == nil {
		main := &Session{ID: a.id(), Title: bot.Name, BotID: botID, Kind: SessionKindMain,
			Updated: a.now(), Preview: "主会话"}
		a.Sessions = append([]*Session{main}, a.Sessions...)
	}
	s := &Session{ID: a.id(), Title: "旁聊", BotID: botID, Kind: SessionKindSide,
		Updated: a.now(), Preview: "旁聊 · 不影响主会话"}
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
	main.PendingContext = append(main.PendingContext, summary)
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
