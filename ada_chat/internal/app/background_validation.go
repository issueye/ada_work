package app

// 派发修复批5:后台验证闭环;主轮阻塞审计补:机器人主轮
// 启动后台验证后注入释放指令,不在主轮 background_wait
// 等长验证(工具侧单次封顶 20 秒),先汇报结论+验证未
// 完成结束本轮,完成经下一轮上下文/收件箱补报。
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

// noteBackgroundValidationRelease 在机器人主轮启动后台
// 验证(background_run 验证类命令已拿到 job id)时注入
// 释放指令,每卡一次(复用 dispatchFailNoted 去重表,
// 键带 bg-validation 前缀不与派发失败撞)。非机器人主轮/
// 非验证命令/注入失败都不动作:工具结果文案同口径兜底。
func (a *App) noteBackgroundValidationRelease(s *Session, m *Message, call *ToolCall) {
	if a == nil || call == nil || !robotMainTurn(s, m) || !m.Streaming ||
		call.State != ToolDone {
		return
	}
	probe := &ToolCall{Name: "run_shell", Args: call.Args, State: call.State}
	if _, ok := classifyValidation(probe); !ok {
		return
	}
	jobID := backgroundJobIDRe.FindString(call.Result)
	if jobID == "" {
		return
	}
	if a.dispatchFailNoted == nil {
		a.dispatchFailNoted = map[string]bool{}
	}
	key := "bg-validation:" + subagentPlanKey(s.ID, m.ID, call.ID)
	if a.dispatchFailNoted[key] {
		return
	}
	a.dispatchFailNoted[key] = true
	text := "【验证已后台·释放主轮】后台验证 " + jobID +
		" 已启动。不要用 background_wait 在主轮等它:先汇报结论并明示验证未完成," +
		"结束本轮释放会话;完成结果会自动回送下一轮上下文,届时 plan_update 回写 evidence 并补报。"
	_ = a.InsertContextForTurn(s.ID, m.ID, text, "验证后台", "bg-validation:"+call.ID)
}
