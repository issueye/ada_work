package app

import (
	"errors"
	"strings"
)

// turn_lifecycle.go 是 Turn 生命周期的唯一定义处(重构 1):
//
//   - 启动:beginTurn 统一建 assistant 占位、定模式/契约/先回复、
//     注册式拼 preamble、落 run/start、发 turn-start;dispatchTurn
//     统一把本轮交给引擎(桌面发送/重新生成/续跑恢复/摘要压缩)。
//     网关(移动端)只 beginTurn 不 dispatch——发送由网关子 agent
//     完成,但占位/preamble/run/start/turn-start 与桌面同一口径,
//     不再出现只有 turn-end 没有 turn-start 的孤立事件。
//   - 收尾:TurnFinalizer 单点定义 done/failed/stopped(含摘要轮)
//     的全部收尾步骤与顺序;BotTurnDone/BotTurnFailed/stopTurnWith
//     只传结局参数,不再各写一份收尾清单。
//
// 四条发送路径的差异只剩 turnStartOptions 的显式参数(Source /
// RecoverFrom / SkipPreamble / History / Mode / Compact),新增
// preamble 段只往 turnPreambleSections 注册表加一行,所有路径
// 自动同口径;新增收尾步骤只改 TurnFinalizer 一处。
//
// 行为口径与小修批一致:网关 preamble 对齐、用量快照冻结(见
// BotUsage)、注入成功才落标记(confirmInjection)、失败回滚重
// 注入(rollbackInjection)、汇报契约核对佐证(finalizeExecReport)。
// 不恢复硬闸/不停轮,不静默降级:preamble 拼不进就明示失败。

// TurnSource 标识本轮由哪条发送路径发起,只用于显式区分参数与
// 诊断,不落盘、不改变收尾口径。
type TurnSource string

const (
	// TurnSourceDesktop 是桌面输入框发送(含排队排空/机器人互发等
	// 经 sendText 的内部发送,口径相同)。
	TurnSourceDesktop TurnSource = "desktop"
	// TurnSourceRegenerate 是重新生成:不新增用户消息,同题再问。
	TurnSourceRegenerate TurnSource = "regenerate"
	// TurnSourceGateway 是网关(移动端)轮次:宿主建占位,网关发送。
	TurnSourceGateway TurnSource = "gateway"
	// TurnSourceRecover 是断点恢复续跑:带 RecoverFrom 标注来源轮。
	TurnSourceRecover TurnSource = "recover"
	// TurnSourceCompact 是摘要压缩轮:不带 preamble、钉 AGENT 模式。
	TurnSourceCompact TurnSource = "compact"
	// TurnSourceConsume 是信箱消费轮(批 3 idle 唤醒):宿主因
	// 后台结果到达开轮核对汇报,不落假 user 气泡、不建新契约。
	TurnSourceConsume TurnSource = "consume"
)

// turnHistoryMode 决定 beginTurn 怎么处理 PendingHistory(新 agent
// 会话重建时喂的历史 preamble)。
type turnHistoryMode int

const (
	// historyCompute 在 UI 线程按当前记录现算(桌面/重新生成/续跑)。
	historyCompute turnHistoryMode = iota
	// historyClear 清空(摘要轮:历史以摘要请求正文过去,不走重建)。
	historyClear
	// historyKeep 不动(网关轮:发送走网关子 agent 的会话恢复,
	// 不取宿主 PendingHistory;显式保留而非各路径默默不同)。
	historyKeep
)

// turnStartOptions 是四条发送路径之间全部的显式差异。
type turnStartOptions struct {
	Source TurnSource
	// RecoverFrom 非零表示续跑恢复,标注到 run/start 的 FromRun。
	// 显式传参,不再靠 App.pendingRecoverFrom 全局瞬时字段传递
	// (全局字段在嵌套/并发发送时会串轮)。
	RecoverFrom int
	// SkipPreamble 为 true 时本轮不拼 preamble(摘要轮:编排/记忆/
	// 待消费留给下一轮真消息)。其余路径一律拼,不得静默降级成
	// 裸发送。
	SkipPreamble bool
	History      turnHistoryMode
	// Mode 非空时钉死本轮 ExecMode(摘要轮钉 agent,不走契约/汇报);
	// 空表示按 EffectiveExecMode 折算。
	Mode string
	// Compact 非空时挂到 assistant 占位上(摘要轮的压缩卡状态)。
	Compact *CompactInfo
	// RunLabel 非空时用作 run/start 的用户原话(摘要轮记指令名,
	// 不把整段摘要请求抄进日志);空表示用本轮文本。
	RunLabel string
	// NoBrief 为 true 时机器人模式也不建新任务契约(消费轮:
	// 不是接活轮,原契约条目随完成 note 带原文核对)。
	NoBrief bool
	// Ack 非空时用作先回复兜底文案(NoBrief 轮次没有契约
	// 确认文案,AI 首段到达即替换,同 AckFallback 口径)。
	Ack string
}

// TurnContext 是一轮发送的全部上下文:preamble 注册段与收尾都只
// 读它,不再各路径自己拼参数。beginTurn 建好后,PendingPreamble
// 已按注册表拼好等发送路径 TakePreamble 取走。
type TurnContext struct {
	App     *App
	Session *Session
	// Bot 是 botForSend 折算的发送目标(任务会话带任务工作区);
	// 网关路径同样走 botForSend,不再直取 BotByID 分叉。
	Bot     *Bot
	Message *Message
	Source  TurnSource
	// Text 是本轮用户原话(重新生成为原问题,续跑为断点提示)。
	Text string
}

// Brief 是本轮任务契约;AGENT/摘要轮为 nil。
func (c *TurnContext) Brief() *TaskBrief {
	if c == nil || c.Message == nil {
		return nil
	}
	return c.Message.Brief
}

// preambleSection 是注册式 preamble 的一段:Build 返回空串表示
// 本轮不注入该段;Sep 是与上一段之间的分隔(段自带前导换行时
// 为空)。顺序即注入顺序,改顺序/加段只动注册表。
type preambleSection struct {
	Name  string
	Sep   string
	Build func(c *TurnContext) string
}

// turnPreambleSections 是 preamble 的唯一注册表:编排、记忆恢复、
// 待消费上下文,机器人模式再加契约/工作台/验证闭环/模型分工/
// 任务图,配了单轮预算再加预算段(不分模式)。桌面/重新生成/
// 网关/续跑共用同一份,口径不可能分叉;摘要轮整表跳过
// (SkipPreamble 显式参数)。
//
// 分隔与重构前逐字一致:顶层段之间空一行;机器人段内契约后
// 工作台换一行,验证/分工/任务图/预算自带前导换行。
var turnPreambleSections = []preambleSection{
	{Name: "orch", Sep: "\n\n", Build: func(c *TurnContext) string {
		return c.App.orchPreamble(c.Session)
	}},
	// 记忆块+任务状态恢复:新会话/重启后首轮、块变化后注入,未变
	// 不重复;只暂存哈希,发送成功才落注入标记。两种模式都注入
	// ——记忆是机器人级的,不分模式。
	{Name: "memory", Sep: "\n\n", Build: func(c *TurnContext) string {
		return c.App.memoryRecoveryPreamble(c.Session)
	}},
	// ①轮次边界获取(批 3):claim 主队列待消费批拼 preamble,
	// 发送成功且被取走才 ack,失败 release(见 mailbox_consume.go)。
	{Name: "pending", Sep: "\n\n", Build: func(c *TurnContext) string {
		return c.App.claimMainBatchText(c.Session)
	}},
	// 后台子代理现状(批3):运行中清单防重复派发/误报完成;
	// 已完成结论经 pending 段(信箱待消费批)回送,不在此重复。
	{Name: "asyncSubagents", Sep: "\n\n", Build: func(c *TurnContext) string {
		return c.App.asyncSubagentPreamble(c.Session)
	}},
	// 降级警告不可绕(批3):断点提示被「知道了/不恢复」摘掉后
	// 警告转存 ContinueWarning,手动下一轮 preamble 仍带先核对
	// 现状;统一继续文本已自带警告时不重复。本轮 done 后清警告
	// (TurnFinalizer),失败/停止保留下一轮再带。
	{Name: "continueWarning", Sep: "\n\n", Build: func(c *TurnContext) string {
		if strings.Contains(c.Text, "先核对现状") {
			return ""
		}
		reason := ""
		for _, m := range c.Session.Messages {
			if m != nil && m != c.Message && m.ContinueWarning != "" {
				reason = m.ContinueWarning
			}
		}
		if reason == "" {
			return ""
		}
		return "【断点警告】" + reason +
			" 本轮不是断点续跑：不按断点跳过已完成写入，动手前先核对现状（文件/记录是否已落盘），现状已符合就跳过，避免重复写入。"
	}},
	{Name: "brief", Sep: "\n\n", Build: func(c *TurnContext) string {
		if c.Brief() == nil {
			return ""
		}
		return briefPreamble(c.Brief(), c.App.RobotPolicyStatusFor(c.Bot))
	}},
	// 长任务文件化工作台:路径每轮注入,压缩后靠它重读四文件。
	{Name: "workbench", Sep: "\n", Build: func(c *TurnContext) string {
		if c.Brief() == nil {
			return ""
		}
		dir := c.App.ensureTaskWorkbench(c.Session, c.Brief())
		if dir == "" {
			return ""
		}
		return workbenchPreamble(dir)
	}},
	// 验证闭环:宿主按工作区标记发现验证命令注入,有写入必须跑、
	// 失败修复重跑,汇报引用真实命令(见 validation_loop.go)。
	{Name: "validation", Build: func(c *TurnContext) string {
		if c.Brief() == nil {
			return ""
		}
		ws := ""
		if c.Bot != nil {
			ws = c.App.EffectiveWorkspace(c.Bot)
		}
		return validationPreamble(ws)
	}},
	{Name: "modelRoles", Build: func(c *TurnContext) string {
		if c.Brief() == nil {
			return ""
		}
		return modelRolesPreamble(c.Bot)
	}},
	// 任务图:静态口径 + 本会话合并图现状与调度建议(批 E),
	// 下一轮模型直接知道哪些已完成勿重派/失败待续/被阻塞。
	{Name: "taskGraph", Build: func(c *TurnContext) string {
		if c.Brief() == nil {
			return ""
		}
		return taskGraphPreambleFor(c.Session)
	}},
	// 单轮预算:配了预算才注入口径+上轮占比(批 E),两种模式
	// 都注入(预算软反馈不分模式);未配返回空不占上下文。
	{Name: "budget", Build: func(c *TurnContext) string {
		return budgetPreambleFor(c)
	}},
}

// Preamble 按注册表拼本轮要进模型上下文的全部宿主说明。只进
// 模型上下文,不写进对话记录。段 Build 的副作用(记忆暂存哈希、
// 建工作台)按注册顺序发生,与重构前一致。插件段(批 3,见
// plugin_contrib.go)拼在内置 11 段全部之后:顺序带只许
// context/tail,插不到契约/验证等判定段之前;与内置段同走
// PendingPreamble 的注入确认/回滚,随用户消息以 user 角色进
// 历史尾部,不进 system 头部(缓存口径见 prompt-cache.md)。
func (c *TurnContext) Preamble() string {
	var sb strings.Builder
	for _, sec := range turnPreambleSections {
		text := sec.Build(c)
		if text == "" {
			continue
		}
		if sb.Len() > 0 {
			sb.WriteString(sec.Sep)
		}
		sb.WriteString(text)
	}
	if c.App != nil && c.Session != nil && c.Message != nil {
		sum := TurnSummary{
			SessionID: c.Session.ID, BotID: c.Session.BotID, Turn: c.Message.ID,
			ExecMode: NormalizeExecMode(c.Message.ExecMode),
			Kind:     SessionKindOf(c.Session),
			Brief:    BriefInfoOf(c.Brief()),
			Text:     Clip(c.Text, 200),
		}
		if extra := c.App.pluginPreambleText(sum); extra != "" {
			if sb.Len() > 0 {
				sb.WriteString("\n\n")
			}
			sb.WriteString(extra)
		}
	}
	return sb.String()
}

// preambleSectionNames 返回注册段名(顺序即注入顺序),供测试
// 守住注册表不被无意增删/重排。
func preambleSectionNames() []string {
	names := make([]string, 0, len(turnPreambleSections))
	for _, sec := range turnPreambleSections {
		names = append(names, sec.Name)
	}
	return names
}

// beginTurn 是所有发送路径的统一启动:定历史/模式/契约/先回复、
// 追加 assistant 占位并落投影、拼 preamble、落 run/start、发 turn-start。
// 调用方负责在此之前把用户消息落进会话(重新生成/摘要轮没有新
// 用户消息);发送本身走 dispatchTurn(网关除外,见文件头)。
func (a *App) beginTurn(s *Session, text string, opts turnStartOptions) *TurnContext {
	bot := a.botForSend(s)
	// 在 UI 线程读取对话记录,避免 bot goroutine 与消息写入并发访问。
	switch opts.History {
	case historyCompute:
		s.PendingHistory = a.HistoryPrompt(s.ID)
	case historyClear:
		s.PendingHistory = ""
	case historyKeep:
	}
	mode := opts.Mode
	if mode == "" {
		mode = a.EffectiveExecMode(s)
	}
	m := &Message{
		ID: a.id(), Role: RoleAssistant, At: a.now(), Streaming: true,
		ExecMode: mode, Compact: opts.Compact,
		ConsumeTurn: opts.Source == TurnSourceConsume,
	}
	if mode == ExecModeRobot && !opts.NoBrief {
		// 接活生成任务契约(继续未完成复用上一轮):先回复按契约确认、
		// preamble 带契约全文,plan/子任务/汇报引用同一组条目 id。
		// AGENT 模式不强制契约。先回复优先 AI 首段文本,发送当刻落
		// 契约确认兜底,AI 首段到达即替换(见 BotDelta)。
		m.Brief = inheritBrief(s, text)
		if m.Brief == nil {
			m.Brief = newTaskBrief(text)
		}
		m.Ack = briefAck(m.Brief)
		m.AckFallback = true
	}
	if opts.Ack != "" {
		m.Ack = opts.Ack
		m.AckFallback = true
	}
	ctx := &TurnContext{App: a, Session: s, Bot: bot, Message: m, Source: opts.Source, Text: text}
	s.Messages = append(s.Messages, m)
	// 写入顺序即崩溃语义（重构 2 状态所有权）:投影先落盘（用户消息+
	// assistant 占位+契约进 state.json,id 高水位随之推进）,再拼
	// preamble（workbench/记忆块副作用）,最后落 run/start 控制面真相。
	// 任一写入点崩溃都可对账:投影在而日志不在=合成中断轮次挂恢复;
	// 日志在而投影旧（.bak 回滚）=孤儿物化;两者都在=按日志修复。
	a.persist()
	if opts.SkipPreamble {
		s.PendingPreamble = ""
	} else {
		s.PendingPreamble = ctx.Preamble()
	}
	s.preambleTaken = false
	// Run 事件日志落 run/start（含模式/契约快照）:进程随后被杀,
	// 重启靠它认出这一轮没结束、从最近 checkpoint 恢复。
	label := opts.RunLabel
	if label == "" {
		label = text
	}
	a.recordRunStart(s, m, label, opts.RecoverFrom)
	// 先把「开始」发出去:后面即使启动/发送失败,也会由收尾发配对
	// 的 turn-end;订阅者不会看到孤立的结束事件。网关轮次同样发
	// (重构前网关只有 turn-end,属分叉,已统一)。
	a.publishTurnStart(s.BotID, s.ID, m.ID)
	return ctx
}

// dispatchTurn 把 beginTurn 建好的一轮交给机器人进程;回答由 RPC
// 事件流式写回,收尾走 TurnFinalizer。桌面发送/重新生成/续跑
// 恢复/摘要压缩共用;网关轮次不走这里(网关子 agent 发送)。
// 同步派发失败（无机器人/引擎未接/启动失败/发送报错）除收尾
// 本轮明示失败外还返回错误（评审中 7）：统一继续/断点恢复
// 据此核对「是否真发出」，不报假成功、不摘提示、不丢 checkpoint。
// 收尾必须同步直达 TurnFinalizer（批3）：beginTurn 已在调用方
// 线程改状态，走 BotTurnFailed 的异步 apply 在真实窗口里要等
// 下一帧才落 Failed，统一继续的回滚核对会扑空、失败轮留下来
// supersede 旧入口。
func (a *App) dispatchTurn(ctx *TurnContext, images []ImageAttachment) error {
	s, m, bot := ctx.Session, ctx.Message, ctx.Bot
	if bot == nil {
		a.TurnFinalizer(s, m, turnFinalizeOptions{Outcome: TurnFailed, Reason: "这个机器人已经不在了"})
		return errors.New("这个机器人已经不在了")
	}
	if a.Engine == nil {
		a.TurnFinalizer(s, m, turnFinalizeOptions{Outcome: TurnFailed, Reason: "机器人进程还没有接上"})
		return errors.New("机器人进程还没有接上")
	}
	if bot.State != BotRunning {
		a.StartBot(bot.ID)
		// StartBot 失败时进程实例还没有登记,Send 只会报“进程还没有
		// 运行”;这里把真正的原因(路径、工作目录、启动错误)带回对话。
		if bot.State != BotRunning && bot.State != BotStarting {
			reason := strings.TrimSpace(bot.Err)
			if reason == "" {
				reason = "机器人启动失败"
			}
			a.TurnFinalizer(s, m, turnFinalizeOptions{Outcome: TurnFailed, Reason: reason})
			return errors.New(reason)
		}
	}
	var sendErr error
	if len(images) > 0 {
		imgEngine, ok := a.Engine.(BotImageEngine)
		if !ok {
			sendErr = errNoImageInput
		} else {
			sendErr = imgEngine.SendImages(bot, m.ID, ctx.Text, images, s.ID)
		}
	} else {
		sendErr = a.Engine.Send(bot, m.ID, ctx.Text, s.ID)
	}
	if sendErr != nil {
		a.TurnFinalizer(s, m, turnFinalizeOptions{Outcome: TurnFailed, Reason: sendErr.Error()})
		a.persist()
		return sendErr
	}
	a.persist()
	return nil
}

// errNoImageInput 是引擎不支持图片输入时的明示错误,不静默丢图。
var errNoImageInput = errors.New("当前 agent 不支持图片输入")

// TakePreamble 取走本轮预计算的 preamble;只应在发送时调用一次。
// 取走不等于送达:待消费批已在拼 preamble 时 claim(批 3
// ①轮次边界),等发送结局——成功 ack(confirmInjection),
// 失败/未取走 release 回 pending(rollbackInjection)。
func (a *App) TakePreamble(sessionID int) string {
	s := a.SessionByID(sessionID)
	if s == nil {
		return ""
	}
	// preamble 为空也算发送路径已取走：消费轮可能只有
	// prompt 清单、无主队列 note，ack 时机不能因空串
	// 误判未取走而 release 后反复开轮。
	out := s.PendingPreamble
	s.PendingPreamble = ""
	s.preambleTaken = true
	return out
}

// confirmInjection 在本轮发送成功收尾时落注入标记:记忆哈希记为
// 已注入、待消费批 ack。preamble 还没被取走就收尾(停止太快/
// 发送路径没跑到)时不算注入,清暂存并 release 待消费批让
// 下一轮重注入。
func (a *App) confirmInjection(s *Session) {
	if s == nil {
		return
	}
	a.memInjectMu.Lock()
	if hash, staged := a.memStaged[s.ID]; staged {
		if s.preambleTaken {
			if a.memInjected == nil {
				a.memInjected = map[int]string{}
			}
			a.memInjected[s.ID] = hash
		}
		delete(a.memStaged, s.ID)
	}
	a.memInjectMu.Unlock()
	if s.preambleTaken {
		a.settleMailboxTaken(s, true, "已注入本轮 preamble 并汇报")
	} else {
		a.settleMailboxTaken(s, false, "preamble 未取走,放回待消费")
	}
	s.preambleTaken = false
}

// rollbackInjection 在本轮发送失败时撤销注入标记:记忆暂存清掉、
// 已 claim 的待消费批 release 回 pending,下一轮重新注入,不静默丢。模型
// 中途失败时它可能已看过这段上下文,重注入一份重复但无害,好过
// 旁聊结论/记忆恢复无声消失。
func (a *App) rollbackInjection(s *Session) {
	if s == nil {
		return
	}
	a.memInjectMu.Lock()
	delete(a.memStaged, s.ID)
	a.memInjectMu.Unlock()
	a.settleMailboxTaken(s, false, "发送失败放回待消费")
	s.preambleTaken = false
}

// TurnOutcome 是一轮的结局;收尾差异全部由它(加消息是否摘要轮)
// 在 TurnFinalizer 里单点折算,调用方不拼收尾清单。
type TurnOutcome int

const (
	TurnDone TurnOutcome = iota
	TurnFailed
	TurnStopped
)

// turnFinalizeOptions 是收尾的显式参数:结局 + 文本/原因 + 停止
// 路径特有的释放策略。
type turnFinalizeOptions struct {
	Outcome TurnOutcome
	// Final 是 done 时的最终正文(已有流式文本时不覆盖)。
	Final string
	// Reason 是 failed/stopped 的原因(汇报/run 日志/等待者摘要)。
	Reason string
	// Release 只对 stopped 有意义:用户在界面停止时,收尾后还要
	// 换推迟的进程、派等互斥的 shared 任务;删机器人/leader 停
	// 成员会话时不能派(机器人要没了/调用方另有释放顺序),显式
	// 传 false。done/failed 的释放是固定口径,不走这个开关。
	Release bool
}

// TurnFinalizer 是收尾的单点定义:注入标记、汇报、run 日志、
// 折叠、预览、摘要卡、审批/提问清理、落盘、turn-end、等待者、
// 任务收尾、换进程、派 shared 任务、排队排空、收件箱——顺序与
// 各结局的差异只在这里写一次。必须在 UI 线程调用(或经 a.apply);
// 返回 false 表示这一轮已收尾过(幂等守卫,迟到回调直接返回)。
func (a *App) TurnFinalizer(s *Session, m *Message, opts turnFinalizeOptions) bool {
	if s == nil || m == nil || !m.Streaming {
		return false
	}
	compact := m.Compact != nil && m.Compact.State == CompactRunning
	botID, turn := s.BotID, m.ID

	// 1. 正文收尾:done 补最终文本,failed/stopped 追加明示注记;
	// 摘要轮失败/停止由 failCompact 清正文,不留半截摘要。
	switch opts.Outcome {
	case TurnDone:
		if strings.TrimSpace(m.Text) == "" && strings.TrimSpace(opts.Final) != "" {
			m.Text = opts.Final
			// 只有工具、没有文本增量时,最终文本也要落到顺序里,
			// 否则界面只显示卡片。
			if len(m.Parts) > 0 {
				m.Parts = append(m.Parts, Part{Kind: PartText, Text: opts.Final})
			}
		}
	case TurnFailed:
		if !compact {
			if strings.TrimSpace(m.Text) == "" {
				m.Text = "（机器人没有回答：" + opts.Reason + "）"
				if len(m.Parts) > 0 {
					m.Parts = append(m.Parts, Part{Kind: PartText, Text: m.Text})
				}
			} else {
				note := "（" + failureLabel(opts.Reason) + "：" + opts.Reason + "）"
				m.Text += "\n\n" + note
				m.Parts = append(m.Parts, Part{Kind: PartText, Text: note})
			}
		}
	case TurnStopped:
		if !compact {
			const note = "（已停止生成）"
			if strings.TrimSpace(m.Text) == "" {
				m.Text = note
			} else {
				m.Text += "\n\n" + note
			}
			if len(m.Parts) > 0 {
				m.Parts = append(m.Parts, Part{Kind: PartText, Text: note})
			}
			for _, call := range m.Tools {
				if call.State == ToolRunning {
					call.State = ToolFailed
					if call.Result == "" {
						call.Result = "已停止生成"
					}
				}
			}
		}
	}

	// 2. 状态落定:流式结束、重试清掉、耗时冻结。Failed 标记只给
	// failed 与摘要停止(摘要卡失败态);普通停止不标失败。
	m.Streaming = false
	m.Retry = nil
	if opts.Outcome == TurnFailed || (opts.Outcome == TurnStopped && compact) {
		m.Failed = true
	}
	m.Elapsed = a.elapsedSince(m.At)

	// 3. 注入标记:done/stopped 且 preamble 已取走算已注入;failed
	// 回滚下一轮重注入。摘要轮不带 preamble,不动标记(待消费
	// 上下文留给下一轮真消息)。
	if !compact {
		if opts.Outcome == TurnFailed {
			a.rollbackInjection(s)
		} else {
			a.confirmInjection(s)
			// 批 2：锚本轮的已送达用户发送（插话/steer/直
			// 发）随本轮收尾标已读，气泡去向同步。
			a.markUserSentReadForTurn(s, turn)
		}
	}

	// 4. 机器人模式汇报(契约核对佐证/用量快照成本);摘要轮与
	// AGENT 轮在 finalizeExecReport 内跳过。
	if !compact {
		reportReason := ""
		if opts.Outcome == TurnFailed {
			reportReason = opts.Reason
		} else if opts.Outcome == TurnStopped {
			reportReason = "用户停止生成"
		}
		a.finalizeExecReport(s, m, reportReason)
	}

	// 5. Run 日志:进程/连接中断的失败转断点恢复提示,不等重启;
	// 其余按结局落 run/end。
	switch opts.Outcome {
	case TurnDone:
		a.recordRunEnd(s, m, RunDone, "")
	case TurnFailed:
		if !compact && interruptedReason(opts.Reason) {
			a.markRunInterrupted(s, m, opts.Reason)
		} else {
			a.recordRunEnd(s, m, RunFailed, opts.Reason)
		}
	case TurnStopped:
		reason := "用户停止生成"
		if compact {
			reason = "用户取消摘要压缩"
		}
		a.recordRunEnd(s, m, RunStopped, reason)
	}

	// 6. 过程折叠 + 会话预览/更新时间。摘要轮的预览由
	// applyCompact/failCompact 写,这里不覆盖。
	collapseReasoning(m)
	collapseTools(m)
	if !compact {
		s.Preview = Clip(m.Text, 88)
		s.Updated = a.now()
	}

	// 7. 摘要卡结局:生成成功才替换原文,摘要为空按失败处理,
	// 原文不动;失败/取消只留失败卡。
	if compact {
		switch opts.Outcome {
		case TurnDone:
			if !a.applyCompact(s, m) {
				a.failCompact(s, m, "模型没有生成摘要")
			}
		case TurnFailed:
			a.failCompact(s, m, opts.Reason)
		case TurnStopped:
			a.failCompact(s, m, "已取消压缩")
		}
	}

	// 8. 审批/提问随轮次结束过期;普通停止连排队消息一并丢掉
	// (停止是「不要再继续」,避免停下来又自动发下一条),摘要
	// 停止不丢排队(取消的只是压缩)。
	a.removeApprovals(botID, turn)
	a.removeQuestions(botID, turn)
	if opts.Outcome == TurnStopped && !compact {
		// 队列连同「排队中」发送记录一并清:不留假气泡
		// 冒充还会发送(见 mailbox_queue.go clearQueued)。
		a.clearQueued(s)
	}

	// 9. 落盘后发 turn-end、唤醒等待者(与 beginTurn 的
	// turn-start 配对,同一轮只发一次,靠上面的 Streaming 守卫)。
	a.persist()
	status, endText, waitText := turnEndTexts(opts, compact, m)
	a.publishTurnEnd(botID, s.ID, turn, status, endText, m.Elapsed)
	a.notifyWaiters(botID, s.ID, turn, waitText)

	// 10. 任务收尾:成员轮次映射回编排任务(done/failed;停止由
	// 取消任务/停会话的调用方处理,摘要轮不是任务轮)。
	// 摘要轮 done 重构前也走 finishBotTask(任务会话不能压缩,实际
	// 为空操作);保留调用不改变口径。摘要 failed/stopped 不走。
	if opts.Outcome == TurnDone || (opts.Outcome == TurnFailed && !compact) {
		a.finishBotTask(botID, s.ID, turn, m.Text, opts.Outcome == TurnFailed, opts.Reason)
	}

	// 11. 释放:先结束任务(停任务进程),再换推迟的进程,再派等
	// 互斥的 shared 任务,最后排空本会话队列——排队消息才会落
	// 在新进程里,shared 任务跑起来后 drainQueue 会把自身队列
	// 继续留着等。done/failed 固定释放(重构前 failed 漏派
	// shared 任务,自身会话失败后排队任务会一直等,属分叉已
	// 统一);stopped 只在 Release 时释放(见 options 说明)。
	release := opts.Outcome != TurnStopped || opts.Release
	doRelease := func() {
		if !release {
			return
		}
		a.applyPendingRestart(botID)
		if s.TaskID == 0 {
			a.dispatchNextBotTask(botID)
		}
	}
	// 12. 收件箱收尾(需拍板过期/本轮里程碑已汇报/消费轮汇报)。
	// 顺序与重构前逐结局一致,互斥判定依赖它:
	//   - done/failed:先释放(换进程/派 shared)再排空队列——
	//     shared 任务先跑起来,drainQueue 才会把自身队列留着等;
	//     反过来排队消息先占住自身会话,shared 就派不出去。
	//   - stopped:先收件箱消费轮汇报再释放——汇报轮先占住自身
	//     会话,shared 互斥才不会被绕过(先派任务再发汇报会让
	//     两者在同一工作区并发)。摘要停止的排空在收件箱之前。
	if opts.Outcome == TurnStopped {
		if compact {
			a.drainQueue(s, a.Engine)
		}
		a.inboxTurnEnded(s, turn)
		doRelease()
	} else {
		doRelease()
		a.drainQueue(s, a.Engine)
		a.inboxTurnEnded(s, turn)
	}
	// 13. 统一继续/断点恢复待确认入口(批3):done 确认消费
	// (落 dismissed/recovered 事件、清警告);无真进展就失败/
	// 停止(pending 还在=没确认过)恢复旧入口并回滚失败轮,
	// checkpoint 不丢。手动轮 done 同样清降级警告——本轮
	// preamble 已带先核对现状,警告使命完成;摘要轮不带
	// preamble,不清。
	if opts.Outcome == TurnDone {
		a.confirmPendingContinue(turn)
		if !compact {
			cleared := false
			for _, msg := range s.Messages {
				if msg != nil && msg != m && msg.ContinueWarning != "" {
					msg.ContinueWarning = ""
					cleared = true
				}
			}
			if cleared {
				a.persist()
			}
		}
	} else {
		a.restorePendingContinue(s, m)
	}
	return true
}

// turnEndTexts 折算 turn-end 状态与等待者摘要文案,各结局口径
// 与重构前一致。
func turnEndTexts(opts turnFinalizeOptions, compact bool, m *Message) (status, endText, waitText string) {
	switch opts.Outcome {
	case TurnDone:
		return "done", m.Text, m.Text
	case TurnFailed:
		if compact {
			return "failed", opts.Reason, "摘要压缩失败，原文未改动：" + opts.Reason
		}
		return "failed", m.Text, "没有完成: " + opts.Reason
	default: // TurnStopped
		if compact {
			return "stopped", "摘要压缩已取消，原文未改动", "摘要压缩已取消，原文未改动"
		}
		return "stopped", "这一轮被用户停止", "这一轮被用户停止"
	}
}
