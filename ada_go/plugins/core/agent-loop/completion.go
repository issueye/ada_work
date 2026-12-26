package agentloop

// completion.go 是回合结束的核对小结:模型停止调用工具即收尾,这里
// 只核对 plan 是否全完成、验收步是否有证据、写后是否验证,把差距
// 明示进小结,不打回续跑——打回会把「模型判断做完了」变成宿主与
// 模型拉锯,未完成明示给用户、由用户决定继续与否。

import (
	"fmt"
	"sort"
	"strings"

	planseam "github.com/issueye/ada_go_v2/plugins/seam/plan"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
)

// exploreOnlyToolThreshold 是「探索型任务回合」下限:工具调用达到它却
// 零写入零 plan,小结明示未落盘,不再按纯问答豁免。
const exploreOnlyToolThreshold = 8

// completionGaps 返回未满足项清单;空表示无差距。
// 纯问答回合(少工具、零写入零 plan)不打扰,跨轮遗留 plan 也不在
// 闲聊时被翻出来;探索型任务回合与无正文收尾明示未完成。
func completionGaps(sess session.Session, g *turnTracker, finalText string) []string {
	var gaps []string
	if strings.TrimSpace(finalText) == "" {
		gaps = append(gaps, "本轮无正文产出(只有思考或流被截断),任务未完成")
	}
	if g.writes == 0 && !g.planTouched {
		if g.toolCalls >= exploreOnlyToolThreshold {
			gaps = append(gaps, fmt.Sprintf("已调用 %d 次工具只探索、零写入且未建 plan,未落盘任何交付物", g.toolCalls))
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
	if g.writes > 0 && !g.verified {
		gaps = append(gaps, "本轮有写入但写后未验证(未跑构建/测试)")
	}
	return gaps
}

// completionSummary 生成回合结束结构化小结:改了什么/验证/剩余。
// 模型自报完成但 gaps 非空时明示未完成,不冒充全部完成。
func completionSummary(sess session.Session, g *turnTracker, gaps []string) string {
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
		if g.verified {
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
		sb.WriteString("未完成/不符:" + strings.Join(gaps, "；") + "。")
	} else {
		sb.WriteString("剩余:无。")
	}
	return sb.String()
}
