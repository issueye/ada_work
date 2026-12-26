package watchpolicy

// reasoning_budget.go 是批 S 思考软预算:本轮思考 token 累计超预算
// 后,后续步逐级降思考档位并明示,全程不停轮。
//
// 为什么是软预算不是硬上限:思考档位是发给上游的 reasoning_effort
// 标签,不是 token 上限参数——上游没有「思考最多 N token」的通用
// 旋钮(max_tokens 截的是正文+思考总输出,截断会丢工具调用)。
// 能做的是计量后降档:每多烧一个预算降一档,下限 low。单步思考
// 仍可能一次烧穿多个预算(48 分钟那轮就是),降档只作用于后续步,
// 所以文案必须明示这是软预算,并建议下一轮调低档位/拆任务。
//
// 计量口径:供应商报的 reasoning_tokens(⊆ 输出 token),经
// agent/usage 事件的本轮累计值进来。批 X:不报的供应商(deepseek
// 经网关实测不报)改用本轮 outputTokens 估算触发降档——定位轮
// 输出绝大部分是思考,output 是思考的上界;文案明示估算,不冒充
// 精确计量。没有估算时思考 max 全程烧 327K output 无人拦。

import (
	"fmt"

	"github.com/issueye/ada_go_v2/plugins/seam/llm"
)

// defaultReasoningBudgetTokens 是单轮思考软预算默认值。定位/探索类
// 任务一轮思考几万 token 已足够;6 万后开始降档,给正常深思考留
// 余量,又不让 max 档位一轮烧到几十万。
const defaultReasoningBudgetTokens = 60000

// effortLadder 是已知思考档位阶梯(低→高)。自定义标签不在阶梯内:
// 猜它的位置可能反而升档,或发一个端点不认的值被拒,只明示。
var effortLadder = []string{"minimal", "low", "medium", "high", "xhigh", "max"}

// effortFloorIndex 是降档下限在阶梯里的位置(low):再低思考质量
// 掉得太狠,且 minimal 不是所有端点都认。
const effortFloorIndex = 1

// noteUsage 记录本轮累计用量(UsageEvent 是累计值,取大不取增量,
// 重复/乱序事件不会把计数弄小)。
func (t *tracker) noteUsage(sessionID, turnID string, usage llm.Usage) {
	if sessionID == "" || t.conf.ReasoningBudgetTokens < 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	st := t.state(sessionID, turnID)
	if usage.ReasoningTokens > st.reasoningTokens {
		st.reasoningTokens = usage.ReasoningTokens
	}
	if usage.OutputTokens > st.outputTokens {
		st.outputTokens = usage.OutputTokens
	}
}

// reasoningDowngrade 在下一次请求前判定:返回这一步应发的档位覆盖
// (空 = 不覆盖,用配置档位)与首次跨档时要明示的 alert。
// 同一档数只明示一次;再烧穿一个预算升一档并再明示。
func (t *tracker) reasoningDowngrade(sessionID, turnID string) (string, *Alert) {
	budget := t.conf.ReasoningBudgetTokens
	if budget <= 0 || sessionID == "" {
		return "", nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	st := t.state(sessionID, turnID)
	// 批 X 估算计量:报了 reasoning 用真值;没报用 output 上界估算。
	effective, estimated := st.reasoningTokens, false
	if effective == 0 && st.outputTokens > 0 {
		effective, estimated = st.outputTokens, true
	}
	notches := effective / budget
	if notches == 0 {
		return "", nil
	}
	target, downgraded := downgradeTarget(t.conf.ReasoningEffort, notches)
	var alert *Alert
	if notches > st.downgradeNotches {
		st.downgradeNotches = notches
		alert = &Alert{
			SessionID: sessionID,
			Reasons:   []string{ReasonReasoningBudget},
			Level:     "warning",
			Text:      reasoningBudgetText(effective, st.outputTokens, budget, t.conf.ReasoningEffort, target, downgraded, estimated),
		}
	}
	return target, alert
}

// downgradeTarget 按已知阶梯降 notches 档(下限 low)。返回目标档位
// 与是否真的降了:当前档位未知/自定义/已在下限时不覆盖。
func downgradeTarget(current string, notches int) (string, bool) {
	idx := -1
	for i, name := range effortLadder {
		if name == current {
			idx = i
			break
		}
	}
	if idx < 0 || notches <= 0 {
		return "", false
	}
	next := idx - notches
	if next < effortFloorIndex {
		next = effortFloorIndex
	}
	if next >= idx {
		return "", false
	}
	return effortLadder[next], true
}

// reasoningBudgetText 是超限明示文案:注入模型 + 上报宿主同一份,
// 用户在监听事件里看到的就是模型收到的。明说软预算边界与下一步。
func reasoningBudgetText(reasoning, output, budget int, current, target string, downgraded, estimated bool) string {
	share := ""
	if output > 0 && !estimated {
		share = fmt.Sprintf("(占本轮输出 %d%%)", reasoning*100/output)
	}
	head := fmt.Sprintf("【监听提醒】本轮思考已烧 %d token%s,超过思考软预算 %d。", reasoning, share, budget)
	if estimated {
		head = fmt.Sprintf("【监听提醒】本轮输出已烧 %d token(上游不报 reasoning_tokens,按输出估算思考),超过思考软预算 %d。", reasoning, budget)
	}
	switch {
	case downgraded:
		return head + fmt.Sprintf("后续步思考档位已由 %s 降为 %s(每多烧一个预算再降一档,下限 low),任务不停轮;这是软预算不是硬上限,单步思考仍可能超支。收敛做法:基于已有信息落盘/派 subagent/明示阻塞,不要继续长思考;下一轮建议把思考等级调低或拆小任务。", current, target)
	case current == "":
		return head + "当前思考档位未知(未注入),无法自动降档;任务不停轮。收敛做法:基于已有信息落盘/派 subagent/明示阻塞;下一轮建议调低思考等级或拆小任务。"
	default:
		return head + fmt.Sprintf("当前思考档位 %s 不在已知阶梯内或已在下限,无法自动降档;任务不停轮。收敛做法:基于已有信息落盘/派 subagent/明示阻塞;下一轮建议调低思考等级或拆小任务。", current)
	}
}
