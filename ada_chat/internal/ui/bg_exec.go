package ui

// 详情弹窗(批1):头部「详情」/状态行点开的单层弹窗,契约/
// 核对/验证/用量/全量过程/回顾都在这里,对话区只留结论。
// 只记来源(session/turn),每帧从 App 读最新快照,执行中实时
// 刷新;弹窗内可切换轮次。查看子会话时先关本弹窗再开抽屉,
// 弹窗深度始终 ≤1。批2/3 接口:轮次清单 detailTurns、当前
// 轮次 u.bgTurn、快照 bgExecSnapshotOf。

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

// detailTurns 是详情弹窗可切换的轮次:本会话全部助手轮次
// (摘要卡除外),按时间序。AGENT 轮次也在内(过程/回顾可看),
// 只是对话区不极简化 AGENT。
func detailTurns(s *app.Session) []*app.Message {
	if s == nil {
		return nil
	}
	var out []*app.Message
	for _, m := range s.Messages {
		if m != nil && m.Role == app.RoleAssistant && m.Compact == nil {
			out = append(out, m)
		}
	}
	return out
}

// turnAnomalyTone 是一轮的异常色调:失败/验证失败=红,
// 待核对/未完成/无验证=琥珀,无异常=0。判定与详情弹窗
// 折叠行同源(app/report_fold),徽标不另立口径。
func turnAnomalyTone(m *app.Message) int {
	if m == nil || m.Streaming {
		return 0
	}
	tone := 0
	if m.Failed {
		tone = reportToneError
	}
	if r := m.Report; r != nil {
		if len(r.Checks) > 0 {
			if _, t := checksFoldSummary(r); t > tone {
				tone = t
			}
		}
		if _, t, _, show := validationFold(r, m); show && t > tone {
			tone = t
		}
	}
	return tone
}

// detailAnomaly 汇总本会话异常轮次:计数与最重色调,供头部
// 「详情」徽标——警告从对话区移走后仍在入口可见。
func detailAnomaly(s *app.Session) (int, int) {
	n, worst := 0, 0
	for _, m := range detailTurns(s) {
		if t := turnAnomalyTone(m); t > 0 {
			n++
			if t > worst {
				worst = t
			}
		}
	}
	return n, worst
}

// openDetail 从头部「详情」打开弹窗:默认定位最新一轮
// (执行中的那轮优先,即最后一轮)。
func (u *UI) openDetail(s *app.Session) {
	turns := detailTurns(s)
	if len(turns) == 0 {
		return
	}
	u.openBgExec(s, turns[len(turns)-1])
}
