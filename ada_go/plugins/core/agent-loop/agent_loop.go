// Package agentloop 是 `core/agent-loop`:最小的一轮 agent 循环。
// 它只消费 session/prompts/llm/tools 四个 seam;模型调用、工具执行、会话存储都不在这里实现(seam-api §6)。
package agentloop

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"strings"
	"sync"
	"time"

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
	DefaultMaxParallelTools = 4  // 同一步内并行工具上限
	DefaultCompactThreshold = 80 // 模型上下文窗口占用百分比达到该值即自动压缩
)

type config struct {
	Model         string `json:"model,omitempty"`
	MaxTokens     int    `json:"maxTokens,omitempty"`
	PromptBudget  int    `json:"promptBudget,omitempty"`
	ContextBudget int    `json:"contextBudget,omitempty"`
	MaxParallel   int    `json:"maxParallelTools,omitempty"`
	// CompactThreshold 是自动压缩阈值(占模型窗口的百分比);0 用默认 80。
	// ContextBudget 是绝对 Token 阈值覆盖(测试/嵌入用);两者都不限制总调用次数或累计用量。
	CompactThreshold int `json:"compactThreshold,omitempty"`
	// Compact 为 true 时只把 ToolsExpose 里的工具直接写进请求的 tools 列表;其余工具不进 schema,
	// 模型按「工具索引」用 tool_find / tool_exec 访问。这是 preset 决定的策略,走 tool_exec 时各层门禁照常生效。
	Compact bool `json:"toolsCompact,omitempty"`
	// ToolsExpose 是 Compact 时直接暴露的工具名。tool_find / tool_exec 会被自动补上(注册表里有才补):
	// 它们是访问隐藏工具的唯一入口,漏配等于把工具全部锁死,这一条不能交给数据层「记得写对」。
	// 发布/示例 preset 的这份名单来自单一事实源 scripts/tool-expose.json
	// (打包时读取、示例由 tool-expose-gen 生成),不要在 preset 里手写维护。
	ToolsExpose []string `json:"toolsExpose,omitempty"`
}

// Agent 是对外服务值:创建会话并跑一轮。
type Agent struct {
	bus      contract.Context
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
	// 正常结束由模型停止调用工具、Terminate、取消/报错负责；不设调用次数/累计 Token 上限。
	// 回合记账(失败连击提示/写入验证/续跑快照)已下沉
	// policy/completion-audit(下沉批B),循环不自带记账,不熔断、不打回。
	for step := 1; ; step++ {
		if opts.MaxSteps > 0 && step > opts.MaxSteps {
			// 批 W 步数硬限:到限 abort,不无限探索。续跑快照
			// 由 completion-audit 经 abort 的 EventTurnAbort
			// 追加到正文(下沉批B),error 只报到限事实。
			if strings.TrimSpace(res.Text) == "" {
				res.Text = fmt.Sprintf("【步数到限】已达步数上限 %d,阶段结论:", opts.MaxSteps)
			}
			return a.abort(ctx, sess, turn, res, userText, seamerr.New(seamerr.ErrLimit, PluginName,
				fmt.Sprintf("步数到限:已达上限 %d 步。", opts.MaxSteps), false))
		}
		if err := ctx.Err(); err != nil {
			return a.abort(ctx, sess, turn, res, userText, err)
		}
		if err := a.checkContext(ctx, sess, model); err != nil {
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
			// 身份字段恢复(下沉批0 守卫):SessionID/TurnID/StepID
			// 是宿主给这次请求的坐标,下游注入上报(context/injected
			// 等)与 provider 按它归属;Metadata 本步未设。waterfall
			// 插件改写内容/工具面/思考档是本职,改坐标等于伪造
			// 来源——改了也不生效,恢复为组装时的真值。Model 是
			// 路由选择不在此列(策略切模型是既有契约面)。
			req.SessionID, req.TurnID, req.StepID = sess.ID(), turn.ID, stepID
			req.Metadata = nil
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
		res.Usage.ReasoningTokens += resp.Usage.ReasoningTokens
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
			if strings.TrimSpace(res.Text) == "" {
				// 无正文不冒充成功:【未完成】 前缀是 subagent-local 转失败的跨模块契约
				// 信号,保留在循环内;具体完成核对小结由 policy/completion-audit 经
				// finish 的 EventTurnFinalize waterfall 追加。
				res.Text = "【未完成】本轮无正文产出(只有思考或流被截断),任务未完成。"
			}
			return a.finish(ctx, sess, turn, res, userText)
		}

		count, terminated, err := a.runTools(ctx, sess, turn, stepID, resp.ToolCalls, &res)
		if err != nil {
			return TurnResult{}, err
		}
		res.ToolCalls += count
		terminate := terminated
		if _, err := sess.Append(session.Event{
			Type: session.TypeStepEnd, TurnID: turn.ID, StepID: stepID, Source: "core/agent-loop",
		}); err != nil {
			return TurnResult{}, err
		}
		if terminate {
			if strings.TrimSpace(res.Text) == "" {
				// Terminate 工具收尾同样无正文不冒充成功:与无工具
				// 收尾同口径加【未完成】兜底,否则空正文会被完成
				// 核对小结包装成「剩余:无」。
				res.Text = "【未完成】本轮无正文产出(工具 terminate 收尾,无结论正文),任务未完成。"
			}
			return a.finish(ctx, sess, turn, res, userText)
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
func (a *Agent) runTools(ctx context.Context, sess session.Session, turn session.TurnInfo, stepID string, calls []llm.ToolCall, res *TurnResult) (int, bool, error) {
	infos := make([]tools.CallInfo, len(calls))
	origin := originOf(sess)
	for i, call := range calls {
		// 语义 tag/readOnly/source 快照随 tool/call 事件透传宿主
		// (批 4+评审修复):汇报判定认声明不认工具名猜测,自报
		// 验证标来源、非只读保守记副作用;未注册工具快照为空/
		// 未知,宿主按内置默认兜底不猜。
		tags, readOnly, source := a.tools.SnapshotOf(call.Name)
		infos[i] = tools.CallInfo{
			ID: call.ID, Name: call.Name, Args: call.Args,
			SessionID: sess.ID(), TurnID: turn.ID, StepID: stepID, Origin: origin,
			Tags: tags, ReadOnly: readOnly, Source: source,
			// 批量序号(下沉批B):Registry 据此把 post-execute/
			// tools/result 观察按调用顺序串行,记账顺序与串行等价。
			Seq: i + 1, BatchSize: len(calls),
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
	// 所有工具(含 policy/robot-tool-face 注册的 declare_short_task)统一经
	// 注册表并发执行;工具面收窄/展开只改后续请求的 schema 列表,不在此特判。
	sem := make(chan struct{}, limit)
	var wg sync.WaitGroup
	// 按调用顺序在主协程占并行槽再启动(下沉批B):已启动集合
	// 恒为序号前缀,顺序门控等的前序必已启动,不与并行上限
	// 互锁(后序先占槽又在门控等未启动前序会死锁)。占槽等待
	// 中 ctx 取消则剩余调用不占槽直调 Invoke,由其入场取消
	// 路径推进门控并回取消错误。
	for i := range infos {
		select {
		case sem <- struct{}{}:
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				defer func() { <-sem }()
				outcomes[i].call = infos[i]
				outcomes[i].result, outcomes[i].err = a.tools.Invoke(ctx, infos[i])
			}(i)
		case <-ctx.Done():
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				outcomes[i].call = infos[i]
				outcomes[i].result, outcomes[i].err = a.tools.Invoke(ctx, infos[i])
			}(i)
		}
	}
	wg.Wait()

	terminate := false
	for i := range outcomes {
		tr := outcomes[i].result
		if outcomes[i].err != nil {
			tr = tools.Result{Status: tools.StatusError, Content: []llm.Block{{Kind: llm.BlockText, Text: outcomes[i].err.Error()}}}
		}
		// 换策略提示已由 completion-audit 在 post-execute 附到
		// 结果 Content(下沉批B),此处原样落盘。
		if tr.Terminate {
			terminate = true
		}
		// 工具可以带用量(子代理、MCP 等);计入本轮总和,缓存命中率按整轮算。
		if tr.Usage != nil && res != nil {
			res.Usage.InputTokens += tr.Usage.InputTokens
			res.Usage.OutputTokens += tr.Usage.OutputTokens
			res.Usage.CacheRead += tr.Usage.CacheRead
			res.Usage.ReasoningTokens += tr.Usage.ReasoningTokens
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

func (a *Agent) contextBudget(model llm.ModelInfo) int {
	if a.conf.ContextBudget > 0 {
		return a.conf.ContextBudget
	}
	pct := a.conf.CompactThreshold
	if pct <= 0 {
		pct = DefaultCompactThreshold
	}
	if pct > 100 {
		pct = 100
	}
	if model.ContextWindow <= 0 {
		return 0
	}
	return model.ContextWindow * pct / 100
}

// checkContext 用实时上下文估算判断是否达到模型窗口阈值；达到即自动调用 compaction，
// 压缩后仍放不下才返回 ECONTEXT；不限制调用次数或累计 Token。
func (a *Agent) checkContext(ctx context.Context, sess session.Session, model llm.ModelInfo) error {
	budget := a.contextBudget(model)
	if budget <= 0 {
		return nil
	}
	ts, err := a.stats(sess)
	if err != nil {
		return err
	}
	if ts == nil || ts.TokenCount() < budget {
		return nil
	}
	if a.bus != nil {
		if raw, ok := a.bus.TryService("compaction"); ok {
			if c, ok := raw.(interface {
				Compact(context.Context, session.Session, any) error
			}); ok {
				before := a.compactedTo(sess)
				if err := c.Compact(ctx, sess, ts); err != nil {
					return err
				}
				// 边界推进了才算真压缩:上报宿主清记忆注入哈希,
				// 下一轮重注入常驻记忆(早期块已被折叠)。观察事件,
				// 不是门禁;没推进(无事可压)不发,免得每轮误清。
				if after := a.compactedTo(sess); after > before {
					a.bus.EmitContext(ctx, seamagent.EventCompacted, seamagent.CompactedEvent{
						SessionID: sess.ID(), UpTo: after,
					})
				}
				ts, err = a.stats(sess)
				if err != nil {
					return err
				}
				if ts == nil || ts.TokenCount() < budget {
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
		fmt.Sprintf("上下文估算 %d tokens 达到自动压缩阈值 %d(模型窗口 %d)，未能压缩到阈值以下", tokens, budget, model.ContextWindow), false)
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

// enforceFinalizeAppend 强制收尾 waterfall 只许在原文后纯追加：
// 返回文本必须以循环原文为前缀，否则整段回退原文（合法追加部分一并
// 丢弃，不做子串挽救）。第三方插件可任意 priority 注册该 waterfall，
// 若整段采纳其 Text，可剥掉空正文【未完成】前缀使失败子代理被报成功
// （subagent-local 靠前缀判失败），或伪造【完成核对】剩余:无。原文为
// 空白时同样不采纳追加——无正文轮次的【未完成】兜底在 finish 前已
// 写入，空白原文只可能来自 terminate 等异常路径，保守回退。
func enforceFinalizeAppend(orig, candidate string) (string, bool) {
	if strings.TrimSpace(orig) == "" {
		return orig, candidate == orig
	}
	return enforceAppend(orig, candidate)
}

// enforceAppend 报告 candidate 是否 orig 的纯追加(aborts 空
// 原文时追加续跑快照是正当形态,空前缀恒成立)。
func enforceAppend(orig, candidate string) (string, bool) {
	if strings.HasPrefix(candidate, orig) {
		return candidate, true
	}
	return orig, false
}

func (a *Agent) finish(ctx context.Context, sess session.Session, turn session.TurnInfo, res TurnResult, userText string) (TurnResult, error) {
	if strings.TrimSpace(res.Text) == "" {
		// 安全网:任何收尾路径空正文都加【未完成】兜底(无工具/
		// terminate 路径已带快照先行写入,这里只兜未来新路径)。
		res.Text = "【未完成】本轮无正文产出(只有思考或流被截断),任务未完成。"
	}
	// 收尾小结扩展点(policy/completion-audit 等):只许在原文后追加小结,
	// 不改回合结局。waterfall 失败只记 warn,不把已完成的轮次变成
	// 失败;只采纳 Text 字段,Usage/Steps 等记账数字始终以循环账本
	// 为准;Text 也只采纳纯追加形态(enforceFinalizeAppend),篡改
	// 原文(含剥【未完成】前缀)整段回退并记 warn。监听者失败/超时
	// 时若已把小结原地追加到输入对象(completion-audit 口径),仍
	// 采纳该纯追加,不让任一监听者失败连带吞掉小结。
	if a.bus != nil {
		in, _ := seamResult(res, nil)
		if v, err := a.bus.Waterfall(ctx, seamagent.EventTurnFinalize, &in); err != nil {
			a.bus.Log().Warn("agent/turn-finalize waterfall 失败,保留原收尾文本与已追加小结", "err", err)
			if text, ok := enforceFinalizeAppend(res.Text, in.Text); ok {
				res.Text = text
			}
		} else if out, ok := v.(*seamagent.Result); ok && out != nil {
			if text, ok := enforceFinalizeAppend(res.Text, out.Text); ok {
				res.Text = text
			} else {
				a.bus.Log().Warn("agent/turn-finalize 返回文本不是原文的纯追加,整段回退原文")
			}
		}
	}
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
	// abort/到限小结扩展点(下沉批B):只许纯追加续跑快照等
	// 文本,不改结局;口径与 finish 的 finalize 相同,ctx 去
	// 取消免监听者一出生就 Done。
	if a.bus != nil {
		reason := seamagent.AbortReasonAbort
		if seamerr.Is(cause, seamerr.ErrLimit) {
			reason = seamagent.AbortReasonLimit
		}
		in, _ := seamResult(res, nil)
		ev := seamagent.AbortEvent{Result: &in, Reason: reason}
		wctx := session.WithSession(context.WithoutCancel(ctx), sess)
		if v, err := a.bus.Waterfall(wctx, seamagent.EventTurnAbort, &ev); err != nil {
			a.bus.Log().Warn("agent/turn-abort waterfall 失败,保留原收尾文本与已追加小结", "err", err)
			if text, ok := enforceAppend(res.Text, in.Text); ok {
				res.Text = text
			}
		} else if out, ok := v.(*seamagent.AbortEvent); ok && out != nil && out.Result != nil {
			if text, ok := enforceAppend(res.Text, out.Result.Text); ok {
				res.Text = text
			} else {
				a.bus.Log().Warn("agent/turn-abort 返回文本不是原文的纯追加,整段回退原文")
			}
		}
	}
	turn.State = session.TurnAborted
	// 终止原因随 turn/end 落盘(截断):子会话失败后只看会话
	// 文件就能定位上游错误/取消/到限,不靠宿主内存里的 error。
	if cause != nil {
		turn.Error = clipText(cause.Error(), 2000)
	}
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
//
// 必须去掉取消:中止轮次的 ctx 已被用户停止取消,若原样透传,内核给监听器
// 的子上下文一出生就 Done,select 与监听器 goroutine 竞态——后台监听
// (retrospect 只做 JSON 拷贝+入队)还没跑就被误报 ETIMEOUT(2s)。
// 回顾的 LLM 调用本就在后台任务预算(120s)里,不占监听同步路径。
func (a *Agent) emitTurnEnd(ctx context.Context, sess session.Session, turn session.TurnInfo, res TurnResult, userText string) {
	if a.bus == nil {
		return
	}
	state := string(session.TurnDone)
	if turn.State == session.TurnAborted {
		state = string(session.TurnAborted)
	}
	a.bus.EmitContext(context.WithoutCancel(ctx), seamagent.EventTurnEnd, seamagent.TurnEndEvent{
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
		// 未知模型窗口回退不伪造(下沉批0):ContextWindow=0
		// 表示未知,压缩预算/用量占比按未知处理;伪造 8192 会
		// 让大窗口模型被误判满格、提前压缩。
		return llm.ModelInfo{ID: pick}, nil
	}
	if len(models) > 0 {
		return models[0], nil
	}
	return llm.ModelInfo{}, fmt.Errorf("agent-loop: 没有任何模型")
}

// toolSchemas 组装本步基础请求工具面(注册表 List + compact 暴露名单裁剪)。
// 机器人模式等模式面收窄由 policy/robot-tool-face 在 llm/request waterfall
// 里改写 req.Tools,循环本身不内置模式业务。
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
			// 只认 bridge/plan 写入的计划(seam 契约验 Source)。
			if ev.Source != planseam.EventSource {
				continue
			}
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
		// 角色用 user 不用 system:不少网关把所有 system 消息合并提到头部,
		// 尾部 system 段被提起后每次 plan_update 都废掉整段历史缓存
		// (2026-12-26 实测 plan 事件后下一步 97% 命中骤降到约 6k token)。
		out = append(out, llm.Message{
			Role:    llm.RoleUser,
			Content: []llm.Block{{Kind: llm.BlockText, Text: "【系统注入·当前计划】\n" + planseam.Text(*latestPlan)}},
		})
	}
	// 出站前修复 tool_calls/结果配对(inject 插队、中止缺结果、压缩孤儿、
	// 空/重复 id):配对坏一条,端点整请求 400 整轮中断。见 history_repair.go。
	return repairToolPairing(out)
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
func Plugin() contract.Plugin {
	return contract.Func(PluginName, func(ctx contract.Context, cfg contract.Config) (contract.Dispose, error) {
		reg, err := contract.Service[*session.Registry](ctx, "session")
		if err != nil {
			return nil, err
		}
		pr, err := contract.Service[*prompts.Engine](ctx, "prompts")
		if err != nil {
			return nil, err
		}
		lm, err := contract.Service[*llm.Registry](ctx, "llm")
		if err != nil {
			return nil, err
		}
		tl, err := contract.Service[*tools.Registry](ctx, "tools")
		if err != nil {
			return nil, err
		}
		var conf config
		if err := cfg.Decode(&conf); err != nil {
			return nil, contract.Fail(contract.CodeInvalid, "agent-loop: 解析配置失败: %v", err)
		}
		agent := &Agent{bus: ctx, sessions: reg, prompts: pr, llms: lm, tools: tl, conf: conf}
		if _, err := ctx.Provide("agent", agent, contract.WithVersion(1), contract.WithKind("object")); err != nil {
			return nil, err
		}
		_, err = ctx.Provide("agent.runner", seamRunner{Agent: agent}, contract.WithVersion(1), contract.WithKind("object"))
		return nil, err
	}).WithInject("session", "prompts", "llm", "tools").WithProvide("agent", "agent.runner")
}
