package app

import (
	"fmt"
	"strconv"
	"strings"
	"time"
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
// 未配不估费用,不编造金额。子会话抽屉用量段与轮次成本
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

// budgetTiers 是单轮 token 预算软反馈分档(批 E,抄思考软预算
// 先例):80% 提醒规划收尾、100% 注入收敛、200% 强收敛。每档
// 每轮至多提醒一次;用量一跳跨多档只报最高档一条,不刷屏。
// 全程软提示:不硬停轮、不拒绝工具,模型有信号、用户可见
// (收件箱里程碑 + 过程里一条折叠的「上下文注入 · 预算」行)。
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

// budgetInjectText 是注入模型的分档软提示文案:带实际用量与
// 百分比,明示软提示不停轮,档位越高收敛要求越强。
func budgetInjectText(tier, total, budget int) string {
	pct := int64(total) * 100 / int64(budget)
	head := fmt.Sprintf("【预算%d%%】本轮已用 %d token,单轮预算 %d,已达 %d%%。", tier, total, budget, pct)
	switch tier {
	case 80:
		return head + "这是软提醒,不停轮:规划收尾路径,优先完成当前关键步与必要验证,少开新线;预计会超预算时先落盘阶段结论与未完成项。"
	case 200:
		return head + "这是强收敛软提示,仍不停轮、不拒绝工具:只做收尾——落盘已有结论与证据、plan_update 同步进度、明示未完成与阻塞后结束本轮汇报;除收尾必需外不要再派子任务或开新工具线。"
	default:
		return head + "这是收敛软提示,不停轮、不拒绝工具:立即收敛——停止探索与新开线,基于已有信息完成当前步、跑必要验证、同步 plan,给出阶段结论;未完成项明示留待下一轮,不要继续扩大范围。"
	}
}

// budgetInjectMaxAttempts 是同一档注入尝试上限:通道瞬时
// 不可用(进程重连等)时后续用量更新重试,不永久放弃该档;
// 通道真死了也不随每步用量更新无限撞注入。
const budgetInjectMaxAttempts = 4

// budgetInjectAttempt 是一档注入的重试状态(批3):尝试次数 +
// 下次可重试时刻。退避防频繁用量更新在通道恢复前烧完封顶
// 次数——失败后 5s/15s/45s 再试,窗口内的用量更新直接跳过
// 不计数。
type budgetInjectAttempt struct {
	attempts  int
	nextRetry time.Time
}

// budgetInjectBackoff 是第 attempts 次失败后的退避时长。
func budgetInjectBackoff(attempts int) time.Duration {
	switch attempts {
	case 1:
		return 5 * time.Second
	case 2:
		return 15 * time.Second
	default:
		return 45 * time.Second
	}
}

// budgetHintInjected 报告该档是否已注入(过程行标记,重启后
// 仍在)。
func budgetHintInjected(s *Session, turn, tier, budget int) bool {
	marker := fmt.Sprintf("【预算%d%%】", tier)
	// 带尾随逗号锚定数值边界:旧行「单轮预算 1000,」含子串
	// 「单轮预算 100」,预算改小后会被误认已注入(批5)。
	budgetMark := fmt.Sprintf("单轮预算 %d,", budget)
	for _, msg := range s.Messages {
		if msg == nil || msg.ID != turn {
			continue
		}
		for _, part := range msg.Parts {
			if part.Kind == PartContext && part.Text == "预算" &&
				strings.Contains(part.Detail, marker) &&
				strings.Contains(part.Detail, budgetMark) {
				return true
			}
		}
	}
	return false
}

// injectBudgetHint 把分档提示经带轮次的上下文注入通道送进
// 正在生成的本轮(下一步模型组装时看到),过程里留一条折叠
// 注入行用户可见。已注入认过程行标记不重复;注入失败记
// 尝试次数并退避(批3:5s/15s/45s,封顶
// budgetInjectMaxAttempts),退避窗口内的用量更新跳过不
// 计数,后续还会重试,不永久放弃该档。幂等键按会话:轮:档:
// 预算确定性生成——注入结果歧义(已写入但响应丢失)时重试
// 同 key 由 agent 侧去重,不重复注入最多四份。本轮不在
// 生成中/已不是最新轮(迟到用量)不注入,更不串到下一轮,
// 返回 false 由调用方在里程碑里明示,下一轮 preamble 会带
// 预算口径。
func (a *App) injectBudgetHint(s *Session, turn, tier, total, budget int) bool {
	if budgetHintInjected(s, turn, tier, budget) {
		return true
	}
	key := fmt.Sprintf("%d:%d:%d:%d", s.ID, turn, tier, budget)
	if a.budgetInjectAttempts == nil {
		a.budgetInjectAttempts = map[string]*budgetInjectAttempt{}
	}
	att := a.budgetInjectAttempts[key]
	if att == nil {
		att = &budgetInjectAttempt{}
		a.budgetInjectAttempts[key] = att
	}
	if att.attempts >= budgetInjectMaxAttempts {
		return false
	}
	if a.now().Before(att.nextRetry) {
		return false
	}
	att.attempts++
	if err := a.InsertContextForTurn(s.ID, turn,
		budgetInjectText(tier, total, budget), "预算",
		"budget:"+key); err != nil {
		att.nextRetry = a.now().Add(budgetInjectBackoff(att.attempts))
		return false
	}
	return true
}

// checkTurnBudget 在用量更新时检查机器人单轮 token 预算分档:
// 跨新档时向模型注入软提示(见 injectBudgetHint)并记一条
// 「成本」里程碑进收件箱合并汇报;一跳跨多档只报最高档。
// 已记录档位若当时注入失败,后续用量更新重试注入(里程碑
// 不重复记,重试成功后把里程碑的「未注入」改成已注入,不留
// 过期口径)。不硬停轮、不拒绝工具。预算 0=不限。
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
	if tier == 0 {
		return
	}
	if tier <= a.recordedBudgetTier(s.ID, turn, bot.TurnTokenBudget) {
		// 该档已记里程碑:只补注入失败的重试。旧版无档键按
		// 100% 认时没有对应档位条目可改,注入成功也不重复记。
		recorded := a.recordedBudgetTier(s.ID, turn, bot.TurnTokenBudget)
		if recorded == tier && !budgetHintInjected(s, turn, tier, bot.TurnTokenBudget) &&
			a.injectBudgetHint(s, turn, tier, total, bot.TurnTokenBudget) {
			key := fmt.Sprintf("budget:%d:%d:%d:%d", s.ID, turn, tier, bot.TurnTokenBudget)
			for _, e := range a.Inbox {
				if e != nil && e.Key == key &&
					strings.Contains(e.Detail, "未注入模型") {
					e.Detail = strings.Replace(e.Detail,
						"本轮不在生成中或注入通道不可用,未注入模型,下一轮 preamble 明示预算",
						"注入通道恢复后已向模型补注入收敛软提示", 1)
					a.persist()
				}
			}
		}
		return
	}
	injected := a.injectBudgetHint(s, turn, tier, total, bot.TurnTokenBudget)
	pct := int64(total) * 100 / int64(bot.TurnTokenBudget)
	title := fmt.Sprintf("本轮用量已达预算 %d%%", tier)
	if tier == 100 {
		title = "本轮用量超预算阈值"
	}
	signal := "已向模型注入收敛软提示"
	if tier == 80 {
		signal = "已向模型注入预算软提醒"
	}
	if !injected {
		signal = "本轮不在生成中或注入通道不可用,未注入模型,下一轮 preamble 明示预算"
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

// budgetPreambleFor 拼单轮预算 preamble 段(批 E):配了预算才
// 注入,模型开轮就知道预算与分档软反馈口径,据此规划步数;
// 上一轮用量达 80% 以上时明示实际占比,提醒拆小步/先收敛。
// 未配预算返回空,不占上下文。两种模式都注入(预算不分模式)。
func budgetPreambleFor(c *TurnContext) string {
	if c == nil || c.Bot == nil || c.Bot.TurnTokenBudget <= 0 {
		return ""
	}
	budget := c.Bot.TurnTokenBudget
	text := fmt.Sprintf("\n【单轮预算】本轮 token 预算 %d(输入+输出):宿主在 80%%/100%%/200%% 分档软提醒并注入收敛提示,不停轮、不拒绝工具;请据此规划步数,接近预算先落盘阶段结论与未完成项,不要把预算烧在探索上。", budget)
	if c.Session != nil {
		for i := len(c.Session.Messages) - 1; i >= 0; i-- {
			m := c.Session.Messages[i]
			if m == nil || m.Role != RoleAssistant || m == c.Message || m.Usage == nil {
				continue
			}
			total := m.Usage.InputTokens + m.Usage.OutputTokens
			if tier := budgetTierFor(total, budget); tier > 0 {
				text += fmt.Sprintf("上一轮已用 %d token(预算 %d%%),本轮请拆小步、先收敛未完成,不要重复烧。", total, int64(total)*100/int64(budget))
			}
			break
		}
	}
	return text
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
