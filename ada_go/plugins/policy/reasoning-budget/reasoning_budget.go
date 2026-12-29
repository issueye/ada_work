// Package reasoningbudget 是思考软预算 policy 插件:本轮思考 token
// 累计超预算后,后续步逐级降思考档位并明示,全程不停轮、不拒绝
// 任何工具调用。原属 watch-policy;监听功能移除后单独保留本机制。
//
// 为什么是软预算不是硬上限:思考档位是发给上游的 reasoning_effort
// 标签,不是 token 上限参数。能做的是计量后降档:每多烧一个预算
// 降一档,下限 low。单步思考仍可能一次烧穿多个预算,降档只作用
// 于后续步,所以文案必须明示这是软预算。
//
// 计量口径:供应商报的 reasoning_tokens(⊆ 输出 token),经
// agent/usage 事件的本轮累计值进来。不报的供应商改用本轮
// outputTokens 估算触发降档——定位轮输出绝大部分是思考,output
// 是思考的上界;文案明示估算,不冒充精确计量。
package reasoningbudget

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	seamagent "github.com/issueye/ada_go_v2/plugins/seam/agent"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
)

// PolicyName 是插件 id。
const PolicyName = "reasoning-budget"

const defaultReasoningBudgetTokens = 60000

var effortLadder = []string{"minimal", "low", "medium", "high", "xhigh", "max"}

const effortFloorIndex = 1

type config struct {
	// ReasoningBudgetTokens 是单轮思考 token 软预算:累计超预算后
	// 后续步逐级降思考档位并明示;0 用默认 60000,负数关闭。
	ReasoningBudgetTokens int `json:"reasoningBudgetTokens,omitempty"`
	// ReasoningEffort 是当前配置的思考档位,由宿主 cli 按
	// ADA_LLM_THINKING 注入,降档阶梯以它为起点;空/自定义标签
	// 不在已知阶梯内时只明示不自动降档。
	ReasoningEffort string `json:"reasoningEffort,omitempty"`
}

func (c config) normalize() config {
	if c.ReasoningBudgetTokens == 0 {
		c.ReasoningBudgetTokens = defaultReasoningBudgetTokens
	}
	c.ReasoningEffort = strings.ToLower(strings.TrimSpace(c.ReasoningEffort))
	return c
}

// Alert 是一次超预算明示(注入模型,不上报宿主、不停轮)。
type Alert struct {
	SessionID string
	Reasons   []string
	Level     string
	Text      string
}

type sessionState struct {
	turnID           string
	reasoningTokens  int
	outputTokens     int
	downgradeNotches int
}

type tracker struct {
	conf     config
	mu       sync.Mutex
	sessions map[string]*sessionState
}

func newTracker(conf config) *tracker {
	return &tracker{conf: conf.normalize(), sessions: map[string]*sessionState{}}
}

func (t *tracker) state(sessionID, turnID string) *sessionState {
	st := t.sessions[sessionID]
	if st == nil {
		st = &sessionState{turnID: turnID}
		t.sessions[sessionID] = st
		return st
	}
	if turnID != "" && st.turnID != "" && turnID != st.turnID {
		st.reasoningTokens = 0
		st.outputTokens = 0
		st.downgradeNotches = 0
	}
	if turnID != "" {
		st.turnID = turnID
	}
	return st
}

// noteUsage 记录本轮累计用量(UsageEvent 是累计值,取大不取增量)。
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
// (空 = 不覆盖)与首次跨档时要明示的 alert。同一档数只明示一次。
func (t *tracker) reasoningDowngrade(sessionID, turnID string) (string, *Alert) {
	budget := t.conf.ReasoningBudgetTokens
	if budget <= 0 || sessionID == "" {
		return "", nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	st := t.state(sessionID, turnID)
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
			Reasons:   []string{"reasoning-budget"},
			Level:     "warning",
			Text:      reasoningBudgetText(effective, st.outputTokens, budget, t.conf.ReasoningEffort, target, downgraded, estimated),
		}
	}
	return target, alert
}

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

func reasoningBudgetText(reasoning, output, budget int, current, target string, downgraded, estimated bool) string {
	share := ""
	if output > 0 && !estimated {
		share = fmt.Sprintf("(占本轮输出 %d%%)", reasoning*100/output)
	}
	head := fmt.Sprintf("【思考预算】本轮思考已烧 %d token%s,超过思考软预算 %d。", reasoning, share, budget)
	if estimated {
		head = fmt.Sprintf("【思考预算】本轮输出已烧 %d token(上游不报 reasoning_tokens,按输出估算思考),超过思考软预算 %d。", reasoning, budget)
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

// Plugin 返回 reasoning-budget 插件:只观察用量、改写后续请求的
// 思考档位覆盖,不注册任何工具 Guard,不拒绝调用、不停轮。
func Plugin() contract.Plugin {
	return contract.Func(PolicyName, func(ctx contract.Context, cfg contract.Config) (contract.Dispose, error) {
		var conf config
		if err := cfg.Decode(&conf); err != nil {
			return nil, contract.Fail(contract.CodeInvalid, "reasoning-budget: 解析配置失败: %v", err)
		}
		tr := newTracker(conf)
		ctx.On(seamagent.EventUsage, func(_ context.Context, _ contract.Context, args []any) (any, error) {
			if len(args) > 0 {
				if ev, ok := args[0].(seamagent.UsageEvent); ok {
					tr.noteUsage(ev.SessionID, ev.TurnID, ev.Usage)
				}
			}
			return nil, nil
		})
		ctx.OnWaterfall(llm.EventRequest, func(_ context.Context, _ contract.Context, input any, next contract.Next) (any, error) {
			if req, ok := input.(*llm.Request); ok && req != nil {
				if target, alert := tr.reasoningDowngrade(req.SessionID, req.TurnID); target != "" || alert != nil {
					if target != "" {
						req.ReasoningEffort = target
					}
					if alert != nil {
						// user 角色尾部注入:system 尾部段会被网关合并提起头部,
						// 告警文本带每步变化的 token 数,一提起就废整段缓存。
						req.Messages = append(req.Messages, llm.Message{
							Role:    llm.RoleUser,
							Content: []llm.Block{{Kind: llm.BlockText, Text: alert.Text}},
						})
					}
				}
			}
			return next(input)
		}, contract.WithPriority(llm.PriorityReasoningBudget))
		return nil, nil
	})
}
