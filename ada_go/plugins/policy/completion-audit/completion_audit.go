// Package completionaudit 是回合完成核对小结策略插件：观察本轮工具结果并
// 核对 plan 进度/证据与任务契约 briefRefs 关联，在正常收尾时通过
// agent/turn-finalize waterfall 把「【完成核对】」段追加到 Result.Text。
//
// 设计边界：
//   - 只追加说明文本，不打回续跑、不取消回合、不改写循环记账字段；原内置在
//     agent-loop 的 completion.go 抽离到此处，循环不再自带小结文案。
//   - 与桌面宿主 ExecReport 不抢真相：宿主仍按模块严格核对验证结局与契约条目；
//     本插件只给模型回合返回值/子代理结果正文一个口径偏保守的小结。
//   - 验证口径故意从严（宁可漏记不误报）：只认写后真实成功执行已知构建/测试
//     命令且未用 ||/|/;/&/换行/重定向掩盖退出码、未带非执行参数
//     （--collect-only/-list/-run '^$' 等），且验证覆盖范围须罩住改动文件
//     （写 A 跑 B 不算 A 已验证，见 completion_validation.go）；不再沿用旧
//     循环「跑过任意 run_shell 就算验证」的宽松口径，避免小结说已验证而
//     宿主汇报未验证的自相矛盾。
package completionaudit

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/validation"
	seamagent "github.com/issueye/ada_go_v2/plugins/seam/agent"
	planseam "github.com/issueye/ada_go_v2/plugins/seam/plan"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// PolicyName 是插件 id。
const PolicyName = "completion-audit"

const (
	// exploreOnlyToolThreshold 探索型零交付判定下限：工具调用达此数却零写入
	// 零 plan 变更时不按纯问答豁免。
	exploreOnlyToolThreshold = 8
	maxGapsShown             = 8
	maxTrackedTurns          = 1024
)

var builtinWriteToolNames = map[string]bool{
	"write_file": true, "edit_file": true, "apply_patch": true,
	"create_file": true, "delete_file": true, "move_file": true,
}

type turnFacts struct {
	toolCalls   int
	seenCalls   map[string]bool
	planTouched bool
	writes      int
	// pending 是尚未被写后验证覆盖的改动文件（归一路径）；验证按
	// 覆盖范围逐个清掉，后写的文件重新进 pending。pendingUnknown
	// 是路径未记录的写入数：无法证明被哪次验证覆盖，永不清。
	pending        []string
	pendingUnknown int
	covered        int
	// coveredFiles 是已被验证覆盖的改动:之后同范围验证失败时
	// 回滚进 pending(通过后再失败不清 verified 是假报)。
	coveredFiles []string
	changedFiles []string
	changedSeen  map[string]bool
}

// verified 报告本轮写入是否全部被写后验证覆盖。
func (f *turnFacts) verified() bool {
	return f.writes > 0 && len(f.pending) == 0 && f.pendingUnknown == 0
}

func newTurnFacts() *turnFacts {
	return &turnFacts{seenCalls: map[string]bool{}, changedSeen: map[string]bool{}}
}

func isWriteCall(c tools.CallInfo) bool {
	if len(c.Tags) > 0 {
		return tools.HasTag(c.Tags, tools.TagWrite)
	}
	return builtinWriteToolNames[strings.ToLower(c.Name)]
}

func targetPath(raw json.RawMessage) string {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return ""
	}
	for _, k := range []string{"path", "file", "filePath", "to", "target"} {
		if s, ok := m[k].(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func shellCommand(raw json.RawMessage) string {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return ""
	}
	for _, k := range []string{"command", "cmd"} {
		if s, ok := m[k].(string); ok {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

type tracker struct {
	mu    sync.Mutex
	turns map[turnKey]*turnFacts
	order []turnKey
}

type turnKey struct{ sessionID, turnID string }

func newTracker() *tracker {
	return &tracker{turns: map[turnKey]*turnFacts{}}
}

func (t *tracker) stateLocked(key turnKey) *turnFacts {
	f := t.turns[key]
	if f == nil {
		f = newTurnFacts()
		t.turns[key] = f
		t.order = append(t.order, key)
		if len(t.order) > maxTrackedTurns {
			oldest := t.order[0]
			t.order = t.order[1:]
			delete(t.turns, oldest)
		}
	}
	return f
}

func (t *tracker) observe(c tools.CallInfo, tr tools.Result) {
	if c.SessionID == "" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	f := t.stateLocked(turnKey{c.SessionID, c.TurnID})
	if c.ID != "" {
		// 去重键 callID+stepID:tool_exec 内外层同键只记一次;
		// 后续步复用同一 callID 的真实调用(第二次 write)照常记,
		// 不再被吞掉导致 verified 不重置。
		key := c.ID + "\x00" + c.StepID
		if f.seenCalls[key] {
			return
		}
		f.seenCalls[key] = true
	}
	f.toolCalls++
	if tr.Status == tools.StatusDenied {
		return
	}
	ok := tr.Status == tools.StatusOK || tr.Status == ""
	name := strings.ToLower(c.Name)
	if name == "plan_set" || name == "plan_update" {
		if ok {
			f.planTouched = true
		}
		return
	}
	if isWriteCall(c) {
		if ok {
			f.recordWrite(targetPath(c.Args))
		}
		return
	}
	if name != "run_shell" && name != "shell" {
		return
	}
	cmd, dir := shellCommand(c.Args), shellDirArg(c.Args)
	scopes, strict := strictValidationScopes(cmd, dir)
	if strict && ok {
		kept := f.pending[:0]
		for _, file := range f.pending {
			if coveredBy(scopes, file) {
				f.covered++
				f.coveredFiles = append(f.coveredFiles, file)
			} else {
				kept = append(kept, file)
			}
		}
		f.pending = kept
	} else if strict && !ok {
		// 验证通过后再失败:同范围已覆盖改动回滚待验证,不留假 verified。
		kept := f.coveredFiles[:0]
		for _, file := range f.coveredFiles {
			if coveredBy(scopes, file) {
				f.covered--
				f.addPending(file)
			} else {
				kept = append(kept, file)
			}
		}
		f.coveredFiles = kept
	}
	if ok {
		// shell 写文件(sed -i/重定向/cp/mv/rm 等)同样是本轮改动:
		// 不计 writes 会让小结报「无文件改动/剩余:无」。写在验证
		// 之后记 pending(同命令内顺序保守按写后未验证)。
		for _, target := range shellWriteTargets(cmd, dir) {
			f.recordWrite(target)
		}
	}
}

func coveredBy(scopes []validationScope, file string) bool {
	for _, s := range scopes {
		if scopeCoversFile(s, file) {
			return true
		}
	}
	return false
}

func (f *turnFacts) addPending(norm string) {
	for _, q := range f.pending {
		if q == norm {
			return
		}
	}
	f.pending = append(f.pending, norm)
}

// recordWrite 记一处成功写入:path 为空表示路径未记录(永不清)。
func (f *turnFacts) recordWrite(p string) {
	f.writes++
	if p == "" {
		f.pendingUnknown++
		return
	}
	if !f.changedSeen[p] {
		f.changedSeen[p] = true
		f.changedFiles = append(f.changedFiles, p)
	}
	f.addPending(normalizePath(p))
}

func (t *tracker) takeSnapshot(sessionID, turnID string) *turnFacts {
	t.mu.Lock()
	defer t.mu.Unlock()
	f, ok := t.turns[turnKey{sessionID, turnID}]
	if !ok {
		return newTurnFacts()
	}
	cp := *f
	cp.changedFiles = append([]string(nil), f.changedFiles...)
	cp.pending = append([]string(nil), f.pending...)
	cp.coveredFiles = append([]string(nil), f.coveredFiles...)
	return &cp
}

func (t *tracker) forget(sessionID, turnID string) {
	t.mu.Lock()
	delete(t.turns, turnKey{sessionID, turnID})
	for i, k := range t.order {
		if k.sessionID == sessionID && k.turnID == turnID {
			t.order = append(t.order[:i], t.order[i+1:]...)
			break
		}
	}
	t.mu.Unlock()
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
		// 计划真相只认 bridge/plan 写入(seam 契约:消费端验 Type
		// 同时验 Source);空 Source/伪造来源事件不进核对。
		if ev.Type != planseam.EventUpdated || ev.Source != planseam.EventSource {
			continue
		}
		if p, err := planseam.Decode(ev.Data); err == nil {
			pp := p
			latest = &pp
		}
	}
	return latest
}

// activeBriefIDs 返回任务契约当前活动条目 id 集合(大写归一)。
// Meta.Brief 是轮次开始快照:本轮 brief_amend 新增/取代的条目要
// 折入本轮 plugin:brief/amended 事件(只认 bridge/brief 来源),
// 否则引用新条目误报悬空、引用已被取代旧条目漏报。
func activeBriefIDs(sess session.Session, b *session.BriefInfo) map[string]bool {
	out := map[string]bool{}
	if b == nil {
		return out
	}
	for _, list := range [][]session.BriefItem{b.Deliverables, b.Acceptance} {
		for _, it := range list {
			if it.SupersededBy == "" && strings.TrimSpace(it.ID) != "" {
				out[strings.ToUpper(strings.TrimSpace(it.ID))] = true
			}
		}
	}
	if sess == nil {
		return out
	}
	evs, err := sess.Events(0, 0)
	if err != nil {
		return out
	}
	turnID := sess.Turn().ID
	for _, ev := range evs {
		if ev.Type != session.EventBriefAmended || ev.Source != session.BriefAmendSource ||
			ev.TurnID != turnID {
			continue
		}
		var am session.BriefAmendment
		if json.Unmarshal(ev.Data, &am) != nil || am.ID == "" || am.Rejected != "" {
			continue
		}
		if am.Supersedes != "" {
			delete(out, strings.ToUpper(strings.TrimSpace(am.Supersedes)))
		}
		out[strings.ToUpper(strings.TrimSpace(am.ID))] = true
	}
	return out
}

func clipRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func auditSummary(sess session.Session, f *turnFacts, text string) string {
	pureQA := f.writes == 0 && !f.planTouched && f.toolCalls < exploreOnlyToolThreshold
	if pureQA {
		return ""
	}
	var gaps []string
	if strings.HasPrefix(strings.TrimSpace(text), "【未完成】本轮无正文产出") {
		gaps = append(gaps, "本轮无正文产出(只有思考或流被截断),任务未完成")
	}
	if f.writes == 0 && !f.planTouched {
		gaps = append(gaps, fmt.Sprintf("已调用 %d 次工具只探索、零写入且未建 plan,未落盘任何交付物", f.toolCalls))
	}
	var p *planseam.Plan
	if f.planTouched || f.writes > 0 {
		p = latestPlan(sess)
	}
	// 只写不动 plan 时同样核对 plan 未完成步/证据/briefRefs(抽离前
	// 口径):只打印 plan 进度却不报差距会出现「plan:1/3 步完成。
	// 剩余:无。」自相矛盾。
	if p != nil {
		brief := sess.Meta().Brief
		activeIDs := activeBriefIDs(sess, brief)
		for i, s := range p.Steps {
			if s.Status != planseam.StatusCompleted {
				label := "未完成"
				if s.Status == planseam.StatusBlocked {
					label = "阻塞未完成"
				}
				gaps = append(gaps, fmt.Sprintf("plan 第 %d 步「%s」%s", i+1, clipRunes(s.Content, 60), label))
			} else if s.Acceptance != "" && strings.TrimSpace(s.Evidence) == "" {
				gaps = append(gaps, fmt.Sprintf("plan 第 %d 步「%s」已标完成但缺证据(验收:%s)", i+1, clipRunes(s.Content, 60), clipRunes(s.Acceptance, 60)))
			}
			if brief != nil {
				seenRef := map[string]bool{}
				for _, ref := range s.BriefRefs {
					clean := strings.TrimSpace(ref)
					up := strings.ToUpper(clean)
					if clean == "" || seenRef[up] {
						continue
					}
					seenRef[up] = true
					if !activeIDs[up] {
						gaps = append(gaps, fmt.Sprintf("plan 第 %d 步 briefRefs 引用悬空或已取代条目 %s", i+1, clipRunes(clean, 32)))
					}
				}
			}
		}
	}
	if f.writes > 0 && !f.verified() {
		if f.covered > 0 && len(f.pending) > 0 {
			// 部分覆盖：点名未被覆盖的改动，不报「剩余:无」。
			pending := append([]string(nil), f.pending...)
			sort.Strings(pending)
			gaps = append(gaps, "以下改动未被写后验证覆盖:"+strings.Join(pending, "、"))
		} else if f.pendingUnknown > 0 && len(f.pending) == 0 {
			gaps = append(gaps, fmt.Sprintf("有 %d 处写入路径未记录,无法确认验证覆盖", f.pendingUnknown))
		} else {
			gaps = append(gaps, "本轮有写入但未确认已知验证通过(未跑已知构建/测试命令、验证未通过或未覆盖改动范围)")
		}
	}

	var sb strings.Builder
	sb.WriteString("\n\n【完成核对】")
	if len(f.changedFiles) > 0 {
		files := append([]string(nil), f.changedFiles...)
		sort.Strings(files)
		sb.WriteString("改动:" + strings.Join(files, "、") + "。")
	} else if f.writes > 0 {
		sb.WriteString("改动:已写入(路径未记录)。")
	} else {
		sb.WriteString("本轮无文件改动。")
	}
	if f.writes > 0 {
		switch {
		case f.verified():
			sb.WriteString("验证:写后已跑已知验证命令(宿主仍按模块复核)。")
		case f.covered > 0:
			sb.WriteString("验证:部分改动已跑已知验证命令,仍有改动未被覆盖(宿主仍按模块复核)。")
		default:
			sb.WriteString("验证:写后未确认已知验证通过。")
		}
	}
	if p != nil && len(p.Steps) > 0 {
		done := 0
		for _, s := range p.Steps {
			if s.Status == planseam.StatusCompleted {
				done++
			}
		}
		fmt.Fprintf(&sb, "plan:%d/%d 步完成。", done, len(p.Steps))
	}
	if len(gaps) > 0 {
		shown := gaps
		if len(shown) > maxGapsShown {
			shown = shown[:maxGapsShown]
		}
		sb.WriteString("未完成/不符:" + strings.Join(shown, "；"))
		if len(gaps) > maxGapsShown {
			fmt.Fprintf(&sb, " …等 %d 项", len(gaps)-maxGapsShown)
		}
		sb.WriteString("。")
	} else {
		sb.WriteString("剩余:无。")
	}
	return sb.String()
}

// Plugin 返回 completion-audit 策略插件。
func Plugin() contract.Plugin {
	return contract.Func(PolicyName, func(ctx contract.Context, _ contract.Config) (contract.Dispose, error) {
		tr := newTracker()
		ctx.On(tools.EventResult, func(_ context.Context, _ contract.Context, args []any) (any, error) {
			if len(args) == 0 {
				return nil, nil
			}
			m, ok := args[0].(map[string]any)
			if !ok || m == nil {
				return nil, nil
			}
			call, ok := m["call"].(tools.CallInfo)
			if !ok {
				return nil, nil
			}
			tr.observe(call, toolResultOf(m["result"]))
			return nil, nil
		})
		ctx.On(seamagent.EventTurnEnd, func(_ context.Context, _ contract.Context, args []any) (any, error) {
			if len(args) > 0 {
				if ev, ok := args[0].(seamagent.TurnEndEvent); ok {
					tr.forget(ev.SessionID, ev.TurnID)
				}
			}
			return nil, nil
		})
		ctx.OnWaterfall(seamagent.EventTurnFinalize, func(wfCtx context.Context, _ contract.Context, input any, next contract.Next) (any, error) {
			res, ok := input.(*seamagent.Result)
			if !ok || res == nil {
				return next(input)
			}
			summary := ""
			if sess, ok := session.FromContext(wfCtx); ok && sess != nil {
				f := tr.takeSnapshot(sess.ID(), res.TurnID)
				summary = auditSummary(sess, f, res.Text)
			}
			// 先让下游监听者处理,再把小结原地追加到输入对象:
			// 任一监听者失败/超时时 waterfall 返回 error,循环侧
			// 仍能从输入对象采纳纯追加的小结,不连带吞掉(见
			// agent-loop finish 的 salvage 口径)。
			out, err := next(input)
			base := res.Text
			if got, ok := out.(*seamagent.Result); ok && got != nil &&
				strings.HasPrefix(got.Text, res.Text) {
				base = got.Text
			}
			res.Text = base + summary
			if err != nil {
				return res, err
			}
			return res, nil
		})
		return nil, nil
	})
}

func toolResultOf(v any) tools.Result {
	if tr, ok := v.(tools.Result); ok {
		return tr
	}
	if m, ok := v.(map[string]any); ok {
		var tr tools.Result
		if s, ok := m["status"].(string); ok {
			tr.Status = tools.Status(s)
		}
		if raw, err := json.Marshal(m["content"]); err == nil {
			_ = json.Unmarshal(raw, &tr.Content)
		}
		return tr
	}
	return tools.Result{}
}

// 验证分类器已抽到 platform/validation 共享包(ADR 0034 方向);
// 本插件只留薄包装,口径见该包与 policy-completion-audit.md §4.2。
type validationScope = validation.Scope

var (
	strictValidationScopes = validation.StrictScopes
	scopeCoversFile        = validation.ScopeCoversFile
	normalizePath          = validation.NormalizePath
	shellDirArg            = validation.ShellDirArg
	shellWriteTargets      = validation.ShellWriteTargets
	isStrictValidationCmd  = validation.IsStrictCmd
)
