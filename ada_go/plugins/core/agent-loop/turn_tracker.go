package agentloop

// turn_tracker.go 是单轮的记账层:记录工具成败、写入与验证、plan
// 触碰,供完成核对小结与续跑快照使用。同类失败连击只在错误结果里
// 附换策略提示,不拒绝调用、不短路相同调用、不停轮——模型拿到提示
// 后自己决定换方法还是继续,阻断只会把可恢复的失败变成整轮中止。

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	planseam "github.com/issueye/ada_go_v2/plugins/seam/plan"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

type failureStreak struct {
	category string
	count    int
}

type turnTracker struct {
	failures     map[string]failureStreak
	changedFiles []string
	changedSeen  map[string]bool
	writes       int
	verified     bool
	toolErrors   int
	planTouched  bool
	toolCalls    int
}

func newTurnTracker() *turnTracker {
	return &turnTracker{
		failures:    map[string]failureStreak{},
		changedSeen: map[string]bool{},
	}
}

var errCodeRe = regexp.MustCompile(`\bE[A-Z]{3,}\b`)

// errorCategory 把工具结果归到错误类别:优先错误码(ESCHEMA/EINVALID…),
// 其次状态。类别相同即同类失败,不看全文。
func errorCategory(tr tools.Result) (string, bool) {
	if tr.Status == tools.StatusOK || tr.Status == "" {
		return "", false
	}
	for _, b := range tr.Content {
		if b.Kind == llm.BlockText {
			if code := errCodeRe.FindString(b.Text); code != "" {
				return code, true
			}
		}
	}
	return string(tr.Status), true
}

var writeTools = map[string]bool{"write_file": true, "edit_file": true}
var verifyTools = map[string]bool{"run_shell": true, "shell": true}

// observe 记录一次工具结果,返回要附到该结果里的换策略提示(空=不附)。
// 提示随结果一起落盘进模型上下文,不另注入、不阻断后续调用。
func (g *turnTracker) observe(call tools.CallInfo, tr tools.Result) string {
	g.toolCalls++
	// policy 拒绝(审批等)不是工具失败:拒绝文案本身就是指令。
	if tr.Status == tools.StatusDenied {
		return ""
	}
	name := call.Name
	category, failed := errorCategory(tr)
	// subagent 步数/超时到限回的是阶段结论,不是工具失败:附收敛提示
	// 让父会话基于阶段结论汇报,不计入失败连击。
	if failed && name == "subagent" && (category == "ELIMIT" || tr.Status == tools.StatusTimeout) {
		return "【换策略】子代理已达防失控上限并回阶段结论。这不是失败:请基于已收集的阶段结论收敛汇报(已确认的结论与证据、未完成部分明示),不要原样重派同一任务;确需继续时缩小范围再派。"
	}
	if !failed {
		delete(g.failures, name)
		if name == "plan_set" || name == "plan_update" {
			g.planTouched = true
		}
		if writeTools[name] {
			g.writes++
			g.verified = false
			if path := argPath(call.Args); path != "" && !g.changedSeen[path] {
				g.changedSeen[path] = true
				g.changedFiles = append(g.changedFiles, path)
			}
		} else if verifyTools[name] && g.writes > 0 {
			g.verified = true
		}
		return ""
	}
	g.toolErrors++
	prev := g.failures[name]
	count := 1
	if prev.category == category {
		count = prev.count + 1
	}
	g.failures[name] = failureStreak{category: category, count: count}
	if count < 2 {
		return ""
	}
	return strategyHint(name, category, count)
}

func strategyHint(tool, category string, count int) string {
	base := fmt.Sprintf("【换策略】工具 %s 已连续 %d 次同类失败(%s),任务不中断,但不要原样重试。", tool, count, category)
	switch category {
	case "ESCHEMA":
		return base + "这是参数问题:按错误信息里的参数表与示例改参数名/类型,不要换一种猜法重试;拿不准先用 tool_find 查该工具 schema。"
	case "EINVALID", "ECONFLICT":
		return base + "先 read_file 核对原文与版本再改;edit 多次未命中时改整文件 write_file,或缩小 old 片段到一行。"
	default:
		return base + "停下来换策略:核对环境/路径/前置条件,或改用其它工具完成同一目的。"
	}
}

func argPath(raw json.RawMessage) string {
	var a struct {
		Path string `json:"path"`
	}
	_ = json.Unmarshal(raw, &a)
	return a.Path
}

// snapshot 生成续跑快照:plan 进度、已改文件、下一步建议。
// 中断/到限后用户说「继续」时,模型靠它接上而不是重新探索。
func (g *turnTracker) snapshot(sess session.Session) string {
	var sb strings.Builder
	sb.WriteString("【续跑快照】")
	if p := latestPlan(sess); p != nil {
		done := 0
		for _, s := range p.Steps {
			if s.Status == planseam.StatusCompleted {
				done++
			}
		}
		fmt.Fprintf(&sb, "plan %d/%d 步完成", done, len(p.Steps))
		for i, s := range p.Steps {
			if s.Status != planseam.StatusCompleted {
				fmt.Fprintf(&sb, ";下一步:第 %d 步「%s」", i+1, s.Content)
				break
			}
		}
		sb.WriteString("。")
	}
	if len(g.changedFiles) > 0 {
		files := append([]string(nil), g.changedFiles...)
		sort.Strings(files)
		sb.WriteString("本轮已改文件:" + strings.Join(files, "、") + "。")
	} else {
		sb.WriteString("本轮尚未成功写入任何文件。")
	}
	if g.writes > 0 && !g.verified {
		sb.WriteString("写入后尚未验证。")
	}
	return sb.String()
}

func latestPlan(sess session.Session) *planseam.Plan {
	if sess == nil {
		return nil
	}
	evs, err := sess.Events(0, 0)
	if err != nil {
		return nil
	}
	var latest *planseam.Plan
	for _, ev := range evs {
		if ev.Type == planseam.EventUpdated && ev.Source == planseam.EventSource {
			if p, derr := planseam.Decode(ev.Data); derr == nil {
				pp := p
				latest = &pp
			}
		}
	}
	return latest
}
