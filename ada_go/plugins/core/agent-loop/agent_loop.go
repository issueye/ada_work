// Package agentloop 是 `core/agent-loop`:最小的一轮 agent 循环。
// 它只消费 session/prompts/llm/tools 四个 seam;模型调用、工具执行、会话存储都不在这里实现(seam-api §6)。
package agentloop

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/issueye/ada_go_v2/platform/kernel"
	seamagent "github.com/issueye/ada_go_v2/plugins/seam/agent"
	"github.com/issueye/ada_go_v2/plugins/seam/approval"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	planseam "github.com/issueye/ada_go_v2/plugins/seam/plan"
	"github.com/issueye/ada_go_v2/plugins/seam/prompts"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
	"github.com/issueye/ada_go_v2/plugins/seam/workspace"
)

// PluginName 是插件 id。
const PluginName = "agent-loop"

const (
	DefaultMaxParallelTools    = 4         // 同一步内并行工具上限
	DefaultMaxSteps            = 64        // 单轮模型调用上限;无上限时工具故障可重试上百轮
	DefaultMaxTurnTokens       = 4_000_000 // 单轮折算 Token:未缓存输入+缓存命中×0.1+输出(含子代理)
	DefaultMaxRepeatedFailures = 3         // 同一工具连续同类失败熔断阈值
	progressReminderEvery      = 8         // 连续只读工具步数阈值:插一次推进提醒,不落盘
)

type config struct {
	Model         string `json:"model,omitempty"`
	MaxTokens     int    `json:"maxTokens,omitempty"`
	PromptBudget  int    `json:"promptBudget,omitempty"`
	ContextBudget int    `json:"contextBudget,omitempty"`
	MaxParallel   int    `json:"maxParallelTools,omitempty"`
	// 本轮预算保护:0 用默认值(64 / 4,000,000 / 3),负数关闭;RunOptions 可逐次覆盖。
	MaxSteps            int `json:"maxSteps,omitempty"`
	MaxTurnTokens       int `json:"maxTurnTokens,omitempty"`
	MaxRepeatedFailures int `json:"maxRepeatedFailures,omitempty"`
	// Compact 为 true 时只把 ToolsExpose 里的工具直接写进请求的 tools 列表;其余工具不进 schema,
	// 模型按「工具索引」用 tool_find / tool_exec 访问。这是 preset 决定的策略,走 tool_exec 时各层门禁照常生效。
	Compact bool `json:"toolsCompact,omitempty"`
	// ToolsExpose 是 Compact 时直接暴露的工具名。tool_find / tool_exec 会被自动补上(注册表里有才补):
	// 它们是访问隐藏工具的唯一入口,漏配等于把工具全部锁死,这一条不能交给数据层「记得写对」。
	ToolsExpose []string `json:"toolsExpose,omitempty"`
}

func effectiveLimit(configured, override, fallback int) int {
	v := configured
	if override != 0 {
		v = override
	}
	if v == 0 {
		v = fallback
	}
	if v < 0 {
		return 0
	}
	return v
}

type failureStreak struct {
	signature string
	count     int
}

type guardTrip struct {
	tool   string
	count  int
	status tools.Status
}

type turnGuard struct {
	maxSteps, maxTurnTokens, maxFailures int
	failures                             map[string]failureStreak
	tripped                              *guardTrip
	idle                                 int
	reminder                             string
}

func (g *turnGuard) checkBeforeCall(step int, res TurnResult) error {
	if g.maxSteps > 0 && step > g.maxSteps {
		return seamerr.New(seamerr.ErrLimit, PluginName, fmt.Sprintf("本轮已达到模型调用上限 maxSteps=%d，已中止以避免空转；请检查进展后发送新消息继续", g.maxSteps), false)
	}
	cached := min(res.Usage.CacheRead, res.Usage.InputTokens)
	used := res.Usage.InputTokens - cached + cached/10 + res.Usage.OutputTokens
	if g.maxTurnTokens > 0 && used >= g.maxTurnTokens {
		return seamerr.New(seamerr.ErrLimit, PluginName,
			fmt.Sprintf("本轮累计 Token 已达上限 maxTurnTokens=%d(折算 %d = 未缓存输入 %d + 缓存命中 %d×0.1 + 输出 %d；原始输入 %d)，已中止以避免继续消耗；请压缩范围后发送新消息继续", g.maxTurnTokens, used, res.Usage.InputTokens-cached, cached, res.Usage.OutputTokens, res.Usage.InputTokens), false)
	}
	return nil
}

func failureSignature(tr tools.Result) (string, bool) {
	if tr.Status == tools.StatusOK || tr.Status == "" {
		return "", false
	}
	var parts []string
	for _, b := range tr.Content {
		if b.Kind == llm.BlockText {
			parts = append(parts, b.Text)
		}
	}
	runes := []rune(strings.Join(parts, "\n"))
	runes = runes[:min(len(runes), 512)]
	return string(tr.Status) + "\x00" + string(runes), true
}

func (g *turnGuard) observe(name string, tr tools.Result) {
	if g.maxFailures <= 0 {
		return
	}
	sig, failed := failureSignature(tr)
	if !failed {
		delete(g.failures, name)
		return
	}
	prev := g.failures[name]
	count := 1
	if prev.signature == sig {
		count = prev.count + 1
	}
	g.failures[name] = failureStreak{signature: sig, count: count}
	if count >= g.maxFailures && g.tripped == nil {
		g.tripped = &guardTrip{tool: name, count: count, status: tr.Status}
	}
}

func (g *turnGuard) tripError() error {
	t := g.tripped
	return seamerr.New(seamerr.ErrLimit, PluginName, fmt.Sprintf("工具 %s 连续 %d 次同类失败(最近状态 %s)，已熔断本轮以避免继续消耗 Token；请检查该工具所需的环境/参数，不要原样重试", t.tool, t.count, t.status), false)
}

func (g *turnGuard) progress(calls []llm.ToolCall) {
	g.idle++
	for _, c := range calls {
		if c.Name == "write_file" || c.Name == "edit_file" || c.Name == "tool_exec" {
			g.idle = 0
		}
	}
	g.reminder = ""
	if g.idle > 0 && g.idle%progressReminderEvery == 0 {
		g.reminder = fmt.Sprintf("【推进提醒】已连续 %d 个工具步骤只做调查或校验，尚未写入/修改交付物。若任务需要创建或修改，请基于已有信息立即落盘第一版，再只修真实报错；若无需改动，请直接给出最终结论。停止扫描无关源码、历史日志、编译产物或重复确认同一事实。", g.idle)
	}
}

// Agent 是对外服务值:创建会话并跑一轮。
type Agent struct {
	bus      *kernel.Context
	sessions *session.Registry
	prompts  *prompts.Engine
	llms     *llm.Registry
	tools    *tools.Registry
	conf     config
}

// TurnResult 是一轮的结果。
//
// Usage 是本轮所有模型调用累加(缓存命中率要按整轮算);ContextUsed 取**最后一次**
// 请求的 prompt+completion,代表下一轮请求大致要占的上下文,用于显示占比。
type TurnResult struct {
	TurnID          string    `json:"turnId"`
	Text            string    `json:"text"`
	Steps           int       `json:"steps"`
	ToolCalls       int       `json:"toolCalls"`
	Usage           llm.Usage `json:"usage"`
	LastInputTokens int       `json:"lastInputTokens,omitempty"`
	LastCacheRead   int       `json:"lastCacheRead,omitempty"`
	Model           string    `json:"model,omitempty"`
	ContextWindow   int       `json:"contextWindow,omitempty"`
	ContextUsed     int       `json:"contextUsed,omitempty"`
}

// seamRunner 把 Agent 适配成 seam/agent.Runner,供控制层使用。
type seamRunner struct{ *Agent }

func (r seamRunner) Run(ctx context.Context, sess session.Session, userText string) (seamagent.Result, error) {
	res, err := r.Agent.Run(ctx, sess, userText)
	return seamResult(res, err)
}

// RunImages 必须显式转发:其接收者是 *Agent,值类型 seamRunner 不会自动获得指针方法,漏了控制层会以为不支持图片。
func (r seamRunner) RunImages(ctx context.Context, sess session.Session, userText string, images []seamagent.Image) (seamagent.Result, error) {
	res, err := r.Agent.RunImages(ctx, sess, userText, images)
	return seamResult(res, err)
}

func (r seamRunner) RunScoped(ctx context.Context, sess session.Session, userText string, opts seamagent.RunOptions) (seamagent.Result, error) {
	res, err := r.Agent.RunScoped(ctx, sess, userText, opts)
	return seamResult(res, err)
}

func seamResult(res TurnResult, err error) (seamagent.Result, error) {
	out := seamagent.Result{
		TurnID: res.TurnID, Text: res.Text, Steps: res.Steps, ToolCalls: res.ToolCalls,
		Usage: res.Usage, LastInputTokens: res.LastInputTokens, LastCacheRead: res.LastCacheRead,
		Model: res.Model, ContextWindow: res.ContextWindow, ContextUsed: res.ContextUsed,
	}
	return out, err
}

var (
	_ seamagent.Runner       = seamRunner{}
	_ seamagent.ScopedRunner = seamRunner{}
	_ seamagent.ImageRunner  = seamRunner{}
)

// Open 创建一个新会话。
func (a *Agent) Open(ctx context.Context, meta session.Meta) (session.Session, error) {
	return a.sessions.Open(ctx, "", meta)
}

// Resume 按 id 恢复既有会话(seam/agent.Resumer):要求默认 session provider 实现 session.Resumer(如 session-jsonl 的 OpenID);
// 否则返回 EUNIMPLEMENTED,由调用方决定是否降级,不静默新建会话。
func (a *Agent) Resume(ctx context.Context, id string) (session.Session, error) {
	if id == "" {
		return nil, seamerr.New(seamerr.ErrInvalid, PluginName, "恢复会话需要 id", false)
	}
	p, err := a.sessions.Provider("")
	if err != nil {
		return nil, err
	}
	r, ok := p.(session.Resumer)
	if !ok {
		return nil, seamerr.New(seamerr.ErrUnimplemented, PluginName,
			"session provider 不支持按 id 恢复: "+p.Name(), false)
	}
	return r.OpenID(ctx, id, session.Meta{})
}

// Run 跑一轮:append user → assemble → stream → tools → append turn/end。
func (a *Agent) Run(ctx context.Context, sess session.Session, userText string) (TurnResult, error) {
	return a.run(ctx, sess, userText, nil, seamagent.RunOptions{})
}

// RunImages 是 Run 的带图版本:图片作为 image 内容块与文字一起写进用户消息。
func (a *Agent) RunImages(ctx context.Context, sess session.Session, userText string, images []seamagent.Image) (TurnResult, error) {
	return a.run(ctx, sess, userText, images, seamagent.RunOptions{})
}

// RunScoped 在这一次运行上叠加模型/提示/工具范围/步数限制;不改变全局注册,也不影响同一 agent 的其它会话。
func (a *Agent) RunScoped(ctx context.Context, sess session.Session, userText string, opts seamagent.RunOptions) (TurnResult, error) {
	return a.run(ctx, sess, userText, nil, opts)
}

func (a *Agent) run(ctx context.Context, sess session.Session, userText string, images []seamagent.Image, opts seamagent.RunOptions) (TurnResult, error) {
	if sess == nil {
		return TurnResult{}, fmt.Errorf("agent-loop: session 不能为 nil")
	}
	if userText == "" && len(images) == 0 {
		return TurnResult{}, fmt.Errorf("agent-loop: 用户消息不能为空")
	}
	// 会话上下文:工具/策略需要把控制面事件(计划等)写到正确的会话。
	ctx = session.WithSession(ctx, sess)
	if len(opts.Tools.Allow) > 0 || len(opts.Tools.Deny) > 0 {
		// 子代理范围与父 ctx 的已有范围取交集;Registry 内会再强制一次,tool_exec 这类 meta 工具无法借道越权。
		ctx = tools.WithScope(ctx, opts.Tools)
	}
	// 子代理的审批落回父会话,而不是 RPC client 不认识的子会话 id。
	if parent := sess.Meta().Parent; parent != "" {
		ctx = approval.WithUISession(ctx, parent, originOf(sess))
	}
	// 工作区绑定来自 session.Meta,不另存映射;无绑定由 workspace provider 的 Current 决定,旧 preset 不受影响。
	if id := sess.Meta().Workspace; id != "" {
		ctx = workspace.WithBinding(ctx, workspace.Binding{
			SessionID: sess.ID(), Workspace: workspace.ID(id),
		})
	}
	model, err := a.model(ctx, opts.Model)
	if err != nil {
		return TurnResult{}, err
	}

	prev := sess.Turn()
	turn := session.TurnInfo{
		ID:      fmt.Sprintf("turn-%d", prev.Index+1),
		Index:   prev.Index + 1,
		State:   session.TurnRunning,
		Started: time.Now().UTC(),
	}
	if _, err := sess.Append(session.Event{
		Type: session.TypeTurnStart, TurnID: turn.ID,
		Data: mustJSON(turn), Source: "core/agent-loop",
	}); err != nil {
		return TurnResult{}, err
	}
	blocks := make([]llm.Block, 0, 1+len(images))
	if userText != "" {
		blocks = append(blocks, llm.Block{Kind: llm.BlockText, Text: userText})
	}
	for _, img := range images {
		blocks = append(blocks, llm.Block{
			Kind: llm.BlockImage, MimeType: img.MimeType, Resource: img.Data,
		})
	}
	user := llm.Message{Role: llm.RoleUser, Content: blocks}
	if _, err := sess.Append(session.Event{
		Type: session.TypeUserMessage, TurnID: turn.ID,
		Data: mustJSON(user), Source: "core/agent-loop",
	}); err != nil {
		return TurnResult{}, err
	}

	res := TurnResult{TurnID: turn.ID, Model: model.ID, ContextWindow: model.ContextWindow}
	// 正常结束由模型停止调用工具、工具 Terminate、ctx 取消/报错或上下文预算负责;预算保护只兜底故障/死循环:
	// 调用前检查步数与累计 Token,同工具连续同类失败在结果落盘后熔断。只读空转则由 progress 在请求尾部插临时提醒。
	guard := &turnGuard{failures: map[string]failureStreak{}}
	guard.maxSteps = effectiveLimit(a.conf.MaxSteps, opts.MaxSteps, DefaultMaxSteps)
	guard.maxTurnTokens = effectiveLimit(a.conf.MaxTurnTokens, opts.MaxTurnTokens, DefaultMaxTurnTokens)
	guard.maxFailures = effectiveLimit(a.conf.MaxRepeatedFailures, opts.MaxRepeatedFailures, DefaultMaxRepeatedFailures)
	for step := 1; ; step++ {
		if err := ctx.Err(); err != nil {
			return a.abort(ctx, sess, turn, res, userText, err)
		}
		if err := guard.checkBeforeCall(step, res); err != nil {
			return a.abort(ctx, sess, turn, res, userText, err)
		}
		res.Steps = step

		stepID := fmt.Sprintf("%s/step-%d", turn.ID, step)
		if _, err := sess.Append(session.Event{
			Type: session.TypeStepStart, TurnID: turn.ID, StepID: stepID,
			Data: mustJSON(map[string]any{"index": step}), Source: "core/agent-loop",
		}); err != nil {
			return TurnResult{}, err
		}

		asmInput := prompts.AssembleInput{
			SessionID: sess.ID(), TurnID: turn.ID, StepID: stepID,
			Model: model, Budget: a.conf.PromptBudget,
		}
		if strings.TrimSpace(opts.PromptSuffix) != "" {
			asmInput.Extra = []prompts.Section{{
				Key: "run.extra", Title: "Subagent", Body: opts.PromptSuffix,
				Order: 1000, Scope: prompts.ScopeTurn,
			}}
		}
		asm, err := a.prompts.Assemble(ctx, asmInput)
		if err != nil {
			return a.abort(ctx, sess, turn, res, userText, err)
		}

		if err := a.checkContext(ctx, sess); err != nil {
			return a.abort(ctx, sess, turn, res, userText, err)
		}
		req := llm.Request{
			Model: model.ID, Messages: a.render(sess),
			Tools: a.toolSchemas(ctx), SessionID: sess.ID(), TurnID: turn.ID, StepID: stepID,
			MaxTokens: a.conf.MaxTokens,
		}
		req.Messages = append([]llm.Message{{Role: llm.RoleSystem, Content: []llm.Block{{Kind: llm.BlockText, Text: asm.Text}}}}, req.Messages...)

		if a.bus != nil {
			if v, err := a.bus.Waterfall(ctx, llm.EventRequest, &req); err != nil {
				return a.abort(ctx, sess, turn, res, userText, err)
			} else if r, ok := v.(*llm.Request); ok && r != nil {
				req = *r
			}
		}
		if guard.reminder != "" {
			req.Messages = append(req.Messages, llm.Message{Role: llm.RoleSystem, Content: []llm.Block{{Kind: llm.BlockText, Text: guard.reminder}}})
		}
		provider, err := a.llms.Get("")
		if err != nil {
			return a.abort(ctx, sess, turn, res, userText, err)
		}
		resp, err := provider.Stream(ctx, req, func(d llm.Delta) error {
			if a.bus != nil {
				delta := d
				if _, werr := a.bus.Waterfall(ctx, llm.EventStream, &delta); werr != nil {
					return werr
				}
				d = delta
			}
			if a.bus != nil && d.Text != "" &&
				(d.Kind == llm.DeltaText || d.Kind == llm.DeltaReasoning) {
				// 观察事件:控制层用它做 token 级流式;不是门禁,失败也不影响本轮。
				a.bus.EmitContext(ctx, seamagent.EventDelta, seamagent.DeltaEvent{
					SessionID: sess.ID(), TurnID: turn.ID, StepID: stepID,
					Kind: string(d.Kind), Text: d.Text,
				})
			}
			return nil
		})
		if err != nil {
			if a.bus != nil {
				a.bus.EmitContext(ctx, llm.EventError, err)
			}
			return a.abort(ctx, sess, turn, res, userText, err)
		}
		res.Usage.InputTokens += resp.Usage.InputTokens
		res.Usage.OutputTokens += resp.Usage.OutputTokens
		res.Usage.CacheRead += resp.Usage.CacheRead
		// 最近一次调用的单次用量单独记；本轮的 Usage 是累计值，不能用来算单次命中。
		res.LastInputTokens = resp.Usage.InputTokens
		res.LastCacheRead = resp.Usage.CacheRead
		// 最后一次请求的用量=下一轮请求大致要带上的上下文(含本轮输出)。
		res.ContextUsed = resp.Usage.InputTokens + resp.Usage.OutputTokens
		if a.bus != nil {
			a.bus.EmitContext(ctx, llm.EventResponse, &resp)
			// 用量快照随每次模型调用广播:宿主实时刷新缓存命中率与上下文占比,不用等到整轮结束。
			a.bus.EmitContext(ctx, seamagent.EventUsage, seamagent.UsageEvent{
				SessionID: sess.ID(), TurnID: turn.ID, Step: step,
				Usage: res.Usage, ContextUsed: res.ContextUsed,
				LastInputTokens: res.LastInputTokens, LastCacheRead: res.LastCacheRead,
				ContextWindow: res.ContextWindow, Model: res.Model,
			})
		}

		payload := assistantPayload{Message: resp.Message, ToolCalls: resp.ToolCalls, Usage: resp.Usage}
		payload.Message.ToolCalls = resp.ToolCalls
		if _, err := sess.Append(session.Event{
			Type: session.TypeAssistantMessage, TurnID: turn.ID, StepID: stepID,
			Data: mustJSON(payload), Source: "core/agent-loop",
		}); err != nil {
			return TurnResult{}, err
		}
		res.Text = resp.Message.Text()

		if len(resp.ToolCalls) == 0 {
			if _, err := sess.Append(session.Event{
				Type: session.TypeStepEnd, TurnID: turn.ID, StepID: stepID, Source: "core/agent-loop",
			}); err != nil {
				return TurnResult{}, err
			}
			return a.finish(ctx, sess, turn, res, userText)
		}

		terminate := false
		count, terminated, err := a.runTools(ctx, sess, turn, stepID, resp.ToolCalls, &res, guard)
		if err != nil {
			return TurnResult{}, err
		}
		res.ToolCalls += count
		terminate = terminated
		guard.progress(resp.ToolCalls)
		if _, err := sess.Append(session.Event{
			Type: session.TypeStepEnd, TurnID: turn.ID, StepID: stepID, Source: "core/agent-loop",
		}); err != nil {
			return TurnResult{}, err
		}
		if terminate {
			return a.finish(ctx, sess, turn, res, userText)
		}
		if guard.tripped != nil {
			return a.abort(ctx, sess, turn, res, userText, guard.tripError())
		}
	}
}

type toolOutcome struct {
	call   tools.CallInfo
	result tools.Result
	err    error
}

// runTools 先按调用顺序写 tool/call,再并发执行,最后仍按调用顺序写 tool/result。
//
// 事件顺序固定,模型看到的结果顺序与 tool_calls 顺序一致;并发只发生在执行阶段。
func (a *Agent) runTools(ctx context.Context, sess session.Session, turn session.TurnInfo, stepID string, calls []llm.ToolCall, res *TurnResult, guard *turnGuard) (int, bool, error) {
	infos := make([]tools.CallInfo, len(calls))
	origin := originOf(sess)
	for i, call := range calls {
		infos[i] = tools.CallInfo{
			ID: call.ID, Name: call.Name, Args: call.Args,
			SessionID: sess.ID(), TurnID: turn.ID, StepID: stepID, Origin: origin,
		}
		if _, err := sess.Append(session.Event{
			Type: session.TypeToolCall, TurnID: turn.ID, StepID: stepID,
			Data: mustJSON(infos[i]), Source: "core/agent-loop",
		}); err != nil {
			return 0, false, err
		}
	}

	limit := a.conf.MaxParallel
	if limit <= 0 {
		limit = DefaultMaxParallelTools
	}
	outcomes := make([]toolOutcome, len(calls))
	sem := make(chan struct{}, limit)
	var wg sync.WaitGroup
	for i := range infos {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			outcomes[i].call = infos[i]
			outcomes[i].result, outcomes[i].err = a.tools.Invoke(ctx, infos[i])
		}(i)
	}
	wg.Wait()

	terminate := false
	for i := range outcomes {
		tr := outcomes[i].result
		if outcomes[i].err != nil {
			tr = tools.Result{Status: tools.StatusError, Content: []llm.Block{{Kind: llm.BlockText, Text: outcomes[i].err.Error()}}}
		}
		guard.observe(outcomes[i].call.Name, tr)
		if tr.Terminate {
			terminate = true
		}
		// 工具可以带用量(子代理、MCP 等);计入本轮总和,缓存命中率按整轮算。
		if tr.Usage != nil && res != nil {
			res.Usage.InputTokens += tr.Usage.InputTokens
			res.Usage.OutputTokens += tr.Usage.OutputTokens
			res.Usage.CacheRead += tr.Usage.CacheRead
		}
		if _, err := sess.Append(session.Event{
			Type: session.TypeToolResult, TurnID: turn.ID, StepID: stepID,
			Data: mustJSON(toolPayload{Call: outcomes[i].call, Result: tr}), Source: "core/agent-loop",
		}); err != nil {
			return i, terminate, err
		}
	}
	return len(outcomes), terminate, nil
}

// checkContext 用 turn-stats 投影估算上下文;超预算时尝试 compaction 服务。
// 投影未挂载时保持旧行为。
func (a *Agent) checkContext(ctx context.Context, sess session.Session) error {
	if a.conf.ContextBudget <= 0 {
		return nil
	}
	ts, err := a.stats(sess)
	if err != nil {
		return err
	}
	if ts == nil || ts.TokenCount() <= a.conf.ContextBudget {
		return nil
	}
	if a.bus != nil {
		if raw, ok := a.bus.TryService("compaction"); ok {
			if c, ok := raw.(interface {
				Compact(context.Context, session.Session, any) error
			}); ok {
				if err := c.Compact(ctx, sess, ts); err != nil {
					return err
				}
				ts, err = a.stats(sess)
				if err != nil {
					return err
				}
				if ts != nil && ts.TokenCount() <= a.conf.ContextBudget {
					return nil
				}
			}
		}
	}
	tokens := 0
	if ts != nil {
		tokens = ts.TokenCount()
	}
	return seamerr.New(seamerr.ErrContext, "agent-loop",
		fmt.Sprintf("上下文估算 %d tokens 超过预算 %d", tokens, a.conf.ContextBudget), false)
}

func (a *Agent) stats(sess session.Session) (interface{ TokenCount() int }, error) {
	v, err := sess.Project(session.ProjectionTurnStats)
	if err != nil {
		if seamerr.Is(err, seamerr.ErrUnimplemented) {
			return nil, nil
		}
		return nil, err
	}
	ts, ok := v.(interface{ TokenCount() int })
	if !ok {
		return nil, nil
	}
	return ts, nil
}

func (a *Agent) compactedTo(sess session.Session) uint64 {
	v, err := sess.Project(session.ProjectionTurnStats)
	if err != nil {
		return 0
	}
	if s, ok := v.(interface{ CompactedToSeq() uint64 }); ok {
		return s.CompactedToSeq()
	}
	return 0
}

func (a *Agent) finish(ctx context.Context, sess session.Session, turn session.TurnInfo, res TurnResult, userText string) (TurnResult, error) {
	turn.State = session.TurnDone
	if _, err := sess.Append(session.Event{
		Type: session.TypeTurnEnd, TurnID: turn.ID,
		Data: mustJSON(turn), Source: "core/agent-loop",
	}); err != nil {
		return TurnResult{}, err
	}
	a.emitTurnEnd(ctx, sess, turn, res, userText)
	return res, nil
}

func (a *Agent) abort(ctx context.Context, sess session.Session, turn session.TurnInfo, res TurnResult, userText string, cause error) (TurnResult, error) {
	turn.State = session.TurnAborted
	_, _ = sess.Append(session.Event{
		Type: session.TypeTurnEnd, TurnID: turn.ID,
		Data: mustJSON(turn), Source: "core/agent-loop",
	})
	a.emitTurnEnd(ctx, sess, turn, res, userText)
	return res, cause
}

// turnEndTextLimit 是 EventTurnEnd 里每段文本的字数上限:事件跨 JSON 边界广播,抄整段既违反 AGENTS §5.6
// 也让每个监听者多付一次解码成本;需要全文的插件用 ada:session.history 分页。
const turnEndTextLimit = 4000

// emitTurnEnd 广播一轮结束。它是观察事件:失败不影响这一轮的结果,
// 也不作为任何门禁——门禁只在装饰器/服务方法里。
func (a *Agent) emitTurnEnd(ctx context.Context, sess session.Session, turn session.TurnInfo, res TurnResult, userText string) {
	if a.bus == nil {
		return
	}
	state := string(session.TurnDone)
	if turn.State == session.TurnAborted {
		state = string(session.TurnAborted)
	}
	a.bus.EmitContext(ctx, seamagent.EventTurnEnd, seamagent.TurnEndEvent{
		SessionID:     sess.ID(),
		TurnID:        turn.ID,
		State:         state,
		Model:         res.Model,
		UserText:      clipText(userText, turnEndTextLimit),
		AssistantText: clipText(res.Text, turnEndTextLimit),
		Steps:         res.Steps,
		ToolCalls:     res.ToolCalls,
		Usage:         res.Usage,
	})
}

// clipText 按字数截断,并留下一个「被截断」的标记。
func clipText(s string, limit int) string {
	r := []rune(s)
	if len(r) <= limit {
		return s
	}
	return string(r[:limit]) + "…"
}

func (a *Agent) model(ctx context.Context, override string) (llm.ModelInfo, error) {
	models, err := a.llms.Models(ctx, "")
	if err != nil {
		return llm.ModelInfo{}, err
	}
	pick := override
	if pick == "" {
		pick = a.conf.Model
	}
	for _, m := range models {
		if pick == "" || m.ID == pick {
			return m, nil
		}
	}
	if pick != "" {
		return llm.ModelInfo{ID: pick, ContextWindow: 8192}, nil
	}
	if len(models) > 0 {
		return models[0], nil
	}
	return llm.ModelInfo{}, fmt.Errorf("agent-loop: 没有任何模型")
}

func (a *Agent) toolSchemas(ctx context.Context) []llm.ToolSchema {
	list, err := a.tools.List(ctx)
	if err != nil {
		return nil
	}
	if a.conf.Compact {
		list = compactTools(list, a.conf.ToolsExpose)
	}
	out := make([]llm.ToolSchema, 0, len(list))
	for _, t := range list {
		s := llm.ToolSchema{Name: t.Name, Description: t.Summary}
		if t.Input != nil {
			s.Input = mustJSON(t.Input.Raw())
		}
		out = append(out, s)
	}
	return out
}

// escapeTools 是「访问隐藏工具」的两个入口,Compact 时必须始终暴露。
const (
	findToolName = "tool_find"
	execToolName = "tool_exec"
)

// compactTools 按名单裁剪直接暴露的工具。名单外名称(拼错、插件禁用)直接忽略:
// 自动补 find/exec 不能替数据层兜底到「全都暴露」,否则上下文预算会悄悄退回旧状态。
func compactTools(list []tools.ToolInfo, expose []string) []tools.ToolInfo {
	allow := make(map[string]bool, len(expose)+2)
	for _, name := range expose {
		if strings.TrimSpace(name) != "" {
			allow[strings.TrimSpace(name)] = true
		}
	}
	// find / exec 是唯一入口:名单里没写、但企业里确实注册了,就补上。
	registered := make(map[string]bool, len(list))
	for _, t := range list {
		registered[t.Name] = true
	}
	for _, name := range []string{findToolName, execToolName} {
		if registered[name] {
			allow[name] = true
		}
	}
	out := make([]tools.ToolInfo, 0, len(allow))
	for _, t := range list {
		if allow[t.Name] {
			out = append(out, t)
		}
	}
	return out
}

type assistantPayload struct {
	Message   llm.Message    `json:"message"`
	ToolCalls []llm.ToolCall `json:"toolCalls,omitempty"`
	Usage     llm.Usage      `json:"usage,omitempty"`
}

type toolPayload struct {
	Call   tools.CallInfo `json:"call"`
	Result tools.Result   `json:"result"`
}

// render 把模型可见的会话事件还原成消息;控制面事件被跳过。
func (a *Agent) render(sess session.Session) []llm.Message {
	evs, err := sess.Events(0, 0)
	if err != nil {
		return nil
	}
	out := make([]llm.Message, 0, len(evs))
	boundary := a.compactedTo(sess)
	var latestPlan *planseam.Plan
	for _, ev := range evs {
		// 计划是跨轮状态:即使被压缩边界覆盖,也要注入最新计划,
		// 否则 compaction 之后模型会忘记当前计划。
		if ev.Seq <= boundary && ev.Type != session.TypeCompactSummary && ev.Type != planseam.EventUpdated {
			continue
		}
		switch ev.Type {
		case session.TypeUserMessage:
			var m llm.Message
			if json.Unmarshal(ev.Data, &m) == nil {
				out = append(out, m)
			}
		case session.TypeAssistantMessage:
			var p assistantPayload
			if json.Unmarshal(ev.Data, &p) == nil {
				out = append(out, p.Message)
			}
		case session.TypeToolResult:
			var p toolPayload
			if json.Unmarshal(ev.Data, &p) != nil {
				continue
			}
			blocks := p.Result.Content
			if len(blocks) == 0 {
				blocks = []llm.Block{{Kind: llm.BlockText, Text: "工具失败: " + p.Call.Name}}
			}
			for i := range blocks {
				if blocks[i].Meta == nil {
					blocks[i].Meta = map[string]string{}
				}
				blocks[i].Meta["toolCallId"] = p.Call.ID
				blocks[i].Meta["toolName"] = p.Call.Name
			}
			out = append(out, llm.Message{Role: llm.RoleTool, Content: blocks})
		case session.TypeCompactSummary:
			var text string
			var v map[string]any
			if json.Unmarshal(ev.Data, &v) == nil {
				text, _ = v["summary"].(string)
			}
			if text != "" {
				out = append(out, llm.Message{Role: llm.RoleSystem, Content: []llm.Block{{Kind: llm.BlockText, Text: text}}})
			}
		case planseam.EventUpdated:
			if p, derr := planseam.Decode(ev.Data); derr == nil {
				pp := p
				latestPlan = &pp
			}
		}
	}
	if latestPlan != nil {
		// 只注入最新计划;旧的计划事件不重复出现。
		//
		// 位置:追加到渲染结果的**末尾**,而不是「最后一条 user 消息之前」。
		// 提示词缓存是前缀缓存:计划会被 plan_update 改写,而「最后一条 user」
		// 每轮都换人——放在它前面,每轮开始都要把上一轮整段对话重算;放在末尾,
		// 计划变化只废掉它自己这一小块,前面的 system、工具索引与整段历史继续命中
		// (与 memory-helper 的尾部注入同一约定)。
		out = append(out, llm.Message{
			Role:    llm.RoleSystem,
			Content: []llm.Block{{Kind: llm.BlockText, Text: planseam.Text(*latestPlan)}},
		})
	}
	return out
}

// originOf 标记工具调用来源:根会话是 model,子代理是 subagent:<agent>。
func originOf(sess session.Session) string {
	if sess == nil {
		return "model"
	}
	if agent := sess.Meta().Agent; agent != "" {
		return "subagent:" + agent
	}
	return "model"
}

func mustJSON(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

// Plugin 返回 agent-loop 插件:inject 四个 seam,提供 agent 服务。
func Plugin() kernel.Plugin {
	return kernel.Func(PluginName, func(ctx *kernel.Context, cfg kernel.Config) (kernel.Dispose, error) {
		reg, err := kernel.Service[*session.Registry](ctx, "session")
		if err != nil {
			return nil, err
		}
		pr, err := kernel.Service[*prompts.Engine](ctx, "prompts")
		if err != nil {
			return nil, err
		}
		lm, err := kernel.Service[*llm.Registry](ctx, "llm")
		if err != nil {
			return nil, err
		}
		tl, err := kernel.Service[*tools.Registry](ctx, "tools")
		if err != nil {
			return nil, err
		}
		var conf config
		if err := cfg.Decode(&conf); err != nil {
			return nil, kernel.Fail(kernel.CodeInvalid, "agent-loop: 解析配置失败: %v", err)
		}
		agent := &Agent{bus: ctx, sessions: reg, prompts: pr, llms: lm, tools: tl, conf: conf}
		if _, err := ctx.Provide("agent", agent, kernel.WithVersion(1), kernel.WithKind("object")); err != nil {
			return nil, err
		}
		_, err = ctx.Provide("agent.runner", seamRunner{Agent: agent}, kernel.WithVersion(1), kernel.WithKind("object"))
		return nil, err
	}).WithInject("session", "prompts", "llm", "tools").WithProvide("agent", "agent.runner")
}
