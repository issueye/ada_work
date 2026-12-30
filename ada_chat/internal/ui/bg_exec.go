package ui

// 轮次详情一级呈现(检查器移除批归单层弹窗):契约/核对/
// 验证/用量/全量过程在轮次详情弹窗打开即见,对话区只留
// 结论。只记来源(session/turn),每帧从 App 读最新快照,
// 执行中实时刷新;步进器切换历史轮次。子代理归任务弹窗,
// 不弹窗套弹窗,深度 ≤1。

import (
	"time"

	"ada_chat/internal/app"
)

// openTurnDetail 打开轮次详情弹窗并定位到指定轮次
// (状态行/异常行/对话菜单共用)。
func (u *UI) openTurnDetail(s *app.Session, m *app.Message) {
	if s == nil || m == nil {
		return
	}
	u.noteModalOpened("bg-exec")
	u.taskModalUp = false
	u.turnDetailUp = true
	u.bgSessionID, u.bgTurn = s.ID, m.ID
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

// bgExecNow 返回详情选中这一刻的会话与轮次;已被删除时返回 nil。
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
// 待核对/未完成/无验证=琥珀,无异常=0。判定与详情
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

// openLatestTurnDetail 打开轮次详情定位最新一轮(执行中
// 的那轮优先,即最后一轮)。
func (u *UI) openLatestTurnDetail(s *app.Session) {
	turns := detailTurns(s)
	if len(turns) == 0 {
		// 无轮次也打开弹窗明示空状态(状态卡/插件动作段
		// 同在),不静默无反应。
		u.noteModalOpened("bg-exec")
		u.taskModalUp = false
		u.turnDetailUp = true
		return
	}
	u.openTurnDetail(s, turns[len(turns)-1])
}

// openAnomalyDetail 从状态条异常行打开轮次详情:定位最新一轮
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
