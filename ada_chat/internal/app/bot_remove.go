// bot_remove.go 负责「移除机器人」：停进程、摘掉机器人与它名下的会话，
// 并留一份可以放回原位的现场，供界面上的「撤销」使用。
//
// 不在 state.go 里做是因为那里只处理落盘与重启归一化；移除还要碰进程与审批队列。
package app

// BotRemoval 是一次移除的现场：撤销时把机器人按原索引放回，并把它的会话一并恢复。
type BotRemoval struct {
	Bot      *Bot
	At       int
	Sessions []*Session
	// ActiveID 是移除前的当前会话；撤销时优先回到它。
	ActiveID int
	// WasRunning 表示移除前进程是否在跑；撤销时按原样重新启动，而不是留下一个停着的机器人。
	WasRunning bool
	// Memberships 是移除前它在哪些 leader 名单里及角色;撤销时按原样放回去。
	// 它自己的编排在 Bot.Orchestration 上,随机器人一起摘/回,不用单独记。
	Memberships []BotMembership
	// Inbox 是移除时摘下的收件箱条目（归属这个机器人）；撤销时放回，
	// 否则徽标会卡在没有主会话可汇报的条目上。
	Inbox []*InboxEntry
}

// BotMembership 是一条名单归属(leader + 角色)。
type BotMembership struct {
	LeaderID int
	Role     string
}

// DeleteBot 移除机器人：先停掉它的进程，再把机器人与它名下的会话从工作台摘掉。
//
// 进程实例是按「工作目录 + 模型 + 权限 + 环境」共享的（见 InstanceKey），所以停进程
// 只会摘掉这个成员；实例里还有别的机器人时进程继续跑（见 Supervisor.Stop）。
// 返回值是撤销现场；第二个返回值说明这个机器人是否存在。
func (a *App) DeleteBot(id int) (BotRemoval, bool) {
	bot := a.BotByID(id)
	if bot == nil {
		return BotRemoval{}, false
	}
	rem := BotRemoval{
		Bot:        bot,
		ActiveID:   a.ActiveID,
		WasRunning: bot.State == BotRunning || bot.State == BotStarting,
	}
	// 先记下名单归属，撤销时要按原角色放回去；记完之后再把它从名单里摘掉。
	for _, leaderID := range a.LeadersOf(id) {
		if leaderID == id {
			continue
		}
		rem.Memberships = append(rem.Memberships, BotMembership{
			LeaderID: leaderID, Role: a.OrchestrationOf(leaderID).MemberRole(id),
		})
	}
	// 未结束任务一起收掉:它作为执行者的、以及它作为 leader 派出的。
	// 机器人都要没了,任务进程不该继续跑,结果也不该再应用回基准工作区。
	a.cancelTasksOfBot(id, "执行者已被移除")
	a.cancelTasksOfLeader(id, "leader 已被移除")
	// 先收尾正在生成的回合：会话马上会被摘掉，迟到的流式事件找不到落点；
	// 不收尾的话，撤销回来的会话会一直显示「生成中」。
	for _, s := range a.Sessions {
		if s.BotID == id {
			// 孤儿子代理(批3):共享进程不随机器人停,先逐个
			// 停活跃子代理再收尾父轮。
			a.stopSessionSubagents(s)
			a.stopTurn(s)
			// 墓碑（重构 2）:家目录与 run 日志保留,对账不复活已删机器人
			// 的会话;撤销移除时会话回投影,墓碑不生效。
			a.tombstoneSessionRuns(s, "bot")
		}
	}
	a.StopBot(id)
	// agent 侧 preamble 登记随机器人移除回收(共享进程里别的
	// 机器人来源不误杀);撤销恢复后插件需重新 register。
	a.RemoveAgentPreambleForBot(id)

	keptBots := make([]*Bot, 0, len(a.Bots))
	for i, b := range a.Bots {
		if b.ID == id {
			rem.At = i
			continue
		}
		keptBots = append(keptBots, b)
	}
	a.Bots = keptBots

	keptSessions := make([]*Session, 0, len(a.Sessions))
	for _, s := range a.Sessions {
		if s.BotID == id {
			rem.Sessions = append(rem.Sessions, s)
			continue
		}
		keptSessions = append(keptSessions, s)
	}
	a.Sessions = keptSessions

	// 当前会话属于被移除的机器人时，落到剩下的第一条；一条都不剩就回空工作台。
	if a.SessionByID(a.ActiveID) == nil {
		a.ActiveID = 0
		if len(a.Sessions) > 0 {
			a.ActiveID = a.Sessions[0].ID
		}
	}
	// 等用户答复的审批随机器人一起作废：机器人没了，没人能回答它们。
	a.dropBotApprovals(id)
	// 等待唤醒也一样:它既不能再被唤醒,也不能再等别人。
	a.DropWaitersForBot(id)
	// 总线订阅属于这个机器人，随它一起移除（含隐式 inbox）。
	if a.Bus != nil {
		a.Bus.RemoveForBot(id)
	}
	// 名单里也不该再留着它:否则侧栏的人数和成员行对不上。
	a.detachDeletedBotFromOrchs(id)
	keptInbox := a.Inbox[:0]
	for _, e := range a.Inbox {
		if e != nil && e.BotID == id {
			rem.Inbox = append(rem.Inbox, e)
			continue
		}
		keptInbox = append(keptInbox, e)
	}
	a.Inbox = keptInbox
	a.persist()
	return rem, true
}

// RestoreBot 撤销一次移除：把机器人放回原位置，会话按原顺序回到列表最前面。
//
// 它按 id 幂等：机器人已经在（比如撤销被点了两次）时什么都不做。
func (a *App) RestoreBot(rem BotRemoval) {
	bot := rem.Bot
	if bot == nil || a.BotByID(bot.ID) != nil {
		return
	}
	at := rem.At
	if at < 0 || at > len(a.Bots) {
		at = len(a.Bots)
	}
	a.Bots = append(a.Bots, nil)
	copy(a.Bots[at+1:], a.Bots[at:])
	a.Bots[at] = bot

	// 撤销回来的机器人是停着的：进程状态不落盘，也不该被「撤销」顺手拉起别的实例。
	// 「等着换进程」的标记一并清掉：移除时它可能还挂着，带着的话派给它的任务会一直排队。
	bot.State, bot.PID, bot.Err, bot.Caps, bot.restartPending = BotStopped, 0, "", nil, false
	a.Sessions = append(append([]*Session{}, rem.Sessions...), a.Sessions...)
	for _, e := range rem.Inbox {
		dup := false
		for _, x := range a.Inbox {
			if x != nil && e != nil && x.Key == e.Key {
				dup = true
				break
			}
		}
		if !dup && e != nil {
			a.Inbox = append(a.Inbox, e)
		}
	}
	switch {
	case rem.ActiveID != 0 && a.SessionByID(rem.ActiveID) != nil:
		a.ActiveID = rem.ActiveID
	case len(rem.Sessions) > 0:
		a.ActiveID = rem.Sessions[0].ID
	}
	// 名单归属也是移除现场的一部分:按原角色放回去。
	for _, m := range rem.Memberships {
		if o := a.OrchestrationOf(m.LeaderID); o != nil && !o.HasMember(bot.ID) &&
			len(o.Members) < MaxOrchMembers {
			o.Members = append(o.Members, OrchMember{BotID: bot.ID, Role: m.Role, JoinedAt: a.now()})
			o.UpdatedAt = a.now()
		}
	}
	// 移除前在跑的，撤销后也恢复运行；启动失败会留在 BotError 里，由界面显示原因。
	if rem.WasRunning {
		a.StartBot(bot.ID)
	}
	if a.Bus != nil {
		a.Bus.AddInbox(bot.ID)
	}
	a.persist()
}

// dropBotApprovals 丢掉属于某个机器人的全部审批请求。
//
// 与 removeApprovals 的区别是粒度：后者按「机器人 + 那一轮」清理，这里机器人整个没了。
func (a *App) dropBotApprovals(botID int) {
	a.approvalMu.Lock()
	for id, ap := range a.approvalOwner {
		if ap.BotID == botID {
			delete(a.approvalOwner, id)
		}
	}
	a.approvalMu.Unlock()

	kept := a.Approvals[:0]
	for _, ap := range a.Approvals {
		if ap.BotID == botID {
			continue
		}
		kept = append(kept, ap)
	}
	a.Approvals = kept
}
