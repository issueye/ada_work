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
	// TeamID/TeamRole 是移除前的项目组归属（0 表示不在组里）；撤销时按原角色放回去。
	TeamID   int
	TeamRole string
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
	// 先记下项目组归属，撤销时要按原角色放回去；记完之后再把它从组里摘掉。
	if t := a.TeamOfBot(id); t != nil {
		rem.TeamID = t.ID
		for _, m := range t.Members {
			if m.BotID == id {
				rem.TeamRole = m.Role
			}
		}
	}
	// 名下还没结束的项目组任务一起收掉:机器人都要没了,任务进程不该继续跑,
	// 结果也不该再应用回项目目录。
	a.cancelTasksOfBot(id, "执行者已被移除")
	// 先收尾正在生成的回合：会话马上会被摘掉，迟到的流式事件找不到落点；
	// 不收尾的话，撤销回来的会话会一直显示「生成中」。
	for _, s := range a.Sessions {
		if s.BotID == id {
			a.stopTurn(s)
		}
	}
	a.StopBot(id)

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
	// 项目组里也不该再留着它:否则侧栏的人数和组员行对不上，团队页还会列一个点不开的成员。
	a.detachDeletedBotFromTeam(id)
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
	switch {
	case rem.ActiveID != 0 && a.SessionByID(rem.ActiveID) != nil:
		a.ActiveID = rem.ActiveID
	case len(rem.Sessions) > 0:
		a.ActiveID = rem.Sessions[0].ID
	}
	// 项目组也是移除现场的一部分:按原角色放回去(撤销的是 leader 就夺回 leader 位)。
	if rem.TeamID != 0 {
		if t := a.TeamByID(rem.TeamID); t != nil {
			bot.TeamID = t.ID
			a.reattachRestoredBot(t, bot.ID, rem.TeamRole)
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
