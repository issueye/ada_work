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
	return &cp
}

// newBranchSession 用来源会话的当前消息建一条独立会话。消息 id 重新分配，
// 因为 turn 查找是全 Bot 按 Message.ID 找的，复制相同 id 会挑错会话。
// 不把 RPCSessionID 带过去：分支要由 HistoryPrompt 重新喂上下文，不能和来源
// 共用 agent 会话。TeamID 由调用方决定；TaskID 留给任务调度设置。
func (a *App) newBranchSession(source *Session, teamID int) *Session {
	ns := &Session{
		ID: a.id(), Title: branchSessionTitle(source.Title), Preview: source.Preview,
		Updated: a.now(), BotID: source.BotID, TeamID: teamID,
		BranchFromSessionID: source.ID,
	}
	for _, m := range source.Messages {
		cp := cloneBranchMessage(m)
		if cp == nil {
			continue
		}
		cp.ID = a.id()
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
	ns := a.newBranchSession(s, s.TeamID)
	a.Sessions = append([]*Session{ns}, a.Sessions...)
	a.ActiveID = ns.ID
	a.persist()
	return ns, nil
}

// branchableTeamSession 校验 team_assign 的 branchFromSessionId：来源必须是
// 目标成员自己的、当前项目组语境内的、已结束生成的会话。
func (a *App) branchableTeamSession(teamID, targetBotID, sessionID int) (*Session, error) {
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
	if s.TeamID != 0 && s.TeamID != teamID {
		return nil, fmt.Errorf("分支来源会话 #%d 属于其他项目组，不能用于任务", sessionID)
	}
	if s.Running() {
		return nil, fmt.Errorf("分支来源会话 #%d 正在生成，等它结束或停止后再用 branchFromSessionId 分支", sessionID)
	}
	return s, nil
}
