package agentloop

// completion.go 是「真正完成任务」的判定层:模型停止调用工具即宣称完成,
// 监听在此核对 plan 是否全完成、验收步是否有证据、写后是否验证。
// 未满足先打回继续(每轮最多 maxCompletionBounces 次),仍不满足则
// 在回合小结里明示差距,不让用户自己发现没做完。

import (
	"fmt"
	"sort"
	"strings"

	planseam "github.com/issueye/ada_go_v2/plugins/seam/plan"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
)

const maxCompletionBounces = 2

// completionGaps 返回未满足项清单;空表示可收尾。
// 只在本轮真动过手(写入或更新 plan)时判定:纯问答回合不打扰,
// 跨轮遗留 plan 也不在闲聊时被翻出来。
func completionGaps(sess session.Session, g *turnGuard) []string {
	if g.writes == 0 && !g.planTouched {
		return nil
	}
	var gaps []string
	if p := latestPlan(sess); p != nil {
		for i, s := range p.Steps {
			if s.Status != planseam.StatusCompleted {
				gaps = append(gaps, fmt.Sprintf("plan 第 %d 步「%s」未完成", i+1, s.Content))
			} else if s.Acceptance != "" && s.Evidence == "" {
				gaps = append(gaps, fmt.Sprintf("plan 第 %d 步「%s」已标完成但缺证据(验收:%s)", i+1, s.Content, s.Acceptance))
			}
		}
	}
	if g.writes > 0 && !g.verifiedAfterWrite {
		gaps = append(gaps, "本轮有写入但写后未验证(未跑构建/测试)")
	}
	return gaps
}

// completionSummary 生成回合结束结构化小结:改了什么/验证/剩余。
// 与证据核对:模型自报完成但 gaps 非空时明示不符。
func completionSummary(sess session.Session, g *turnGuard, gaps []string) string {
	if g.writes == 0 && !g.planTouched {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("\n\n【完成核对】")
	if len(g.changedFiles) > 0 {
		files := append([]string(nil), g.changedFiles...)
		sort.Strings(files)
		sb.WriteString("改动:" + strings.Join(files, "、") + "。")
	} else if g.writes > 0 {
		sb.WriteString("改动:已写入(路径未记录)。")
	} else {
		sb.WriteString("本轮无文件改动。")
	}
	if g.writes > 0 {
		if g.verifiedAfterWrite {
			sb.WriteString("验证:写后已跑命令验证。")
		} else {
			sb.WriteString("验证:写后未验证。")
		}
	}
	if p := latestPlan(sess); p != nil {
		done := 0
		for _, s := range p.Steps {
			if s.Status == planseam.StatusCompleted {
				done++
			}
		}
		fmt.Fprintf(&sb, "plan:%d/%d 步完成。", done, len(p.Steps))
	}
	if len(gaps) > 0 {
		sb.WriteString("剩余/不符:" + strings.Join(gaps, "；") + "。")
	} else {
		sb.WriteString("剩余:无。")
	}
	return sb.String()
}

// bounceText 是打回继续时注入模型的纠正文本。
func bounceText(gaps []string) string {
	return "【监听·完成核对】你已停止调用工具,但核对未通过,还差:" + strings.Join(gaps, "；") +
		"。请继续完成:做完剩余步骤、为已完成步补 evidence(plan_update 带 evidence)、跑验证命令;确实做不到就明确说明阻塞,不要宣称完成。"
}
