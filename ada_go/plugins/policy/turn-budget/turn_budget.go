// Package turnbudget 是单轮 token 预算软反馈 policy 插件（下沉批B）：
// 原桌面宿主 cost.go 的 80%/100%/200% 分档注入与退避重试迁到 agent
// 层，桌面/移动端网关/直连 RPC 同口径。计量认 agent/usage 本轮累计
// （输入+输出），提示随下一次 llm/request 尾部注入并经
// context/injected（来源「预算」）上报宿主过程行。
//
// 边界（守状态/传输真相与记账聚合留宿主）：
//   - 只软提示，不停轮、不拒绝工具、不改权限/审批；预算配置真相在
//     宿主 Bot.TurnTokenBudget，经 Meta 投影（逐轮）/ env
//     ADA_BOT_TURN_TOKEN_BUDGET（进程级默认）/ preset 配置三路进来，
//     正数 Meta 优先，其次 env，其次 preset；全为 0/未声明即不限，
//     本插件不注入任何文本（headless 默认行为不变）；
//   - 里程碑与收件箱去重仍由宿主落盘（checkTurnBudget 只记里程碑），
//     本插件不写 session、不记账聚合；汇报成本行预算占比仍宿主算；
//   - 子代理会话不适用：预算是宿主一轮的总量口径（子代理用量经
//     工具用量汇入父轮累计），子会话自己再分档会重复催收敛；
//   - 末步跨档（用量事件后本轮直接收尾、无下一次请求）不再注入已
//     结束的轮：里程碑照记，下一轮预算口径段明示上一轮占比。
package turnbudget

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	seamagent "github.com/issueye/ada_go_v2/plugins/seam/agent"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
)

// PolicyName 是插件 id。
const PolicyName = "turn-budget"

// llm/request 优先级见 seam/llm 登记表 PriorityTurnBudget。

// sourceLabel 是上报宿主过程行的来源标签，与原宿主注入行一致。
const sourceLabel = "预算"

// budgetTiers 是分档百分比：80 提醒规划收尾、100 收敛、200 强收敛。
// 每档每轮至多首次注入一次；用量一跳跨多档只报最高档一条。
var budgetTiers = []int{80, 100, 200}

func tierFor(total, budget int) int {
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

// hintText 是分档软提示文案：与原宿主 budgetInjectText 逐字一致。
func hintText(tier, total, budget int) string {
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

// guidanceText 是预算口径段：与原宿主 budgetPreambleFor 逐字一致
// （去掉 preamble 段自带的前导换行），配了预算的每步请求尾部带上
// （原口径段进历史后每步同样可见）；prevTotal 是上一轮用量，达
// 80% 以上时明示占比提醒拆小步。
func guidanceText(budget, prevTotal int) string {
	text := fmt.Sprintf("【单轮预算】本轮 token 预算 %d(输入+输出):宿主在 80%%/100%%/200%% 分档软提醒并注入收敛提示,不停轮、不拒绝工具;请据此规划步数,接近预算先落盘阶段结论与未完成项,不要把预算烧在探索上。", budget)
	if prevTotal > 0 && tierFor(prevTotal, budget) > 0 {
		text += fmt.Sprintf("上一轮已用 %d token(预算 %d%%),本轮请拆小步、先收敛未完成,不要重复烧。",
			prevTotal, int64(prevTotal)*100/int64(budget))
	}
	return text
}

// 注入尝试上限与退避（原宿主 budgetInjectMaxAttempts/Backoff 迁入）：
// llm/request 下游组装失败时该档不算已注入，后续请求按 5s/15s/45s
// 退避重试，封顶 4 次；退避窗口内的请求跳过该档不计数。进程内
// 尾注入本身不会失败，退避只兜下游 waterfall 报错后同轮再组装的
// 路径，不让失败请求把档位误记为已送达。
const maxInjectAttempts = 4

func injectBackoff(attempts int) time.Duration {
	switch attempts {
	case 1:
		return 5 * time.Second
	case 2:
		return 15 * time.Second
	default:
		return 45 * time.Second
	}
}

type config struct {
	// TurnTokenBudget 是 preset 级单轮预算默认：Meta/env 都未
	// 声明正数时用它；0=不限，负数关闭（显式不用预算）。
	TurnTokenBudget int `json:"turnTokenBudget,omitempty"`
	// Inject 是否注入预算口径与分档提示：nil（未配置）默认开启。
	Inject *bool `json:"inject,omitempty"`
}

func (c config) injectEnabled() bool { return c.Inject == nil || *c.Inject }

// envBudget 解析 env 预算：空/0=未声明不限；非法值明示报错让插件
// 装配失败可见，不静默当不限（宿主写入恒为十进制整数）。
func envBudget(raw string) (int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("turn-budget: %s 非法 %q(须为非负整数,0=不限)", control.BotEnvTurnTokenBudget, raw)
	}
	return n, nil
}

// resolveBudget 折算生效预算：Meta 正数 > env 正数 > preset 正数；
// preset 负数是显式关闭，压过 env 默认但不压过 Meta 声明。
func resolveBudget(metaBudget, env, preset int) int {
	if metaBudget > 0 {
		return metaBudget
	}
	if preset < 0 {
		return 0
	}
	if env > 0 {
		return env
	}
	if preset > 0 {
		return preset
	}
	return 0
}

type tierState struct {
	tier      int
	text      string
	attempts  int
	nextRetry time.Time
	injected  bool
	reported  bool
}

type turnState struct {
	budget int
	// tiers 是本轮已跨档位（升序），注入成功后仍随每步请求尾部
	// 带上（原注入进历史后每步可见的等价形态）。
	tiers []*tierState
	// recorded 是已登记的最高档：同档不重复、一跳跨多档只登记
	// 最高档（与宿主里程碑去重同口径）。
	recorded int
	lastSeen time.Time
}

type turnKey struct{ sessionID, turnID string }

const maxTrackedTurns = 1024

type tracker struct {
	conf  config
	env   int
	now   func() time.Time
	mu    sync.Mutex
	turns map[turnKey]*turnState
	order []turnKey
	// prevTotal 是每会话上一轮最终用量（turn-end 记），供下一轮
	// 口径段明示占比；插件重启后首轮无记录则不提上一轮。
	prevTotal map[string]int
	prevOrder []string
	onInject  func(sessionID, turnID, text string)
}

func newTracker(conf config, env int, now func() time.Time) *tracker {
	if now == nil {
		now = time.Now
	}
	return &tracker{conf: conf, env: env, now: now,
		turns: map[turnKey]*turnState{}, prevTotal: map[string]int{}}
}

func (t *tracker) stateLocked(key turnKey, budget int) *turnState {
	st := t.turns[key]
	if st == nil {
		st = &turnState{budget: budget}
		t.turns[key] = st
		t.order = append(t.order, key)
		for len(t.order) > maxTrackedTurns {
			oldest := t.order[0]
			t.order = t.order[1:]
			delete(t.turns, oldest)
		}
	}
	// 预算中途改小/改大（Meta 逐轮声明、env 换进程）：以最新
	// 生效值为准，已登记档位不回滚（与宿主里程碑键带预算值、
	// 改预算按新口径重新提醒的差异：插件内已注入提示已进模型
	// 上下文，重复注入同档只刷屏；新档跨越仍照常登记）。
	st.budget = budget
	st.lastSeen = t.now()
	return st
}

// observeUsage 计量一次用量快照：跨新档登记待注入提示。
func (t *tracker) observeUsage(sessionID, turnID string, budget, total int) {
	if sessionID == "" || budget <= 0 || total <= 0 {
		return
	}
	tier := tierFor(total, budget)
	if tier == 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	st := t.stateLocked(turnKey{sessionID, turnID}, budget)
	if tier <= st.recorded {
		return
	}
	st.recorded = tier
	st.tiers = append(st.tiers, &tierState{tier: tier, text: hintText(tier, total, budget)})
}

// prepareRequest 返回本次请求尾部文本与待上报的首次注入提示：
// 口径段恒带（配了预算时），分档提示带已注入档与退避窗口外可
// 尝试的未注入档。调用方在下游组装成功后调 commitInjected 落
// 注入/上报，失败调 failInjected 记尝试与退避。
func (t *tracker) prepareRequest(sessionID, turnID string, budget int) (string, []*tierState) {
	if sessionID == "" || budget <= 0 {
		return "", nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	st := t.stateLocked(turnKey{sessionID, turnID}, budget)
	parts := []string{guidanceText(budget, t.prevTotal[sessionID])}
	var pending []*tierState
	now := t.now()
	for _, ts := range st.tiers {
		if ts.injected {
			parts = append(parts, ts.text)
			continue
		}
		if ts.attempts >= maxInjectAttempts || now.Before(ts.nextRetry) {
			continue
		}
		parts = append(parts, ts.text)
		pending = append(pending, ts)
	}
	return strings.Join(parts, "\n\n"), pending
}

// commitInjected 标记待注入档已随请求送达并上报宿主展示一次。
func (t *tracker) commitInjected(sessionID, turnID string, pending []*tierState) {
	var fresh []string
	t.mu.Lock()
	for _, ts := range pending {
		ts.injected = true
		if !ts.reported {
			ts.reported = true
			fresh = append(fresh, ts.text)
		}
	}
	t.mu.Unlock()
	if t.onInject != nil {
		for _, text := range fresh {
			t.onInject(sessionID, turnID, text)
		}
	}
}

// failInjected 记一次注入尝试失败并退避（封顶后不再重试该档）。
func (t *tracker) failInjected(pending []*tierState) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, ts := range pending {
		if ts.injected {
			continue
		}
		ts.attempts++
		ts.nextRetry = t.now().Add(injectBackoff(ts.attempts))
	}
}

// forgetTurn 清本轮状态并记上一轮用量（turn-end）。
func (t *tracker) forgetTurn(sessionID, turnID string, total int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.turns, turnKey{sessionID, turnID})
	for i, k := range t.order {
		if k.sessionID == sessionID && k.turnID == turnID {
			t.order = append(t.order[:i], t.order[i+1:]...)
			break
		}
	}
	if sessionID != "" && total > 0 {
		if _, ok := t.prevTotal[sessionID]; !ok {
			t.prevOrder = append(t.prevOrder, sessionID)
			for len(t.prevOrder) > maxTrackedTurns {
				delete(t.prevTotal, t.prevOrder[0])
				t.prevOrder = t.prevOrder[1:]
			}
		}
		t.prevTotal[sessionID] = total
	}
}

// budgetOf 从会话 Meta 折算生效预算；子代理会话返回 0 不适用。
// 会话未知（直连 emit/测试）时按 env/preset 默认。
func (t *tracker) budgetOf(ctx context.Context, sessionID string) int {
	metaBudget := 0
	if sess, ok := session.FromContext(ctx); ok && sess != nil && sess.ID() == sessionID {
		meta := sess.Meta()
		if meta.Agent != "" || meta.Parent != "" || meta.Depth > 0 {
			return 0
		}
		metaBudget = meta.TurnTokenBudget
	}
	return resolveBudget(metaBudget, t.env, t.conf.TurnTokenBudget)
}

// Plugin 返回 turn-budget 插件：agent/usage 计量分档、llm/request
// 尾注入，不停轮、不拒绝工具；无必需服务依赖。
func Plugin() contract.Plugin {
	return contract.Func(PolicyName, func(ctx contract.Context, cfg contract.Config) (contract.Dispose, error) {
		var raw config
		if err := cfg.Decode(&raw); err != nil {
			return nil, contract.Fail(contract.CodeInvalid, "turn-budget: 解析配置失败: %v", err)
		}
		if !raw.injectEnabled() {
			return nil, nil
		}
		env, err := envBudget(os.Getenv(control.BotEnvTurnTokenBudget))
		if err != nil {
			return nil, contract.Fail(contract.CodeInvalid, "%v", err)
		}
		tr := newTracker(raw, env, nil)
		tr.onInject = func(sessionID, turnID, text string) {
			data, merr := json.Marshal(control.ContextInjected{Source: sourceLabel, Text: text})
			if merr != nil {
				return
			}
			// 上报只影响宿主过程行，脱离回合取消上下文防展示事件被丢。
			ctx.EmitContext(context.Background(), control.EventUpdate, control.Update{
				SessionID: sessionID, TurnID: turnID, Kind: control.UpdateContext, Data: data,
			})
		}
		ctx.On(seamagent.EventUsage, func(callCtx context.Context, _ contract.Context, args []any) (any, error) {
			if len(args) == 0 {
				return nil, nil
			}
			ev, ok := args[0].(seamagent.UsageEvent)
			if !ok {
				return nil, nil
			}
			budget := tr.budgetOf(callCtx, ev.SessionID)
			tr.observeUsage(ev.SessionID, ev.TurnID, budget,
				ev.Usage.InputTokens+ev.Usage.OutputTokens)
			return nil, nil
		})
		ctx.On(seamagent.EventTurnEnd, func(_ context.Context, _ contract.Context, args []any) (any, error) {
			if len(args) > 0 {
				if ev, ok := args[0].(seamagent.TurnEndEvent); ok {
					tr.forgetTurn(ev.SessionID, ev.TurnID,
						ev.Usage.InputTokens+ev.Usage.OutputTokens)
				}
			}
			return nil, nil
		})
		ctx.OnWaterfall(llm.EventRequest, func(reqCtx context.Context, _ contract.Context, input any, next contract.Next) (any, error) {
			req, ok := input.(*llm.Request)
			if !ok || req == nil || req.SessionID == "" {
				return next(input)
			}
			budget := tr.budgetOf(reqCtx, req.SessionID)
			text, pending := tr.prepareRequest(req.SessionID, req.TurnID, budget)
			// post-next 追加：下游召回等按用户原话处理完再挂预算段。
			out, err := next(input)
			if err != nil {
				tr.failInjected(pending)
				return out, err
			}
			if strings.TrimSpace(text) == "" {
				return out, nil
			}
			target := req
			if got, ok := out.(*llm.Request); ok && got != nil {
				target = got
			}
			target.Messages = append(target.Messages, llm.Message{
				Role:    llm.RoleUser,
				Content: []llm.Block{{Kind: llm.BlockText, Text: text}},
			})
			tr.commitInjected(req.SessionID, req.TurnID, pending)
			return out, nil
		}, contract.WithPriority(llm.PriorityTurnBudget))
		return nil, nil
	})
}
