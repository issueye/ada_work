package app

// 机器人主轮工具面收窄(C)宿主投影:agent-loop 默认面只给
// 派发/计划/问答/只读速查,模型调 declare_short_task 声明
// 短任务即展开本轮全集。展开状态不另存字段——声明调用本身
// 是本轮工具卡片,随消息落盘,投影从卡片派生,重开聊天
// 记录仍能回看哪一轮展开过、理由是什么。

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// DeclareShortTaskTool 是声明展开工具名,与 agent 插件
// policy/robot-tool-face 注册的展开工具同名(宿主只认线形状)。
const DeclareShortTaskTool = "declare_short_task"

// ExpandedDirectOf 报告本轮是否已声明展开直做及声明理由:
// 取最后一次成功的 declare_short_task 调用(重复声明以后到为准)。
// 只认 ToolDone:声明失败(参数校验/非机器人会话直调报错)或还在
// 运行的卡片不算已展开,状态条不能假报「本轮已展开直做」——失败
// 原因在工具卡片本身明示。理由为空也算已展开(宿主不拒绝声明),
// 理由原样返回空串,展示层明示未填,不编造。参数形状容错与
// agent 侧一致:remainingSteps 写成字符串/浮点也尽量读出步数。
func ExpandedDirectOf(m *Message) (reason string, remainingSteps int, ok bool) {
	if m == nil {
		return "", 0, false
	}
	for _, c := range m.Tools {
		if c == nil || !strings.EqualFold(c.Name, DeclareShortTaskTool) {
			continue
		}
		if c.State != ToolDone {
			continue
		}
		ok = true
		reason, remainingSteps = "", 0
		var in map[string]any
		if json.Unmarshal([]byte(c.Args), &in) == nil {
			if v, isStr := in["reason"].(string); isStr {
				reason = strings.TrimSpace(v)
			}
			switch v := in["remainingSteps"].(type) {
			case float64:
				remainingSteps = int(v)
			case string:
				if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
					remainingSteps = n
				}
			}
		}
	}
	return reason, remainingSteps, ok
}

// ExpandedDirectLabel 是展开状态的一行明示(状态条/轮次详情
// 共用同一口径):「本轮已展开直做」+ 理由 + 剩余步数;
// 理由未填明示未填,不省略成看不出展开过。
func ExpandedDirectLabel(m *Message) (string, bool) {
	reason, steps, ok := ExpandedDirectOf(m)
	if !ok {
		return "", false
	}
	label := "本轮已展开直做"
	if reason != "" {
		label += "：" + Clip(reason, 60)
	} else {
		label += "（声明理由未填）"
	}
	if steps > 0 {
		label += fmt.Sprintf(" · 还剩 %d 步", steps)
	}
	return label, true
}
