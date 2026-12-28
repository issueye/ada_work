package ui

// 详情弹窗:检查器运行页签「打开轮次详情」点开的单层弹窗,契约/
// 核对/验证/用量/全量过程/回顾都在这里,对话区只留结论。
// 只记来源(session/turn),每帧从 App 读最新快照,执行中实时
// 刷新;弹窗内可切换轮次。查看子会话时先关本弹窗再开抽屉,
// 弹窗深度始终 ≤1。批2/3 接口:轮次清单 detailTurns、当前
// 轮次 u.bgTurn、快照 bgExecSnapshotOf。

import (
	"time"

	"ada_chat/internal/app"
)

// bgRecentTools 是弹窗最近工具默认展示条数(设计稿最近 3 行,
// 「展开全部 ›」看本轮全量)。
const bgRecentTools = 3

func (u *UI) openBgExec(s *app.Session, m *app.Message) {
	if s == nil || m == nil {
		return
	}
	u.bgSessionID, u.bgTurn = s.ID, m.ID
	u.bgUp = true
	u.bgTickAt = time.Time{}
	// 打开时停在最新一轮才跟随新轮次;从状态行点开旧轮
	// 不跟随,免得查看被新轮次抢走。
	turns := detailTurns(s)
	u.bgFollow = len(turns) > 0 && turns[len(turns)-1].ID == m.ID
}

// bgSelectTurn 是详情内手动切轮(步进器/下拉/状态条共用):
// 切到最新一轮恢复跟随,切到旧轮停跟随不打断。
func (u *UI) bgSelectTurn(id int) {
	u.bgTurn = id
	u.bgFollow = false
	for _, s := range u.App.Sessions {
		if s.ID != u.bgSessionID {
			continue
		}
		if turns := detailTurns(s); len(turns) > 0 &&
			turns[len(turns)-1].ID == id {
			u.bgFollow = true
		}
	}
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

// openDetail 从检查器运行页签打开弹窗:默认定位最新一轮
// (执行中的那轮优先,即最后一轮)。
func (u *UI) openDetail(s *app.Session) {
	turns := detailTurns(s)
	if len(turns) == 0 {
		return
	}
	u.openBgExec(s, turns[len(turns)-1])
}
