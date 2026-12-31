package ui

// 子代理卡片解码缓存(卡顿修复批1):details 含完整
// transcript,帧折算每帧对全部历史卡重复 JSON 解码是长
// 历史卡顿主因。按卡指针缓存解码结果,Args/Details/Result
// 原文任一变化即失效重解(原文相等判定:同底层串走指针
// 快路,内容相同的新串走 memcmp,都远便宜于 Unmarshal)。
// 派生量(计划回放/活动/结论)是解码内容的纯函数,一并
// 缓存。缓存条目只读:消费方不得改写其中的切片。

import (
	"strings"
	"sync"

	"ada_chat/internal/app"
)

// subagentCardDecode 是一张卡的解码+派生缓存条目。
type subagentCardDecode struct {
	argsRaw, detailsRaw, resultRaw string
	args                           subagentArgs
	details                        subagentDetails
	hasDetails                     bool
	// planFallback 是 details 无 planSteps 时从 transcript
	// 回放折算的计划(有 planSteps 时为空,不用)。
	planFallback []SubagentPlanStep
	// activity 是运行中活动一行(排队文案恒定,不缓存);
	// conclusion/conclusionFirst 是已结束结论与首句。
	activity        string
	conclusion      string
	conclusionFirst string
	// childKey/statusRaw 是合并身份与归一化状态原文(批2:
	// 徽标/头部轻量计数每帧对全部历史卡拼 key 串与
	// ToLower 是纯浪费,随解码缓存一次算好)。
	childKey  string
	statusRaw string
}

// subagentDecodeCacheCap 是缓存条目上限:超限整表清空
// 重解一轮,防已删会话的卡指针长期占内存(指针键不回收)。
const subagentDecodeCacheCap = 8192

var subagentDecodeCache = struct {
	sync.Mutex
	byCard map[*app.ToolCall]*subagentCardDecode
}{byCard: map[*app.ToolCall]*subagentCardDecode{}}

// decodeSubagentCard 取卡的解码缓存:原文未变直接命中,
// 变了重解并替换条目。
func decodeSubagentCard(call *app.ToolCall) *subagentCardDecode {
	if call == nil {
		return &subagentCardDecode{}
	}
	subagentDecodeCache.Lock()
	if hit, ok := subagentDecodeCache.byCard[call]; ok &&
		hit.argsRaw == call.Args && hit.detailsRaw == call.Details &&
		hit.resultRaw == call.Result {
		subagentDecodeCache.Unlock()
		return hit
	}
	subagentDecodeCache.Unlock()

	dec := &subagentCardDecode{
		argsRaw: call.Args, detailsRaw: call.Details,
		resultRaw: call.Result,
	}
	dec.args = decodeSubagentArgs(call.Args)
	dec.details, dec.hasDetails = decodeSubagentDetails(call.Details)
	sub := dec.details.Subagent
	if len(sub.PlanSteps) == 0 {
		dec.planFallback = planStepsFromTranscript(sub.Transcript)
	}
	if child := firstNonEmpty(sub.ChildSessionID,
		dec.args.ChildSessionID); child != "" {
		dec.childKey = "child:" + child
	}
	dec.statusRaw = strings.ToLower(strings.TrimSpace(sub.Status))
	dec.activity = subagentActivity(SubagentRunning, sub.Transcript)
	dec.conclusion = subagentConclusion(call, dec.details)
	dec.conclusionFirst = firstSentence(dec.conclusion)

	subagentDecodeCache.Lock()
	if len(subagentDecodeCache.byCard) >= subagentDecodeCacheCap {
		clear(subagentDecodeCache.byCard)
	}
	subagentDecodeCache.byCard[call] = dec
	subagentDecodeCache.Unlock()
	return dec
}
