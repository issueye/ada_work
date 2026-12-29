package app

// 汇报投影构建（批 F）：把桌面汇报卡的折叠行口径折成
// control.ReportProjection 下发移动端只读渲染。判定与文案全部
// 复用 report_fold.go 同一份纯逻辑，移动端不重算；机器人轮次
// 带定性/结论/待办/契约核对/验证/用量，AGENT 轮次只在轻核对
// 异常时带一条核对行（正常静默，与桌面一致）。

import (
	"github.com/issueye/ada_go_v2/plugins/seam/control"
)

// reportToneName 把折叠色调档位转成线协议词表。
func reportToneName(tone int) string {
	switch tone {
	case ReportToneAmber:
		return control.ReportToneAmber
	case ReportToneError:
		return control.ReportToneError
	}
	return control.ReportToneMuted
}

// turnOrdinal 是消息在会话内的轮次序号：只数带模式快照的轮次
// 助手消息（beginTurn 落 ExecMode），存量收件箱无模式汇报/旁聊带回
// 等非轮次助手消息不计数，摘要轮不计数。移动端历史里每轮一条
// 助手消息，同口径对位；对不上时移动端兜底挂最近一条。
func turnOrdinal(s *Session, target *Message) int {
	if s == nil || target == nil {
		return -1
	}
	n := 0
	for _, m := range s.Messages {
		if m == nil || m.Role != RoleAssistant || m.Compact != nil ||
			NormalizeExecMode(m.ExecMode) == "" {
			continue
		}
		if m == target {
			return n
		}
		n++
	}
	return -1
}

// TurnReportProjection 折一轮的汇报投影；无可下发内容（生成中、
// AGENT 正常轮次、无汇报的旧轮次）返回 nil，调用方不下发，
// 不伪造空汇报。
func (a *App) TurnReportProjection(s *Session, m *Message) *control.ReportProjection {
	if s == nil || m == nil || m.Streaming || m.Compact != nil {
		return nil
	}
	ord := turnOrdinal(s, m)
	if ord < 0 {
		return nil
	}
	mode := NormalizeExecMode(m.ExecMode)
	if mode == "" {
		mode = a.EffectiveExecMode(s)
	}
	p := &control.ReportProjection{
		Turn: ord, ExecMode: mode, ElapsedMs: m.Elapsed.Milliseconds(),
	}
	if mode == ExecModeAgent {
		check := a.AgentTurnCheck(s, m)
		if check == nil {
			return nil
		}
		tone := control.ReportToneAmber
		if check.Failed {
			tone = control.ReportToneError
		}
		p.Folds = []control.ReportFold{{
			Title: "核对", Summary: check.Summary, Tone: tone, Lines: check.Lines,
		}}
		return p
	}
	r := m.Report
	if r == nil {
		return nil
	}
	p.Qualifier = ReportQualifierText(r)
	p.Conclusion = Clip(ReportConclusionText(r), 2000)
	p.Todos = ReportTodos(r)
	if len(r.Checks) > 0 {
		summary, tone := ChecksFoldSummary(r)
		p.Folds = append(p.Folds, control.ReportFold{
			Title: "契约核对", Summary: summary, Tone: reportToneName(tone),
			Lines: BriefCheckLines(r),
		})
	}
	if summary, tone, lines, show := ValidationFold(r, m); show {
		p.Folds = append(p.Folds, control.ReportFold{
			Title: "验证", Summary: summary, Tone: reportToneName(tone), Lines: lines,
		})
	}
	p.Usage = ReportUsageLine(r)
	return p
}

// SessionReportProjections 是会话全部轮次的汇报投影（session.load
// 下发），按轮次序号升序；无投影的轮次不占位。
func (a *App) SessionReportProjections(s *Session) []control.ReportProjection {
	if s == nil {
		return nil
	}
	var out []control.ReportProjection
	for _, m := range s.Messages {
		if p := a.TurnReportProjection(s, m); p != nil {
			out = append(out, *p)
		}
	}
	return out
}
