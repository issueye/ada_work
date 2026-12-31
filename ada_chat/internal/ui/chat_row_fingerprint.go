package ui

// 消息行输入指纹(卡顿修复批2):行折算读到的全部输入的
// 值拷贝,帧间逐项比对判定缓存命中。字符串比对走内容
// (同底层串指针快路,内容相同的新串 memcmp),都远便宜于
// 重折汇报全文归一化。新增行折算输入时必须同步进指纹,
// 否则缓存行会拿旧值冒充现状(守卫测试见
// frame_perf_batch2_internal_test.go)。

import (
	"slices"
	"time"

	"ada_chat/internal/app"
)

type toolFingerprint struct {
	id, name, args, details, result, source string
	state                                   app.ToolState
	took                                    time.Duration
	open, liveSubagent                      bool
	readOnly                                int8 // -1 未声明/0 false/1 true
	tags                                    []string
	images                                  []app.ImageAttachment
}

type reportFingerprint struct {
	conclusion, qualifier, diffStat, cost string
	shellWrites                           bool
	todos, changes, artifacts             []string
	validation, unfinished, risks         []string
	models                                []string
	checks                                []app.BriefCheck
	extra                                 []app.ReportSection
}

type compactFingerprint struct {
	state, errText           string
	originalCount, keptCount int
	at                       int64
	original                 []compactOrigFingerprint
}

type compactOrigFingerprint struct {
	role       app.Role
	text       string
	conclusion string
	hasReport  bool
}

type rowFingerprint struct {
	// 帧上下文输入。
	sessID, botID                        int
	sessKind, effMode                    string
	userName, assistantName              string
	hasBot                               bool
	botIcon, botColor                    string
	workspace, workbench, appWorkspace   string
	hasSlot                              bool
	slotIDs                              string
	superseded, processOpen, compactOpen bool
	todoHash                             uint64
	nextAt                               int64
	// 消息本体输入。
	id                                   int
	role                                 app.Role
	text, execMode, ack, continueWarning string
	at                                   int64
	failed, ackFallback                  bool
	continueConsumed, consumeTurn        bool
	elapsed, reasoningElapsed            time.Duration
	hasBrief                             bool
	briefGoal                            string
	review                               *app.ReviewInfo
	report                               *reportFingerprint
	recovery                             *app.RunRecovery
	compact                              *compactFingerprint
	planSteps                            []app.TodoStep
	usage                                *app.Usage
	images                               []app.ImageAttachment
	parts                                []app.Part
	tools                                []toolFingerprint
}

func (u *UI) rowFingerprintOf(ctx *rowFoldCtx, index int,
	m *app.Message) *rowFingerprint {
	fp := &rowFingerprint{
		sessID: ctx.sess.ID, botID: ctx.sess.BotID,
		sessKind: ctx.sess.Kind, effMode: ctx.effMode,
		userName: ctx.userName, assistantName: ctx.assistantName,
		hasBot: ctx.hasBot, botIcon: ctx.botIcon, botColor: ctx.botColor,
		workspace: ctx.workspace, workbench: ctx.workbench,
		appWorkspace: u.App.Workspace,
		hasSlot:      ctx.hasSlot, slotIDs: ctx.slotIDs,
		superseded:  ctx.superseded[index],
		processOpen: u.processOpen[m.ID],
		compactOpen: u.compactOpen[m.ID],
		todoHash:    ctx.todoHash,
		id:          m.ID, role: m.Role, text: m.Text,
		execMode: m.ExecMode, ack: m.Ack,
		continueWarning: m.ContinueWarning,
		at:              m.At.UnixNano(),
		failed:          m.Failed, ackFallback: m.AckFallback,
		continueConsumed: m.ContinueConsumed,
		consumeTurn:      m.ConsumeTurn,
		elapsed:          m.Elapsed,
		reasoningElapsed: m.ReasoningElapsed,
	}
	fp.nextAt = ctx.nextAt[index]
	if m.Brief != nil {
		// 行折算只经 ContinuePlan 文本读 Brief.Goal(文本不进
		// 快照,只影响继续层存在性之外的拼装),其余契约字段
		// 不进对话行,不入指纹。
		fp.hasBrief, fp.briefGoal = true, m.Brief.Goal
	}
	if m.Review != nil {
		review := *m.Review
		review.Kinds = slices.Clone(m.Review.Kinds)
		fp.review = &review
	}
	if r := m.Report; r != nil {
		fp.report = &reportFingerprint{
			conclusion: r.Conclusion, qualifier: r.Qualifier,
			diffStat: r.DiffStat, cost: r.Cost,
			shellWrites: r.ShellWrites,
			todos:       slices.Clone(r.Todos),
			changes:     slices.Clone(r.Changes),
			artifacts:   slices.Clone(r.Artifacts),
			validation:  slices.Clone(r.Validation),
			unfinished:  slices.Clone(r.Unfinished),
			risks:       slices.Clone(r.Risks),
			models:      slices.Clone(r.Models),
			checks:      slices.Clone(r.Checks),
			extra:       cloneReportSections(r.Extra),
		}
	}
	if m.Recovery != nil {
		recovery := *m.Recovery
		fp.recovery = &recovery
	}
	if info := m.Compact; info != nil {
		compact := &compactFingerprint{
			state: info.State, errText: info.Error,
			originalCount: info.OriginalCount,
			keptCount:     info.KeptCount,
			at:            info.At.UnixNano(),
		}
		for _, orig := range info.Original {
			if orig == nil {
				compact.original = append(compact.original,
					compactOrigFingerprint{role: -1})
				continue
			}
			of := compactOrigFingerprint{role: orig.Role, text: orig.Text}
			if orig.Report != nil {
				of.hasReport = true
				of.conclusion = orig.Report.Conclusion
			}
			compact.original = append(compact.original, of)
		}
		fp.compact = compact
	}
	if len(m.PlanSteps) > 0 {
		fp.planSteps = make([]app.TodoStep, len(m.PlanSteps))
		for i, st := range m.PlanSteps {
			st.BriefRefs = slices.Clone(st.BriefRefs)
			fp.planSteps[i] = st
		}
	}
	if m.Usage != nil {
		usage := *m.Usage
		fp.usage = &usage
	}
	fp.images = slices.Clone(m.Images)
	fp.parts = slices.Clone(m.Parts)
	if len(m.Tools) > 0 {
		fp.tools = make([]toolFingerprint, len(m.Tools))
		for i, call := range m.Tools {
			if call == nil {
				fp.tools[i].readOnly = -1
				fp.tools[i].state = -1
				continue
			}
			tf := toolFingerprint{
				id: call.ID, name: call.Name, args: call.Args,
				details: call.Details, result: call.Result,
				source: call.Source, state: call.State,
				took: call.Took, open: call.Open,
				liveSubagent: call.LiveSubagent, readOnly: -1,
				tags:   slices.Clone(call.Tags),
				images: slices.Clone(call.Images),
			}
			if call.ReadOnly != nil {
				tf.readOnly = 0
				if *call.ReadOnly {
					tf.readOnly = 1
				}
			}
			fp.tools[i] = tf
		}
	}
	return fp
}

func cloneReportSections(in []app.ReportSection) []app.ReportSection {
	if len(in) == 0 {
		return nil
	}
	out := make([]app.ReportSection, len(in))
	for i, sec := range in {
		sec.Lines = slices.Clone(sec.Lines)
		out[i] = sec
	}
	return out
}

func ptrValueEqual[T comparable](a, b *T) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func reviewEqual(a, b *app.ReviewInfo) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Action == b.Action && a.Written == b.Written &&
		a.SkillsWritten == b.SkillsWritten && a.Reason == b.Reason &&
		slices.Equal(a.Kinds, b.Kinds)
}

func todoStepsEqual(a, b []app.TodoStep) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		x, y := a[i], b[i]
		if x.ID != y.ID || x.Content != y.Content ||
			x.Status != y.Status || x.Priority != y.Priority ||
			x.Acceptance != y.Acceptance || x.Evidence != y.Evidence ||
			!x.UpdatedAt.Equal(y.UpdatedAt) ||
			!slices.Equal(x.BriefRefs, y.BriefRefs) {
			return false
		}
	}
	return true
}

// matches 把存量指纹与当前输入直比(命中路径零分配:不建
// 新指纹、不克隆切片)。字段口径与 rowFingerprintOf 一一
// 对应,改一处必须改另一处。
func (fp *rowFingerprint) matches(u *UI, ctx *rowFoldCtx, index int,
	m *app.Message) bool {
	a := fp
	if a.sessID != ctx.sess.ID || a.botID != ctx.sess.BotID ||
		a.sessKind != ctx.sess.Kind || a.effMode != ctx.effMode ||
		a.userName != ctx.userName || a.assistantName != ctx.assistantName ||
		a.hasBot != ctx.hasBot || a.botIcon != ctx.botIcon ||
		a.botColor != ctx.botColor || a.workspace != ctx.workspace ||
		a.workbench != ctx.workbench || a.appWorkspace != u.App.Workspace ||
		a.hasSlot != ctx.hasSlot || a.slotIDs != ctx.slotIDs ||
		a.superseded != ctx.superseded[index] ||
		a.processOpen != u.processOpen[m.ID] ||
		a.compactOpen != u.compactOpen[m.ID] ||
		a.todoHash != ctx.todoHash || a.nextAt != ctx.nextAt[index] ||
		a.id != m.ID || a.role != m.Role || a.text != m.Text ||
		a.execMode != m.ExecMode || a.ack != m.Ack ||
		a.continueWarning != m.ContinueWarning ||
		a.at != m.At.UnixNano() ||
		a.failed != m.Failed || a.ackFallback != m.AckFallback ||
		a.continueConsumed != m.ContinueConsumed ||
		a.consumeTurn != m.ConsumeTurn || a.elapsed != m.Elapsed ||
		a.reasoningElapsed != m.ReasoningElapsed {
		return false
	}
	if m.Brief == nil {
		if a.hasBrief {
			return false
		}
	} else if !a.hasBrief || a.briefGoal != m.Brief.Goal {
		return false
	}
	if !reviewEqual(a.review, m.Review) ||
		!reportMatches(a.report, m.Report) ||
		!ptrValueEqual(a.recovery, m.Recovery) ||
		!compactMatches(a.compact, m.Compact) ||
		!ptrValueEqual(a.usage, m.Usage) ||
		!todoStepsEqual(a.planSteps, m.PlanSteps) ||
		!slices.Equal(a.images, m.Images) ||
		!slices.Equal(a.parts, m.Parts) ||
		len(a.tools) != len(m.Tools) {
		return false
	}
	for i, call := range m.Tools {
		if !toolMatches(&a.tools[i], call) {
			return false
		}
	}
	return true
}

func reportMatches(a *reportFingerprint, r *app.ExecReport) bool {
	if a == nil || r == nil {
		return a == nil && r == nil
	}
	if a.conclusion != r.Conclusion || a.qualifier != r.Qualifier ||
		a.diffStat != r.DiffStat || a.cost != r.Cost ||
		a.shellWrites != r.ShellWrites ||
		!slices.Equal(a.todos, r.Todos) ||
		!slices.Equal(a.changes, r.Changes) ||
		!slices.Equal(a.artifacts, r.Artifacts) ||
		!slices.Equal(a.validation, r.Validation) ||
		!slices.Equal(a.unfinished, r.Unfinished) ||
		!slices.Equal(a.risks, r.Risks) ||
		!slices.Equal(a.models, r.Models) ||
		!slices.Equal(a.checks, r.Checks) ||
		len(a.extra) != len(r.Extra) {
		return false
	}
	for i := range a.extra {
		if a.extra[i].PluginID != r.Extra[i].PluginID ||
			a.extra[i].Title != r.Extra[i].Title ||
			!slices.Equal(a.extra[i].Lines, r.Extra[i].Lines) {
			return false
		}
	}
	return true
}

func compactMatches(a *compactFingerprint, info *app.CompactInfo) bool {
	if a == nil || info == nil {
		return a == nil && info == nil
	}
	if a.state != info.State || a.errText != info.Error ||
		a.originalCount != info.OriginalCount ||
		a.keptCount != info.KeptCount ||
		a.at != info.At.UnixNano() ||
		len(a.original) != len(info.Original) {
		return false
	}
	for i, orig := range info.Original {
		of := a.original[i]
		if orig == nil {
			if of.role != -1 {
				return false
			}
			continue
		}
		if of.role != orig.Role || of.text != orig.Text {
			return false
		}
		if orig.Report == nil {
			if of.hasReport {
				return false
			}
		} else if !of.hasReport || of.conclusion != orig.Report.Conclusion {
			return false
		}
	}
	return true
}

func toolMatches(a *toolFingerprint, call *app.ToolCall) bool {
	if call == nil {
		return a.state == -1 && a.id == "" && a.name == ""
	}
	readOnly := int8(-1)
	if call.ReadOnly != nil {
		readOnly = 0
		if *call.ReadOnly {
			readOnly = 1
		}
	}
	return a.id == call.ID && a.name == call.Name && a.args == call.Args &&
		a.details == call.Details && a.result == call.Result &&
		a.source == call.Source && a.state == call.State &&
		a.took == call.Took && a.open == call.Open &&
		a.liveSubagent == call.LiveSubagent && a.readOnly == readOnly &&
		slices.Equal(a.tags, call.Tags) &&
		slices.Equal(a.images, call.Images)
}
