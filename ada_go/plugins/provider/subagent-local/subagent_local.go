// Package subagentlocal 是 `provider/subagent-local`:在进程内把子代理
// 跑成一个独立 session 的 agent-loop 第二轮。
//
// 它不创建进程、不越过 caps/workspace/approval:子会话继承父工作区,
// 工具范围由 agent.RunScoped 放进 ctx 后由 tools.Registry 强制。
package subagentlocal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	seamagent "github.com/issueye/ada_go_v2/plugins/seam/agent"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	planseam "github.com/issueye/ada_go_v2/plugins/seam/plan"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	"github.com/issueye/ada_go_v2/plugins/seam/subagent"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

const (
	// 回放预算:够长到覆盖一次多步探索(29 次工具/18 步),又不至于把 details
	// 撑到影响 RPC 行与 state.json。超出时保留最近的记录并在开头说明。
	maxTranscriptEntries = 256
	maxTranscriptChars   = 128 << 10
	maxTranscriptEntry   = 8 << 10
)

// PluginName 是后端名(也是插件 id)。
const PluginName = "subagent-local"

const (
	// defaultMaxSteps 子代理步数上限默认值:分析类长任务需要较长
	// 调研时间,限额只作防失控兜底而非强限制(档案 maxSteps 可配,
	// 负数不限)。
	defaultMaxSteps      = 120
	defaultMaxDepth      = 1
	defaultMaxConcurrent = 2
	defaultTimeout       = 1800 * time.Second // 子代理默认 30 分钟,分析类长任务不强限,档案可调小
	maxTimeout           = 30 * time.Minute
	titleLimit           = 48
)

type config struct {
	MaxDepth             int `json:"maxDepth,omitempty"`
	MaxConcurrent        int `json:"maxConcurrent,omitempty"`
	DefaultTimeoutSecond int `json:"defaultTimeoutSeconds,omitempty"`
	DefaultMaxSteps      int `json:"defaultMaxSteps,omitempty"`
	MaxTimeoutSecond     int `json:"maxTimeoutSeconds,omitempty"`
}

type backend struct {
	runner   seamagent.ScopedRunner
	sessions *session.Registry
	// subs 是 seam 注册表:子会话建好后登记 steer 注入端点
	// (批3),排队期积压的 steer 在此 flush 进子会话。
	subs *subagent.Registry
	bus  contract.Context
	sem  chan struct{}
	conf config
}

// Plugin 返回 subagent-local:inject subagent/session/agent.runner,
// 并在 subagent 注册表里注册自己。
func Plugin() contract.Plugin {
	return contract.Func(PluginName, func(ctx contract.Context, cfg contract.Config) (contract.Dispose, error) {
		reg, err := contract.Service[*subagent.Registry](ctx, "subagent")
		if err != nil {
			return nil, err
		}
		sessions, err := contract.Service[*session.Registry](ctx, "session")
		if err != nil {
			return nil, err
		}
		runner, err := contract.Service[seamagent.ScopedRunner](ctx, "agent.runner")
		if err != nil {
			return nil, err
		}
		var conf config
		if err := cfg.Decode(&conf); err != nil {
			return nil, contract.Fail(contract.CodeInvalid, "subagent-local: 解析配置失败: %v", err)
		}
		normalize(&conf)
		b := &backend{
			runner:   runner,
			sessions: sessions,
			subs:     reg,
			bus:      ctx,
			sem:      make(chan struct{}, conf.MaxConcurrent),
			conf:     conf,
		}
		return reg.Register(b)
	}).WithInject("subagent", "session", "agent.runner")
}

func normalize(c *config) {
	if c.MaxDepth < 0 {
		c.MaxDepth = 0
	}
	if c.MaxDepth == 0 {
		c.MaxDepth = defaultMaxDepth
	}
	if c.MaxConcurrent <= 0 {
		c.MaxConcurrent = defaultMaxConcurrent
	}
	if c.DefaultTimeoutSecond <= 0 {
		c.DefaultTimeoutSecond = int(defaultTimeout / time.Second)
	}
	if c.MaxTimeoutSecond <= 0 || c.MaxTimeoutSecond > int(maxTimeout/time.Second) {
		c.MaxTimeoutSecond = int(maxTimeout / time.Second)
	}
	if c.DefaultMaxSteps == 0 {
		c.DefaultMaxSteps = defaultMaxSteps
	}
}

// Name 实现 subagent.Backend。
func (b *backend) Name() string { return PluginName }

// Run 实现 subagent.Backend:开子 session,按请求的超时/范围跑一轮。
func (b *backend) Run(ctx context.Context, req subagent.Request) (subagent.Result, error) {
	if req.ParentSessionID == "" || strings.TrimSpace(req.Prompt) == "" {
		return subagent.Result{}, seamerr.New(seamerr.ErrInvalid, PluginName, "缺少父会话或 prompt", false)
	}
	if req.Depth > b.conf.MaxDepth {
		return subagent.Result{Status: tools.StatusDenied, Error: "子代理深度超过上限"},
			seamerr.New(seamerr.ErrDenied, PluginName,
				fmt.Sprintf("子代理深度 %d 超过上限 %d", req.Depth, b.conf.MaxDepth), false)
	}
	select {
	case b.sem <- struct{}{}:
		defer func() { <-b.sem }()
	case <-ctx.Done():
		return subagent.Result{Status: tools.StatusTimeout, Error: "等待子代理并发槽位时取消"}, ctx.Err()
	}

	started := time.Now().UTC()
	child, err := b.resolveChild(ctx, req)
	if err != nil {
		return subagent.Result{Status: tools.StatusError, Error: err.Error(), Started: started, Ended: time.Now().UTC()}, err
	}
	// 范围落盘:桌面抽屉直发子会话时 agent-control 据此按档案范围
	// 续跑,不因续聊放宽工具面。续派旧子会话也补写,之后抽屉可直发。
	recordScope(child, req)

	timeout := b.timeout(req.Timeout)
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// steer 通道(批3):子会话建好即登记注入端点,用户运行中
	// 发的消息 append 成 user 事件,子代理下一步组装时读到
	// (与 session.inject 同机制)。closed 在 RunScoped 返回
	// 后置位:迟到 steer 明示失败,不写进已结束的子会话冒充
	// 送达。排队期积压的 steer 先 flush,写失败记进结果明示。
	var steerMu sync.Mutex
	steerClosed := false
	appendSteer := func(text string) error {
		steerMu.Lock()
		defer steerMu.Unlock()
		if steerClosed {
			return seamerr.New(seamerr.ErrInvalid, PluginName,
				"子代理已结束,消息未送达;可续派同一子会话", false)
		}
		msg := llm.Message{Role: llm.RoleUser, Content: []llm.Block{
			{Kind: llm.BlockText, Text: "【用户补充/纠正】\n" + text},
		}}
		data, err := json.Marshal(msg)
		if err != nil {
			return err
		}
		_, err = child.Append(session.Event{
			Type: session.TypeUserMessage, Data: data, Source: "subagent.steer",
		})
		return err
	}
	var steerNote string
	if b.subs != nil && req.HandleID != "" {
		for _, pending := range b.subs.BindChild(req.HandleID, child.ID(), appendSteer) {
			if err := appendSteer(pending); err != nil {
				steerNote = "排队期补充消息写入子会话失败:" + err.Error()
			}
		}
	}
	defer func() {
		steerMu.Lock()
		steerClosed = true
		steerMu.Unlock()
	}()

	// 实时回调在子会话写事件/模型增量时触发,让宿主在子代理结束前就能展开查看。
	// 它只观察,不影响执行;done 之后迟到的更新由调用方忽略。
	stopWatch := b.watch(runCtx, child, req)
	maxSteps := req.MaxSteps
	if maxSteps == 0 {
		maxSteps = b.conf.DefaultMaxSteps
	}
	out, runErr := b.runner.RunScoped(runCtx, child, req.Prompt, seamagent.RunOptions{
		Model: req.Model, PromptSuffix: req.PromptSuffix, Tools: req.Tools, MaxSteps: maxSteps,
	})
	// 先停订阅(它会把排队的事件发完),再发 done:运行期快照不能因为
	// 队列里还有事件就被 done 抢先关掉。
	stopWatch()
	if req.OnUpdate != nil {
		req.OnUpdate(subagent.Update{Kind: "done", ChildSessionID: child.ID()})
	}
	res := subagent.Result{
		ChildSessionID: child.ID(),
		Status:         tools.StatusOK,
		Summary:        out.Text,
		Model:          out.Model,
		Steps:          out.Steps,
		ToolCalls:      out.ToolCalls,
		Usage:          out.Usage,
		Transcript:     transcriptOf(child),
		PlanSteps:      planStepsOf(child),
		Started:        started,
		Ended:          time.Now().UTC(),
	}
	res.Note = steerNote
	if runErr != nil {
		res.Error = runErr.Error()
		switch {
		case errors.Is(runErr, context.DeadlineExceeded), seamerr.Is(runErr, seamerr.ErrTimeout):
			res.Status = tools.StatusTimeout
		case errors.Is(runErr, context.Canceled), seamerr.Is(runErr, seamerr.ErrCanceled):
			// 单独停止子代理/父轮取消(批3):明示 stopped,
			// 不冒充失败,桌面据此标已中断可续派。
			res.Status = tools.Status("stopped")
		case seamerr.Is(runErr, seamerr.ErrDenied):
			res.Status = tools.StatusDenied
		default:
			res.Status = tools.StatusError
		}
	}
	// 超时/失败时模型往往还没产出最终正文;用回放里的最后进展补一个摘要,
	// 否则父代理只拿到一行错误,无法基于已完成的部分继续。
	if strings.TrimSpace(res.Summary) == "" {
		if last := transcriptFallback(res.Transcript); last != "" {
			res.Summary = last
		}
	}
	// 无正文收尾(只有思考/流截断)不冒充成功:agent-loop 以
	// 【未完成】正文正常 finish,子代理层转失败+阶段结论,
	// 否则父轮/收件箱把未完成当完成汇报。
	if runErr == nil && strings.HasPrefix(strings.TrimSpace(res.Summary), "【未完成】") {
		res.Status = tools.StatusError
		res.Error = "子代理无正文产出(只有思考或流被截断),任务未完成"
		runErr = errors.New(res.Error)
	}
	if runErr != nil {
		// 一切非正常收尾都回阶段结论(批 W 先做超时/到限,现
		// 扩到失败/中断/拒绝):此前通用失败的 Summary 是最后
		// 一步的中间文本(「我来验证…」),盖过 Error 被汇报成
		// 像思考泄漏的结论,真实原因反而看不到。阶段结论=
		// 状态+步数/工具+原因,最后进展明确标注非结论。
		verb := "失败"
		switch {
		case res.Status == tools.StatusTimeout:
			verb = "超时"
		case seamerr.Is(runErr, seamerr.ErrLimit):
			verb = "步数到限"
		case res.Status == tools.Status("stopped"):
			verb = "已中断"
		case res.Status == tools.StatusDenied:
			verb = "被拒绝"
		}
		progress := strings.TrimSpace(res.Summary)
		progress = strings.TrimPrefix(progress, "【阶段结论】")
		progress = strings.TrimPrefix(progress, "【步数到限】")
		progress = strings.TrimPrefix(progress, "【未完成】")
		progress = strings.TrimSpace(progress)
		if res.Status == tools.StatusTimeout || seamerr.Is(runErr, seamerr.ErrLimit) {
			res.Limited = true
		}
		res.StageConclusion = fmt.Sprintf("子代理%s:%d 步/%d 次工具。原因:%s",
			verb, res.Steps, res.ToolCalls, clipRunes(res.Error, 500))
		if progress != "" {
			res.StageConclusion += "\n最后进展(非结论):" + progress
		} else {
			res.StageConclusion += "\n暂无可用进展,请缩小任务重新委派或父代理直接收敛给结论。"
		}
		res.Summary = "【阶段结论】" + res.StageConclusion
	}
	return res, nil
}

// transcriptFallback 从回放里挑一段还能用的进展:优先最后一条助手正文,
// 没有再退到最后一次工具结果。它只用于摘要缺失的降级路径。
func transcriptFallback(entries []subagent.TranscriptEntry) string {
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		if e.Kind == "assistant" && strings.TrimSpace(e.Text) != "" {
			return clipRunes(strings.TrimSpace(e.Text), 2000)
		}
	}
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		if e.Kind == "tool" && strings.TrimSpace(e.Text) != "" {
			return "最后工具结果:\n" + clipRunes(strings.TrimSpace(e.Text), 1200)
		}
	}
	return ""
}

func (b *backend) openChild(ctx context.Context, req subagent.Request) (session.Session, error) {
	title := "子代理 · " + req.Agent
	if d := clipRunes(strings.TrimSpace(req.Description), titleLimit); d != "" {
		title += " · " + d
	}
	return b.sessions.Open(ctx, "", session.Meta{
		Title:         title,
		Parent:        req.ParentSessionID,
		RootSessionID: b.rootSessionID(ctx, req.ParentSessionID),
		Workspace:     req.Workspace,
		Model:         req.Model,
		Agent:         req.Agent,
		Depth:         req.Depth,
	})
}

// rootSessionID 解析子会话的根会话:父会话自身是子代理时取它的
// 根,否则父会话即根。查不到父 meta 不阻断派发——退回父 id,
// 宿主侧还有卡片归属兜底。
func (b *backend) rootSessionID(ctx context.Context, parentID string) string {
	prov, err := b.sessions.Provider("")
	if err != nil {
		return parentID
	}
	resumer, ok := prov.(session.Resumer)
	if !ok {
		return parentID
	}
	parent, err := resumer.OpenID(ctx, parentID, session.Meta{})
	if err != nil || parent == nil {
		return parentID
	}
	if root := strings.TrimSpace(parent.Meta().RootSessionID); root != "" {
		return root
	}
	return parentID
}

func recordScope(child session.Session, req subagent.Request) {
	data, err := json.Marshal(subagent.ScopeRecord{
		Agent: req.Agent, Model: req.Model, PromptSuffix: req.PromptSuffix,
		Tools: req.Tools, MaxSteps: req.MaxSteps,
	})
	if err != nil {
		return
	}
	_, _ = child.Append(session.Event{
		Type: subagent.ScopeEventType, Source: PluginName, Data: data, Ignorable: true,
	})
}

// resolveChild 新建子会话,或按 ChildSessionID 续派既有子会话:
// 上下文保留、范围按本次请求重施。续派须校验父子关系,防拿别家
// 会话 id 串话;provider 不支持按 id 恢复时明示,不静默新建。
func (b *backend) resolveChild(ctx context.Context, req subagent.Request) (session.Session, error) {
	if strings.TrimSpace(req.ChildSessionID) == "" {
		return b.openChild(ctx, req)
	}
	prov, err := b.sessions.Provider("")
	if err != nil {
		return nil, err
	}
	resumer, ok := prov.(session.Resumer)
	if !ok {
		return nil, seamerr.New(seamerr.ErrUnimplemented, PluginName,
			"当前 session provider 不支持按 id 恢复,无法续派子会话 "+req.ChildSessionID, false)
	}
	child, err := resumer.OpenID(ctx, req.ChildSessionID, session.Meta{})
	if err != nil {
		return nil, seamerr.New(seamerr.ErrInvalid, PluginName,
			"子会话不存在或无法恢复: "+req.ChildSessionID, false)
	}
	if meta := child.Meta(); meta.Parent != req.ParentSessionID {
		return nil, seamerr.New(seamerr.ErrDenied, PluginName,
			"子会话 "+req.ChildSessionID+" 不属于当前父会话,不能续派", false)
	}
	return child, nil
}

func (b *backend) timeout(req time.Duration) time.Duration {
	t := req
	if t <= 0 {
		t = time.Duration(b.conf.DefaultTimeoutSecond) * time.Second
	}
	max := time.Duration(b.conf.MaxTimeoutSecond) * time.Second
	if t > max {
		t = max
	}
	return t
}

// watch 订阅子会话事件与子会话的模型增量,把运行过程实时交给 OnUpdate。
// 返回的 stop 在本次运行结束时停止订阅;停止之前会先发出 start。
func (b *backend) watch(ctx context.Context, child session.Session, req subagent.Request) func() {
	if req.OnUpdate == nil {
		return func() {}
	}
	emit := req.OnUpdate
	emit(subagent.Update{
		Kind: "start", ChildSessionID: child.ID(), Model: req.Model, Name: req.Agent,
	})

	updates, dispose := child.Subscribe(1)
	stop := make(chan struct{})
	exited := make(chan struct{})
	var once sync.Once
	go func() {
		defer close(exited)
		for {
			select {
			case ev, ok := <-updates:
				if !ok {
					return
				}
				if u, ok := updateOf(ev, child.ID()); ok {
					emit(u)
				}
			case <-stop:
				// 停止前先把已排队的事件交给 OnUpdate:通道有缓冲,调度慢时
				// 这些事件还停在队列里,直接关停会让运行期快照只剩 start。
				for {
					select {
					case ev, ok := <-updates:
						if !ok {
							return
						}
						if u, ok := updateOf(ev, child.ID()); ok {
							emit(u)
						}
					default:
						return
					}
				}
			}
		}
	}()

	var deltaDispose contract.Dispose
	if b.bus != nil {
		deltaDispose = b.bus.On(seamagent.EventDelta, func(_ context.Context, _ contract.Context, args []any) (any, error) {
			if len(args) == 0 {
				return nil, nil
			}
			d, ok := args[0].(seamagent.DeltaEvent)
			if !ok || d.SessionID != child.ID() || d.Kind != string(llm.DeltaText) || d.Text == "" {
				return nil, nil
			}
			emit(subagent.Update{Kind: "assistant_delta", ChildSessionID: d.SessionID, Text: d.Text})
			return nil, nil
		})
	}

	return func() {
		once.Do(func() {
			close(stop)
			<-exited
			_ = dispose(ctx)
			if deltaDispose != nil {
				_ = deltaDispose(ctx)
			}
		})
	}
}

// updateOf 把子会话的一条事件翻译成运行期更新;控制面事件(轮/步边界之外)忽略。
func updateOf(ev session.Event, childID string) (subagent.Update, bool) {
	u := subagent.Update{ChildSessionID: childID}
	switch ev.Type {
	case session.TypeStepStart:
		var p struct {
			Index int `json:"index"`
		}
		if json.Unmarshal(ev.Data, &p) != nil || p.Index <= 0 {
			return u, false
		}
		u.Kind, u.Step = "step", p.Index
	case session.TypeUserMessage:
		var m llm.Message
		if json.Unmarshal(ev.Data, &m) != nil {
			return u, false
		}
		u.Kind, u.Text = "user", m.Text()
	case session.TypeAssistantMessage:
		var p struct {
			Message llm.Message `json:"message"`
		}
		if json.Unmarshal(ev.Data, &p) != nil {
			return u, false
		}
		u.Kind, u.Text = "assistant", p.Message.Text()
	case session.TypeToolCall:
		var info tools.CallInfo
		if json.Unmarshal(ev.Data, &info) != nil {
			return u, false
		}
		u.Kind, u.Name, u.Args, u.Status = "tool", info.Name, string(info.Args), "running"
	case session.TypeToolResult:
		var p struct {
			Call   tools.CallInfo `json:"call"`
			Result tools.Result   `json:"result"`
		}
		if json.Unmarshal(ev.Data, &p) != nil {
			return u, false
		}
		var b strings.Builder
		for _, block := range p.Result.Content {
			if block.Kind == "" || block.Kind == llm.BlockText {
				b.WriteString(block.Text)
			}
		}
		u.Kind, u.Name, u.Args, u.Status = "tool", p.Call.Name, string(p.Call.Args), string(p.Result.Status)
		u.Text = b.String()
	case session.TypeCompactSummary:
		var v map[string]any
		if json.Unmarshal(ev.Data, &v) != nil {
			return u, false
		}
		if s, _ := v["summary"].(string); s != "" {
			u.Kind, u.Text = "info", "（较早内容已压缩）\n"+s
		}
	case planseam.EventUpdated:
		// 计划投影(检查器批6):只认 ada:plan 宿主盖的
		// Source,防子会话里外部插件伪造计划事件进检查器。
		steps, ok := planStepsOfEvent(ev)
		if !ok {
			return u, false
		}
		u.Kind, u.PlanSteps = "plan", steps
	default:
		return u, false
	}
	return u, true
}

// planStepsOfEvent 把一条子会话 plan 事件折成宿主投影;
// Source 不对或载荷坏返回 false,不猜计划。
func planStepsOfEvent(ev session.Event) ([]subagent.PlanStep, bool) {
	p, ok := planseam.DecodeEvent(ev)
	if !ok || len(p.Steps) == 0 {
		return nil, false
	}
	out := make([]subagent.PlanStep, 0, len(p.Steps))
	for _, st := range p.Steps {
		status := string(st.Status)
		if status == "" {
			status = string(planseam.StatusPending)
		}
		out = append(out, subagent.PlanStep{
			ID: st.ID, Content: clipRunes(st.Content, 200), Status: status,
		})
	}
	return out, true
}

// planStepsOf 取子会话最新一条 plan 事件的投影(结束结果
// 用,续派旧子会话也带回既有计划);没建过计划返回 nil。
func planStepsOf(sess session.Session) []subagent.PlanStep {
	evs, err := sess.Events(0, 0)
	if err != nil {
		return nil
	}
	for i := len(evs) - 1; i >= 0; i-- {
		if steps, ok := planStepsOfEvent(evs[i]); ok {
			return steps
		}
	}
	return nil
}

func clipRunes(s string, n int) string {
	if n <= 0 || utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n]) + "…"
}

// transcriptOf 把子会话里模型可见的事件压成只读回放,给宿主弹窗用。
// 预算:256 条 / 128K runes,单条不超过 8K runes。超出时保留最近的记录,
// 在开头标注省略;它不进模型上下文。
func transcriptOf(sess session.Session) []subagent.TranscriptEntry {
	evs, err := sess.Events(0, 0)
	if err != nil {
		return nil
	}
	var out []subagent.TranscriptEntry
	total := 0
	trimmed := false
	for _, ev := range evs {
		var entry subagent.TranscriptEntry
		switch ev.Type {
		case session.TypeUserMessage:
			var m llm.Message
			if json.Unmarshal(ev.Data, &m) != nil {
				continue
			}
			entry = subagent.TranscriptEntry{Kind: "user", Text: m.Text()}
		case session.TypeAssistantMessage:
			var p struct {
				Message llm.Message `json:"message"`
			}
			if json.Unmarshal(ev.Data, &p) != nil {
				continue
			}
			entry = subagent.TranscriptEntry{Kind: "assistant", Text: p.Message.Text()}
		case session.TypeToolResult:
			var p struct {
				Call   tools.CallInfo `json:"call"`
				Result tools.Result   `json:"result"`
			}
			if json.Unmarshal(ev.Data, &p) != nil {
				continue
			}
			var b strings.Builder
			for _, block := range p.Result.Content {
				if block.Kind == "" || block.Kind == llm.BlockText {
					b.WriteString(block.Text)
				}
			}
			entry = subagent.TranscriptEntry{
				Kind: "tool", Name: p.Call.Name, Args: clipRunes(string(p.Call.Args), maxTranscriptEntry/2),
				Status: string(p.Result.Status), Text: clipRunes(b.String(), maxTranscriptEntry),
			}
		case session.TypeCompactSummary:
			var v map[string]any
			if json.Unmarshal(ev.Data, &v) != nil {
				continue
			}
			if s, _ := v["summary"].(string); s != "" {
				entry = subagent.TranscriptEntry{Kind: "info", Text: "（较早内容已压缩）\n" + s}
			}
		default:
			continue
		}
		if entry.Text == "" && entry.Args == "" {
			continue
		}
		if e := utf8.RuneCountInString(entry.Text); e > maxTranscriptEntry {
			entry.Text = clipRunes(entry.Text, maxTranscriptEntry)
		}
		out = append(out, entry)
		total += entryChars(entry)
		for len(out) > maxTranscriptEntries || total > maxTranscriptChars {
			// 保留第一条任务说明与最近的记录;从第二条开始丢。
			drop := 0
			if len(out) > 1 {
				drop = 1
			} else {
				break
			}
			total -= entryChars(out[drop])
			out = append(out[:drop], out[drop+1:]...)
			trimmed = true
		}
	}
	if len(out) > 0 {
		// 只有发生省略时才提示;恰好放得下的回放不需要噪音。
		if trimmed {
			out = append([]subagent.TranscriptEntry{{Kind: "info",
				Text: "（较早的记录已省略，完整记录在子会话 " + sess.ID() + "）"}}, out...)
		}
		out = append(out, subagent.TranscriptEntry{Kind: "info",
			Text: "（以上为子会话的只读回放，完整记录在子会话 " + sess.ID() + "）"})
	}
	return out
}

// entryChars 估算一条回放占用的字符预算。
func entryChars(e subagent.TranscriptEntry) int {
	return utf8.RuneCountInString(e.Text) + utf8.RuneCountInString(e.Args)
}
