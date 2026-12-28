package ui

// 后台执行弹窗:机器人模式状态行点开的单层弹窗,看这一轮后台在干什么。
// 只记来源(session/turn),每帧从 App 读最新快照,执行中实时刷新;
// 完成后同一弹窗转汇报摘要,不再开第二层。查看子会话时先关本弹窗
// 再开抽屉,弹窗深度始终 ≤1。

import (
	"strings"

	"ada_chat/internal/app"
)

// bgRecentTools 是弹窗工具流水最多展示的条数:最近的在下面,更早的
// 在对话过程回看里看全量。
const bgRecentTools = 8

func (u *UI) openBgExec(s *app.Session, m *app.Message) {
	if s == nil || m == nil {
		return
	}
	u.bgSessionID, u.bgTurn = s.ID, m.ID
	u.bgUp = true
}

// bgExecNow 返回弹窗这一刻的会话与轮次;已被删除时返回 nil。
func (u *UI) bgExecNow() (*app.Session, *app.Message) {
	for _, s := range u.App.Sessions {
		if s.ID != u.bgSessionID {
			continue
		}
		for _, m := range s.Messages {
			if m.ID == u.bgTurn {
				return s, m
			}
		}
		return s, nil
	}
	return nil, nil
}

func (u *UI) bgExecCost(s *app.Session, m *app.Message) string {
	if m.Report != nil && m.Report.Cost != "" {
		return m.Report.Cost
	}
	if frozen := u.App.TurnCostLine(m); frozen != "" {
		return frozen
	}
	if m.Streaming {
		return u.App.CostLine(s)
	}
	return ""
}

func planStepLabel(step app.TodoStep) string {
	label := step.Content
	if step.ID != "" {
		label = step.ID + " " + label
	}
	if len(step.BriefRefs) > 0 {
		label += "（契约 " + strings.Join(step.BriefRefs, ",") + "）"
	}
	return label
}
