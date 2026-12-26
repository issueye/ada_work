package app

import (
	"strings"
)

// quietAck 是静默执行发送当刻的即时应答:确认理解 + 计划一句。
// 宿主生成不等模型,用户立刻知道机器人接下了什么、打算怎么推进。
func quietAck(s *Session, text string) string {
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
		return "收到，我来处理「" + goal + "」。先推进：" + step + "；后台执行，完成后给你报告。"
	}
	return "收到，我来处理「" + goal + "」。我先定计划再推进，后台执行，完成后给你报告。"
}

// quietPreamble 是静默模式拼进模型上下文的收尾要求:最终正文按
// 结论/改动/验证/未完成组织,宿主报告据此提炼;过程照常执行,
// 监听/硬闸/收尾保底不受影响。
const quietPreamble = "【静默执行】用户选择了静默执行:过程在后台跑,用户只看应答、状态行与完成报告。" +
	"请照常使用工具与 plan 推进;最终正文必须按四段组织:结论 / 改动 / 验证 / 未完成" +
	"(没有的段写「无」),不要把过程流水账写进最终正文。需要用户拍板时照常 ask_user,不要静默猜测。"

var writeToolNames = map[string]bool{
	"edit_file": true, "write_file": true, "create_file": true,
	"apply_patch": true, "delete_file": true, "move_file": true,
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
	for _, c := range m.Tools {
		if c == nil {
			continue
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
		if r.Conclusion == "" {
			r.Conclusion = "本轮未完成：" + Clip(failReason, 300)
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

// finalizeExecReport 给静默轮次落报告;详细轮次不生成。
func (a *App) finalizeExecReport(s *Session, m *Message, failReason string) {
	if m == nil || m.ExecMode != ExecModeQuiet {
		return
	}
	m.Report = buildExecReport(s, m, failReason)
}
