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

// exploreOnlyToolThreshold 是「探索型任务回合」下限:工具调用达到它却
// 零写入零 plan,不再按纯问答豁免(真实会话 38 次探索零写入被放行)。
const exploreOnlyToolThreshold = 8

// maxEmptyTextBounces 是无正文收尾的打回次数:流截断/只有 reasoning 时
// 给模型一次补正文的机会,仍空则明示中断,不冒充完成。
const maxEmptyTextBounces = 1

// completionGaps 返回未满足项清单;空表示可收尾。
// 纯问答回合(少工具、零写入零 plan)不打扰,跨轮遗留 plan 也不在
// 闲聊时被翻出来;但探索型任务回合与无正文收尾不再豁免。
func completionGaps(sess session.Session, g *turnGuard, finalText string) []string {
	var gaps []string
	if strings.TrimSpace(finalText) == "" {
		gaps = append(gaps, "本轮无正文产出(只有思考或流被截断),任务未完成")
	}
	if g.writes == 0 && !g.planTouched {
		if g.toolCalls >= exploreOnlyToolThreshold {
			gaps = append(gaps, fmt.Sprintf("已调用 %d 次工具只探索、零写入且未建 plan:先 plan_set 建计划并落盘第一版,或明确说明阻塞,不要就此收尾", g.toolCalls))
		}
		return gaps
	}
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
	if g.writes == 0 && !g.planTouched && g.toolCalls < exploreOnlyToolThreshold {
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
