package app

import (
	"encoding/json"
	"strings"
)

// robotAckFallback 是机器人模式先回复的宿主兜底:AI 首段文本到达前
// 先给确认+打算一句,模型直奔工具未产出文本时也留它,不空白等待。
// 不复述用户原话——那是模板腔;确认收到+先做什么+何时汇报即可。
func robotAckFallback(s *Session, text string) string {
	step := ""
	if s != nil && s.Todo != nil {
		for _, st := range s.Todo.Steps {
			if st.Status == "in_progress" || st.Status == "pending" {
				step = Clip(st.Content, 60)
				break
			}
		}
	}
	if step != "" {
		return "收到，这个我来办。先" + step + "，摸清情况后在后台推进，做完向你汇报。"
	}
	return "收到，这个我来办。我先定个计划分头推进，预计几分钟内能给你阶段结果，做完正式汇报。"
}

// robotPreamble 是机器人模式拼进模型上下文的要求:先简单回复再执行、
// 最后汇报。过程照常执行,监听/硬闸/收尾保底不受影响。
const robotPreamble = "【机器人模式】像同事接活一样:先用一两句话简单回复用户——用自己的话确认理解(不要复述原话)、" +
	"说清打算怎么做(先什么后什么)、给个粗略预计(大概多久或先摸清再报,没把握不要承诺具体时长)," +
	"这段先回复必须是任何工具调用之前的纯文本;然后开始任务后台执行,过程用户默认不看;" +
	"最后汇报:最终正文按四段组织:结论 / 改动 / 验证 / 未完成(没有内容的段直接省略,不要写「无」或「无记录」)," +
	"结论用自己的话组织,不要贴错误码、堆栈或中止原文;不要把过程流水账写进汇报。" +
	"子任务失败时先用已收集的内容汇报,未完成项明示,不要整轮放弃。需要用户拍板时照常 ask_user,不要自行猜测。"

var writeToolNames = map[string]bool{
	"edit_file": true, "write_file": true, "create_file": true,
	"apply_patch": true, "delete_file": true, "move_file": true,
}

// captureRobotAck 把机器人模式下 AI 在首个工具调用前产出的首段文本
// 收为先回复,替换宿主模板兜底。工具已开始后的文本不再改 Ack。
func captureRobotAck(m *Message) {
	if m == nil || NormalizeExecMode(m.ExecMode) != ExecModeRobot || len(m.Tools) > 0 {
		return
	}
	text := strings.TrimSpace(m.Text)
	if i := strings.Index(text, "\n\n"); i > 0 {
		text = strings.TrimSpace(text[:i])
	}
	if text == "" {
		return
	}
	m.Ack = Clip(text, 300)
	m.AckFallback = false
}

func isValidationTool(c *ToolCall) bool {
	if c == nil {
		return false
	}
	name := strings.ToLower(c.Name)
	if strings.Contains(name, "test") || strings.Contains(name, "vet") ||
		strings.Contains(name, "check") || strings.Contains(name, "lint") {
		return true
	}
	if name == "run_shell" || name == "shell" || name == "exec" {
		args := strings.ToLower(c.Args + " " + c.Details)
		for _, kw := range []string{"go test", "go vet", "go build", "npm test", "pytest", "cargo test", "tsc", "ada check"} {
			if strings.Contains(args, kw) {
				return true
			}
		}
	}
	return false
}

// buildExecReport 在回合收尾时拼结构化报告。结论取最终正文首段;
// 改动取写入类工具;验证取验证类工具与 plan 证据;未完成取 plan
// 未完成步与失败原因。全部来自已有记录,不额外调模型。
func buildExecReport(s *Session, m *Message, failReason string) *ExecReport {
	if m == nil {
		return nil
	}
	r := &ExecReport{}
	text := strings.TrimSpace(m.Text)
	// 先回复不重复进汇报结论:正文以 AI 先回复开头时剥掉那一段。
	if ack := strings.TrimSpace(m.Ack); ack != "" && !m.AckFallback && strings.HasPrefix(text, ack) {
		text = strings.TrimSpace(strings.TrimPrefix(text, ack))
	}
	if text != "" {
		first := text
		if i := strings.Index(first, "\n\n"); i > 0 {
			first = first[:i]
		}
		r.Conclusion = Clip(first, 600)
	}
	seen := map[string]bool{}
	add := func(dst *[]string, v string) {
		v = Clip(v, 240)
		if v == "" || seen[v] {
			return
		}
		seen[v] = true
		*dst = append(*dst, v)
	}
	// 子任务已收集的结论:子代理失败/到限回的阶段结论也算已收集,
	// 汇报保底靠它——子任务全失败也不能零回答。
	var gathered []string
	for _, c := range m.Tools {
		if c == nil {
			continue
		}
		if strings.ToLower(c.Name) == "subagent" {
			if res := cleanGathered(c.Result); res != "" {
				gathered = append(gathered, res)
			}
			if c.State == ToolFailed {
				add(&r.Unfinished, "子任务未完成："+subagentLabel(c))
			}
		}
		if writeToolNames[strings.ToLower(c.Name)] && c.State == ToolDone {
			label := c.Name
			if args := Clip(c.Args, 120); args != "" {
				label += " " + args
			}
			add(&r.Changes, label)
		}
		if isValidationTool(c) {
			state := "通过"
			if c.State == ToolFailed {
				state = "失败"
			}
			label := c.Name + " " + Clip(c.Args, 100) + "（" + state + "）"
			add(&r.Validation, label)
		}
	}
	if s != nil && s.Todo != nil {
		for _, step := range s.Todo.Steps {
			if step.Status == "completed" && strings.TrimSpace(step.Evidence) != "" {
				add(&r.Validation, step.Content+"："+step.Evidence)
			}
			if step.Status != "completed" {
				label := step.Content
				if step.Status == "blocked" {
					label += "（阻塞）"
				}
				add(&r.Unfinished, label)
			}
		}
	}
	if strings.TrimSpace(failReason) != "" {
		// 未完成段只写人话原因,错误原文留在过程回看里,不进汇报。
		add(&r.Unfinished, humanFailReason(failReason))
		// 失败轮正文常是「机器人没有回答/已中止」占位,不是结论:
		// 用已收集的子任务阶段结论拼汇报,已收集+未完成都明示,不零回答,
		// 也不把中止原文塞进结论段。
		if isPlaceholderConclusion(r.Conclusion) {
			r.Conclusion = "这轮没能做完，先把已收集到的汇报给你，剩下的列在未完成里，可以一键继续。"
			if len(gathered) > 0 {
				r.Conclusion += "已收集：" + Clip(strings.Join(gathered, "；"), 900)
			}
		}
	}
	// 空段不占位:没有改动/验证/未完成就不展示该段(UI 按空跳过)。
	return r
}

// isPlaceholderConclusion 判断结论是不是宿主占位/中止原文而非机器人组织的话。
func isPlaceholderConclusion(s string) bool {
	s = strings.TrimSpace(s)
	return s == "" ||
		strings.HasPrefix(s, "（机器人没有回答") ||
		strings.HasPrefix(s, "（本轮已中止") ||
		strings.HasPrefix(s, "(本轮已中止") ||
		strings.Contains(s, "保护机制触发") ||
		strings.Contains(s, "ELIMIT")
}

// humanFailReason 把失败原文翻成人话一句;原文留在过程回看,不进汇报。
func humanFailReason(reason string) string {
	upper := strings.ToUpper(reason)
	switch {
	case strings.Contains(reason, "用户停止"):
		return "你中途停止了本轮"
	case strings.Contains(reason, "保护机制") || strings.Contains(upper, "ELIMIT"):
		return "子任务连续失败触发保护，本轮先停在这里"
	case strings.Contains(reason, "已达单轮") || strings.Contains(upper, "DEADLINE") || strings.Contains(reason, "超时"):
		return "本轮用时到上限，先收尾汇报"
	case strings.Contains(upper, "RPC") || strings.Contains(upper, "ECANCELED") || strings.Contains(upper, "EUNAVAILABLE"):
		return "与机器人进程的连接中断"
	case strings.Contains(reason, "400") || strings.Contains(upper, "EINVALID"):
		return "模型端点拒绝了请求"
	default:
		return "执行中断，未能完成"
	}
}

// cleanGathered 清掉子任务结果里的机器标记([error] 行、阶段结论标签、
// ELIMIT 括号),只留阶段结论本身进汇报。
func cleanGathered(res string) string {
	var kept []string
	for _, line := range strings.Split(res, "\n") {
		line = strings.TrimSpace(line)
		line = strings.TrimPrefix(line, "【阶段结论】")
		line = strings.TrimPrefix(line, "【续跑快照】")
		if line == "" || strings.HasPrefix(line, "[error]") ||
			strings.HasPrefix(line, "【步数到限】") || strings.Contains(line, "ELIMIT") {
			continue
		}
		kept = append(kept, line)
	}
	return Clip(strings.Join(kept, " "), 400)
}

// subagentLabel 从 subagent 工具参数里取人话标签(描述优先,其次档案名),
// 不把原始 JSON 参数贴进汇报。
func subagentLabel(c *ToolCall) string {
	var args struct {
		Agent       string `json:"agent"`
		Description string `json:"description"`
	}
	_ = json.Unmarshal([]byte(c.Args), &args)
	if d := strings.TrimSpace(args.Description); d != "" {
		return Clip(d, 80)
	}
	if a := strings.TrimSpace(args.Agent); a != "" {
		return a + " 子任务"
	}
	return "子任务"
}

// subagentChildID 取工具卡片 details 里的子会话 id(续派入口)。
func subagentChildID(c *ToolCall) string {
	var d subagentCardDetails
	if json.Unmarshal([]byte(c.Details), &d) != nil {
		return ""
	}
	return strings.TrimSpace(d.Subagent.ChildSessionID)
}

// ContinueUnfinishedText 生成「一键继续」要发的话:带上未完成项与
// 失败子任务的子会话 id,让机器人续派同一子会话带上下文继续,
// 而不是从头再来。无未完成时返回空。
func ContinueUnfinishedText(m *Message) string {
	if m == nil || m.Report == nil || len(m.Report.Unfinished) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("继续上一轮未完成的部分。先用已收集的内容收敛,不要从头重做。未完成项:\n")
	for _, it := range m.Report.Unfinished {
		b.WriteString("- " + it + "\n")
	}
	var children []string
	for _, c := range m.Tools {
		if c != nil && strings.ToLower(c.Name) == "subagent" && c.State == ToolFailed {
			if id := subagentChildID(c); id != "" {
				children = append(children, subagentLabel(c)+"（childSessionId="+id+"）")
			}
		}
	}
	if len(children) > 0 {
		b.WriteString("失败的子任务用 childSessionId 续派同一子会话带上下文继续:" +
			strings.Join(children, "；") + "。\n")
	}
	b.WriteString("做完按机器人模式汇报。")
	return b.String()
}

// finalizeExecReport 给机器人模式轮次落汇报;AGENT 轮次不生成。
func (a *App) finalizeExecReport(s *Session, m *Message, failReason string) {
	if m == nil || NormalizeExecMode(m.ExecMode) != ExecModeRobot {
		return
	}
	m.Report = buildExecReport(s, m, failReason)
}
