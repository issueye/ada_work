package app

import "fmt"

// CostLine 拼会话最近一轮成本一行:token/缓存命中率/费用估算。
// 只用于执行中实时展示与预算里程碑;已收尾轮次的汇报/弹窗认
// TurnCostLine 的本轮快照冻结值。费用只在模型配了单价
// (ModelSpec 价格字段,USD/百万 token,供应商模型编辑器可填)时
// 估算并明示「估算」;未配单价只报 token 与命中,不编造金额。
func (a *App) CostLine(s *Session) string {
	if s == nil {
		return ""
	}
	return a.usageCostLine(s.Usage, nil)
}

// TurnCostLine 拼某一轮的成本一行,认 Message.Usage 本轮快照:
// 本轮没报用量返回空,不串会话最近一轮的数字。费用按模型分段
// 估算(主会话段已扣子任务用量,不双计;见 turnUsageParts),
// 任一段未配单价则整行不估费用并明示。
func (a *App) TurnCostLine(m *Message) string {
	if m == nil || m.Usage == nil {
		return ""
	}
	return a.usageCostLine(m.Usage, turnUsageParts(m))
}

func (a *App) usageCostLine(u *Usage, parts []usagePart) string {
	if u == nil || (u.InputTokens == 0 && u.OutputTokens == 0) {
		return ""
	}
	line := fmt.Sprintf("输入 %d · 输出 %d token", u.InputTokens, u.OutputTokens)
	if u.InputTokens > 0 {
		line += fmt.Sprintf(" · 缓存命中 %d%%（读 %d）", u.CacheRead*100/u.InputTokens, u.CacheRead)
	}
	if usd, ok := a.estimatePartsUSD(u, parts); ok {
		line += fmt.Sprintf(" · 费用约 $%.4f（按配置单价估算）", usd)
	} else {
		line += " · 未配模型单价，不估费用（供应商→模型编辑可填单价）"
	}
	return line
}

// estimatePartsUSD 按模型分段估费用。parts 为空时整段按 u.Model
// 估(实时展示口径);有分段时逐段查单价,任一段有 token 却没
// 配单价返回未配,不拿主模型单价冒充子任务模型。
func (a *App) estimatePartsUSD(u *Usage, parts []usagePart) (float64, bool) {
	if a == nil || u == nil {
		return 0, false
	}
	if len(parts) == 0 {
		return a.estimateCostUSD(u.Model, u.InputTokens, u.OutputTokens, u.CacheRead)
	}
	total := 0.0
	for _, part := range parts {
		if part.in == 0 && part.out == 0 {
			continue
		}
		usd, ok := a.estimateCostUSD(part.model, part.in, part.out, part.cache)
		if !ok {
			return 0, false
		}
		total += usd
	}
	return total, true
}

func (a *App) estimateCostUSD(model string, in, out, cache int) (float64, bool) {
	if a == nil || model == "" {
		return 0, false
	}
	for _, p := range a.Prefs.Providers {
		for _, ms := range p.Models {
			if ms.ID != model {
				continue
			}
			if ms.PriceInputPerM == 0 && ms.PriceOutputPerM == 0 {
				return 0, false
			}
			fresh := in - cache
			if fresh < 0 {
				fresh = 0
			}
			cachePrice := ms.PriceCacheReadPerM
			if cachePrice == 0 {
				cachePrice = ms.PriceInputPerM
			}
			return (float64(fresh)*ms.PriceInputPerM +
				float64(cache)*cachePrice +
				float64(out)*ms.PriceOutputPerM) / 1e6, true
		}
	}
	return 0, false
}

// checkTurnBudget 在用量更新时检查机器人单轮 token 预算:超阈值
// 只记一条里程碑进收件箱(按轮去重),不硬停轮、不拒绝工具。
// 预算 0=不限。
func (a *App) checkTurnBudget(s *Session, turn int) {
	if s == nil || s.Usage == nil {
		return
	}
	bot := a.BotByID(s.BotID)
	if bot == nil || bot.TurnTokenBudget <= 0 {
		return
	}
	total := s.Usage.InputTokens + s.Usage.OutputTokens
	if total < bot.TurnTokenBudget {
		return
	}
	a.recordInbox(InboxEntry{
		Key:       fmt.Sprintf("budget:%d:%d", s.ID, turn),
		Kind:      InboxBudget,
		BotID:     a.inboxOwnerBot(s),
		SessionID: s.ID,
		Turn:      turn,
		Title:     "本轮用量超预算阈值",
		Detail: fmt.Sprintf("已用 %d token（阈值 %d），任务继续执行未中断；%s",
			total, bot.TurnTokenBudget, a.CostLine(s)),
		At: a.now(),
	})
}
