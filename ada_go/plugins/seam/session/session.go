// Package session 是 `seam/session` 的契约层:只有类型、接口、事件名与选择规则,
// 没有实现(实现属于 plugins/provider/*,策略属于 plugins/policy/*)。
//
// 契约来源:docs/seam-api.md §4。不变量(比接口更重要):
//  1. append-only:会话是事件日志,只追加,不改写;
//  2. 唯一事实来源:模型看到的内容必须能从事件重建(fork / resume / replay);
//  3. 未知事件必须可忽略:插件自有事件写 plugin:<id>/... 且 Ignorable=true;
//  4. 单写者:一个 session 同时只有一个写入方,读者可任意多;
//  5. 顺序即因果:seq 单调递增,跨插件因果靠坐标而不是时间。
package session

import (
	"context"
	"encoding/json"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/issueye/ada_go_v2/plugins/seam/seamerr"
)

// 标准事件类型(seam-api §4.3)。
const (
	TypeUserMessage      = "user/message"
	TypeAssistantMessage = "assistant/message"
	TypeToolCall         = "tool/call"
	TypeToolResult       = "tool/result"
	TypeTurnStart        = "turn/start"
	TypeTurnEnd          = "turn/end"
	TypeStepStart        = "step/start"
	TypeStepEnd          = "step/end"
	TypeCompactSummary   = "compact/summary"
	TypeError            = "error"
	// EventBriefAmended 是契约修订事件(批 G):brief_amend 工具经
	// ada:brief.amendBrief 写入,载荷 BriefAmendment。append-only:
	// 只能新增条目或 supersede 旧条目,宿主据此修订任务契约并在
	// 汇报明示;Ignorable=true,旧读取器可忽略。
	EventBriefAmended = "plugin:brief/amended"
	// BriefAmendSource 是 EventBriefAmended 的唯一合法来源:
	// ada:brief.amendBrief 的宿主实现写入时盖此 Source。消费端
	// (宿主落契约、amendBrief 折算)必须同时验 Type 与 Source,
	// 只认 Type 时,取 id=brief 的外部插件经 ada:session.append
	// 写出的同名事件(Source=其插件 id)会被误认成契约修订,
	// 绕过 ada:brief 的 consent(赵云复核残余批 1)。
	BriefAmendSource = "bridge/brief"
)

// ReservedPluginEventNamespace 报告插件 id 是否落在宿主保留的
// 事件命名空间:brief/plan/subagent-local 三个命名空间的事件
// 由宿主实现写入并被宿主消费(契约修订/计划变更/子会话档案
// 范围),ada:session.append 不许任何插件用这些 id 写事件——
// 否则 append("amended") 之类就能伪造宿主事件。插件取这些
// id 本身不禁(装配层同 id 冲突另有裁决),只是拿不到
// append 写事件面;真要写自有事件请换 id。
func ReservedPluginEventNamespace(id string) bool {
	switch strings.ToLower(strings.TrimSpace(id)) {
	case "brief", "plan", "subagent-local":
		return true
	}
	return false
}

// ModelVisible 判断某事件类型是否进入模型可见上下文。
//
// 「控制面事件」与「模型可见事件」必须分开:否则把 turn/start 拼进请求,
// 模型会开始猜测调度细节。
func ModelVisible(eventType string) bool {
	switch eventType {
	case TypeUserMessage, TypeAssistantMessage, TypeToolResult, TypeCompactSummary:
		return true
	}
	return false
}

// TurnState 是本轮的状态。
type TurnState string

const (
	TurnRunning TurnState = "running"
	TurnDone    TurnState = "done"
	TurnAborted TurnState = "aborted"
)

// Event 是会话里的一条事实。
type Event struct {
	Seq       uint64          `json:"seq"`
	TS        time.Time       `json:"ts"`
	Type      string          `json:"type"`
	SessionID string          `json:"sessionId"`
	TurnID    string          `json:"turnId,omitempty"`
	StepID    string          `json:"stepId,omitempty"`
	Source    string          `json:"source"`
	Data      json.RawMessage `json:"data,omitempty"`
	Ignorable bool            `json:"ignorable,omitempty"`
}

// TurnInfo 是本轮的坐标与状态。
type TurnInfo struct {
	ID      string    `json:"id"`
	Index   int       `json:"index"`
	State   TurnState `json:"state"`
	Started time.Time `json:"started"`
	// Error 是 aborted 时的终止原因(截断落盘):此前 turn/end
	// 只记 state,子会话失败后无从定位是上游错误/取消/到限。
	Error string `json:"error,omitempty"`
}

// Meta 是会话的元信息。
type Meta struct {
	Title     string `json:"title,omitempty"`
	Workspace string `json:"workspace,omitempty"`
	Model     string `json:"model,omitempty"`
	Parent    string `json:"parent,omitempty"`
	// RootSessionID 是子代理的根会话 id:宿主只按根会话登记机器人
	// 绑定,子会话经 ada:host.invoke 调反向方法(search_code 等)
	// 时以根会话作身份继承父机器人绑定。父会话为空;旧子会话
	// 无此字段时身份回退 Parent(见 HostIdentityID)。
	RootSessionID string `json:"rootSessionId,omitempty"`
	// Agent 是子代理档案名;父会话为空。
	Agent string `json:"agent,omitempty"`
	// Depth 是子代理层级:父会话 0,子代理父 Depth+1。
	Depth int `json:"depth,omitempty"`
	// ExecMode/Kind/Brief 是模式感知只读投影(批 1):宿主声明的
	// 对话模式(robot/agent)、会话类型(main/side/task)与本轮任务
	// 契约投影。真相在宿主,seam 只承载投影形状;宿主未声明时为空
	// (直连 agent/子代理会话),无契约时 Brief 为 nil,不伪造。
	// ada:session.current() 只读透出这三字段,插件按模式分流不再
	// 解析 preamble 文案嗅探。不进 kernel contract v1。
	ExecMode string     `json:"execMode,omitempty"`
	Kind     string     `json:"kind,omitempty"`
	Brief    *BriefInfo `json:"brief,omitempty"`
	// TurnTokenBudget 是单轮 token 预算只读投影(下沉批B):宿主
	// 声明的机器人单轮预算,policy/turn-budget 据此分档软反馈;
	// 0=不限或未声明(插件再看 env/preset 配置默认)。真相在
	// 宿主配置,这里只承载投影,不进 kernel contract v1。
	TurnTokenBudget int `json:"turnTokenBudget,omitempty"`
}

// HostIdentityID 返回宿主反向调用应使用的身份会话 id:子代理
// 会话继承根会话的机器人绑定(RootSessionID 优先,旧子会话回退
// Parent),其余会话用自身 id。fork 会话 Depth/Agent 与父相同
// (主会话 fork 为 0/空),不冒充父会话身份——它有自己的绑定。
func (m Meta) HostIdentityID(self string) string {
	if root := strings.TrimSpace(m.RootSessionID); root != "" {
		return root
	}
	if parent := strings.TrimSpace(m.Parent); parent != "" && (m.Depth > 0 || m.Agent != "") {
		return parent
	}
	return self
}

// BriefInfo 是任务契约的只读投影(批 1):目标/分类/交付/验收/边界/
// 需拍板,条目 id 与宿主 plan briefRefs、汇报核对同源。形状与限长
// 口径与 seam/control、ada_chat app 的同名投影一致,改一处须同步。
type BriefInfo struct {
	Goal         string      `json:"goal"`
	Kind         string      `json:"kind,omitempty"`
	Deliverables []BriefItem `json:"deliverables,omitempty"`
	Acceptance   []BriefItem `json:"acceptance,omitempty"`
	Boundaries   []string    `json:"boundaries,omitempty"`
	Decisions    []string    `json:"decisions,omitempty"`
	// Amendments 是契约修订留痕(批 G):取代关系/原因/被拒尝试,
	// 与条目 SupersededBy 标注同源,投影面不拿旧条目当现行验收。
	Amendments []BriefAmendment `json:"amendments,omitempty"`
}

// BriefAmendment 是一条契约修订(批 G,append-only):ID 是新条目
// id(宿主/agent 侧按现行契约分配,模型不能自选),Supersedes
// 非空表示取代该旧条目(原文保留标 SupersededBy,核对以新条目
// 为准);Rejected 非空是宿主拒绝留痕。形状与 seam/control、
// ada_chat app 的同名记录一致,改一处须同步。
type BriefAmendment struct {
	ID         string `json:"id,omitempty"`
	Section    string `json:"section"` // deliverable | acceptance
	Text       string `json:"text"`
	Supersedes string `json:"supersedes,omitempty"`
	Reason     string `json:"reason"`
	RunID      int    `json:"runId,omitempty"`
	Rejected   string `json:"rejected,omitempty"`
}

// BriefItem 是契约投影里可核对的一条:ID 稳定(D1…/A1…)。
// Kind 是结构化类别(change/validation/conclusion/disclosure/
// custom,批 4),宿主汇报核对认它不认文案;旧宿主不带时为空。
type BriefItem struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	Kind string `json:"kind,omitempty"`
	// SupersededBy 非空表示已被修订取代(批 G):原文留痕,核对
	// 口径以 SupersededBy 条目为准,不再按本条判定。
	SupersededBy string `json:"supersededBy,omitempty"`
}

// Clipped 返回限长净化后的投影副本(goal ≤200 rune、条目文本
// ≤200(与 brief_amend 文本上限同数,投影不截断现行条目原文,
// agent 侧重复/同文校验与宿主等价,评审中 8)、条目 id ≤32、
// 交付/验收各 ≤16 条(与契约每段上限同数,修订新增不被截掉)、
// 边界/需拍板各 ≤4 条、修订留痕 ≤16 条,
// 截断带省略号);nil 返回 nil。控制层写入 Meta 前用它收口,宿主
// 声明再长也不撑爆投影面。Kind/条目 Kind 枚举净化(词表见
// seam/control vocab,此处本地白名单避免 seam 间耦合):非法
// 契约分类丢弃、非法条目类别归 custom,不透出任意字符串。
func (b *BriefInfo) Clipped() *BriefInfo {
	if b == nil {
		return nil
	}
	out := &BriefInfo{Goal: clipRunes(b.Goal, 200), Kind: clipBriefKind(b.Kind)}
	out.Deliverables = clipBriefItems(b.Deliverables)
	out.Acceptance = clipBriefItems(b.Acceptance)
	out.Boundaries = clipBriefStrings(b.Boundaries)
	out.Decisions = clipBriefStrings(b.Decisions)
	out.Amendments = clipBriefAmendments(b.Amendments)
	return out
}

// clipBriefKind 净化契约分类:只留 change/analysis/answer。
func clipBriefKind(kind string) string {
	switch kind {
	case "change", "analysis", "answer":
		return kind
	}
	return ""
}

// clipBriefItemKind 净化条目类别:枚举外归 custom 不透出原文。
func clipBriefItemKind(kind string) string {
	switch kind {
	case "change", "validation", "conclusion", "disclosure", "custom":
		return kind
	}
	return "custom"
}

func clipBriefItems(items []BriefItem) []BriefItem {
	if len(items) == 0 {
		return nil
	}
	if len(items) > 16 {
		items = items[:16]
	}
	out := make([]BriefItem, 0, len(items))
	for _, it := range items {
		// SupersededBy 必须保留:丢了它 agent 侧会把已被取代
		// 条目当现行条目再取代/重复新增,报成功后宿主复核
		// 拒绝,模型拿到假 id(评审中 8)。
		out = append(out, BriefItem{ID: clipRunes(it.ID, 32),
			Text: clipRunes(it.Text, 200), Kind: clipBriefItemKind(it.Kind),
			SupersededBy: clipRunes(it.SupersededBy, 32)})
	}
	return out
}

// clipBriefAmendments 限长修订留痕:最多 16 条留最新,段名只留
// deliverable/acceptance,其余字段限长净化。
func clipBriefAmendments(list []BriefAmendment) []BriefAmendment {
	if len(list) == 0 {
		return nil
	}
	if len(list) > 16 {
		list = list[len(list)-16:]
	}
	out := make([]BriefAmendment, 0, len(list))
	for _, a := range list {
		section := a.Section
		if section != "deliverable" && section != "acceptance" {
			section = ""
		}
		out = append(out, BriefAmendment{
			ID: clipRunes(a.ID, 32), Section: section,
			Text: clipRunes(a.Text, 200), Supersedes: clipRunes(a.Supersedes, 32),
			Reason: clipRunes(a.Reason, 200), RunID: a.RunID,
			Rejected: clipRunes(a.Rejected, 200),
		})
	}
	return out
}

func clipBriefStrings(list []string) []string {
	if len(list) == 0 {
		return nil
	}
	if len(list) > 4 {
		list = list[:4]
	}
	out := make([]string, 0, len(list))
	for _, s := range list {
		out = append(out, clipRunes(s, 120))
	}
	return out
}

// clipRunes 按 rune 截断并压平空白(与宿主 Clip 同口径)。
func clipRunes(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// sessionKey 是 ctx 中保存当前会话的键类型;避免字符串键冲突。
type sessionKey struct{}

// WithSession 把当前会话放进 ctx,供工具/策略追加控制面事件。
//
// 作用域是一次 Run:它不是跨会话索引,也不替代 session.Registry;
// 没有会话上下文的调用(例如直接 Invoke 工具)应当被工具拒绝。
func WithSession(ctx context.Context, s Session) context.Context {
	if ctx == nil || s == nil {
		return ctx
	}
	return context.WithValue(ctx, sessionKey{}, s)
}

// FromContext 读取当前调用作用域的会话。
func FromContext(ctx context.Context) (Session, bool) {
	if ctx == nil {
		return nil, false
	}
	s, ok := ctx.Value(sessionKey{}).(Session)
	return s, ok && s != nil
}

// Session 是会话的读写契约。
//
// 每个方法都收 context 吗?接口里只有 Compact 收 —— 其余是纯内存读写,
// 真正的取消语义由调用方通过 Compact 与 Subscribe 的 dispose 表达。
type Session interface {
	ID() string
	Meta() Meta

	// Append 追加事件并返回分配的 seq(从 1 开始、连续)。
	Append(events ...Event) ([]uint64, error)
	// Events 返回 seq >= from 的事件;from=0 表示从头;limit<=0 表示不限。
	Events(from uint64, limit int) ([]Event, error)
	// Subscribe 订阅事件(先回放既有事件,再推送新事件);dispose 后停止推送。
	Subscribe(from uint64) (<-chan Event, contract.Dispose)

	Turn() TurnInfo
	// Fork 复制 at 为止的历史成为一个新会话;父子互不影响。
	Fork(at uint64) (Session, contract.Dispose, error)
	// Compact 把 upTo 之前的范围标记为已压缩,并追加一条摘要事件。
	Compact(ctx context.Context, upTo uint64, summary Event) error
	// Project 返回命名投影的当前视图(见 projection.go)。
	Project(name string) (any, error)
}

// Provider 是 session seam 的实现方(例如 session-memory)。
type Provider interface {
	// Name 是提供者名,用于确定性选择与诊断。
	Name() string
	// Version 是契约主版本;消费者期望的版本更高时视为依赖未满足。
	Version() int
	// Open 打开一个会话。
	Open(ctx context.Context, meta Meta) (Session, error)
}

// Resumer 是 provider 的可选扩展:按既有 id 打开会话。
//
// 它是扩展而非 Registry 方法:只有能持久化或索引会话的 provider 才实现它。
// id 不存在时返回错误,不静默创建新会话——否则「恢复」会变成「悄悄换一个」。
type Resumer interface {
	OpenID(ctx context.Context, id string, meta Meta) (Session, error)
}

// Registry 是 seam 插件提供的服务值:provider 向它注册,消费者从它选择。
//
// 选择规则与注册顺序无关:默认取名字排序后的第一个 provider。
// 「后注册的覆盖先注册的」会让装配顺序决定行为,这是装配层最忌讳的随机性。
type Registry struct {
	mu          sync.RWMutex
	providers   map[string]Provider
	projections *ProjectionRegistry
}

// NewRegistry 构造一个空注册表。
func NewRegistry() *Registry {
	return &Registry{
		providers:   make(map[string]Provider),
		projections: NewProjectionRegistry(),
	}
}

// Projections 返回投影注册表;投影插件通过它注册派生状态。
func (r *Registry) Projections() *ProjectionRegistry { return r.projections }

// ProjectionBinder 由 provider 可选实现:Registry 注册时把投影表注入 provider,
// 使 provider 创建的 Session 能执行 Project。
type ProjectionBinder interface {
	BindProjections(*ProjectionRegistry)
}

// Register 注册一个 provider;dispose 时注销。
func (r *Registry) Register(p Provider) (contract.Dispose, error) {
	if p == nil {
		return nil, seamerr.New(seamerr.ErrInvalid, "session", "provider 不能为 nil", false)
	}
	name := p.Name()
	if name == "" {
		return nil, seamerr.New(seamerr.ErrInvalid, "session", "provider 的 Name 不能为空", false)
	}
	if b, ok := p.(ProjectionBinder); ok {
		b.BindProjections(r.projections)
	}
	r.mu.Lock()
	if _, exists := r.providers[name]; exists {
		r.mu.Unlock()
		return nil, seamerr.New(seamerr.ErrInvalid, name, "同名 provider 已注册", false)
	}
	r.providers[name] = p
	r.mu.Unlock()
	return func(context.Context) error {
		r.mu.Lock()
		if cur, ok := r.providers[name]; ok && cur == p {
			delete(r.providers, name)
		}
		r.mu.Unlock()
		return nil
	}, nil
}

// Names 返回已注册的 provider 名(排序)。
func (r *Registry) Names() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.providers))
	for name := range r.providers {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// Provider 按名字取一个 provider;name 为空时取默认(名字排序第一个)。
func (r *Registry) Provider(name string) (Provider, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if name == "" {
		names := make([]string, 0, len(r.providers))
		for n := range r.providers {
			names = append(names, n)
		}
		sort.Strings(names)
		if len(names) == 0 {
			return nil, seamerr.Unimplemented("session", "没有任何 session provider")
		}
		name = names[0]
	}
	p, ok := r.providers[name]
	if !ok {
		return nil, seamerr.New(seamerr.ErrUnimplemented, name, "session provider 未注册", false)
	}
	return p, nil
}

// Open 是 Provider(name).Open 的语法糖;name 为空时用默认 provider。
func (r *Registry) Open(ctx context.Context, name string, meta Meta) (Session, error) {
	p, err := r.Provider(name)
	if err != nil {
		return nil, err
	}
	s, err := p.Open(ctx, meta)
	if err != nil {
		return nil, err
	}
	if s == nil {
		return nil, seamerr.New(seamerr.ErrInvalid, p.Name(), "provider 返回了 nil session", false)
	}
	return s, nil
}

// pluginID 是 seam 插件的默认 id(也是它 id 的 kebab-case 形式)。
const pluginID = "seam-session"

// Plugin 返回 seam/session 插件:它只提供 session 服务(Registry),不提供实现。
//
// 为什么 seam 是插件:产品可以只装一部分 seam 而不装实现,未配置后端时
// 消费者拿到的是 EUNIMPLEMENTED,而不是「服务不存在」导致 fiber pending 卡死。
func Plugin() contract.Plugin {
	return contract.Func(pluginID, func(ctx contract.Context, cfg contract.Config) (contract.Dispose, error) {
		_, err := ctx.Provide("session", NewRegistry(), contract.WithVersion(1), contract.WithKind("object"))
		return nil, err
	}).WithProvide("session")
}

// EventTypes 便于诊断:返回标准事件类型列表。
func EventTypes() []string {
	out := []string{
		TypeUserMessage, TypeAssistantMessage, TypeToolCall, TypeToolResult,
		TypeTurnStart, TypeTurnEnd, TypeStepStart, TypeStepEnd,
		TypeCompactSummary, TypeError,
	}
	sort.Strings(out)
	return out
}

// PluginEvent 构造插件自有事件名:plugin:<id>/<kind>。
//
// 约定(seam-api §4.3):插件自有事件必须 Ignorable=true,旧读取器才能继续打开会话。
func PluginEvent(id, kind string) string {
	return "plugin:" + id + "/" + kind
}

// FormatSeq 便于日志与报告。
func FormatSeq(seq uint64) string { return strconv.FormatUint(seq, 10) }
