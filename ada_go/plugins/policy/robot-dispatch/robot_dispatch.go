// Package robotdispatch 是机器人主轮快速派发与转后台软闸 policy 插件：
// 按会话模式投影识别机器人模式主轮（主会话/旁聊，非编排任务会话、非子代理），
// 向模型请求尾部注入快速派发纪律；主轮自己跑的工具步数/时长超软阈值时，
// 注入「转后台」软提醒并经 control/update（context/injected）上报宿主展示。
//
// 定位约束（AGENTS 红线 3 与 policy 软预算口径）：
//   - 只软提醒，不停轮、不拒绝工具、不取消回合；权限与审批边界仍由装饰器/guard 承担；
//   - 不代替引擎迁移前台轮：宿主与 agent 都没有把运行中主轮整体搬到后台的 API，
//     提醒只能要求模型下一步用 subagent async=true 派发后结束本轮；
//   - 只改当次请求消息尾部、不写 session：不污染会话日志与压缩历史，每次请求重算
//     追加，主轮多步循环后续请求仍能读到；快速派发纪律常驻尾部不随步移动进头部，
//     避免破坏 system/tools 前缀缓存；
//   - 不放后台定时器：软闸在下次 llm/request 前评估。模型在长工具执行期间本来也
//     读不到任何注入，等它返回组装下一步请求时再注入既不晚到，也避免在 tool_calls
//     与 tool/result 之间插入 user 消息打乱配对。
package robotdispatch

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	seamagent "github.com/issueye/ada_go_v2/plugins/seam/agent"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// PolicyName 是插件 id。
const PolicyName = "robot-dispatch"

// llmRequestPriority 必须高于 memory-helper(120)：memory-helper 是
// post-next 语义（先调 next 再取 lastUserText 作自动召回 query），本插件
// 若在它内层（priority 更低）先把纪律追加为最后一条 user 消息，召回
// query 就变成纪律样板文而非用户原话。本插件以更高优先级包住下游、
// 在 next 返回后才追加（post-next），纪律仍是请求最后一条消息，但下游
// 注入者读到的 lastUserText 仍是用户原话。低于 robot-tool-face/
// context-inject 的 200、background-helper 的 150，不干扰工具面
// 收窄、上下文注入与后台结果注入的既有顺序。
const llmRequestPriority = 130

const (
	defaultStepThreshold = 3
	defaultTimeSeconds   = 20
	defaultMaxReminders  = 2
	maxRemindersCap      = 5
	// 提醒上报来源标签固定「转后台」：宿主 NoteAgentContext 按同一轮同一来源合并，
	// 多档提醒只保留一条折叠过程行并更新正文，不刷屏。与旧桌面展示一致。
	reminderSourceLabel = "转后台"
	// 活跃轮状态表兜底容量，防宿主异常未发 agent/turn-end 时内存无限增长。
	maxTrackedTurns = 1024
)

type config struct {
	// StepThreshold 步数软闸基础步数：0 取默认 3，负数关闭步数闸。
	StepThreshold int `json:"stepThreshold,omitempty"`
	// TimeThresholdSeconds 时长软闸基础秒数：0 取默认 20，负数关闭时长闸。
	TimeThresholdSeconds int `json:"timeThresholdSeconds,omitempty"`
	// MaxReminders 每轮最多软提醒档数：0 取默认 2，负数关闭软提醒，硬上限 5。
	MaxReminders int `json:"maxReminders,omitempty"`
	// InjectGuidance 是否注入快速派发纪律文本：nil（未配置）默认开启。
	InjectGuidance *bool `json:"injectGuidance,omitempty"`
}

func (c config) normalize() config {
	if c.StepThreshold == 0 {
		c.StepThreshold = defaultStepThreshold
	}
	if c.StepThreshold < 0 {
		c.StepThreshold = 0
	}
	if c.TimeThresholdSeconds == 0 {
		c.TimeThresholdSeconds = defaultTimeSeconds
	}
	if c.TimeThresholdSeconds < 0 {
		c.TimeThresholdSeconds = 0
	}
	if c.MaxReminders == 0 {
		c.MaxReminders = defaultMaxReminders
	}
	if c.MaxReminders < 0 {
		c.MaxReminders = 0
	}
	if c.MaxReminders > maxRemindersCap {
		c.MaxReminders = maxRemindersCap
	}
	return c
}

func (c config) guidanceEnabled() bool {
	return c.InjectGuidance == nil || *c.InjectGuidance
}

// dispatchGuidance 快速派发纪律主体：口径与原桌面 robotDispatchDiscipline 一致，
// 由 agent 层插件统一带给桌面/移动端网关/直连 RPC 的机器人主轮，宿主不再拼进发送文本。
// 工具面尾段按 robot-tool-face 是否在场投影(批2):收窄与 declare_short_task
// 只在该插件装载时存在,只停用 face 时纪律不宣称不存在的收窄面。
const dispatchGuidanceHead = "【主会话快速派发纪律】机器人模式主轮只做任务管理与派发,不自己执行长任务:" +
	"先一两句回复确认;只有简单问答、或一两步能完的短任务才在主轮直接答/做;" +
	"长任务/多步执行一律用 subagent async=true 派发,不要在主轮长跑探索/执行占着会话。" +
	"派发前最多 2 个只读工具摸现状,超过即派发;摸不清就把未知写进派发 prompt 让子代理摸," +
	"探索本身就是子代理的活,不要在主轮把现状摸透了才派发。" +
	"派发 prompt 自带目标、范围、现状与验收,并要求子代理第一步先给出计划和方向" +
	"(目标理解、步骤、方向与风险;多步任务先 plan_set)再执行。" +
	"派发后不要等计划:用一两句向用户说明已派发(任务与预期产出)就结束本轮释放会话," +
	"不编造计划;计划到达后宿主异步回送(收件箱计划更新+下一轮上下文),完成结论经收件箱/下一轮上下文回送。" +
	"派发失败不要自己下场补位执行长任务:修正参数重试派发、换档案重派,或明示派发失败与原因后结束本轮。"

const dispatchGuidanceFacePresent = "主轮默认工具面只有派发/计划/问答汇报/只读速查,写文件/shell/tool_exec 不在默认面;" +
	"确属一两步能完的短任务要直做,先调 declare_short_task 声明展开本轮工具面(reason 写清为什么短、还剩几步)再做," +
	"展开只限本轮、下一轮恢复默认面,界面会明示「本轮已展开直做」与理由;不要借展开在主轮长跑,发现其实是长任务就改派发。"

const dispatchGuidanceFaceMissing = "主轮工具面未收窄(robot-tool-face 未装载/已停用,机器人模式降级,界面已明示):" +
	"写文件/shell/tool_exec 都在默认面、没有 declare_short_task,不要调用不存在的工具;" +
	"确属一两步能完的短任务要直做,先在正文说明为什么短、还剩几步再做;" +
	"不要因为工具面未收窄就在主轮长跑,发现其实是长任务就改派发。"

// dispatchGuidance 是 face 在场形态(与下沉前逐字一致)。
const dispatchGuidance = dispatchGuidanceHead + dispatchGuidanceFacePresent

func (c config) gateSummary() string {
	var parts []string
	if c.StepThreshold > 0 {
		parts = append(parts, fmt.Sprintf("步数闸 %d 步", c.StepThreshold))
	}
	if c.TimeThresholdSeconds > 0 {
		parts = append(parts, fmt.Sprintf("时长闸 %d 秒", c.TimeThresholdSeconds))
	}
	return strings.Join(parts, "/")
}

func (c config) guidanceText(facePresent bool) string {
	base := dispatchGuidance
	if !facePresent {
		base = dispatchGuidanceHead + dispatchGuidanceFaceMissing
	}
	if c.gateSummary() == "" || c.MaxReminders <= 0 {
		return base
	}
	var triggers []string
	if c.StepThreshold > 0 {
		triggers = append(triggers, fmt.Sprintf("主轮非子代理工具达 %d 步", c.StepThreshold))
	}
	if c.TimeThresholdSeconds > 0 {
		triggers = append(triggers, fmt.Sprintf("运行时长超 %d 秒", c.TimeThresholdSeconds))
	}
	return base + strings.Join(triggers, "或") + "会收到转后台软提醒(只软提醒不硬停)。"
}

func reminderText(tier, toolsRun, seconds int, conf config, facePresent bool) string {
	gates := conf.gateSummary()
	if tier <= 1 {
		return fmt.Sprintf("【转后台】本轮已跑 %d 个非子代理工具、已用时约 %d 秒,仍未释放会话(%s):主轮只管任务管理与派发、不自己执行长任务,"+
			"下一步立即把剩余工作用 subagent async=true 异步派发(已派发的不要重复派发),"+
			"派发 prompt 须自带目标、范围、现状与验收(子代理看不到本轮未落盘上下文),并要求子代理先给出计划和方向再执行;"+
			"派发后不要等计划,说明已派发就结束本轮释放会话,计划异步回送不编造,不要继续在主轮探索/执行。"+
			"%s"+
			"不得以收尾/验证为由继续在主轮跑工具。完成结论会经收件箱/下一轮上下文回送。", toolsRun, seconds, gates, shortTaskClause(facePresent))
	}
	return fmt.Sprintf("【转后台 · 再次提醒】本轮已跑 %d 个非子代理工具、已用时约 %d 秒,仍未释放会话(%s):不要再调用探索/执行工具,"+
		"立即把剩余工作 subagent async=true 异步派发(已派发勿重复)并结束本轮;"+
		"%s实在无法派发就在正文里明示阻塞原因后结束本轮,"+
		"不要继续占着会话长跑。", toolsRun, seconds, gates, shortTaskClauseTier2(facePresent))
}

// shortTaskClause 是转后台提醒里短任务直做的台阶:face 在场走
// declare_short_task 展开,缺失时明示无此工具、改走正文说明。
func shortTaskClause(facePresent bool) string {
	if facePresent {
		return "只有确属一两步能完的短任务才可不派发,但必须先调 declare_short_task 声明「短任务直做」展开本轮工具面并说清还剩几步,"
	}
	return "只有确属一两步能完的短任务才可不派发,但工具面未收窄、没有 declare_short_task(不要调用不存在的工具),必须先在正文说明为什么短、还剩几步,"
}

func shortTaskClauseTier2(facePresent bool) string {
	if facePresent {
		return "确属短任务直做的先调 declare_short_task 声明展开并说清剩余步数;"
	}
	return "确属短任务直做的先在正文说明为什么短、还剩几步(工具面未收窄、没有 declare_short_task,不要调用不存在的工具);"
}

// facePresentInRequest 按请求工具面判定 robot-tool-face 是否在场:
// face 以 priority=200 在本插件(130)外层组装 Tools,机器人主轮
// 默认面/展开面恒含 declare_short_task;未装载时该工具不在注册表,
// 请求里不会出现。只认工具名线形状,不依赖插件间服务。
func facePresentInRequest(req *llm.Request) bool {
	if req == nil {
		return false
	}
	for _, t := range req.Tools {
		if strings.EqualFold(t.Name, "declare_short_task") {
			return true
		}
	}
	return false
}

// modeCache 按 (sessionID, agentTurnID) 缓存本轮机器人模式判定：模式投影在
// session.prompt 开始时刷新，同一 agent 轮内固定，每轮至多查一次 session.list。
type modeCache struct {
	mu      sync.Mutex
	entries map[string]modeEntry
}

type modeEntry struct {
	turnID string
	robot  bool
}

func (m *modeCache) robot(ctx context.Context, c contract.Context, sessionID, turnID string) bool {
	if sessionID == "" {
		return false
	}
	m.mu.Lock()
	if e, ok := m.entries[sessionID]; ok && turnID != "" && e.turnID == turnID {
		m.mu.Unlock()
		return e.robot
	}
	m.mu.Unlock()

	robot := lookupRobot(ctx, c, sessionID)
	if turnID != "" {
		m.mu.Lock()
		if len(m.entries) >= maxTrackedTurns {
			m.entries = map[string]modeEntry{}
		}
		if m.entries == nil {
			m.entries = map[string]modeEntry{}
		}
		m.entries[sessionID] = modeEntry{turnID: turnID, robot: robot}
		m.mu.Unlock()
	}
	return robot
}

func (m *modeCache) forget(sessionID string) {
	m.mu.Lock()
	delete(m.entries, sessionID)
	m.mu.Unlock()
}

func lookupRobot(ctx context.Context, c contract.Context, sessionID string) bool {
	v, ok := c.TryService("control")
	if !ok {
		return false
	}
	inv, ok := v.(control.Invoker)
	if !ok || inv == nil {
		return false
	}
	raw, err := inv.Invoke(ctx, control.MethodSessionList, nil)
	if err != nil || len(raw) == 0 {
		return false
	}
	var list []control.SessionInfo
	if json.Unmarshal(raw, &list) != nil {
		return false
	}
	for _, info := range list {
		if info.ID != sessionID {
			continue
		}
		// 子代理不在 agent-control 会话表内；即便被宿主装载，仍与 robotFaceFor
		// 同口径排除编排任务会话(task)。AGENT/未声明模式不猜、不收窄不提醒。
		return control.NormalizeExecMode(info.ExecMode) == control.ExecModeRobot &&
			control.NormalizeKind(info.Kind) != control.SessionKindTask
	}
	return false
}

type turnKey struct {
	sessionID string
	turnID    string
}

type turnState struct {
	startedAt time.Time
	calls     map[string]bool
	tools     int
	reminders int
	texts     []string
	// lastSeen 供容量兜底淘汰最旧活跃轮。
	lastSeen time.Time
}

type tracker struct {
	mu       sync.Mutex
	conf     config
	now      func() time.Time
	turns    map[turnKey]*turnState
	order    []turnKey
	onRemind func(sessionID, turnID, text string)
}

func newTracker(conf config, now func() time.Time) *tracker {
	if now == nil {
		now = time.Now
	}
	return &tracker{conf: conf.normalize(), now: now, turns: map[turnKey]*turnState{}}
}

// isCountedTool 派发与声明展开是主轮期望动作，不计入步数闸（与旧宿主同口径）。
func isCountedTool(name string) bool {
	return !strings.EqualFold(name, "subagent") &&
		!strings.EqualFold(name, "declare_short_task")
}

func (t *tracker) stateLocked(key turnKey, now time.Time) *turnState {
	st := t.turns[key]
	if st == nil {
		st = &turnState{startedAt: now, calls: map[string]bool{}, lastSeen: now}
		t.turns[key] = st
		t.order = append(t.order, key)
		if len(t.order) > maxTrackedTurns {
			oldest := t.order[0]
			t.order = t.order[1:]
			delete(t.turns, oldest)
		}
	}
	st.lastSeen = now
	return st
}

func (t *tracker) observeTool(sessionID, turnID, callID, name string) {
	if sessionID == "" || !isCountedTool(name) {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	st := t.stateLocked(turnKey{sessionID, turnID}, t.now())
	if callID != "" {
		if st.calls[callID] {
			return
		}
		st.calls[callID] = true
	}
	st.tools++
}

// prepareRequest 返回本次请求尾部应追加的文本（可为空）；本次新触发档位里最新
// 的一档提醒经 onRemind 回调上报宿主展示。
func (t *tracker) prepareRequest(sessionID, turnID string, facePresent bool) string {
	now := t.now()
	t.mu.Lock()
	st := t.stateLocked(turnKey{sessionID, turnID}, now)
	elapsed := now.Sub(st.startedAt)
	if elapsed < 0 {
		elapsed = 0
	}
	seconds := int(elapsed.Round(time.Second) / time.Second)
	var latest string
	for st.reminders < t.conf.MaxReminders {
		tier := st.reminders + 1
		hitStep := t.conf.StepThreshold > 0 && st.tools >= t.conf.StepThreshold*tier
		hitTime := t.conf.TimeThresholdSeconds > 0 && elapsed >= time.Duration(t.conf.TimeThresholdSeconds*tier)*time.Second
		if !hitStep && !hitTime {
			break
		}
		msg := reminderText(tier, st.tools, seconds, t.conf, facePresent)
		st.texts = append(st.texts, msg)
		st.reminders++
		latest = msg
	}
	var parts []string
	if t.conf.guidanceEnabled() {
		parts = append(parts, t.conf.guidanceText(facePresent))
	}
	parts = append(parts, st.texts...)
	t.mu.Unlock()

	if latest != "" && t.onRemind != nil {
		t.onRemind(sessionID, turnID, latest)
	}
	return strings.Join(parts, "\n\n")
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

// callFromResult 解析 tools/result 载荷（进程内为 map[string]any{"call": tools.CallInfo}）。
func callFromResult(arg any) (tools.CallInfo, bool) {
	m, ok := arg.(map[string]any)
	if !ok || m == nil {
		return tools.CallInfo{}, false
	}
	if call, ok := m["call"].(tools.CallInfo); ok {
		return call, true
	}
	if cm, ok := m["call"].(map[string]any); ok {
		var call tools.CallInfo
		call.ID, _ = cm["id"].(string)
		call.Name, _ = cm["name"].(string)
		call.SessionID, _ = cm["sessionId"].(string)
		call.TurnID, _ = cm["turnId"].(string)
		return call, call.Name != ""
	}
	return tools.CallInfo{}, false
}

// Plugin 返回 robot-dispatch 插件:只观察工具结果与改写当次模型请求尾部，
// 全程不停轮、不拒绝工具；不依赖必需服务（control 为可选服务，缺席时不注入）。
func Plugin() contract.Plugin {
	return contract.Func(PolicyName, func(ctx contract.Context, cfg contract.Config) (contract.Dispose, error) {
		var raw config
		if err := cfg.Decode(&raw); err != nil {
			return nil, contract.Fail(contract.CodeInvalid, "robot-dispatch: 解析配置失败: %v", err)
		}
		conf := raw.normalize()
		tr := newTracker(conf, nil)
		modes := &modeCache{entries: map[string]modeEntry{}}
		tr.onRemind = func(sessionID, turnID, text string) {
			data, err := json.Marshal(control.ContextInjected{Source: reminderSourceLabel, Text: text})
			if err != nil {
				return
			}
			// 上报只影响宿主过程行展示，失败不改变注入模型的事实；脱离回合取消上下文，
			// 防止请求组装时的取消标记把展示事件一并丢弃。
			ctx.EmitContext(context.Background(), control.EventUpdate, control.Update{
				SessionID: sessionID, TurnID: turnID, Kind: control.UpdateContext, Data: data,
			})
		}

		ctx.On(tools.EventResult, func(callCtx context.Context, c contract.Context, args []any) (any, error) {
			if len(args) == 0 {
				return nil, nil
			}
			call, ok := callFromResult(args[0])
			if !ok || call.SessionID == "" || !isCountedTool(call.Name) {
				return nil, nil
			}
			if modes.robot(callCtx, c, call.SessionID, call.TurnID) {
				tr.observeTool(call.SessionID, call.TurnID, call.ID, call.Name)
			}
			return nil, nil
		})

		ctx.On(seamagent.EventTurnEnd, func(_ context.Context, _ contract.Context, args []any) (any, error) {
			if len(args) > 0 {
				if ev, ok := args[0].(seamagent.TurnEndEvent); ok {
					tr.forget(ev.SessionID, ev.TurnID)
					modes.forget(ev.SessionID)
				}
			}
			return nil, nil
		})

		ctx.OnWaterfall(llm.EventRequest, func(reqCtx context.Context, c contract.Context, input any, next contract.Next) (any, error) {
			req, ok := input.(*llm.Request)
			if !ok || req == nil || req.SessionID == "" || !modes.robot(reqCtx, c, req.SessionID, req.TurnID) {
				return next(input)
			}
			text := tr.prepareRequest(req.SessionID, req.TurnID, facePresentInRequest(req))
			// post-next 追加：先让下游（memory-helper 召回等）按用户原话
			// 处理请求，返回后再把纪律挂到尾部，见 llmRequestPriority。
			// 下游报错时请求本就失败，不再追加。
			out, err := next(input)
			if err != nil || strings.TrimSpace(text) == "" {
				return out, err
			}
			target := req
			if got, ok := out.(*llm.Request); ok && got != nil {
				target = got
			}
			target.Messages = append(target.Messages, llm.Message{
				Role:    llm.RoleUser,
				Content: []llm.Block{{Kind: llm.BlockText, Text: text}},
			})
			return out, nil
		}, contract.WithPriority(llmRequestPriority))
		return nil, nil
	}).WithOptional("control")
}
