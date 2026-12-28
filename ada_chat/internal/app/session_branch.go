package app

import (
	"encoding/json"
	"fmt"
	"strings"
)

// branchSessionTitle 给分支会话加一个一眼能认出来的标题，来源标题原样保留。
func branchSessionTitle(title string) string {
	title = strings.TrimSpace(title)
	if title == "" {
		return "分支"
	}
	return title + "（分支）"
}

// cloneBranchMessage 深拷贝一条消息；复制来的历史不能和来源共享指针/切片。
// Retry 是瞬时状态（json:"-"）不复制，分支里的旧消息不会显示「重试中」。
func cloneBranchMessage(m *Message) *Message {
	if m == nil {
		return nil
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return nil
	}
	var cp Message
	if err := json.Unmarshal(raw, &cp); err != nil {
		return nil
	}
	cp.Retry = nil
	if cp.Compact != nil {
		// 摘要卡的原文快照与分界 id 属于来源会话：分支里撤销会把
		// 来源 id 的消息塞回来与全 Bot turn 查找撞号。分支只留摘要
		// 正文与计数，原文/撤销回来源会话操作。但任务图节点不能
		// 随原文一起剥掉(批3):剥前留骨架,分支会话图与来源同口径
		// (骨架 id 在 newBranchSession 里重分配,不与来源撞号)。
		if len(cp.Compact.GraphSkeleton) == 0 && len(cp.Compact.Original) > 0 {
			cp.Compact.GraphSkeleton = graphSkeleton(cp.Compact.Original)
		}
		cp.Compact.Original = nil
		cp.Compact.OlderIDs = nil
		cp.Compact.KeptIDs = nil
	}
	// 抽屉真运行标记是来源会话的瞬时状态,分支里不冒充真运行。
	for _, c := range cp.Tools {
		if c != nil {
			c.LiveSubagent = false
		}
	}
	return &cp
}

// newBranchSession 用来源会话的当前消息建一条独立会话。消息 id 重新分配，
// 因为 turn 查找是全 Bot 按 Message.ID 找的，复制相同 id 会挑错会话。
// 不把 RPCSessionID 带过去：分支要由 HistoryPrompt 重新喂上下文，不能和来源
// 共用 agent 会话。TaskID 留给任务调度设置,分支本身是普通会话。
func (a *App) newBranchSession(source *Session) *Session {
	ns := &Session{
		ID: a.id(), Title: branchSessionTitle(source.Title), Preview: source.Preview,
		Updated: a.now(), BotID: source.BotID,
		BranchFromSessionID: source.ID,
		// 分支是支线:归旁聊,不抢主会话。
		Kind: SessionKindSide,
		// 分支继承来源会话创建时选定的对话模式。
		ExecMode: a.EffectiveExecMode(source),
	}
	for _, m := range source.Messages {
		cp := cloneBranchMessage(m)
		if cp == nil {
			continue
		}
		cp.ID = a.id()
		if cp.Compact != nil {
			for _, skel := range cp.Compact.GraphSkeleton {
				if skel != nil {
					skel.ID = a.id()
				}
			}
		}
		ns.Messages = append(ns.Messages, cp)
	}
	return ns
}

// BranchSession 从一条会话创建独立分支：复制消息并保留上下文，来源会话不被修改。
// 来源正在生成时不允许分支，等它结束或先停止这一轮，避免复制到半截回答。
func (a *App) BranchSession(sessionID int) (*Session, error) {
	s := a.SessionByID(sessionID)
	if s == nil {
		return nil, fmt.Errorf("会话 #%d 不存在", sessionID)
	}
	if s.Running() {
		return nil, fmt.Errorf("会话 #%d 正在生成，等它结束或停止后再创建分支", sessionID)
	}
	ns := a.newBranchSession(s)
	a.Sessions = append([]*Session{ns}, a.Sessions...)
	a.ActiveID = ns.ID
	a.persist()
	return ns, nil
}

// branchableBotTaskSession 校验 bot_task_assign 的 branchFromSessionId：来源必须是
// 目标成员自己的、已结束生成的会话。
func (a *App) branchableBotTaskSession(targetBotID, sessionID int) (*Session, error) {
	s := a.SessionByID(sessionID)
	if s == nil {
		return nil, fmt.Errorf("分支来源会话 #%d 不存在", sessionID)
	}
	if s.BotID != targetBotID {
		return nil, fmt.Errorf("分支来源会话 #%d 不属于目标成员", sessionID)
	}
	if s.Archived {
		return nil, fmt.Errorf("分支来源会话 #%d 已归档，请选未归档会话", sessionID)
	}
	if s.Running() {
		return nil, fmt.Errorf("分支来源会话 #%d 正在生成，等它结束或停止后再用 branchFromSessionId 分支", sessionID)
	}
	return s, nil
}
