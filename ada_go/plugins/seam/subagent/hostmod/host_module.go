// Package hostmod 是 ada:subagent 的贡献者:shim 与方法实现随
// seam/subagent 一起维护,bridge 不再认识 subagent 命名空间。住 seam
// 的子包是为了守住「seam 包只放类型/错误/事件名」(AGENTS §5.1)。
//
// 脚本只传「档案参数与任务」;父会话/轮次/步骤(经 CallInfo 机制字段
// 归因)、工具范围求交、实时进度与最终 Result 的落盘语义都在宿主完成。
// 运行期快照仍走 tools.ReportProgress,细节结构与桌面抽屉一致
// (docs/tool-subagent-helper.md)。实例无状态:运行期聚合器按次创建。
package hostmod

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/issueye/ada_go_v2/platform/hostmod"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
	"github.com/issueye/ada_go_v2/plugins/seam/subagent"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
	"github.com/issueye/ada_jsrt/pluginhost"
)

// init 自注册:贡献者声明自己,中心清单不再枚举(见 platform/hostmod)。
func init() { hostmod.MustRegister(HostModule()) }

// HostModule 返回 ada:subagent 的宿主模块贡献。subagent 服务缺席时
// 模块不进模块表(静态 import 失败),与迁移前一致。
func HostModule() pluginhost.HostModule {
	return hostmod.Stateless("subagent", `const host = globalThis.__adaHost;
export function run(spec) { return host.dispatchAsync("subagent", "run", JSON.stringify(spec === undefined ? {} : spec)).then(function (raw) { return JSON.parse(raw); }); }
`, call,
		hostmod.RequireService[*subagent.Registry](subagent.ServiceName))
}

func call(ctx context.Context, info pluginhost.CallInfo, method string, payload []byte) ([]byte, error) {
	if method != "run" {
		return nil, fmt.Errorf("ada:subagent 没有方法 %q", method)
	}
	reg, _ := hostmod.Service[*subagent.Registry](info, subagent.ServiceName)
	toolsReg, _ := hostmod.Service[*tools.Registry](info, "tools")
	// 外层工具调用坐标经 CallInfo 机制字段重建(见 pluginhost.CallInfo)。
	hasCall := info.CallAttrs != nil
	cur := tools.CallInfo{
		ID: info.CallID, Name: info.CallAttrs["toolName"], SessionID: info.SessionID,
		TurnID: info.CallAttrs["turnId"], StepID: info.CallAttrs["stepId"],
		Origin: info.CallAttrs["origin"],
	}
	out, err := hostSubagentRun(ctx, string(payload), reg, toolsReg, cur, hasCall)
	return []byte(out), err
}

// subagentSpec 是脚本给的委派参数(档案字段由 preset 决定,脚本只选档案与任务)。
type subagentSpec struct {
	Agent          string   `json:"agent"`
	ChildSessionID string   `json:"childSessionId,omitempty"`
	Description    string   `json:"description"`
	Prompt         string   `json:"prompt"`
	Model          string   `json:"model,omitempty"`
	PromptSuffix   string   `json:"promptSuffix,omitempty"`
	ToolsAllow     []string `json:"toolsAllow,omitempty"`
	ToolsDeny      []string `json:"toolsDeny,omitempty"`
	TimeoutMs      int64    `json:"timeoutMs,omitempty"`
	MaxSteps       int      `json:"maxSteps,omitempty"`
	// Async 异步派发(批3):登记活跃运行后立即返回句柄,
	// 后台 goroutine 跑子代理,进度/完成经 tools 进度事件
	// 回送(父轮已结束也送,details 带 async+final 标记)。
	Async bool `json:"async,omitempty"`
	// 派发对接字段(对接审计批):契约关联/预期产出/任务图
	// 坐标由工具插件传入,随每次进度快照与完成回送透出到
	// 宿主卡片——只在工具结果 details 里时,首个进度快照就
	// 会把它们冲掉,主轮完成核对/任务图/契约关联全断。
	BriefRefs      []string `json:"briefRefs,omitempty"`
	ExpectedOutput string   `json:"expectedOutput,omitempty"`
	TaskID         string   `json:"taskId,omitempty"`
	Role           string   `json:"role,omitempty"`
	DependsOn      []string `json:"dependsOn,omitempty"`
	JoinCondition  string   `json:"joinCondition,omitempty"`
}

// hostSubagentRun 执行一次子代理委派,返回 subagent.Result 的 JSON。
func hostSubagentRun(ctx context.Context, specJSON string, reg *subagent.Registry,
	toolsReg *tools.Registry, call tools.CallInfo, hasCall bool) (string, error) {
	if reg == nil {
		return "", fmt.Errorf("subagent 服务不可用:请挂载 seam-subagent 与 provider/subagent-local")
	}
	if toolsReg == nil {
		return "", fmt.Errorf("tools 服务不可用:请挂载 seam-tools")
	}
	if !hasCall || call.SessionID == "" {
		return "", fmt.Errorf("子代理只能由工具调用发起:缺少当前调用的会话信息")
	}
	parent, ok := session.FromContext(ctx)
	if !ok || parent == nil {
		return "", fmt.Errorf("子代理需要父会话上下文")
	}
	var spec subagentSpec
	if err := json.Unmarshal([]byte(specJSON), &spec); err != nil {
		return "", fmt.Errorf("子代理参数不是合法 JSON: %w", err)
	}
	spec.Agent = strings.TrimSpace(spec.Agent)
	if spec.Agent == "" {
		return "", fmt.Errorf("子代理档案不能为空")
	}
	if strings.TrimSpace(spec.Prompt) == "" {
		return "", fmt.Errorf("prompt 不能为空")
	}

	// 工具范围与父可见集合取交集;subagent 永远 deny(默认不允许递归)。
	visible, err := toolsReg.List(ctx)
	if err != nil {
		return "", err
	}
	parentTools := make(map[string]bool, len(visible))
	for _, info := range visible {
		parentTools[info.Name] = true
	}
	scope := tools.Scope{Deny: append([]string(nil), spec.ToolsDeny...)}
	scope.Deny = append(scope.Deny, "subagent")
	for _, name := range spec.ToolsAllow {
		if !parentTools[name] {
			return "", fmt.Errorf("档案工具 %q 不在父可见集合里", name)
		}
		scope.Allow = append(scope.Allow, name)
	}

	req := subagent.Request{
		ParentSessionID:  parent.ID(),
		ParentTurnID:     call.TurnID,
		ParentStepID:     call.StepID,
		ParentToolCallID: call.ID,
		Agent:            spec.Agent,
		ChildSessionID:   strings.TrimSpace(spec.ChildSessionID),
		Description:      spec.Description,
		Prompt:           spec.Prompt,
		Workspace:        parent.Meta().Workspace,
		Model:            spec.Model,
		PromptSuffix:     spec.PromptSuffix,
		Tools:            scope,
		Depth:            parent.Meta().Depth + 1,
	}
	if spec.TimeoutMs > 0 {
		req.Timeout = time.Duration(spec.TimeoutMs) * time.Millisecond
	}
	if spec.MaxSteps != 0 {
		req.MaxSteps = spec.MaxSteps
	}
	// 句柄以工具调用 id 为基底唯一化(批3):模型调用 id
	// 跨步/跨轮可重复,直接当句柄会撞号丢登记(见
	// Registry.UniqueHandle)。同步/异步都登记活跃运行,
	// steer/stop 按句柄(或子会话 id)寻址。同步运行的 cancel
	// 是本次调用的子 ctx:单独停子代理不连带停父轮,父轮取消
	// 经 ctx 传播仍停子代理。异步运行的 ctx 脱离父轮
	// (WithoutCancel):父轮收尾释放会话,子代理后台继续;
	// 停止只能走 subagent.stop/删会话时宿主逐个停,超时上限
	// 仍由后端施加,不无限跑。
	handle := reg.UniqueHandle(call.ID)
	req.HandleID = handle
	req.Async = spec.Async
	live := newSubagentLive(time.Now().UTC(), spec.Agent, spec.Description, spec.Model)
	live.briefRefs = append([]string(nil), spec.BriefRefs...)
	live.expectedOutput = spec.ExpectedOutput
	live.taskID = spec.TaskID
	live.role = spec.Role
	live.dependsOn = append([]string(nil), spec.DependsOn...)
	live.joinCondition = spec.JoinCondition
	live.async = spec.Async
	live.handle = handle
	others := 0
	for _, info := range reg.Active(parent.ID()) {
		if info.HandleID != handle {
			others++
		}
	}
	if spec.Async {
		runCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
		finish := reg.Track(subagent.ActiveInfo{
			HandleID: handle, ParentSessionID: parent.ID(),
			ChildSessionID: req.ChildSessionID,
			Agent:          spec.Agent, Description: spec.Description, Async: true,
		}, cancel)
		req.OnUpdate = func(u subagent.Update) {
			live.apply(runCtx, call, toolsReg, u)
		}
		go func() {
			defer finish()
			defer cancel()
			res, runErr := reg.Run(runCtx, "", req)
			live.close()
			if runErr != nil && res.Error == "" {
				res.Error = runErr.Error()
			}
			if res.Status == "" {
				res.Status = "error"
			}
			// 完成回送:最终进度事件带完整 details(final=true),
			// 宿主据此更新卡片/收件箱/绑定的排队消息。父轮
			// 已结束也必须送达——控制层对 async 进度放行。
			live.final(runCtx, call, toolsReg, res)
		}()
		note := ""
		if others > 0 {
			note = fmt.Sprintf("本会话已有 %d 个子代理在后台运行;并行写同一工作区可能冲突,写集不重叠才并行,重叠的改串行派。", others)
		}
		res := subagent.Result{
			ChildSessionID: req.ChildSessionID, Status: "running",
			Async: true, HandleID: handle, Note: note,
			Started: live.started,
		}
		body, err := json.Marshal(res)
		if err != nil {
			cancel()
			finish()
			return "", fmt.Errorf("ada:subagent.run 编码失败: %w", err)
		}
		return string(body), nil
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	finish := reg.Track(subagent.ActiveInfo{
		HandleID: handle, ParentSessionID: parent.ID(),
		ChildSessionID: req.ChildSessionID,
		Agent:          spec.Agent, Description: spec.Description,
	}, cancel)
	defer finish()
	req.OnUpdate = func(u subagent.Update) {
		live.apply(runCtx, call, toolsReg, u)
	}
	res, runErr := reg.Run(runCtx, "", req)
	res.HandleID = handle // 同步结果也带句柄,details.handle 供宿主寻址
	live.close()
	if runErr != nil {
		res.Error = runErr.Error()
	}
	body, err := json.Marshal(res)
	if err != nil {
		return "", fmt.Errorf("ada:subagent.run 编码失败: %w", err)
	}
	return string(body), nil
}

// subagentLive 聚合运行期快照并节流上报;窗口按预算滑动(与旧 Go 工具一致)。
type subagentLive struct {
	mu sync.Mutex

	childID     string
	model       string
	agent       string
	description string
	started     time.Time
	// async/handle 随每次快照透出(批3):控制层据 async 放行
	// 父轮结束后的进度,宿主据 handle 对账活跃注册表。
	async  bool
	handle string
	// 派发对接字段随快照/终态透出,见 subagentSpec 同名字段。
	briefRefs      []string
	expectedOutput string
	taskID         string
	role           string
	dependsOn      []string
	joinCondition  string

	steps      int
	toolCalls  int
	transcript []subagent.TranscriptEntry
	// planSteps 是子会话最新计划投影(检查器批6),随每次
	// 快照透出;子代理没建计划时为空。
	planSteps []subagent.PlanStep
	chars     int
	closed    bool
	lastEmit  time.Time
}

const (
	subLiveInterval = 200 * time.Millisecond
	subLiveEntries  = 64
	subLiveChars    = 48 << 10
	subLiveTextMax  = 8 << 10
	subLiveArgsMax  = 2 << 10
)

func newSubagentLive(start time.Time, agent, description, model string) *subagentLive {
	return &subagentLive{started: start, agent: agent, description: description, model: model}
}

func (l *subagentLive) close() {
	l.mu.Lock()
	l.closed = true
	l.mu.Unlock()
}

// apply 把一条运行期更新并入快照,并按节流上报;开始/步骤/工具/完整发言立即上报。
func (l *subagentLive) apply(ctx context.Context, call tools.CallInfo, reg *tools.Registry, u subagent.Update) {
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
	case "plan":
		l.planSteps = append([]subagent.PlanStep(nil), u.PlanSteps...)
	default:
		l.mu.Unlock()
		return
	}
	if !force && now.Sub(l.lastEmit) < subLiveInterval {
		l.mu.Unlock()
		return
	}
	l.lastEmit = now
	snap := l.snapshotLocked()
	l.mu.Unlock()

	details, _ := json.Marshal(map[string]any{"subagent": l.dispatchFields(map[string]any{
		"childSessionId": snap.childID, "agent": snap.agent, "description": snap.description,
		"model": snap.model, "status": "running", "steps": snap.steps, "toolCalls": snap.toolCalls,
		"startedAt": snap.started, "transcript": snap.transcript,
		"planSteps": snap.planSteps,
		"async":     l.async, "handle": l.handle,
	})})
	reg.ReportProgress(ctx, call, fmt.Sprintf("子代理运行中 · %d 步 / %d 次工具", snap.steps, snap.toolCalls), details)
}

// final 是异步运行的完成回送(批3):最终 details 与同步工具
// 结果同形(status/结论/用量/transcript)+async/final/handle,
// 宿主据 final 判定终态,不靠文本猜。同步路径不走这里——
// 它的终态就是工具结果本身。
func (l *subagentLive) final(ctx context.Context, call tools.CallInfo, reg *tools.Registry, res subagent.Result) {
	details, _ := json.Marshal(map[string]any{"subagent": l.dispatchFields(map[string]any{
		"childSessionId": res.ChildSessionID, "agent": l.agent, "description": l.description,
		"model": res.Model, "status": string(res.Status), "steps": res.Steps,
		"toolCalls": res.ToolCalls, "usage": res.Usage, "transcript": res.Transcript,
		"planSteps":       res.PlanSteps,
		"stageConclusion": res.StageConclusion, "limited": res.Limited,
		"summary": res.Summary, "error": res.Error, "note": res.Note,
		"startedAt": res.Started, "endedAt": res.Ended,
		"async": true, "final": true, "handle": l.handle,
	})})
	text := "子代理已完成"
	switch res.Status {
	case "stopped":
		text = "子代理已停止"
	case "timeout":
		text = "子代理已超时"
	case "denied", "error", "failed":
		text = "子代理失败"
	}
	reg.ReportProgress(ctx, call, text, details)
}

// dispatchFields 把派发对接字段并入快照/终态 details:契约
// 关联/预期产出/任务图坐标每次透出,不被进度快照冲掉。
func (l *subagentLive) dispatchFields(m map[string]any) map[string]any {
	m["briefRefs"] = l.briefRefs
	m["expectedOutput"] = l.expectedOutput
	m["taskId"] = l.taskID
	m["role"] = l.role
	m["dependsOn"] = l.dependsOn
	m["joinCondition"] = l.joinCondition
	return m
}

type subagentSnap struct {
	childID, model, agent, description string
	started                            time.Time
	steps, toolCalls                   int
	transcript                         []subagent.TranscriptEntry
	planSteps                          []subagent.PlanStep
}

func (l *subagentLive) snapshotLocked() subagentSnap {
	return subagentSnap{
		childID: l.childID, model: l.model, agent: l.agent, description: l.description,
		started: l.started, steps: l.steps, toolCalls: l.toolCalls,
		transcript: append([]subagent.TranscriptEntry(nil), l.transcript...),
		planSteps:  append([]subagent.PlanStep(nil), l.planSteps...),
	}
}

func subEntryChars(e subagent.TranscriptEntry) int {
	return utf8.RuneCountInString(e.Text) + utf8.RuneCountInString(e.Args)
}

func clipSubText(s string, max int) string {
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max]) + "…"
}

func clipSubEntry(e subagent.TranscriptEntry) subagent.TranscriptEntry {
	e.Text = clipSubText(e.Text, subLiveTextMax)
	e.Args = clipSubText(e.Args, subLiveArgsMax)
	return e
}

// addLocked 追加记录并滑动窗口:任务说明固定保留,超预算丢最早的过程记录。
func (l *subagentLive) addLocked(e subagent.TranscriptEntry) {
	e = clipSubEntry(e)
	if e.Text == "" && e.Args == "" {
		return
	}
	l.transcript = append(l.transcript, e)
	l.chars += subEntryChars(e)
	l.trimLocked()
}

func (l *subagentLive) trimLocked() {
	for len(l.transcript) > 1 {
		if len(l.transcript) <= subLiveEntries && l.processCharsLocked() <= subLiveChars {
			return
		}
		drop := 0
		if l.transcript[0].Kind == "user" {
			drop = 1
		}
		if drop >= len(l.transcript)-1 {
			return
		}
		l.chars -= subEntryChars(l.transcript[drop])
		l.transcript = append(l.transcript[:drop], l.transcript[drop+1:]...)
	}
}

func (l *subagentLive) processCharsLocked() int {
	n := l.chars
	if len(l.transcript) > 0 && l.transcript[0].Kind == "user" {
		n -= subEntryChars(l.transcript[0])
	}
	return n
}

func (l *subagentLive) deltaLocked(text string) {
	if text == "" {
		return
	}
	if n := len(l.transcript); n > 0 && l.transcript[n-1].Kind == "assistant" {
		if l.transcript[n-1].Status != "streaming" {
			return
		}
		if utf8.RuneCountInString(l.transcript[n-1].Text)+utf8.RuneCountInString(text) > subLiveTextMax {
			return
		}
		l.transcript[n-1].Text += text
		l.chars += utf8.RuneCountInString(text)
		l.trimLocked()
		return
	}
	l.addLocked(subagent.TranscriptEntry{Kind: "assistant", Status: "streaming", Text: text})
}

func (l *subagentLive) replaceAssistantLocked(text string) {
	if n := len(l.transcript); n > 0 && l.transcript[n-1].Kind == "assistant" &&
		l.transcript[n-1].Status == "streaming" {
		l.chars -= subEntryChars(l.transcript[n-1])
		l.transcript[n-1] = clipSubEntry(subagent.TranscriptEntry{Kind: "assistant", Text: text})
		l.chars += subEntryChars(l.transcript[n-1])
		l.trimLocked()
		return
	}
	l.addLocked(subagent.TranscriptEntry{Kind: "assistant", Text: text})
}

func (l *subagentLive) toolLocked(u subagent.Update) {
	args := clipSubText(u.Args, subLiveArgsMax)
	entry := clipSubEntry(subagent.TranscriptEntry{
		Kind: "tool", Name: u.Name, Args: u.Args, Status: u.Status, Text: u.Text,
	})
	if u.Status == "running" {
		l.addLocked(entry)
		return
	}
	for i := len(l.transcript) - 1; i >= 0; i-- {
		e := &l.transcript[i]
		if e.Kind == "tool" && e.Name == u.Name && e.Args == args && e.Status == "running" {
			l.chars -= subEntryChars(*e)
			*e = entry
			l.chars += subEntryChars(*e)
			l.trimLocked()
			return
		}
	}
	l.addLocked(entry)
}
