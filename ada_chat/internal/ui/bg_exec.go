package ui

// 轮次详情下钻(信息架构批3):契约/核对/验证/用量/全量
// 过程/回顾都在检查器运行页签内下钻呈现,对话区只留结论,
// 旧详情弹窗已整删不留双路。只记来源(session/turn),每帧
// 从 App 读最新快照,执行中实时刷新;下钻内可切换轮次,
// 返回运行列表退出。子代理抽屉从下钻内打开、关抽屉回下钻,
// 不弹窗套面板,深度始终 ≤1。

import (
	"time"

	"ada_chat/internal/app"
)

// bgRecentTools 是下钻最近工具默认展示条数(设计稿最近 3 行,
// 「展开全部 ›」看本轮全量)。
const bgRecentTools = 3

// openTurnDetail 进入检查器运行页签轮次详情下钻并定位到
// 指定轮次(状态行/异常行/运行页签入口共用)。
func (u *UI) openTurnDetail(s *app.Session, m *app.Message) {
	if s == nil || m == nil {
		return
	}
	u.openInspector(inspectorTabRun)
	u.bgSessionID, u.bgTurn = s.ID, m.ID
	u.detailDrill = true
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

// bgExecNow 返回下钻这一刻的会话与轮次;已被删除时返回 nil。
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
// 待核对/未完成/无验证=琥珀,无异常=0。判定与详情下钻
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

// openLatestTurnDetail 从检查器运行页签进入下钻:默认定位
// 最新一轮(执行中的那轮优先,即最后一轮)。
func (u *UI) openLatestTurnDetail(s *app.Session) {
	turns := detailTurns(s)
	if len(turns) == 0 {
		return
	}
	u.openTurnDetail(s, turns[len(turns)-1])
}

// openAnomalyDetail 从状态条异常行进入下钻:定位最新一轮
// 异常(状态条口径即最新轮异常);无异常退最新轮。
func (u *UI) openAnomalyDetail(s *app.Session) {
	turns := detailTurns(s)
	for i := len(turns) - 1; i >= 0; i-- {
		if turnAnomalyTone(turns[i]) > 0 {
			u.openTurnDetail(s, turns[i])
			return
		}
	}
	u.openLatestTurnDetail(s)
}

// closeTurnDetail 退出下钻返回运行列表,并停实时刷新链。
func (u *UI) closeTurnDetail() {
	u.detailDrill = false
	u.bgTickAt = time.Time{}
}
