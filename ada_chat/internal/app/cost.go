package app

import "fmt"

// CostLine 拼本轮成本一行:token/缓存命中率/费用估算。费用只在
// 模型配了单价(ModelSpec 价格字段,USD/百万 token)时估算并明示
// 「估算」;未配单价只报 token 与命中,不编造金额。
func (a *App) CostLine(s *Session) string {
	if s == nil || s.Usage == nil {
		return ""
	}
	u := s.Usage
	if u.InputTokens == 0 && u.OutputTokens == 0 {
		return ""
	}
	line := fmt.Sprintf("输入 %d · 输出 %d token", u.InputTokens, u.OutputTokens)
	if u.InputTokens > 0 {
		line += fmt.Sprintf(" · 缓存命中 %d%%（读 %d）", u.CacheRead*100/u.InputTokens, u.CacheRead)
	}
	if usd, ok := a.estimateCostUSD(u); ok {
		line += fmt.Sprintf(" · 费用约 $%.4f（按配置单价估算）", usd)
	} else {
		line += " · 未配模型单价，不估费用"
	}
	return line
}

func (a *App) estimateCostUSD(u *Usage) (float64, bool) {
	if a == nil || u == nil || u.Model == "" {
		return 0, false
	}
	for _, p := range a.Prefs.Providers {
		for _, ms := range p.Models {
			if ms.ID != u.Model {
				continue
			}
			if ms.PriceInputPerM == 0 && ms.PriceOutputPerM == 0 {
				return 0, false
			}
			fresh := u.InputTokens - u.CacheRead
			if fresh < 0 {
				fresh = 0
			}
			cachePrice := ms.PriceCacheReadPerM
			if cachePrice == 0 {
				cachePrice = ms.PriceInputPerM
			}
			return (float64(fresh)*ms.PriceInputPerM +
				float64(u.CacheRead)*cachePrice +
				float64(u.OutputTokens)*ms.PriceOutputPerM) / 1e6, true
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
