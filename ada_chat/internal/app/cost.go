package app

import (
	"fmt"
	"strconv"
	"strings"
)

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

// EstimateUsageUSD 按模型配置单价估一段用量的费用(USD);
// 未配单价或模型不在供应商清单返回 ok=false,调用方明示
// 未配不估费用,不编造金额。任务弹窗用量段与轮次成本
// 同一口径,共用 estimateCostUSD。
func (a *App) EstimateUsageUSD(model string, in, out, cache int) (float64, bool) {
	return a.estimateCostUSD(model, in, out, cache)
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

// budgetTiers 是单轮 token 预算软反馈分档:80% 提醒规划收尾、
// 100% 注入收敛、200% 强收敛(注入在 policy/turn-budget,下沉
// 批B;宿主只按同分档记里程碑)。每档每轮至多一条里程碑;
// 用量一跳跨多档只报最高档一条,不刷屏。全程软提示:不硬停
// 轮、不拒绝工具,用户可见收件箱里程碑与过程注入行。
var budgetTiers = []int{80, 100, 200}

// budgetTierFor 返回 total 已跨过的最高预算档(百分比),未达
// 80% 或预算不限返回 0。
func budgetTierFor(total, budget int) int {
	if budget <= 0 || total <= 0 {
		return 0
	}
	pct := int64(total) * 100 / int64(budget)
	tier := 0
	for _, t := range budgetTiers {
		if pct >= int64(t) {
			tier = t
		}
	}
	return tier
}

// recordedBudgetTier 读收件箱里本轮已记录的最高预算档:新键
// budget:<会话>:<轮>:<档>:<预算值>(评审低 13:去重键带预算
// 值,中途改预算后同档按新口径重新提醒,不被旧预算的记录
// 吞掉),无预算值旧键与无档键按旧口径认(升级后不重复报)。
func (a *App) recordedBudgetTier(sessionID, turn, budget int) int {
	prefix := fmt.Sprintf("budget:%d:%d", sessionID, turn)
	recorded := 0
	for _, e := range a.Inbox {
		if e == nil {
			continue
		}
		if e.Key == prefix {
			if recorded < 100 {
				recorded = 100
			}
			continue
		}
		rest, ok := strings.CutPrefix(e.Key, prefix+":")
		if !ok {
			continue
		}
		parts := strings.Split(rest, ":")
		tier, err := strconv.Atoi(parts[0])
		if err != nil {
			continue
		}
		if len(parts) > 1 {
			// 带预算值的键只认同预算值:改预算即新口径。
			if v, err := strconv.Atoi(parts[1]); err != nil || v != budget {
				continue
			}
		}
		if tier > recorded {
			recorded = tier
		}
	}
	return recorded
}

// checkTurnBudget 在用量更新时检查单轮 token 预算分档并记
// 里程碑（下沉批B）：分档注入与退避重试已迁 policy/turn-budget
// （agent/usage 计量 + llm/request 尾注入），宿主只留里程碑
// 落盘与去重（状态真相留宿主）——跨新档记一条「成本」里程碑
// 进收件箱，一跳跨多档只报最高档，旧无档键按 100% 认。里程碑
// 明示注入归属三态：插件在场将下一次请求注入、缺失明示未注入
// （降级）、未知不断言。不硬停轮、不拒绝工具。预算 0=不限。
func (a *App) checkTurnBudget(s *Session, turn int) {
	if s == nil || s.Usage == nil {
		return
	}
	bot := a.BotByID(s.BotID)
	if bot == nil || bot.TurnTokenBudget <= 0 {
		return
	}
	total := s.Usage.InputTokens + s.Usage.OutputTokens
	tier := budgetTierFor(total, bot.TurnTokenBudget)
	if tier == 0 || tier <= a.recordedBudgetTier(s.ID, turn, bot.TurnTokenBudget) {
		return
	}
	pct := int64(total) * 100 / int64(bot.TurnTokenBudget)
	title := fmt.Sprintf("本轮用量已达预算 %d%%", tier)
	if tier == 100 {
		title = "本轮用量超预算阈值"
	}
	var signal string
	switch a.RobotPolicyStatusFor(bot).TurnBudget {
	case RobotPolicyPresent:
		signal = "turn-budget 插件将在下一次模型请求注入收敛软提示"
		if tier == 80 {
			signal = "turn-budget 插件将在下一次模型请求注入预算软提醒"
		}
	case RobotPolicyMissing:
		signal = "turn-budget 插件未装载/已停用,未注入模型(机器人模式降级已明示)"
	default:
		signal = "turn-budget 装载状态未知,无法确认是否已注入模型"
	}
	a.recordInbox(InboxEntry{
		Key:       fmt.Sprintf("budget:%d:%d:%d:%d", s.ID, turn, tier, bot.TurnTokenBudget),
		Kind:      InboxBudget,
		BotID:     a.inboxOwnerBot(s),
		SessionID: s.ID,
		Turn:      turn,
		Title:     title,
		Detail: fmt.Sprintf("已用 %d token（预算 %d,已达 %d%%），%s；任务继续执行未中断；%s",
			total, bot.TurnTokenBudget, pct, signal, a.CostLine(s)),
		At: a.now(),
	})
}

// budgetCostSuffix 给汇报成本行补预算占比(批 E):用户在汇报
// 里直接看到本轮烧了预算多少、是否超软预算,不必去收件箱找。
// 未配预算或本轮无用量返回空。
func (a *App) budgetCostSuffix(s *Session, m *Message) string {
	if s == nil || m == nil || m.Usage == nil {
		return ""
	}
	bot := a.BotByID(s.BotID)
	if bot == nil || bot.TurnTokenBudget <= 0 {
		return ""
	}
	total := m.Usage.InputTokens + m.Usage.OutputTokens
	if total <= 0 {
		return ""
	}
	pct := int64(total) * 100 / int64(bot.TurnTokenBudget)
	suffix := fmt.Sprintf(" · 单轮预算 %d%%（已用 %d / 预算 %d", pct, total, bot.TurnTokenBudget)
	if pct >= 100 {
		suffix += "，已超软预算"
	}
	return suffix + "）"
}
