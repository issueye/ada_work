package agentloop

// guard.go 是单轮的「监听快路」:工具错误连击、相同调用重复、只探索不写入
// 都在这里即时判定。干预阶梯:hint 注入(计数到 2)→ 熔断(连击或累计预算
// 用尽,附续跑快照)。旧签名按错误全文算,「缺 new/缺 old」横跳即清零,
// 真实会话 19 次参数错误没触发熔断;现在按错误类别计数,横跳也算连击。

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	planseam "github.com/issueye/ada_go_v2/plugins/seam/plan"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// cumulativeBudgetFactor 是每工具累计错误预算 = 连击阈值 × 本系数。
// 成功只清连击不清累计:成功一次又 relapse 的模式靠累计预算兜底。
const cumulativeBudgetFactor = 4

type failureStreak struct {
	category string
	count    int
}

type guardTrip struct {
	tool     string
	count    int
	category string
	status   tools.Status
	reason   string // streak / budget
}

type turnGuard struct {
	maxFailures int
	failures    map[string]failureStreak
	cumulative  map[string]int
	tripped     *guardTrip
	idle        int
	reminder    string
	hint        string
	// failedCalls 记录本轮已失败的相同调用哈希;成功写入后清空
	// (文件状态变了,同参数重试可能有新结果)。
	failedCalls  map[string]string // 哈希→错误类别;只短路确定性类别
	changedFiles []string
	changedSeen  map[string]bool
	// 监听信号(批 J 快路与批 K 完成判定共用)
	stepsSinceWrite    int
	writes             int
	verifiedAfterWrite bool
	toolErrors         int
	repeatedCalls      int
	planTouched        bool
	toolCalls          int // 本轮工具调用总数:完成判定区分纯问答与探索型任务回合
}

func newTurnGuard(maxFailures int) *turnGuard {
	return &turnGuard{
		maxFailures: maxFailures,
		failures:    map[string]failureStreak{},
		cumulative:  map[string]int{},
		failedCalls: map[string]string{},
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

// callHash 是相同调用判定键:工具名 + 规范化参数(JSON 键排序后哈希)。
func callHash(call tools.CallInfo) string {
	var v any
	if err := json.Unmarshal(call.Args, &v); err != nil {
		v = string(call.Args)
	}
	b, _ := json.Marshal(v)
	sum := sha256.Sum256(append([]byte(call.Name+"\x00"), b...))
	return hex.EncodeToString(sum[:8])
}

// shortCircuit 判定相同调用是否应短路:本轮同工具同参数已失败过,
// 且其间没有成功写入改变状态。返回给模型的纠正文本。
func (g *turnGuard) shortCircuit(call tools.CallInfo) (string, bool) {
	if g.maxFailures <= 0 {
		return "", false
	}
	// 只短路确定性错误(参数/原文不匹配):同参数必然同结果;
	// 瞬时错误(网络/进程)同参数重试可能成功,不拦。
	if cat, ok := g.failedCalls[callHash(call)]; ok && deterministicCategory(cat) {
		g.repeatedCalls++
		return fmt.Sprintf("工具 %s 的这次调用与本轮已失败的一次完全相同(同参数),已短路未执行。请换策略:先核对错误信息里的参数名/原文,或改用其它工具,不要原样重试。", call.Name), true
	}
	return "", false
}

var writeTools = map[string]bool{"write_file": true, "edit_file": true}
var verifyTools = map[string]bool{"run_shell": true, "shell": true}

// observe 记录一次工具结果:连击/累计/相同调用/写入与验证信号。
func (g *turnGuard) observe(call tools.CallInfo, tr tools.Result) {
	g.toolCalls++
	// policy 拒绝(审批/探索预算硬闸)不是工具失败:拒绝文案本身就是
	// 转向指令,计入连击会让硬闸的收窄被熔断成停轮,违背监听永不停轮。
	if tr.Status == tools.StatusDenied {
		return
	}
	name := call.Name
	category, failed := errorCategory(tr)
	// subagent 步数/超时到限回的是阶段结论,不是工具失败:分析类长
	// 任务多个子代理并行到限是常态,计入连击会熔断整轮、连已收集
	// 的结论一起丢。豁免熔断,注入收敛指令让父会话基于阶段结论
	// 汇报;其它类别的 subagent 失败仍按同类失败计数。
	if failed && name == "subagent" && (category == "ELIMIT" || tr.Status == tools.StatusTimeout) {
		g.hint = "【监听纠正】子代理已达防失控上限并回阶段结论。这不是失败:请基于已收集的阶段结论收敛汇报(已确认的结论与证据、未完成部分明示),不要原样重派同一任务;确需继续时缩小范围再派。"
		return
	}
	if !failed {
		delete(g.failures, name)
		if name == "plan_set" || name == "plan_update" {
			g.planTouched = true
		}
		if writeTools[name] {
			g.writes++
			g.stepsSinceWrite = 0
			g.verifiedAfterWrite = false
			g.failedCalls = map[string]string{}
			if path := argPath(call.Args); path != "" && !g.changedSeen[path] {
				g.changedSeen[path] = true
				g.changedFiles = append(g.changedFiles, path)
			}
		} else if verifyTools[name] && g.writes > 0 {
			g.verifiedAfterWrite = true
		}
		return
	}
	g.toolErrors++
	g.failedCalls[callHash(call)] = category
	if g.maxFailures <= 0 {
		return
	}
	prev := g.failures[name]
	count := 1
	if prev.category == category {
		count = prev.count + 1
	}
	g.failures[name] = failureStreak{category: category, count: count}
	g.cumulative[name]++
	// 干预阶梯第一级:连击到 2 先注入纠正提示,给模型一次自救机会。
	if count == 2 && g.maxFailures > 2 {
		g.hint = correctionHint(name, category)
	}
	if g.tripped != nil {
		return
	}
	if count >= g.maxFailures {
		g.tripped = &guardTrip{tool: name, count: count, category: category, status: tr.Status, reason: "streak"}
	} else if g.cumulative[name] >= g.maxFailures*cumulativeBudgetFactor {
		g.tripped = &guardTrip{tool: name, count: g.cumulative[name], category: category, status: tr.Status, reason: "budget"}
	}
}

func correctionHint(tool, category string) string {
	base := fmt.Sprintf("【监听纠正】工具 %s 已连续 2 次同类失败(%s)。", tool, category)
	switch category {
	case "ESCHEMA":
		return base + "这是参数问题:按错误信息里的参数表与示例改参数名/类型,不要换一种猜法重试;拿不准先用 tool_find 查该工具 schema。"
	case "EINVALID", "ECONFLICT":
		return base + "先 read_file 核对原文与版本再改;edit 多次未命中时改整文件 write_file,或缩小 old 片段到一行。"
	default:
		return base + "停下来换策略:核对环境/路径/前置条件,或改用其它工具;再原样失败将熔断本轮。"
	}
}

func argPath(raw json.RawMessage) string {
	var a struct {
		Path string `json:"path"`
	}
	_ = json.Unmarshal(raw, &a)
	return a.Path
}

// progress 在每步工具执行后更新只探索计数与推进提醒。
// 旧逻辑「调用了 edit_file 就清零」让失败的 edit 也算推进;现在只认成功写入。
func (g *turnGuard) progress(wroteThisStep bool) {
	if wroteThisStep {
		g.idle = 0
	} else {
		g.idle++
		g.stepsSinceWrite++
	}
	g.reminder = ""
	if g.idle > 0 && g.idle%progressReminderEvery == 0 {
		g.reminder = fmt.Sprintf("【推进提醒】已连续 %d 个工具步骤只做调查或校验，尚未写入/修改交付物。若任务需要创建或修改，请基于已有信息立即落盘第一版，再只修真实报错；若无需改动，请直接给出最终结论。停止扫描无关源码、历史日志、编译产物或重复确认同一事实。", g.idle)
	}
}

// injection 合并本步要注入模型的监听文本(hint + 推进提醒),注入后清空 hint。
func (g *turnGuard) injection() string {
	parts := []string{}
	if g.hint != "" {
		parts = append(parts, g.hint)
		g.hint = ""
	}
	if g.reminder != "" {
		parts = append(parts, g.reminder)
	}
	return strings.Join(parts, "\n")
}

// snapshot 生成续跑快照:plan 进度、已改文件、下一步建议。
// 熔断/中断后用户说「继续」时,模型靠它接上而不是重新探索。
func (g *turnGuard) snapshot(sess session.Session) string {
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
	if g.writes > 0 && !g.verifiedAfterWrite {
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
		if ev.Type == planseam.EventUpdated {
			if p, derr := planseam.Decode(ev.Data); derr == nil {
				pp := p
				latest = &pp
			}
		}
	}
	return latest
}

func (g *turnGuard) tripError(sess session.Session) error {
	t := g.tripped
	kind := "连续"
	if t.reason == "budget" {
		kind = "累计"
	}
	return seamerr.New(seamerr.ErrLimit, PluginName, fmt.Sprintf("工具 %s %s %d 次同类失败(%s，最近状态 %s)，已熔断本轮以避免继续消耗 Token；请检查该工具所需的环境/参数，不要原样重试。%s", t.tool, kind, t.count, t.category, t.status, g.snapshot(sess)), false)
}

func deterministicCategory(cat string) bool {
	switch cat {
	case "ESCHEMA", "EINVALID", "ECONFLICT", "ENOTFOUND":
		return true
	}
	return false
}
