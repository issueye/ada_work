// bot_ops.go 是桌面宿主提供给 agent 的机器人操作:列表、跨机器人发消息与新建机器人。
//
// 这些方法都只能在 UI 线程调用(由 RPC 反向请求经 App.OnUI 投递),因为
// 会话、消息与 nextID 都由 UI 线程独占;工具层只拿到返回的快照。
package app

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// MaxBotMessageRunes 是一条跨机器人消息的正文上限。
//
// 早先取 8000,把「机器人之间转发一份资料汇总」这种正常用法挡在门外
// (用户看到的「回复内容被截断」就是它)。它是**防护**,不是交互语的语体约束:
// 真正的失控是拿它当文件传输灌几十 MB,而不是 3 万字的情报。
// 放到 256 KiB 级的 1/8:既容得下长文档,又仍能挡住整文件灌入。
//
// 与 inject 侧的兜底上限(app.MaxInjectedContextRunes、bot.maxContextReportRunes)
// 同一口径:限高靠 UI 的 Scroll,不靠丢数据。
const MaxBotMessageRunes = 64 << 10

// MaxBots 是工作台里机器人数量上限。机器人各自带进程,不设上限时一个循环里的
// agent 可以无限拉起子进程;这个值只约束 agent 新建(bot/add),用户手动添加不受限。
const MaxBots = 20

// BotOpsInfo 是 bot/list 返回的机器人只读视图。
type BotOpsInfo struct {
	ID          int      `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Workspace   string   `json:"workspace"`
	Permission  string   `json:"permission"`
	Model       string   `json:"model,omitempty"`
	Thinking    string   `json:"thinking,omitempty"`
	State       string   `json:"state"`
	Self        bool     `json:"self,omitempty"`
	WaitingFor  []string `json:"waitingFor,omitempty"`
	// Team 是所属项目组名字;空表示不在任何组里。
	// bot_add 带 team 时用它回报「确实进组了」,而不是让调用方自己再查一遍。
	Team string `json:"team,omitempty"`
	// Template 是创建时用到的模板 key(空表示没用模板)。
	Template string `json:"template,omitempty"`
}

// BotSendResult 是一次跨机器人发送的结果。
type BotSendResult struct {
	To        BotOpsInfo `json:"to"`
	SessionID int        `json:"sessionId"`
	Queued    bool       `json:"queued"`
	Waiting   bool       `json:"waiting,omitempty"`
}

// BotMessageInfo 是 bot/read 返回的一条消息只读视图。
type BotMessageInfo struct {
	ID        int       `json:"id"`
	Role      string    `json:"role"`
	Text      string    `json:"text"`
	At        time.Time `json:"at,omitempty"`
	Streaming bool      `json:"streaming,omitempty"`
}

// BotReadResult 是 bot/read 的结果。
type BotReadResult struct {
	To        BotOpsInfo       `json:"to"`
	SessionID int              `json:"sessionId,omitempty"`
	Messages  []BotMessageInfo `json:"messages"`
}

// BotList 返回当前工作台里的机器人;selfID 标记调用方自己。
func (a *App) BotList(selfID int) []BotOpsInfo {
	out := make([]BotOpsInfo, 0, len(a.Bots))
	for _, b := range a.Bots {
		out = append(out, botOpsInfo(a, b, b.ID == selfID))
	}
	return out
}

// ResolveBot 按 id 或名字解析机器人;名字必须唯一,否则要求调用方改用 id。
func (a *App) ResolveBot(ref string) (*Bot, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil, fmt.Errorf("目标机器人不能为空")
	}
	if id, err := strconv.Atoi(ref); err == nil {
		if b := a.BotByID(id); b != nil {
			return b, nil
		}
		return nil, fmt.Errorf("没有 id 为 %d 的机器人", id)
	}
	var match *Bot
	for _, b := range a.Bots {
		if !strings.EqualFold(b.Name, ref) {
			continue
		}
		if match != nil {
			return nil, fmt.Errorf("有多个机器人叫 %q,请改用 id", ref)
		}
		match = b
	}
	if match == nil {
		return nil, fmt.Errorf("没有叫 %q 的机器人", ref)
	}
	return match, nil
}

// latestChatSession 返回机器人最近一条普通会话:未归档,而且不是任务会话。
//
// 任务会话是宿主托管的只读会话,用户输入对它是关着的。机器人互发、唤醒、总线投递
// 和「打开机器人的最近会话」都要跳过它,否则别的机器人的消息会排进一个用户没法
// 接管的会话,干扰正在跑的任务。没有这样的会话时返回 nil。
func (a *App) latestChatSession(botID int) *Session {
	for _, s := range a.Sessions {
		if s != nil && s.BotID == botID && !s.Archived && s.TaskID == 0 {
			return s
		}
	}
	return nil
}

// SendBotMessage 把 from 的一条消息发给 to:默认复用 to 最近一条普通会话
// (任务会话是只读的,不会被选中),newSession 为 true 时强制新建一条;
// to 正在生成时进队列,等这一轮结束再发。
//
// 消息正文带「来自 X」前缀,让目标机器人看到的用户消息自带来源;否则同一个
// 会话里用户与机器人之间的消息无法区分。
//
// await 为 true 时先登记一条「等待唤醒」:目标这一轮完成后宿主会唤醒发起方。
// 先把等待登记好再发送,登记失败就不发,避免「消息发了却没人等」的悬空状态。
func (a *App) SendBotMessage(fromID, fromSessionID, toID int, text string, newSession, await bool, note string) (BotSendResult, error) {
	from, to := a.BotByID(fromID), a.BotByID(toID)
	if from == nil {
		return BotSendResult{}, fmt.Errorf("发送方机器人不存在")
	}
	if to == nil {
		return BotSendResult{}, fmt.Errorf("目标机器人不存在")
	}
	if from.ID == to.ID {
		return BotSendResult{}, fmt.Errorf("不能给自己的机器人发消息")
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return BotSendResult{}, fmt.Errorf("消息不能为空")
	}
	if utf8.RuneCountInString(text) > MaxBotMessageRunes {
		return BotSendResult{}, fmt.Errorf("消息超过 %d 字符", MaxBotMessageRunes)
	}

	var s *Session
	if !newSession {
		s = a.latestChatSession(toID)
	}
	if s == nil {
		s = &Session{
			ID: a.id(), Title: "来自 " + from.Name, BotID: toID,
			Updated: a.now(), Preview: "来自 " + from.Name + " 的消息",
		}
		a.Sessions = append([]*Session{s}, a.Sessions...)
	}

	// 等待登记必须在发送之前:发起会话、目标会话、重复/互等都在这里一次性校验。
	var wait BotWait
	if await {
		w, err := a.AddWaiter(fromID, fromSessionID, toID, s.ID, 0, note)
		if err != nil {
			return BotSendResult{}, err
		}
		wait = w
	}

	body := "【来自 " + from.Name + "】" + text
	res := BotSendResult{To: botOpsInfo(a, to, false), SessionID: s.ID, Waiting: await}

	// 投递原语与总线 auto 共用（见 bus.go 的 deliverToBotSession）：先尝试注入，
	// 不能注入时忙/已有用户排队则排队，否则开新一轮。这里只额外负责
	// 「等待唤醒」的轮次绑定；排队消息的绑定由 drainQueue 按 tag 完成。
	queued := a.deliverToBotSession(s, body, "来自 "+from.Name, wait.ID)
	res.Queued = queued
	if await && !queued {
		turn := lastTurnID(s)
		a.bindWaitTurn(wait.ID, turn)
		// 发送当场失败(进程没起来/没有引擎)时这一轮已经结束;
		// 此刻绑定后再唤醒一次,免得发起方等到 TTL 超时。
		a.wakeIfTurnFinished(toID, s, turn)
	}
	// 用户不在目标会话上时给未读标记,让侧栏能提示收到跨机器人消息。
	if s.ID != a.ActiveID {
		s.Unread++
		a.persist()
	}
	return res, nil
}

// BotCreateInput 是 bot/add 的输入:模型与思考等级只能填资料,不能指定 id,也不能带环境变量
// (环境变量里可能是 API key,只应由用户在界面里填)。
type BotCreateInput struct {
	Name       string `json:"name"`
	Workspace  string `json:"workspace,omitempty"`
	Permission string `json:"permission,omitempty"`
	Model      string `json:"model,omitempty"`
	// Thinking 是思考等级标签;不传时跟随模型配置,原样注入 ADA_LLM_THINKING。
	Thinking    string `json:"thinking,omitempty"`
	Instruction string `json:"instruction,omitempty"`
	Description string `json:"description,omitempty"`
	// Team 是项目组名字:给了就**在组里**建这个机器人(成员身份先于进程启动写好,
	// 见 CreateTeamMember),不给是普通机器人。只有该组的 leader 能这样建;
	// 空组没有 leader,第一名成员要由用户在界面里创建。
	//
	// 用名字而不是 id:模型看得到的是名字(bots.list / team_info),id 它记不住也用不上。
	Team string `json:"team,omitempty"`
	// Template 是机器人模板的 key:给了就用模板的资料做默认值,
	// 本次请求里显式给的字段优先(见 applyTemplate)。
	// 模板清单用 bot_template_list 查。
	Template string `json:"template,omitempty"`
}

// AddBotByOps 由某个机器人(通常经 bot-helper 的 bot_add)新建一个机器人并立即启动它。
//
// 约束:
//   - 新机器人的权限档位不能高于发起方:agent 可以管理机器人,但不能替用户提权;
//   - 工作目录为空时用发起方的工作目录,新机器人通常和它共享同一个进程实例;
//   - 名字不能与已有机器人重名:bot_send / bot_read 用名字寻址,重名会让目标不唯一;
//   - 机器人总数受 MaxBots 限制,避免一个循环里的 agent 无限拉起子进程。
func (a *App) AddBotByOps(fromID int, in BotCreateInput) (BotOpsInfo, error) {
	from := a.BotByID(fromID)
	if from == nil {
		return BotOpsInfo{}, fmt.Errorf("发起方机器人不存在")
	}
	// 模板先展开成默认值,下面的校验与创建都用展开后的结果。
	// 名字必填这一条在模板之后才判:只有模板、不填名字也是合法的。
	draft, tpl, err := a.applyTemplate(Bot{
		Name: in.Name, Description: in.Description, Instruction: in.Instruction,
		Permission: in.Permission, Model: in.Model, Thinking: in.Thinking, Icon: "bot",
	}, in.Template)
	if err != nil {
		return BotOpsInfo{}, err
	}
	name := Clip(strings.TrimSpace(draft.Name), 40)
	if name == "" {
		return BotOpsInfo{}, fmt.Errorf("机器人名字不能为空")
	}
	if len(a.Bots) >= MaxBots {
		return BotOpsInfo{}, fmt.Errorf("机器人数量已达上限 %d", MaxBots)
	}
	for _, b := range a.Bots {
		if strings.EqualFold(strings.TrimSpace(b.Name), name) {
			return BotOpsInfo{}, fmt.Errorf("已有同名机器人 %q,请换一个名字", b.Name)
		}
	}
	permission := strings.TrimSpace(draft.Permission)
	if permission == "" {
		permission = PermissionWorkspace
	}
	if !ValidPermission(permission) {
		return BotOpsInfo{}, fmt.Errorf("权限档位非法: %q,可选 %s / %s / %s",
			permission, PermissionReadOnly, PermissionWorkspace, PermissionFull)
	}
	if permissionRank(permission) > permissionRank(EffectivePermission(from.Permission)) {
		return BotOpsInfo{}, fmt.Errorf("新建机器人的权限(%s)不能高于发起方(%s)",
			permission, EffectivePermission(from.Permission))
	}
	ws := strings.TrimSpace(in.Workspace)
	if ws == "" {
		ws = from.Workspace
	} else if !filepath.IsAbs(ws) {
		// 相对路径会按宿主进程(cwd 与机器人不同)解析,结果不可预期,直接拒绝。
		return BotOpsInfo{}, fmt.Errorf("workspace 必须是绝对路径: %q", ws)
	}
	// 项目组成员的进程工作目录由项目组基准工作区决定(EffectiveWorkspace),
	// 机器人自己的 Workspace 不参与。用户/模型另给了目录时如实拒绝,
	// 而不是默默忽略——那会让人以为新机器人跑在指定目录里。
	teamName := strings.TrimSpace(in.Team)
	if teamName != "" {
		team := a.findTeamByName(teamName)
		if team == nil {
			return BotOpsInfo{}, fmt.Errorf("项目组 %q 不存在", teamName)
		}
		// 只有 leader 能往组里加人:成员名单归 leader 管,组外机器人和普通成员不能
		// 替它扩编。空组没有 leader,第一名成员由用户在界面里创建。
		if team.LeaderID != from.ID {
			if team.LeaderID == 0 {
				return BotOpsInfo{}, fmt.Errorf("项目组「%s」还没有 leader，请在界面里用「创建组员」添加第一名成员", team.Name)
			}
			return BotOpsInfo{}, fmt.Errorf("只有项目组「%s」的 leader 能添加成员", team.Name)
		}
		if given := strings.TrimSpace(in.Workspace); given != "" && !samePath(given, team.Workspace) {
			return BotOpsInfo{}, fmt.Errorf(
				"项目组成员的工作目录固定为项目组基准工作区 %s,不能再指定 workspace(%q)",
				team.Workspace, given)
		}
		bot, err := a.CreateTeamMember(team.ID, Bot{
			Name: name, Description: draft.Description, Instruction: draft.Instruction,
			Workspace: team.Workspace, Permission: permission, Model: draft.Model,
			Thinking: draft.Thinking, Icon: botIcon(draft.Icon), Color: draft.Color, Template: draft.Template,
		})
		if err != nil {
			return BotOpsInfo{}, err
		}
		info := botOpsInfo(a, bot, false)
		info.Team = team.Name
		info.Template = templateKey(tpl)
		return info, nil
	}
	bot, err := a.AddBot(Bot{
		Name: name, Description: draft.Description, Instruction: draft.Instruction,
		Workspace: ws, Permission: permission, Model: draft.Model,
		Thinking: draft.Thinking, Icon: botIcon(draft.Icon), Color: draft.Color, Template: draft.Template,
	})
	if err != nil {
		return BotOpsInfo{}, err
	}
	info := botOpsInfo(a, bot, false)
	info.Template = templateKey(tpl)
	return info, nil
}

// botIcon 兜底图标:模板没给或给了空值时仍用通用图标。
func botIcon(icon string) string {
	if strings.TrimSpace(icon) == "" {
		return "bot"
	}
	return icon
}

// templateKey 把模板折成结果里的 key(没有模板时为空串)。
func templateKey(t *BotTemplate) string {
	if t == nil {
		return ""
	}
	return t.Key
}

// findTeamByName 按名字找项目组(大小写不敏感,忽略首尾空白)。
//
// 模型用名字寻址(与 bot_send 一致);同名项目组在建组时已被 teamNameTaken 挡住,
// 所以这里不会出现歧义。
func (a *App) findTeamByName(name string) *Team {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil
	}
	for _, t := range a.Teams {
		if t != nil && strings.EqualFold(strings.TrimSpace(t.Name), name) {
			return t
		}
	}
	return nil
}

// BotUpdateInput 是 bot/update 的输入。字段用指针表示「改不改」:
// nil 是保持原值,显式空串是清空(名字、工作目录、权限不能清空)。
type BotUpdateInput struct {
	Name        *string `json:"name,omitempty"`
	Description *string `json:"description,omitempty"`
	Instruction *string `json:"instruction,omitempty"`
	Workspace   *string `json:"workspace,omitempty"`
	Permission  *string `json:"permission,omitempty"`
	Model       *string `json:"model,omitempty"`
	Thinking    *string `json:"thinking,omitempty"`
}

// UpdateBotByOps 由某个机器人(通常经 bot-helper 的 bot_update)修改另一个机器人的资料。
//
// 约束:
//   - 权限档位不能高于发起方(与 bot/add 同一条门禁);
//   - 不能改自己的工作目录/权限/模型/思考等级:那会重启承载当前这一轮的进程,回答会当场中断;
//   - 名字不能与其它机器人重名;工作目录必须是已存在的绝对路径;
//   - 工作目录/权限/模型/思考等级真的变了,UpdateBot 会重启目标机器人的进程;名称与介绍立即生效,
//     系统提示词与模型等进程级配置在它下一次启动时生效。
func (a *App) UpdateBotByOps(fromID int, ref string, in BotUpdateInput) (BotOpsInfo, error) {
	from := a.BotByID(fromID)
	if from == nil {
		return BotOpsInfo{}, fmt.Errorf("发起方机器人不存在")
	}
	target, err := a.ResolveBot(ref)
	if err != nil {
		return BotOpsInfo{}, err
	}
	if in.Name == nil && in.Description == nil && in.Instruction == nil &&
		in.Workspace == nil && in.Permission == nil && in.Model == nil && in.Thinking == nil {
		// 空请求不该白白走一次 UpdateBot(可能触发重启与落盘),也让调用方知道参数没生效。
		return BotOpsInfo{}, fmt.Errorf("至少需要一个要修改的字段")
	}
	// 用副本走完校验,最后交给 UpdateBot;Env 等未暴露的字段保持目标的原值。
	patch := *target
	permission := EffectivePermission(patch.Permission)
	if in.Permission != nil {
		permission = strings.TrimSpace(*in.Permission)
		if !ValidPermission(permission) {
			return BotOpsInfo{}, fmt.Errorf("权限档位非法: %q,可选 %s / %s / %s",
				permission, PermissionReadOnly, PermissionWorkspace, PermissionFull)
		}
		if permissionRank(permission) > permissionRank(EffectivePermission(from.Permission)) {
			return BotOpsInfo{}, fmt.Errorf("权限(%s)不能高于发起方(%s)",
				permission, EffectivePermission(from.Permission))
		}
	}
	workspace := patch.Workspace
	if in.Workspace != nil {
		workspace = strings.TrimSpace(*in.Workspace)
		if workspace == "" {
			return BotOpsInfo{}, fmt.Errorf("workspace 不能为空")
		}
		if !filepath.IsAbs(workspace) {
			return BotOpsInfo{}, fmt.Errorf("workspace 必须是绝对路径: %q", workspace)
		}
	}
	name := patch.Name
	if in.Name != nil {
		name = Clip(strings.TrimSpace(*in.Name), 40)
		if name == "" {
			return BotOpsInfo{}, fmt.Errorf("机器人名字不能为空")
		}
		for _, b := range a.Bots {
			if b.ID != target.ID && strings.EqualFold(strings.TrimSpace(b.Name), name) {
				return BotOpsInfo{}, fmt.Errorf("已有同名机器人 %q,请换一个名字", b.Name)
			}
		}
	}
	model := patch.Model
	if in.Model != nil {
		model = strings.TrimSpace(*in.Model)
	}
	thinking := patch.Thinking
	if in.Thinking != nil {
		thinking = strings.TrimSpace(*in.Thinking)
	}
	if target.ID == from.ID &&
		(workspace != patch.Workspace || permission != EffectivePermission(patch.Permission) ||
			model != patch.Model || thinking != patch.Thinking) {
		return BotOpsInfo{}, fmt.Errorf("不能修改自己的工作目录、权限、模型或思考等级: 那会重启当前进程,这一轮回答会中断")
	}
	patch.Name, patch.Permission, patch.Workspace, patch.Model = name, permission, workspace, model
	patch.Thinking = thinking
	if in.Description != nil {
		patch.Description = strings.TrimSpace(*in.Description)
	}
	if in.Instruction != nil {
		patch.Instruction = strings.TrimSpace(*in.Instruction)
	}
	updated, err := a.UpdateBot(target.ID, patch)
	if err != nil {
		return BotOpsInfo{}, err
	}
	return botOpsInfo(a, updated, false), nil
}

// permissionRank 把权限档位排成可比较的高低:仅可查看 < 工作区修改 < 完全权限。
func permissionRank(p string) int {
	switch EffectivePermission(p) {
	case PermissionFull:
		return 2
	case PermissionReadOnly:
		return 0
	}
	return 1
}

// BotRecentMessages 返回目标机器人指定会话的最后 limit 条消息;targetSessionID
// 为 0 时取最近一条普通会话(任务会话只读,要点名才读)。它用于 A 查看 B 对自己消息的
// 回复;没有会话时返回空列表而不是报错,让调用方区分「还没发过消息」与「目标不存在」。
func (a *App) BotRecentMessages(toID, targetSessionID, limit int) (BotReadResult, error) {
	to := a.BotByID(toID)
	if to == nil {
		return BotReadResult{}, fmt.Errorf("目标机器人不存在")
	}
	if limit <= 0 {
		limit = 10
	}
	if limit > 50 {
		limit = 50
	}
	res := BotReadResult{To: botOpsInfo(a, to, false)}
	var s *Session
	if targetSessionID != 0 {
		s = a.SessionByID(targetSessionID)
		if s == nil || s.BotID != toID {
			return BotReadResult{}, fmt.Errorf("会话 #%d 不属于 %s", targetSessionID, to.Name)
		}
	} else {
		s = a.latestChatSession(toID)
	}
	if s == nil {
		res.Messages = []BotMessageInfo{}
		return res, nil
	}
	res.SessionID = s.ID
	start := len(s.Messages) - limit
	if start < 0 {
		start = 0
	}
	res.Messages = make([]BotMessageInfo, 0, len(s.Messages)-start)
	for _, m := range s.Messages[start:] {
		role := "user"
		if m.Role == RoleAssistant {
			role = "assistant"
		}
		res.Messages = append(res.Messages, BotMessageInfo{
			ID: m.ID, Role: role, Text: m.Text, At: m.At, Streaming: m.Streaming,
		})
	}
	return res, nil
}

// botOpsInfo 把 Bot 映射成只读快照,状态用界面可读的中文。
func botOpsInfo(a *App, b *Bot, self bool) BotOpsInfo {
	info := BotOpsInfo{
		ID: b.ID, Name: b.Name, Description: b.Description, Workspace: b.Workspace,
		Permission: EffectivePermission(b.Permission), Model: a.EffectiveModel(b),
		Thinking: a.EffectiveThinking(b),
		State:    botStateName(b.State), Self: self, WaitingFor: a.WaitingNames(b.ID),
		Template: b.Template,
	}
	// 项目组成员的实际工作目录是基准工作区,不是 Bot.Workspace;
	// 报给模型的是它真正会跑在哪,免得它按 Bot.Workspace 去算相对路径。
	if t := a.TeamOfBot(b.ID); t != nil {
		info.Team = t.Name
		info.Workspace = a.EffectiveWorkspace(b)
	}
	return info
}

func botStateName(s BotState) string {
	switch s {
	case BotRunning:
		return "运行中"
	case BotStarting:
		return "启动中"
	case BotError:
		return "异常"
	default:
		return "已停止"
	}
}
