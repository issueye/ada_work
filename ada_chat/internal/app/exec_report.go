package app

import (
	"strings"
)

// robotAckFallback 是机器人模式先回复的宿主兜底:AI 首段文本到达前
// 先给确认+计划一句,模型直奔工具未产出文本时也留它,不空白等待。
func robotAckFallback(s *Session, text string) string {
	goal := Clip(text, 60)
	if goal == "" {
		goal = "这件事"
	}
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
		return "收到，我来处理「" + goal + "」。先推进：" + step + "；后台执行，完成后向你汇报。"
	}
	return "收到，我来处理「" + goal + "」。我先定计划再推进，后台执行，完成后向你汇报。"
}

// robotPreamble 是机器人模式拼进模型上下文的要求:先简单回复再执行、
// 最后汇报。过程照常执行,监听/硬闸/收尾保底不受影响。
const robotPreamble = "【机器人模式】像同事接活一样:先用一两句话简单回复用户(复述理解+打算怎么做)," +
	"这段先回复必须是任何工具调用之前的纯文本;然后开始任务后台执行,过程用户默认不看;" +
	"最后汇报:最终正文按四段组织:结论 / 改动 / 验证 / 未完成(没有的段写「无」)," +
	"不要把过程流水账写进汇报。需要用户拍板时照常 ask_user,不要自行猜测。"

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
			if res := strings.TrimSpace(c.Result); res != "" {
				gathered = append(gathered, Clip(res, 400))
			}
			if c.State == ToolFailed {
				label := "子任务未完成"
				if args := Clip(c.Args, 120); args != "" {
					label += "：" + args
				}
				add(&r.Unfinished, label)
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
		add(&r.Unfinished, failReason)
		// 失败轮正文常是「机器人没有回答」占位,不是结论:用已收集
		// 的子任务阶段结论拼汇报,已收集+未完成都明示,不零回答。
		if r.Conclusion == "" || strings.HasPrefix(r.Conclusion, "（机器人没有回答") {
			r.Conclusion = "本轮未完成：" + Clip(failReason, 300)
			if len(gathered) > 0 {
				r.Conclusion += "。已收集：" + Clip(strings.Join(gathered, "；"), 900)
			}
		}
	}
	if len(r.Changes) == 0 {
		r.Changes = []string{"无文件改动记录"}
	}
	if len(r.Validation) == 0 {
		r.Validation = []string{"无验证记录"}
	}
	if len(r.Unfinished) == 0 {
		r.Unfinished = []string{"无"}
	}
	return r
}

// finalizeExecReport 给机器人模式轮次落汇报;AGENT 轮次不生成。
func (a *App) finalizeExecReport(s *Session, m *Message, failReason string) {
	if m == nil || NormalizeExecMode(m.ExecMode) != ExecModeRobot {
		return
	}
	m.Report = buildExecReport(s, m, failReason)
}
