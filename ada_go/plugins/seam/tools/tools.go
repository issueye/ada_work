// Package tools 是 `seam/tools` 的契约层:工具定义、调用管线与注册表。
//
// 审批/超时策略不在这里:Guard 是同步硬拒绝,审批属于 policy(seam-api §3.4)。
package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/issueye/ada_go_v2/platform/kernel/schema"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
)

// Status 是工具结果状态。
type Status string

const (
	StatusOK      Status = "ok"
	StatusDenied  Status = "denied"
	StatusError   Status = "error"
	StatusTimeout Status = "timeout"
)

// Handler 是工具实现。
type Handler func(ctx context.Context, call CallInfo) (Result, error)

// 工具语义 tag(批 4):注册时声明,宿主汇报据此判定改动/验证段,
// 不再靠写死工具名+关键词子串猜。write=会落盘改动(汇报改动段取
// 其参数里的文件),validation=跑验证(汇报验证段取其命令与结局)。
// 第三方工具声明后与内置工具同口径进汇报;未声明不猜(宿主只对
// 内置默认名单兜底,见 ada_chat exec_report)。tag 是自由词表,
// 这两个是宿主认识的语义,其余 tag 原样透传给展示/索引。
//
// validation 是插件自报口径(评审修复):声明只让汇报把该次调用标
// 来源列进验证段,不单独判契约验证条目完成、不抑制「有写入无
// 验证」风险——宿主核对只认自己观察到的验证(如内置 shell 跑
// 已知验证命令)。声明非 write 但 ReadOnly=false 的工具按有副
// 作用保守记 run 日志,不因 tag 声明豁免。
const (
	TagWrite      = "write"
	TagValidation = "validation"
	// 身份 tag(下沉批B):声明工具的类别身份,完成核对/失败连击
	// 等 agent 层记账认 tag 不认硬编码工具名。plan=计划工具
	// (plan_set/plan_update),shell=同步 shell 执行(命令文本在
	// args.command,验证/写入按命令结构判定;后台启动类不声明,
	// 启动成功不等于验证完成),subagent=子代理派发。
	// 身份 tag 不改变宿主汇报口径:宿主对 shell 仍按命令结构做
	// 观察验证/写入识别,plan/subagent 不进改动段与未知副作用集。
	TagPlan     = "plan"
	TagShell    = "shell"
	TagSubagent = "subagent"
)

// NormalizeTags 归一 tag 声明:去空白/小写/去重,非法形状(空、含
// 空白或大写外字符)报错——声明写错要在注册期明示,不能静默丢掉
// 让汇报少一段。返回 nil 表示未声明。
func NormalizeTags(tags []string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, tag := range tags {
		tag = strings.ToLower(strings.TrimSpace(tag))
		if tag == "" {
			return nil, seamerr.New(seamerr.ErrInvalid, "tools", "工具 tag 不能为空", false)
		}
		for _, r := range tag {
			if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
				return nil, seamerr.New(seamerr.ErrInvalid, "tools", "工具 tag "+tag+" 非法(只许小写字母/数字/-/_)", false)
			}
		}
		if !seen[tag] {
			seen[tag] = true
			out = append(out, tag)
		}
	}
	return out, nil
}

// HasTag 报告 tags 是否含某个语义 tag(大小写不敏感)。
func HasTag(tags []string, want string) bool {
	for _, tag := range tags {
		if strings.EqualFold(strings.TrimSpace(tag), want) {
			return true
		}
	}
	return false
}

// ToolDef 是一个工具的定义;Handler 不进模型请求,json 忽略。
type ToolDef struct {
	Name     string         `json:"name"`
	Summary  string         `json:"summary,omitempty"`
	Input    *schema.Schema `json:"-"`
	Output   *schema.Schema `json:"-"`
	ReadOnly bool           `json:"readOnly,omitempty"`
	Timeout  time.Duration  `json:"timeout,omitempty"`
	Source   string         `json:"source,omitempty"`
	Tags     []string       `json:"tags,omitempty"`
	Handler  Handler        `json:"-"`
}

// ToolInfo 是 List 的返回项。
type ToolInfo struct {
	ToolDef
	Visible bool `json:"visible"`
}

// CallInfo 是一次调用。
type CallInfo struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Args      json.RawMessage `json:"args"`
	SessionID string          `json:"sessionId,omitempty"`
	TurnID    string          `json:"turnId,omitempty"`
	StepID    string          `json:"stepId,omitempty"`
	Origin    string          `json:"origin,omitempty"`
	// Tags 是调用时工具声明的语义 tag 快照(批 4):agent-loop 写
	// tool/call 事件前从注册表填,宿主落到工具卡片,汇报据此判定
	// 改动/验证段。旧事件无此字段=未声明,宿主按内置默认兜底。
	Tags []string `json:"tags,omitempty"`
	// ReadOnly 是调用时工具声明的只读快照:指针区分「已声明
	// false」与旧事件「未知」(nil)。声明非 write 但
	// ReadOnly=false 时宿主保守按有副作用记 run 日志,不因
	// tag 声明豁免;未知不猜,按旧口径。
	ReadOnly *bool `json:"readOnly,omitempty"`
	// Source 是工具所属插件 id 快照:汇报给插件自报验证标
	// 来源用;未声明为空,宿主明示来源未声明不伪造。
	Source string `json:"source,omitempty"`
	// Seq/BatchSize 是同一步并行批量调用的序号与批量大小
	// (下沉批B,加法字段):agent-loop 并行执行同 step 工具时
	// 按模型调用顺序填 1..N。Registry 据此把 post-execute 与
	// tools/result 广播按调用顺序串行(工具本体仍并行),让
	// 失败连击/写后验证等顺序敏感记账与串行观察等价。0=不在
	// 批量内(直调/tool_exec 内层),不进顺序门控。
	Seq       int `json:"seq,omitempty"`
	BatchSize int `json:"batchSize,omitempty"`
}

// Result 是工具结果;Content 会回到模型,Details 只给 UI。
type Result struct {
	Content   []llm.Block     `json:"content"`
	Details   json.RawMessage `json:"details,omitempty"`
	Status    Status          `json:"status"`
	Terminate bool            `json:"terminate,omitempty"`
	Usage     *llm.Usage      `json:"usage,omitempty"`
	// Call 是 post-execute waterfall 期间的调用快照(下沉批B
	// 加法字段):监听者据此知道结果属于哪次调用(工具名/Tags/
	// Args/坐标),可把提示附到 Content 随结果落盘进模型上下文。
	// 只在 waterfall 期间填充,Registry 在 waterfall 后清为 nil:
	// 不落盘、不进 tools/result 的 result 部分;监听者改写它
	// 不生效。旧监听者忽略此字段不受影响。
	Call *CallInfo `json:"call,omitempty"`
}

// Progress 是工具执行期间的进度观察:只给宿主/UI,不进入模型上下文,
// 也不改变工具结果。长任务(子代理、MCP、批处理)用它在结束前持续上报。
type Progress struct {
	Call    CallInfo        `json:"call"`
	Text    string          `json:"text,omitempty"`
	Details json.RawMessage `json:"details,omitempty"`
}

// Scope 是一次运行的可见性范围(例如子代理的工具集)。
//
// Allow 为空表示「父可见集合里的全部」,Deny 永远优先;它只作用于
// 当前 ctx,不修改全局 Restrict。多次 WithScope 取交集,不能放宽。
type Scope struct {
	Allow []string `json:"allow,omitempty"`
	Deny  []string `json:"deny,omitempty"`
}

// scopeKey 是 ctx 中保存运行范围的私有键。
type scopeKey struct{}

// WithScope 把范围放进 ctx;已有范围时与它取交集。
func WithScope(ctx context.Context, s Scope) context.Context {
	if ctx == nil {
		return ctx
	}
	if cur, ok := ScopeFrom(ctx); ok {
		s = intersectScope(cur, s)
	}
	return context.WithValue(ctx, scopeKey{}, normalizeScope(s))
}

// ScopeFrom 读取当前运行范围;不存在时返回 false(等价于“父可见集合”)。
func ScopeFrom(ctx context.Context) (Scope, bool) {
	if ctx == nil {
		return Scope{}, false
	}
	s, ok := ctx.Value(scopeKey{}).(Scope)
	return s, ok
}

// Allows 报告名字是否在范围内;Deny 优先于 Allow。
func (s Scope) Allows(name string) bool {
	for _, d := range s.Deny {
		if d == name {
			return false
		}
	}
	if len(s.Allow) == 0 {
		return true
	}
	for _, a := range s.Allow {
		if a == name {
			return true
		}
	}
	return false
}

func normalizeScope(s Scope) Scope {
	return Scope{Allow: append([]string(nil), s.Allow...), Deny: append([]string(nil), s.Deny...)}
}

// intersectScope 合并两个范围:Allow 取交集(空表示全集),Deny 取并集。
func intersectScope(a, b Scope) Scope {
	out := Scope{Deny: append(append([]string(nil), a.Deny...), b.Deny...)}
	switch {
	case len(a.Allow) == 0:
		out.Allow = append([]string(nil), b.Allow...)
	case len(b.Allow) == 0:
		out.Allow = append([]string(nil), a.Allow...)
	default:
		seen := make(map[string]bool, len(a.Allow))
		for _, n := range a.Allow {
			seen[n] = true
		}
		for _, n := range b.Allow {
			if seen[n] {
				out.Allow = append(out.Allow, n)
			}
		}
	}
	return out
}

// Guard 是同步拒绝:返回错误即拒绝,与注册顺序无关。
type Guard func(ctx context.Context, call CallInfo) error

// Tools 是工具契约。
type Tools interface {
	Register(def ToolDef) (contract.Dispose, error)
	List(ctx context.Context) ([]ToolInfo, error)
	Restrict(names ...string) (contract.Dispose, error)
	Guard(fn Guard) (contract.Dispose, error)
	Invoke(ctx context.Context, call CallInfo) (Result, error)
}

// 事件:前三个是 waterfall,后两个是观察点。
const (
	EventPreExecute  = "tools/pre-execute"
	EventExecute     = "tools/execute"
	EventPostExecute = "tools/post-execute"
	EventResult      = "tools/result"
	// EventProgress 是执行中的进度观察;监听器失败不影响工具本身。
	EventProgress = "tools/progress"
)

// Registry 是 seam 插件提供的服务值。
type Registry struct {
	mu       sync.Mutex
	seq      uint64
	tools    map[string]ToolDef
	restrict map[string]int
	guards   []guardEntry
	bus      contract.Context
	// gates 是并行批量顺序门控表(下沉批B),键 session|turn|step。
	gateMu sync.Mutex
	gates  map[string]*batchGate
}

// batchGate 串行化同一 step 并行批量的后置观察:next 是下一个
// 应处理序号,done 记已完成(取消/乱序完成时跳过缺口),
// changed 广播推进。批量全部完成即删表项。
type batchGate struct {
	total   int
	next    int
	done    map[int]bool
	changed chan struct{}
}

// gateMark 标在下游 ctx(handler/post/emit)上:同一批量同一
// 序号的嵌套 Invoke 检测到标记绕过门控,防自死锁。
type gateMark struct {
	key string
	seq int
}

type gateMarkKey struct{}

type guardEntry struct {
	id uint64
	fn Guard
}

// NewRegistry 构造注册表;bus 可为 nil(单元测试/无事件场景)。
func NewRegistry(bus contract.Context) *Registry {
	return &Registry{tools: map[string]ToolDef{}, restrict: map[string]int{}, bus: bus, gates: map[string]*batchGate{}}
}

// Register 注册工具;同名重复失败,disposer 后消失。
func (r *Registry) Register(def ToolDef) (contract.Dispose, error) {
	if def.Name == "" {
		return nil, seamerr.New(seamerr.ErrInvalid, "tools", "工具名不能为空", false)
	}
	if def.Handler == nil {
		return nil, seamerr.New(seamerr.ErrInvalid, "tools", "工具 "+def.Name+" 缺少 Handler", false)
	}
	tags, err := NormalizeTags(def.Tags)
	if err != nil {
		return nil, err
	}
	def.Tags = tags
	r.mu.Lock()
	if _, ok := r.tools[def.Name]; ok {
		r.mu.Unlock()
		return nil, seamerr.New(seamerr.ErrInvalid, "tools", "工具已存在: "+def.Name, false)
	}
	r.tools[def.Name] = def
	r.mu.Unlock()
	return func(context.Context) error {
		r.mu.Lock()
		delete(r.tools, def.Name)
		r.mu.Unlock()
		return nil
	}, nil
}

// List 返回未被 restrict 的工具;存在运行范围时还要按范围过滤。
func (r *Registry) List(ctx context.Context) ([]ToolInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, seamerr.Wrap(seamerr.ErrCanceled, "tools", "列工具前已取消", err)
	}
	scope, hasScope := ScopeFrom(ctx)
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]ToolInfo, 0, len(r.tools))
	for name, def := range r.tools {
		if r.restrict[name] > 0 {
			continue
		}
		if hasScope && !scope.Allows(name) {
			continue
		}
		out = append(out, ToolInfo{ToolDef: def, Visible: true})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// TagsOf 返回工具声明的语义 tag 快照(副本);未注册/未声明返回 nil。
// agent-loop 写 tool/call 事件时用它把 tag 随调用透传给宿主。
func (r *Registry) TagsOf(name string) []string {
	tags, _, _ := r.SnapshotOf(name)
	return tags
}

// SnapshotOf 返回工具声明快照:语义 tag(副本)、只读声明、所属
// 插件。未注册时 readOnly 为 nil(未知,宿主不猜);已注册时指针
// 指向声明值,区分「声明 readOnly=false」与未知——声明非 write
// 但非只读的工具宿主保守按有副作用记。source 为空表示注册方
// 未声明来源,宿主标来源时明示未声明。
func (r *Registry) SnapshotOf(name string) (tags []string, readOnly *bool, source string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	def, ok := r.tools[name]
	if !ok {
		return nil, nil, ""
	}
	if len(def.Tags) > 0 {
		tags = append([]string(nil), def.Tags...)
	}
	ro := def.ReadOnly
	return tags, &ro, def.Source
}

// Restrict 隐藏一组工具;disposer 只撤销自己这一次的隐藏。
func (r *Registry) Restrict(names ...string) (contract.Dispose, error) {
	r.mu.Lock()
	for _, n := range names {
		r.restrict[n]++
	}
	r.mu.Unlock()
	var once sync.Once
	return func(context.Context) error {
		once.Do(func() {
			r.mu.Lock()
			for _, n := range names {
				if r.restrict[n] > 1 {
					r.restrict[n]--
				} else {
					delete(r.restrict, n)
				}
			}
			r.mu.Unlock()
		})
		return nil
	}, nil
}

// Guard 注册同步拒绝;返回 disposer。
func (r *Registry) Guard(fn Guard) (contract.Dispose, error) {
	if fn == nil {
		return nil, seamerr.New(seamerr.ErrInvalid, "tools", "guard 不能为 nil", false)
	}
	r.mu.Lock()
	r.seq++
	entry := guardEntry{id: r.seq, fn: fn}
	r.guards = append(r.guards, entry)
	r.mu.Unlock()
	var once sync.Once
	return func(context.Context) error {
		once.Do(func() {
			r.mu.Lock()
			for i := range r.guards {
				if r.guards[i].id == entry.id {
					r.guards = append(r.guards[:i], r.guards[i+1:]...)
					break
				}
			}
			r.mu.Unlock()
		})
		return nil
	}, nil
}

// Invoke 执行工具:可见性 → guard → pre → schema → handler → post → 观察。
func (r *Registry) Invoke(ctx context.Context, call CallInfo) (Result, error) {
	if err := ctx.Err(); err != nil {
		// 批量内调用入场即取消也要推进顺序门控,否则同批后继
		// 在 finish 里等一个永不到达的序号。
		r.markGateDone(call)
		return Result{}, seamerr.Wrap(seamerr.ErrCanceled, "tools", "调用前已取消", err)
	}
	r.mu.Lock()
	def, ok := r.tools[call.Name]
	restricted := r.restrict[call.Name] > 0
	guards := append([]guardEntry(nil), r.guards...)
	bus := r.bus
	r.mu.Unlock()
	// 声明快照以注册表为准(下沉批B):Tags/ReadOnly/Source
	// 一律用工具定义覆盖调用方填的值,防伪造语义 tag 进记账;
	// 未知工具清掉快照。tool_exec 内层调用由此也拿到真实 tag,
	// 不再靠硬编码工具名兜底。
	if ok {
		call.Tags = append([]string(nil), def.Tags...)
		ro := def.ReadOnly
		call.ReadOnly = &ro
		call.Source = def.Source
	} else {
		call.Tags, call.ReadOnly, call.Source = nil, nil, ""
	}

	if !ok {
		// 未知工具也走 finish 广播 tools/result:模型猜名调用是真实
		// 发生的一步,步数软闸/完成核对等观察者要能数到它;只回
		// error 不发事件时猜名探索不计步、不可见。广播后仍返回
		// error,保持 Invoke 契约(直调方以 err 判工具不存在)。
		err := seamerr.New(seamerr.ErrInvalid, "tools", "未知工具: "+call.Name, false)
		res, _ := r.finishNote(ctx, bus, call, "", failed(StatusError, err))
		return res, err
	}
	if restricted {
		return r.finishNote(ctx, bus, call, "", denied("工具已被 restrict: "+call.Name))
	}
	// provider 侧无法还原为完整合法 JSON 的参数（含被 max_tokens 截断的参数）：
	// 不进入审批/守卫与工具执行，直接以普通工具错误结果回给模型，让它在下一轮重发。
	if reason, ok := llm.InvalidToolArgsReason(call.Args); ok {
		return r.finishNote(ctx, bus, call, "", failed(StatusError, fmt.Errorf("%s", reason)))
	}
	// 范围检查在 guard/pre-execute 之前:不在本次运行可见集合里的工具
	// 既不该触发审批,也不该被 meta 工具(tool_exec)绕进来执行。
	if scope, ok := ScopeFrom(ctx); ok && !scope.Allows(call.Name) {
		return r.finishNote(ctx, bus, call, "", denied("工具不在当前运行范围: "+call.Name))
	}
	// 参数别名归一在 guard 之前:审批/策略看到的应是工具真正收到的参数。
	normalized, aliasNotes := normalizeArgs(def.Input, call.Args)
	call.Args = normalized
	note := aliasNote(call.Name, aliasNotes)
	for _, g := range guards {
		if err := g.fn(ctx, call); err != nil {
			return r.finishNote(ctx, bus, call, note, denied(err.Error()))
		}
	}

	if bus != nil {
		identity := call
		v, err := bus.Waterfall(ctx, EventPreExecute, &call)
		if err != nil {
			return r.finishNote(ctx, bus, call, note, failed(StatusDenied, err))
		}
		if c, ok := v.(*CallInfo); ok && c != nil {
			call = *c
		}
		// 身份字段恢复(下沉批0 守卫):pre-execute 只许改写
		// Args(审批后参数收紧等);ID/Name/SessionID/TurnID/
		// StepID/Origin/Tags/ReadOnly/Source 是调用坐标与来源
		// 快照,改了等于伪造调用归属或语义 tag,恢复真值。
		call.ID, call.Name = identity.ID, identity.Name
		call.SessionID, call.TurnID, call.StepID = identity.SessionID, identity.TurnID, identity.StepID
		call.Origin, call.Tags, call.ReadOnly, call.Source = identity.Origin, identity.Tags, identity.ReadOnly, identity.Source
		call.Seq, call.BatchSize = identity.Seq, identity.BatchSize
	}

	// pre-execute waterfall 可能改写参数,再归一一次(说明合并,不重复附)。
	if more, notes2 := normalizeArgs(def.Input, call.Args); len(notes2) > 0 {
		call.Args = more
		if note == "" {
			note = aliasNote(call.Name, notes2)
		}
	}
	if def.Input != nil {
		if err := validateArgsRich(call.Name, def.Input, call.Args); err != nil {
			return r.finishNote(ctx, bus, call, note, failed(StatusError, err))
		}
	}

	run := Execution{Call: &call, DeclaredTimeout: def.Timeout}
	if bus != nil {
		identity := call // waterfall 前快照:监听器原地改 Call 时不能拿改后值当真值
		v, werr := bus.Waterfall(ctx, EventExecute, &run)
		if werr != nil {
			return r.finishNote(ctx, bus, call, note, failed(StatusError, werr))
		}
		// 采用 waterfall 返回的 Execution(包括只改 Timeout/Call 而未置 Done 的情况):
		// TS 监听器拿到的是 JSON 副本,无法像 Go 监听器那样原地改写;
		// 只认同一指针会让跨语言的时间策略静默失效。
		if e, ok := v.(*Execution); ok && e != nil {
			// execute waterfall 只许改 Timeout/Done/Result 与
			// Args;Call 身份字段同 pre-execute 口径恢复,防
			// 换 Call 冒充别的工具/会话执行。
			run = *e
			if run.Call == nil {
				run.Call = &identity
			} else {
				args := run.Call.Args
				*run.Call = identity
				run.Call.Args = args
			}
			call = *run.Call
		}
	}
	if !run.Done {
		res, err := run.execute(r.downstreamCtx(ctx, call), def)
		if err != nil {
			return r.finishNote(ctx, bus, call, note, failed(StatusError, err))
		}
		run.Result = res
	}

	return r.finishExecuted(ctx, bus, call, note, run.Result)
}

// Execution 是 tools/execute waterfall 的输入:监听者可改写 Call/Timeout,
// 或设置 Done+Result 直接替换执行(例如缓存/权限桩);返回的 Execution 会被采用。
type Execution struct {
	Call    *CallInfo
	Result  Result
	Done    bool
	Timeout time.Duration // >0 时覆盖 ToolDef.Timeout(policy 可收紧/放宽)
	// DeclaredTimeout 是工具自报预算(run_shell/subagent 等长工具
	// 按参数/上限声明),供 policy 区分:全局 default 只兜底未声明
	// 工具,不无差别压过自报预算把长命令中途截断;按工具名显式
	// 覆盖仍可收紧。监听者改它不影响执行,执行只认 Timeout/ToolDef。
	DeclaredTimeout time.Duration
}

// execute 执行实际工具,并强制 Timeout(默认 30s)与 panic 隔离。
func (e *Execution) execute(ctx context.Context, def ToolDef) (Result, error) {
	if e == nil || e.Call == nil {
		return Result{}, fmt.Errorf("tools: 执行请求为空")
	}
	timeout := def.Timeout
	if e.Timeout > 0 {
		timeout = e.Timeout
	}
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	actx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	start := time.Now()
	done := make(chan struct {
		res Result
		err error
	}, 1)
	go func() {
		defer func() {
			if rec := recover(); rec != nil {
				done <- struct {
					res Result
					err error
				}{Result{Status: StatusError, Content: []llm.Block{{Kind: llm.BlockText, Text: fmt.Sprintf("工具 panic: %v", rec)}}}, nil}
			}
		}()
		res, err := def.Handler(actx, *e.Call)
		done <- struct {
			res Result
			err error
		}{res, err}
	}()
	select {
	case r := <-done:
		return r.res, r.err
	case <-actx.Done():
		// 单工具超时只终止该工具:结构化结果回模型,轮次继续
		// 下一步换路,不阻断后续。父 ctx 已取消是整轮取消
		// (用户停止),文案与工具自身超时分开,模型/宿主不误判。
		elapsed := time.Since(start).Round(time.Millisecond)
		if ctx.Err() != nil {
			return Result{Status: StatusTimeout, Content: []llm.Block{{Kind: llm.BlockText,
				Text: fmt.Sprintf("工具超时: %s(整轮已取消,已运行 %s;超时上限 %s)", def.Name, elapsed, timeout)}}}, nil
		}
		details, _ := json.Marshal(map[string]any{
			"timedOut": true, "tool": def.Name,
			"timeoutMs": timeout.Milliseconds(), "durationMs": elapsed.Milliseconds(),
		})
		return Result{
			Status:  StatusTimeout,
			Details: details,
			Content: []llm.Block{{Kind: llm.BlockText, Text: fmt.Sprintf(
				"工具超时: %s(已运行 %s;超时上限 %s)。该工具已终止,本轮不中断:不要原样重试,换策略继续下一步(拆小范围/改用其它工具/长任务用 background_run 后台执行)。",
				def.Name, elapsed, timeout)}},
		}, nil
	}
}

// ReportProgress 广播一次执行中的进度;没有事件总线时静默忽略。
//
// 它是观察事件而不是门禁:监听器不能改变结果,失败也不影响工具执行。
// Call 必须带 SessionID/TurnID/CallID,控制层据此把更新只送给发起调用的会话。
func (r *Registry) ReportProgress(ctx context.Context, call CallInfo, text string, details json.RawMessage) {
	if r == nil || r.bus == nil || call.ID == "" || call.SessionID == "" {
		return
	}
	r.bus.EmitContext(ctx, EventProgress, Progress{Call: call, Text: text, Details: details})
}

// finishNote 是旁路结果(未真正执行:未知/restrict/非法参数/
// 范围/guard/pre/schema/execute waterfall/handler error)的收尾:
// 进 post-execute 让观察者附提示(如 ESCHEMA 换策略),但
// Status/Terminate 不可被监听者翻转——安全闸与校验结局不下放,
// 监听者只能变换 Content/Details。post 报错保留原结果,不用
// post 错误覆盖原始拒绝/校验错误。
func (r *Registry) finishNote(ctx context.Context, bus contract.Context, call CallInfo, note string, res Result) (Result, error) {
	return r.finish(ctx, bus, call, note, res, false)
}

// finishExecuted 是已执行结果的收尾:post-execute 可变换结果
// (含 Status,旧契约),post 报错转 error 结果(旧契约)。
func (r *Registry) finishExecuted(ctx context.Context, bus contract.Context, call CallInfo, note string, res Result) (Result, error) {
	return r.finish(ctx, bus, call, note, res, true)
}

// finish 统一收尾:顺序门控内 post-execute → 附参数归一提示 →
// 广播 tools/result → 推进门控。并行批量按调用顺序串行观察,
// 工具本体执行仍并行;短工具的结果广播可能等长工具前序,
// 总时长仍由最慢工具决定(agent-loop 本就等全部完成)。
// 调用上下文已取消时不进 post(超时/取消结果原样带回,不被
// 监听器自己的超时覆盖),但仍推进门控释放后继。
func (r *Registry) finish(ctx context.Context, bus contract.Context, call CallInfo, note string, res Result, executed bool) (Result, error) {
	if res.Status == "" {
		res.Status = StatusOK
	}
	release := r.acquireGate(ctx, call)
	defer release()
	if bus != nil && ctx.Err() == nil {
		origStatus, origTerminate := res.Status, res.Terminate
		snapshot := call
		res.Call = &snapshot
		v, err := bus.Waterfall(r.downstreamCtx(ctx, call), EventPostExecute, &res)
		switch {
		case err != nil && executed:
			res = failed(StatusError, err)
		case err != nil:
			// 旁路 post 报错:保留原结果(监听者已原地追加的
			// Content 留下),状态在下方恢复。
			if bus.Log() != nil {
				bus.Log().Warn("tools post-execute 旁路监听失败,保留原结果", "tool", call.Name, "error", err.Error())
			}
		default:
			if p, ok := v.(*Result); ok && p != nil {
				res = *p
			}
		}
		res.Call = nil
		if !executed {
			res.Status, res.Terminate = origStatus, origTerminate
		}
	}
	if note != "" {
		res.Content = append(res.Content, llm.Block{Kind: llm.BlockText, Text: note})
	}
	if bus != nil {
		payload := map[string]any{"call": call, "result": res}
		bus.EmitContext(r.downstreamCtx(ctx, call), EventResult, payload)
	}
	return res, nil
}

// gateKeyOf 给批量调用算门控键;不在批量内或无 step 坐标
// 返回空(不进门控)。
func gateKeyOf(call CallInfo) string {
	if call.Seq <= 0 || call.BatchSize <= 0 || call.Seq > call.BatchSize || call.StepID == "" {
		return ""
	}
	return call.SessionID + "|" + call.TurnID + "|" + call.StepID
}

// downstreamCtx 给 handler/post/emit 的 ctx 带门控标记。
func (r *Registry) downstreamCtx(ctx context.Context, call CallInfo) context.Context {
	key := gateKeyOf(call)
	if key == "" {
		return ctx
	}
	return context.WithValue(ctx, gateMarkKey{}, gateMark{key: key, seq: call.Seq})
}

// acquireGate 等到轮到本序号处理后置观察,返回推进门控的
// release(幂等)。已完成/重复序号直接放行;等待中 ctx 取消
// 则标记本序号完成、释放后继并放行(取消轮不挂死)。门控表
// 满 1024(异常泄漏兜底)时新批量不进门控、顺序降级不挂死。
func (r *Registry) acquireGate(ctx context.Context, call CallInfo) func() {
	key := gateKeyOf(call)
	if key == "" {
		return func() {}
	}
	if mark, ok := ctx.Value(gateMarkKey{}).(gateMark); ok && mark.key == key && mark.seq == call.Seq {
		return func() {} // 同批量同序号嵌套调用绕过,防自死锁
	}
	for {
		r.gateMu.Lock()
		g, ok := r.gates[key]
		if !ok {
			if len(r.gates) >= 1024 {
				r.gateMu.Unlock()
				return func() {}
			}
			g = &batchGate{total: call.BatchSize, next: 1, done: map[int]bool{}, changed: make(chan struct{})}
			r.gates[key] = g
		}
		if call.Seq < g.next || g.done[call.Seq] {
			r.gateMu.Unlock()
			return func() {} // 已处理/重复序号不挂死
		}
		if call.Seq == g.next {
			r.gateMu.Unlock()
			var once sync.Once
			return func() { once.Do(func() { r.markGateDone(call) }) }
		}
		changed := g.changed
		r.gateMu.Unlock()
		select {
		case <-ctx.Done():
			r.markGateDone(call)
			return func() {}
		case <-changed:
		}
	}
}

// markGateDone 标记序号完成并推进 next(跳过已完成缺口),
// 广播等待者;批量全部完成删表项。
func (r *Registry) markGateDone(call CallInfo) {
	key := gateKeyOf(call)
	if key == "" {
		return
	}
	r.gateMu.Lock()
	defer r.gateMu.Unlock()
	g, ok := r.gates[key]
	if !ok {
		if len(r.gates) >= 1024 {
			return
		}
		g = &batchGate{total: call.BatchSize, next: 1, done: map[int]bool{}, changed: make(chan struct{})}
		r.gates[key] = g
	}
	g.done[call.Seq] = true
	for g.done[g.next] {
		g.next++
	}
	close(g.changed)
	g.changed = make(chan struct{})
	if g.next > g.total {
		delete(r.gates, key)
	}
}

func denied(msg string) Result {
	return Result{Status: StatusDenied, Content: []llm.Block{{Kind: llm.BlockText, Text: msg}}}
}

func failed(status Status, err error) Result {
	return Result{Status: status, Content: []llm.Block{{Kind: llm.BlockText, Text: err.Error()}}}
}

func validateArgs(s *schema.Schema, raw json.RawMessage) error {
	if len(raw) == 0 {
		raw = json.RawMessage("{}")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return seamerr.New(seamerr.ErrSchema, "tools", "参数不是合法 JSON: "+err.Error(), false)
	}
	if err := s.Validate(v); err != nil {
		return seamerr.Wrap(seamerr.ErrSchema, "tools", "参数不符合 schema", err)
	}
	return nil
}

const pluginID = "seam-tools"

// Plugin 返回 seam/tools 插件:提供 tools 服务(Registry)。
func Plugin() contract.Plugin {
	return contract.Func(pluginID, func(ctx contract.Context, cfg contract.Config) (contract.Dispose, error) {
		_, err := ctx.Provide("tools", NewRegistry(ctx), contract.WithVersion(1), contract.WithKind("object"))
		return nil, err
	}).WithProvide("tools")
}
