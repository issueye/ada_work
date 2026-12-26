package app

// turn_wrapup.go 是批 U 收尾保底的宿主侧:单轮总时长闸到限不再
// 整轮掐死零回答。剩 10/5 分钟注入收敛;到限先强制一轮无工具
// 收尾(supervisor 侧);收尾仍无产出时宿主用 plan 证据、工具
// 记录与已写文件拼阶段小结落界面。收尾是收敛不是终止任务:
// 小结明示未完成步与下一步,用户续发即可接着做。

import (
	"fmt"
	"strings"
	"time"
)

// TurnConvergeText 是总时长闸预警注入文案:剩 remain 时要求收敛。
func TurnConvergeText(remain time.Duration) string {
	mins := int(remain.Round(time.Minute) / time.Minute)
	if mins < 1 {
		mins = 1
	}
	return fmt.Sprintf("【监听·收敛】本轮只剩约 %d 分钟就到单轮上限:立即停止探索与新工具调用,基于已有信息给出阶段结论——已确认什么、证据在哪、未完成什么、下一步是什么;plan_update 同步当前步与证据。不要再开新线,结论先行。", mins)
}

// TurnWrapupPrompt 是到限强制收尾轮的指令:只许正文+plan_update。
const TurnWrapupPrompt = "【收尾轮】上一轮已达单轮时长上限,现在强制收尾:不要调用任何探索/写入/shell/subagent 工具,只允许 plan_update 同步进度;直接用正文给出阶段结论——已确认的结论与证据(文件路径/关键事实)、未完成项、阻塞与下一步。没有把握的明说不确定,不要编造。结论给完即结束,任务未完成部分等用户续发再继续。"

// TurnStageSummary 用 plan 证据、工具记录与已写文件拼阶段小结。
// 收尾轮仍无产出时由宿主落界面,保证长轮到限必有结论/小结,
// 不再出现「机器人没有回答 + ECANCELED」。无任何记录时也给明示。
func (a *App) TurnStageSummary(botID, turn int) string {
	var out string
	a.apply(func() {
		m, s := a.botTurn(botID, turn)
		if m == nil || s == nil {
			out = "本轮已达单轮时长上限,已自动收尾。暂无可汇总的 plan/工具记录,请续发消息让机器人基于已有上下文继续。"
			return
		}
		var sb strings.Builder
		sb.WriteString("本轮已达单轮时长上限,已自动收尾(阶段小结由宿主按 plan 与工具记录汇总,不是机器人结论)。\n")
		if s.Todo != nil && len(s.Todo.Steps) > 0 {
			done, total := s.Todo.Counts()
			fmt.Fprintf(&sb, "\n计划进度 %d/%d:\n", done, total)
			for _, step := range s.Todo.Steps {
				mark := "未完成"
				switch step.Status {
				case "completed":
					mark = "已完成"
				case "in_progress":
					mark = "进行中"
				case "blocked":
					mark = "阻塞"
				}
				fmt.Fprintf(&sb, "- [%s] %s", mark, step.Content)
				if ev := strings.TrimSpace(step.Evidence); ev != "" {
					fmt.Fprintf(&sb, "(证据:%s)", Clip(ev, 200))
				}
				sb.WriteString("\n")
			}
		}
		writes := []string{}
		tools := map[string]int{}
		for _, tc := range m.Tools {
			if tc == nil {
				continue
			}
			tools[tc.Name]++
			if (tc.Name == "write_file" || tc.Name == "edit_file") && tc.State != ToolFailed {
				writes = append(writes, Clip(strings.TrimSpace(tc.Args), 160))
			}
		}
		if len(tools) > 0 {
			parts := []string{}
			for name, n := range tools {
				parts = append(parts, fmt.Sprintf("%s×%d", name, n))
			}
			fmt.Fprintf(&sb, "\n本轮工具:%s。\n", strings.Join(parts, "、"))
		}
		if len(writes) > 0 {
			sb.WriteString("已写入/草稿:\n")
			for _, w := range writes {
				fmt.Fprintf(&sb, "- %s\n", w)
			}
		}
		if txt := strings.TrimSpace(m.Text); txt != "" {
			fmt.Fprintf(&sb, "\n机器人已产出正文见上。\n")
		}
		sb.WriteString("\n未完成部分请续发消息继续;机器人会基于已有 plan 与上下文接着做,不要从头重查。")
		out = sb.String()
	})
	return out
}

// HumanizeTurnError 把总时长闸/取消类 RPC 错误改人话:用户看到的
// 不该是 ECANCELED 内部码。非此类返回空,调用方用原 reason。
func HumanizeTurnError(reason string) string {
	lower := strings.ToLower(reason)
	if strings.Contains(lower, "ecanceled") || strings.Contains(lower, "context deadline exceeded") {
		return "已达单轮时长上限,已自动收尾"
	}
	return ""
}
