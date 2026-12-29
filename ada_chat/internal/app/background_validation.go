package app

// 派发修复批5:后台验证闭环。启动后台验证后的轮内释放
// 指令已下沉 agent 层 robot-dispatch(下沉批A2,tools/result
// 触发);宿主保留跨轮兜底:本轮未回判定(汇报标未完成)与
// 完成收件箱补报。
//
// 验证命令丢 background_run 后结果未回就出汇报,契约核对
// 只剩 plan 自报、验证条目标「进行中」收尾——完成没有回写
// plan/契约的闭环。这里宿主侧判定本轮未回的后台验证:
// background_run 启动了验证类命令,且本轮没有 background_wait/
// status 拿到该 job 的终态结果。汇报据此标未完成+风险,
// 不以「进行中」冒充收尾;结果回送后下一轮模型须 plan_update
// 回写 evidence(纪律与注入文案同口径)。

import (
	"regexp"
	"strings"
)

var backgroundJobIDRe = regexp.MustCompile(`job-[A-Za-z0-9_-]+`)

// pendingBackgroundValidations 返回本轮已启动未回的后台
// 验证清单(人话行)。非验证命令的后台任务不进此清单。
func pendingBackgroundValidations(m *Message) []string {
	if m == nil {
		return nil
	}
	// 已拿到终态的 job:wait/status 结果不含「仍在运行」。
	done := map[string]bool{}
	for _, c := range m.Tools {
		if c == nil {
			continue
		}
		switch strings.ToLower(c.Name) {
		case "background_wait", "background_status":
			if strings.Contains(c.Result, "仍在运行") {
				continue
			}
			for _, id := range backgroundJobIDRe.FindAllString(c.Args+" "+c.Result, -1) {
				done[id] = true
			}
		}
	}
	var out []string
	for _, c := range m.Tools {
		if c == nil || strings.ToLower(c.Name) != "background_run" ||
			c.State == ToolFailed {
			continue
		}
		// 验证判定复用 shell 结构化识别:借 run_shell 形态分类。
		probe := &ToolCall{Name: "run_shell", Args: c.Args, State: c.State}
		if _, ok := classifyValidation(probe); !ok {
			continue
		}
		id := backgroundJobIDRe.FindString(c.Result)
		if id != "" && done[id] {
			continue
		}
		label := Clip(shellCommandText(c), 80)
		if id != "" {
			label = id + " " + label
		}
		out = append(out, label)
	}
	return out
}
