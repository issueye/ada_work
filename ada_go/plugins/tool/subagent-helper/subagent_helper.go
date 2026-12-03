// Package subagenthelper 是 `tool/subagent-helper`:把子代理委派暴露成模型工具。
//
// 档案(agents)是 preset 数据:prompt、模型、工具范围、步数与超时都由配置决定,
// 模型只能选档案名与任务文本,不能改范围/上限。子代理只回摘要,完整 transcript
// 留在子会话;默认不允许再嵌套子代理。
package subagenthelper

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/issueye/ada_go_v2/platform/kernel"
	"github.com/issueye/ada_go_v2/platform/kernel/schema"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/prompts"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	"github.com/issueye/ada_go_v2/plugins/seam/subagent"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// PluginName 是插件 id 与工具来源。
const PluginName = "subagent-helper"

const toolName = "subagent"

const (
	defaultResultChars = 8192
	defaultToolTimeout = 15 * time.Minute
	maxToolTimeout     = 30 * time.Minute
)

type profile struct {
	Description    string      `json:"description,omitempty"`
	Prompt         string      `json:"prompt,omitempty"`
	Model          string      `json:"model,omitempty"`
	TimeoutSeconds int         `json:"timeoutSeconds,omitempty"`
	Tools          tools.Scope `json:"tools,omitempty"`
}

type config struct {
	DefaultAgent      string              `json:"defaultAgent,omitempty"`
	ResultMaxChars    int                 `json:"resultMaxChars,omitempty"`
	MaxTimeoutSeconds int                 `json:"maxTimeoutSeconds,omitempty"`
	Backend           string              `json:"backend,omitempty"`
	Agents            map[string]*profile `json:"agents,omitempty"`
	// InjectPrompt 是否把「什么时候/怎么用」注册成系统提示 section。
	// 缺省 true;显式 false 关闭。
	InjectPrompt *bool `json:"injectPrompt,omitempty"`
	// Prompt 覆盖默认提示正文;为空时按 agents 生成默认说明。
	Prompt string `json:"prompt,omitempty"`
}

type helper struct {
	subagents   *subagent.Registry
	tools       *tools.Registry
	agents      map[string]*profile
	names       []string
	defAgent    string
	resultMax   int
	toolTimeout time.Duration
	backend     string
	inject      bool
	prompt      string
}

// Plugin 返回 subagent-helper:inject tools + subagent(+prompts),
// 注册 `subagent` 工具和默认使用说明 section。
func Plugin() kernel.Plugin {
	return kernel.Func(PluginName, func(ctx *kernel.Context, cfg kernel.Config) (kernel.Dispose, error) {
		reg, err := kernel.Service[*subagent.Registry](ctx, "subagent")
		if err != nil {
			return nil, err
		}
		tr, err := kernel.Service[*tools.Registry](ctx, "tools")
		if err != nil {
			return nil, err
		}
		var conf config
		if err := cfg.Decode(&conf); err != nil {
			return nil, kernel.Fail(kernel.CodeInvalid, "subagent-helper: 解析配置失败: %v", err)
		}
		h, err := newHelper(reg, tr, conf)
		if err != nil {
			return nil, err
		}
		var disposers []kernel.Dispose
		toolDispose, err := tr.Register(h.def())
		if err != nil {
			return nil, err
		}
		disposers = append(disposers, toolDispose)

		if h.inject {
			pr, err := kernel.Service[*prompts.Engine](ctx, "prompts")
			if err != nil {
				_ = toolDispose(context.Background())
				return nil, kernel.Fail(kernel.CodeNotProvider,
					"subagent-helper: injectPrompt 需要 prompts 服务: %v", err)
			}
			promptDispose, err := pr.Section(prompts.Section{
				Key: "subagent", Title: "Subagent", Body: h.prompt,
				Order: 30, Scope: prompts.ScopeSession,
			})
			if err != nil {
				_ = toolDispose(context.Background())
				return nil, err
			}
			disposers = append(disposers, promptDispose)
		}
		return func(c context.Context) error {
			var first error
			for i := len(disposers) - 1; i >= 0; i-- {
				if err := disposers[i](c); err != nil && first == nil {
					first = err
				}
			}
			return first
		}, nil
	}).WithInject("tools", "subagent", "prompts")
}

func newHelper(reg *subagent.Registry, tr *tools.Registry, conf config) (*helper, error) {
	if len(conf.Agents) == 0 {
		return nil, kernel.Fail(kernel.CodeInvalid, "subagent-helper: agents 不能为空")
	}
	h := &helper{
		subagents: reg, tools: tr, agents: map[string]*profile{},
		backend: strings.TrimSpace(conf.Backend),
	}
	for name, p := range conf.Agents {
		if p == nil {
			continue
		}
		h.agents[name] = p
		h.names = append(h.names, name)
	}
	sort.Strings(h.names)
	if h.agents[conf.DefaultAgent] == nil {
		h.defAgent = h.names[0]
	} else {
		h.defAgent = conf.DefaultAgent
	}
	h.resultMax = conf.ResultMaxChars
	if h.resultMax <= 0 {
		h.resultMax = defaultResultChars
	}
	h.inject = conf.InjectPrompt == nil || *conf.InjectPrompt
	h.prompt = strings.TrimSpace(conf.Prompt)
	if h.prompt == "" {
		h.prompt = defaultPrompt(h)
	}
	h.toolTimeout = defaultToolTimeout
	if conf.MaxTimeoutSeconds > 0 {
		h.toolTimeout = time.Duration(conf.MaxTimeoutSeconds) * time.Second
	}
	if h.toolTimeout > maxToolTimeout {
		h.toolTimeout = maxToolTimeout
	}
	return h, nil
}

// defaultPrompt 生成写给模型的「什么时候/怎么用 subagent」说明。
// 它随插件注册成 prompts section,不依赖产品 preset 里另写一段。
func defaultPrompt(h *helper) string {
	var b strings.Builder
	b.WriteString("独立、可并行的子任务用 subagent 委派;不要在父上下文里一边做一边把所有中间过程塞进来。\n")
	b.WriteString("- 什么时候用:只读探索/独立审查、多个互不依赖的调查、任务会产生大量日志或中间结果、需要隔离上下文时。\n")
	b.WriteString("- 什么时候不用:答案只差一步、必须用到父对话里未写进 prompt 的上下文、需要连续多轮追问同一件事时。\n")
	b.WriteString("- 怎么用:description 写一句话任务名;prompt 必须自包含(子代理看不到父对话),写清目标、范围、约束与验收标准;")
	b.WriteString("可用 context 补充文件片段、报错或约束。\n")
	b.WriteString("- 可用档案:")
	for i, name := range h.names {
		if i > 0 {
			b.WriteString("、")
		}
		b.WriteString("`")
		b.WriteString(name)
		b.WriteString("`")
		if desc := strings.TrimSpace(h.agents[name].Description); desc != "" {
			b.WriteString("(")
			b.WriteString(desc)
			b.WriteString(")")
		}
	}
	b.WriteString(";不填 agent 用 `" + h.defAgent + "`。\n")
	b.WriteString("- 子代理只回摘要与用量;完整过程在子会话里。需要更多信息时,重新委派并把新线索放进 prompt/context。\n")
	b.WriteString("- 子代理只做交办的那一段,不会继承父会话的对话或计划;不要让它\"继续刚才的对话\"。")
	return b.String()
}

func (h *helper) def() tools.ToolDef {
	enum := make([]any, 0, len(h.names))
	for _, n := range h.names {
		enum = append(enum, n)
	}
	return tools.ToolDef{
		Name:     toolName,
		Summary:  "委派一个子代理完成独立任务;子代理有独立会话与工具范围,只返回摘要",
		ReadOnly: false,
		Timeout:  h.toolTimeout,
		Source:   PluginName,
		Input: schema.FromMap(map[string]any{
			"type":     "object",
			"required": []any{"description", "prompt"},
			"properties": map[string]any{
				"description": map[string]any{"type": "string", "description": "一句话任务名,用于 UI 与日志"},
				"agent":       map[string]any{"type": "string", "enum": enum, "description": "档案名;缺省 " + h.defAgent},
				"prompt":      map[string]any{"type": "string", "description": "完整任务说明;子代理看不到父对话"},
				"context":     map[string]any{"type": "string", "description": "可选补充数据(片段、约束、验收标准)"},
			},
		}),
		Handler: h.run,
	}
}

type args struct {
	Description string `json:"description"`
	Agent       string `json:"agent"`
	Prompt      string `json:"prompt"`
	Context     string `json:"context"`
}

func (h *helper) run(ctx context.Context, call tools.CallInfo) (tools.Result, error) {
	parent, ok := session.FromContext(ctx)
	if !ok || parent == nil {
		return status(tools.StatusDenied, "子代理需要父会话上下文"), nil
	}
	var in args
	if err := json.Unmarshal(call.Args, &in); err != nil {
		return status(tools.StatusError, "参数解析失败: "+err.Error()), nil
	}
	name := strings.TrimSpace(in.Agent)
	if name == "" {
		name = h.defAgent
	}
	prof, ok := h.agents[name]
	if !ok {
		return status(tools.StatusError, "未知子代理档案: "+name), nil
	}
	if strings.TrimSpace(in.Prompt) == "" {
		return status(tools.StatusError, "prompt 不能为空"), nil
	}
	scope, err := h.scope(ctx, prof.Tools)
	if err != nil {
		return status(tools.StatusError, err.Error()), nil
	}
	prompt := in.Prompt
	if c := strings.TrimSpace(in.Context); c != "" {
		prompt += "\n\n补充上下文:\n" + c
	}
	req := subagent.Request{
		ParentSessionID: parent.ID(), ParentTurnID: call.TurnID, ParentStepID: call.StepID,
		ParentToolCallID: call.ID, Agent: name, Description: in.Description, Prompt: prompt,
		Workspace: parent.Meta().Workspace, Model: prof.Model, PromptSuffix: prof.Prompt,
		Tools: scope, Depth: parent.Meta().Depth + 1,
	}
	if prof.TimeoutSeconds > 0 {
		req.Timeout = time.Duration(prof.TimeoutSeconds) * time.Second
	}
	live := newLiveState(time.Now().UTC(), name, in.Description, prof.Model)
	req.OnUpdate = func(u subagent.Update) { h.applyLive(ctx, call, live, u) }
	res, err := h.subagents.Run(ctx, h.backend, req)
	live.close()
	if err != nil {
		// 后端在「建子会话前」失败时没有可回放的内容;有子会话/回放时把两者一起带回。
		if strings.TrimSpace(res.ChildSessionID) == "" && len(res.Transcript) == 0 {
			return statusErr(err), nil
		}
		res.Error = err.Error()
		if res.Status == "" {
			switch {
			case seamerr.Is(err, seamerr.ErrTimeout):
				res.Status = tools.StatusTimeout
			case seamerr.Is(err, seamerr.ErrDenied):
				res.Status = tools.StatusDenied
			default:
				res.Status = tools.StatusError
			}
		}
	}
	summary := strings.TrimSpace(res.Summary)
	if summary == "" {
		summary = transcriptFallback(res.Transcript)
	}
	if res.Error != "" {
		// 技术错误留在 details;对父模型只说清楚「为什么没完成」,避免把
		// EUNAVAILABLE/context deadline 这类底层串当结论。
		reason := res.Error
		switch res.Status {
		case tools.StatusTimeout:
			reason = "超过运行时限"
		case tools.StatusDenied:
			reason = "被策略拒绝"
		}
		if summary == "" {
			summary = reason
		} else {
			summary += "\n(" + reason + ")"
		}
	}
	if summary == "" {
		summary = "（子代理运行结束，但没有产出文本摘要）"
	}
	text, truncated := clip(summary, h.resultMax)
	if truncated {
		text += fmt.Sprintf("\n…(已截断,子会话: %s)", res.ChildSessionID)
	}
	res.Truncated = truncated

	st := res.Status
	if st == "" {
		if res.Error != "" {
			st = tools.StatusError
		} else {
			st = tools.StatusOK
		}
	}
	prefix := fmt.Sprintf("[%s] %s · %d 步 / %d 次工具", st, name, res.Steps, res.ToolCalls)
	if res.ChildSessionID != "" {
		prefix += " · 子会话 " + res.ChildSessionID
	}
	details, _ := json.Marshal(map[string]any{"subagent": map[string]any{
		"childSessionId": res.ChildSessionID, "agent": name, "description": in.Description,
		"model": res.Model, "status": st, "steps": res.Steps, "toolCalls": res.ToolCalls,
		"usage": res.Usage, "truncated": truncated, "transcript": res.Transcript,
		"error": res.Error, "startedAt": res.Started, "endedAt": res.Ended,
	}})
	var usage *llm.Usage
	if res.Usage.InputTokens != 0 || res.Usage.OutputTokens != 0 || res.Usage.CacheRead != 0 {
		u := res.Usage
		usage = &u
	}
	return tools.Result{
		Status:  st,
		Content: []llm.Block{{Kind: llm.BlockText, Text: prefix + "\n" + text}},
		Details: details,
		Usage:   usage,
	}, nil
}

// liveState 汇总子代理运行期的实时记录。回调可能来自子会话事件与模型
// 增量两条 goroutine,所有字段都由 mu 保护;done 之后迟到的更新一律忽略。
type liveState struct {
	mu sync.Mutex

	childID     string
	model       string
	agent       string
	description string
	started     time.Time

	steps      int
	toolCalls  int
	transcript []subagent.TranscriptEntry
	chars      int
	closed     bool
	lastEmit   time.Time
}

const (
	liveInterval = 200 * time.Millisecond
	// 运行期快照要覆盖一次多步探索的可见过程(实时抽屉直接读它);
	// 最终 Result 另有独立、更大的回放预算。
	maxLiveEntries = 64
	maxLiveChars   = 48 << 10
	// 单条记录的正文/参数上限:一条超大工具结果不该吃掉整个窗口,
	// 否则同一步里后面的记录都会被挤出运行期快照。
	maxLiveEntryText = 8 << 10
	maxLiveEntryArgs = 2 << 10
)

func newLiveState(start time.Time, agent, description, model string) *liveState {
	return &liveState{started: start, agent: agent, description: description, model: model}
}

func (l *liveState) close() {
	l.mu.Lock()
	l.closed = true
	l.mu.Unlock()
}

// applyLive 把一条运行期更新并入快照,并按节流上报。强制类事件(开始/步骤/
// 工具/完整发言)立即上报;token 增量最多每 liveInterval 一次,避免刷屏。
func (h *helper) applyLive(ctx context.Context, call tools.CallInfo, l *liveState, u subagent.Update) {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return
	}
	now := time.Now()
	force := true
	switch u.Kind {
	case "done":
		l.closed = true
		l.mu.Unlock()
		return
	case "start":
		if u.ChildSessionID != "" {
			l.childID = u.ChildSessionID
		}
		if u.Model != "" {
			l.model = u.Model
		}
	case "step":
		if u.Step > l.steps {
			l.steps = u.Step
		}
		// 步数是运行中快照的骨架,不参与节流:新一步开始时卡片与抽屉应立即
		// 从「N 步」变成「N+1 步」,而不是等下一次工具事件顺带刷新。
	case "user":
		l.addLocked(subagent.TranscriptEntry{Kind: "user", Text: u.Text})
	case "assistant_delta":
		force = false
		l.deltaLocked(u.Text)
	case "assistant":
		l.replaceAssistantLocked(u.Text)
	case "tool":
		if u.Status == "running" {
			l.toolCalls++
		}
		l.toolLocked(u)
	case "info":
		l.addLocked(subagent.TranscriptEntry{Kind: "info", Text: u.Text})
	default:
		l.mu.Unlock()
		return
	}
	if !force && now.Sub(l.lastEmit) < liveInterval {
		l.mu.Unlock()
		return
	}
	l.lastEmit = now
	snap := l.snapshotLocked()
	l.mu.Unlock()

	details, _ := json.Marshal(map[string]any{"subagent": map[string]any{
		"childSessionId": snap.childID, "agent": snap.agent, "description": snap.description,
		"model": snap.model, "status": "running", "steps": snap.steps, "toolCalls": snap.toolCalls,
		"startedAt": snap.started, "transcript": snap.transcript,
	}})
	h.tools.ReportProgress(ctx, call,
		fmt.Sprintf("子代理运行中 · %d 步 / %d 次工具", snap.steps, snap.toolCalls), details)
}

type liveSnapshot struct {
	childID, model, agent, description string
	started                            time.Time
	steps, toolCalls                   int
	transcript                         []subagent.TranscriptEntry
}

func (l *liveState) snapshotLocked() liveSnapshot {
	return liveSnapshot{
		childID: l.childID, model: l.model, agent: l.agent, description: l.description,
		started: l.started, steps: l.steps, toolCalls: l.toolCalls,
		transcript: append([]subagent.TranscriptEntry(nil), l.transcript...),
	}
}

func entryChars(e subagent.TranscriptEntry) int {
	return utf8.RuneCountInString(e.Text) + utf8.RuneCountInString(e.Args)
}

// addLocked 追加一条记录,并按预算滑动窗口:保留开头的任务说明与最新的记录,
// 超出条数/字符预算时从最早的过程记录开始丢。窗口不能「放不下就不收」:那样
// 只要前面几条大结果吃满预算,运行期快照就停在最初几步,抽屉看起来不再刷新。
func (l *liveState) addLocked(e subagent.TranscriptEntry) {
	e = clipEntry(e)
	if e.Text == "" && e.Args == "" {
		return
	}
	l.transcript = append(l.transcript, e)
	l.chars += entryChars(e)
	l.trimLocked()
}

// clipEntry 给单条记录套上正文/参数上限;截断只影响运行期快照,最终回放另有预算。
func clipEntry(e subagent.TranscriptEntry) subagent.TranscriptEntry {
	e.Text = clipRunes(e.Text, maxLiveEntryText)
	e.Args = clipRunes(e.Args, maxLiveEntryArgs)
	return e
}

// clipRunes 按字符(不是字节)截断,末尾补省略号避免切坏多字节字符。
func clipRunes(s string, max int) string {
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max]) + "…"
}

// trimLocked 把窗口修剪到预算内。第一条任务说明固定保留,且不计入字符预算;
// 预算只约束会持续变长的过程记录,因此最新一步永远进得来。
func (l *liveState) trimLocked() {
	for len(l.transcript) > 1 {
		if len(l.transcript) <= maxLiveEntries && l.processCharsLocked() <= maxLiveChars {
			return
		}
		drop := 0
		if l.transcript[0].Kind == "user" {
			drop = 1
		}
		// 至少留下任务说明与最新一条:窗口不能把自己修剪空。
		if drop >= len(l.transcript)-1 {
			return
		}
		l.chars -= entryChars(l.transcript[drop])
		l.transcript = append(l.transcript[:drop], l.transcript[drop+1:]...)
	}
}

// processCharsLocked 是不含任务说明的字符数;任务说明只保留一份,不参与滑动。
func (l *liveState) processCharsLocked() int {
	n := l.chars
	if len(l.transcript) > 0 && l.transcript[0].Kind == "user" {
		n -= entryChars(l.transcript[0])
	}
	return n
}

func (l *liveState) deltaLocked(text string) {
	if text == "" {
		return
	}
	if n := len(l.transcript); n > 0 && l.transcript[n-1].Kind == "assistant" {
		// 完整发言已经落地时,迟到的增量不再追加,避免同一段出现两次。
		if l.transcript[n-1].Status != "streaming" {
			return
		}
		if utf8.RuneCountInString(l.transcript[n-1].Text)+utf8.RuneCountInString(text) > maxLiveEntryText {
			return
		}
		l.transcript[n-1].Text += text
		l.chars += utf8.RuneCountInString(text)
		l.trimLocked()
		return
	}
	l.addLocked(subagent.TranscriptEntry{Kind: "assistant", Status: "streaming", Text: text})
}

func (l *liveState) replaceAssistantLocked(text string) {
	if n := len(l.transcript); n > 0 && l.transcript[n-1].Kind == "assistant" &&
		l.transcript[n-1].Status == "streaming" {
		l.chars -= entryChars(l.transcript[n-1])
		l.transcript[n-1] = clipEntry(subagent.TranscriptEntry{Kind: "assistant", Text: text})
		l.chars += entryChars(l.transcript[n-1])
		l.trimLocked()
		return
	}
	l.addLocked(subagent.TranscriptEntry{Kind: "assistant", Text: text})
}

func (l *liveState) toolLocked(u subagent.Update) {
	// 入窗时参数会按 maxLiveEntryArgs 截断,匹配 running 记录也要用同一形态,
	// 否则长参数调用的结果会另起一条,抽屉里出现两条同名工具。
	args := clipRunes(u.Args, maxLiveEntryArgs)
	entry := clipEntry(subagent.TranscriptEntry{
		Kind: "tool", Name: u.Name, Args: u.Args, Status: u.Status, Text: u.Text,
	})
	if u.Status == "running" {
		l.addLocked(entry)
		return
	}
	for i := len(l.transcript) - 1; i >= 0; i-- {
		e := &l.transcript[i]
		if e.Kind == "tool" && e.Name == u.Name && e.Args == args && e.Status == "running" {
			l.chars -= entryChars(*e)
			*e = entry
			l.chars += entryChars(*e)
			l.trimLocked()
			return
		}
	}
	l.addLocked(entry)
}

// scope 把档案的工具范围与父可见集合取交集;P0 不允许再嵌套子代理。
func (h *helper) scope(ctx context.Context, want tools.Scope) (tools.Scope, error) {
	visible, err := h.tools.List(ctx)
	if err != nil {
		return tools.Scope{}, err
	}
	parent := make(map[string]bool, len(visible))
	for _, t := range visible {
		parent[t.Name] = true
	}
	out := tools.Scope{Deny: append([]string(nil), want.Deny...)}
	out.Deny = append(out.Deny, toolName) // 默认禁止递归;嵌套留给后续显式模式
	if len(want.Allow) > 0 {
		for _, name := range want.Allow {
			if !parent[name] {
				return tools.Scope{}, fmt.Errorf("档案工具 %q 不在父可见集合里", name)
			}
			out.Allow = append(out.Allow, name)
		}
	}
	return out, nil
}

// transcriptFallback 在子代理没有返回摘要时,从回放里取最后一段可用进展:
// 优先最后一条助手正文,没有再退到最后一次工具结果。
func transcriptFallback(entries []subagent.TranscriptEntry) string {
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		if e.Kind == "assistant" && strings.TrimSpace(e.Text) != "" {
			s, _ := clip(strings.TrimSpace(e.Text), 2000)
			return s
		}
	}
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		if e.Kind == "tool" && strings.TrimSpace(e.Text) != "" {
			s, _ := clip(strings.TrimSpace(e.Text), 1200)
			return "最后工具结果:\n" + s
		}
	}
	return ""
}

func clip(s string, max int) (string, bool) {
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s, false
	}
	r := []rune(s)
	return string(r[:max]), true
}

func status(st tools.Status, text string) tools.Result {
	return tools.Result{Status: st, Content: []llm.Block{{Kind: llm.BlockText, Text: text}}}
}

func statusErr(err error) tools.Result {
	text := err.Error()
	switch {
	case seamerr.Is(err, seamerr.ErrDenied):
		return status(tools.StatusDenied, text)
	case seamerr.Is(err, seamerr.ErrTimeout):
		return status(tools.StatusTimeout, text)
	default:
		return status(tools.StatusError, text)
	}
}
