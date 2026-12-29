package plan

import "github.com/issueye/ada_go_v2/plugins/seam/session"

// 本文件是计划事件消费端的共享校验与最新计划读取(下沉批C)。
//
// 背景:「只认 bridge/plan 写入的计划事件」此前在 agent-loop
// render、completion-audit、ada:plan 宿主实现与 subagent-local
// 四处各写一份 Type+Source 判定与倒序扫描,任一处漏验 Source
// 都会让取 id=plan 的外部插件经 ada:session.append 伪造计划
// 进模型上下文/核对/检查器。Source 校验是安全闸,不随尾部
// 注入下沉到 plan 插件自证:插件经 ada:plan.get() 读到的
// 计划由宿主实现用本 helper 折算,插件代码不接触事件流、
// 无从绕过。消费端一律走这里,不再自写判定。

// IsEvent 报告 ev 是否是可信的计划变更事件:Type 与 Source
// 同时对上才算,同名伪造(Source 不是 bridge/plan)不进
// 计划真相。
func IsEvent(ev session.Event) bool {
	return ev.Type == EventUpdated && ev.Source == EventSource
}

// DecodeEvent 校验并解码一条计划事件;来源不对或载荷坏
// 返回 ok=false,不猜计划。
func DecodeEvent(ev session.Event) (Plan, bool) {
	if !IsEvent(ev) {
		return Plan{}, false
	}
	p, err := Decode(ev.Data)
	if err != nil {
		return Plan{}, false
	}
	return p, true
}

// Latest 从会话事件里取最新一份可信计划:倒序扫描,跳过
// 伪造来源与载荷坏的事件继续找更旧的可信计划(与原
// ada:plan 宿主实现、agent-loop render、completion-audit
// 三处读取同口径合一)。没有可信计划返回 ok=false。
func Latest(events []session.Event) (Plan, bool) {
	for i := len(events) - 1; i >= 0; i-- {
		if p, ok := DecodeEvent(events[i]); ok {
			return p, true
		}
	}
	return Plan{}, false
}
