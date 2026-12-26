// Package watchpolicy 是单机器人监听的规则层(policy 插件):
// 观察工具结果,识别「只探索不写入 / plan 停滞 / 写后未验证」,
// 在下一次模型请求前注入纠正提示,并广播 watch/alert 供宿主展示。
//
// 批 Q 探索预算硬闸:连续探索步数达阈值(默认 12)后收窄工具面——
// 经 tools Guard 同步拒绝探索类调用,只放行 plan/subagent/写入/
// ask_user/验证,拒绝文案给可操作转向;转向成功自动恢复。
// 宿主慢路 correct 强纠正被无视 2 次同样升级到收窄。
// 硬闸收窄工具面、不是终止:全程不停轮,模型始终有转向出路。
//
// 批 R 指定派单:硬闸触发且本轮未派过 subagent 时,强纠正与拒绝
// 文案不再给「或派 subagent」的选项,而是指定立即派 explore 并把
// prompt 按 plan 第一步(或当前任务)拟好可直接照抄。宿主自动派
// explore 注入摘要评估后不做:档案配置是 subagent-helper 的 preset
// 数据、本插件无从得知工具范围,自动派单不进会话工具卡、看板不可
// 见,且摘要注入运行中回合没有现成通道——降级为指定动作+收窄
// 工具面(只剩 subagent/plan/写入/ask 与验证/后台等待),模型照
// 指定调用即转向成功自动恢复。
//
// 批 T plan 前置:任务类回合前 3 个工具(探索/写入)还没有 plan
// 就 hint 提醒先 plan_set,不阻断;已有 plan 的会话不重复提醒。
// correct 强纠正与硬闸拒绝文案要求先 plan_update 同步再转向。
//
// 批 V 硬闸补漏:写入后 shell 不全算验证(只认 verifyRe 词表,
// 只读 shell 永远算探索,草稿写入不是探索通行证);探索预算累计制
// (plan_update 减半、subagent 折扣不清零、整轮探索总量上限默认
// 40);分析类任务转向出口含「直接给结论」;correct 去重按原因+级别
// 计,不被步数变化的文案绕过。宿主慢路 bot_watch 同口径。
//
// 批 S 思考软预算:本轮思考 token(供应商报的 reasoning_tokens)
// 累计超预算(默认 6 万)后,后续步经 llm.Request.ReasoningEffort
// 逐级降档(每多烧一个预算降一档,下限 low)并明示,不停轮。
// 这是软预算不是硬上限:单步思考可能一次烧穿,降档只作用于后续
// 步;批 X 供应商不报 reasoning_tokens 时用 outputTokens 估算
// 触发并明示估算,不冒充精确计量。
//
// 与 agent-loop guard 的分工:guard 管错误连击与熔断(硬),本插件管
// 偏离与停滞;与宿主慢路 watch 的分工:本插件在 agent 进程内秒级
// 生效并握有工具面,宿主负责跨会话扫描与界面事件。
// 规则阈值全部走 preset 配置,不写死在宿主或内核。
package watchpolicy

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync"

	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	seamagent "github.com/issueye/ada_go_v2/plugins/seam/agent"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
	"github.com/issueye/ada_go_v2/plugins/seam/llm"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// PolicyName 是插件 id。
const PolicyName = "watch-policy"

// EventAlert 是监听命中广播:宿主据此在机器人页显示事件。
const EventAlert = "watch/alert"

// CorrectMarker 是宿主慢路 correct 强纠正注入文本的前缀,与
// ada_chat bot_watch 的 botWatchText 共用词表:快路在 llm 请求
// 历史里数它,判定 correct 是否被无视。改一处必须改另一处。
const CorrectMarker = "【监听·correct】"

// Alert 是一次监听命中。
type Alert struct {
	SessionID string   `json:"sessionId,omitempty"`
	Reasons   []string `json:"reasons"`
	Level     string   `json:"level"` // hint / warning / correct
	Text      string   `json:"text"`
}

// 原因码与宿主慢路共用词表。
const (
	ReasonExploreOnly     = "explore-only"
	ReasonPlanStale       = "plan-stale"
	ReasonWriteUnverified = "write-unverified"
	// ReasonPlanMissing 是任务类回合前几步无 plan(批 T)。
	ReasonPlanMissing = "plan-missing"
	// ReasonReasoningBudget 是本轮思考 token 超软预算(批 S)。
	ReasonReasoningBudget = "reasoning-budget"
)

type config struct {
	// ExploreThreshold 是连续只探索不写入的工具步数阈值:达阈值注入
	// 纠正并收窄工具面(硬闸)。0 用默认 12,负数关闭探索信号与硬闸。
	ExploreThreshold int `json:"exploreThreshold,omitempty"`
	// PlanStaleSteps 是 plan 建立后多少步没更新算停滞;0 用默认 40,负数关闭。
	PlanStaleSteps int `json:"planStaleSteps,omitempty"`
	// PlanEarlySteps 是任务类回合前几步无 plan 就提醒(批 T):只数
	// 探索/写入步,0 用默认 3,负数关闭;只提醒不阻断。
	PlanEarlySteps int `json:"planEarlySteps,omitempty"`
	// DisableExploreGate 关闭硬闸收窄,只保留 hint→warning 软提示阶梯。
	DisableExploreGate bool `json:"disableExploreGate,omitempty"`
	// ExploreTotalCap 是整轮探索总量上限(批 V 累计制):写入/plan/
	// subagent 转向只减连续计数,不清总量;达上限收窄。0 默认 40,负数关闭。
	ExploreTotalCap int `json:"exploreTotalCap,omitempty"`
	// ReasoningBudgetTokens 是单轮思考 token 软预算(批 S):累计超
	// 预算后后续步逐级降思考档位并明示;0 用默认 60000,负数关闭。
	// 计量靠供应商报的 reasoning_tokens,不报则不触发。
	ReasoningBudgetTokens int `json:"reasoningBudgetTokens,omitempty"`
	// ReasoningEffort 是当前配置的思考档位,由宿主 cli 按
	// ADA_LLM_THINKING 注入(与 llm-openai 同值),降档阶梯以它为
	// 起点;空/自定义标签不在已知阶梯内时只明示不自动降档——
	// 猜一个档位发给端点可能被拒,也可能反而升档。
	ReasoningEffort string `json:"reasoningEffort,omitempty"`
}

func (c config) normalize() config {
	if c.ExploreThreshold == 0 {
		c.ExploreThreshold = 12
	}
	if c.PlanStaleSteps == 0 {
		c.PlanStaleSteps = 40
	}
	if c.PlanEarlySteps == 0 {
		c.PlanEarlySteps = 3
	}
	if c.ExploreTotalCap == 0 {
		c.ExploreTotalCap = 40
	}
	if c.ReasoningBudgetTokens == 0 {
		c.ReasoningBudgetTokens = defaultReasoningBudgetTokens
	}
	c.ReasoningEffort = strings.ToLower(strings.TrimSpace(c.ReasoningEffort))
	return c
}

// exploreWarningExtra 是关硬闸时 hint 后允许再探索的步数:超过升 warning。
const exploreWarningExtra = 8

// correctIgnoredLimit 是 correct 被无视几次后升级到收窄。
const correctIgnoredLimit = 2

// maxSameAlertText 是同一文案注入上限:超过去重抑制,靠变文案/硬闸推进,
// 不再同文刷屏(真实会话 correct 同文注入 20 次被无视的教训)。
const maxSameAlertText = 2

type sessionState struct {
	turnID            string
	exploreSinceWrite int
	// exploreTotal 是整轮探索总量(批 V 累计制,转向不清零)。
	exploreTotal   int
	writes         int
	verified       bool
	planSeen       bool
	stepsSincePlan int
	// 批 T 本轮已数的任务步与是否已提醒无 plan;随轮次重置。
	earlyTools       int
	earlyAlerted     bool
	alertedExploreAt int
	alertedPlanAt    int
	pending          *Alert
	// 硬闸状态:收窄中、被拒计数(文案计数)、收窄轮次(变文案)。
	narrowed       bool
	gateDenied     int
	narrowEpisodes int
	// correct 跟踪:历史已见数、待观察是否被无视、已无视次数。
	correctSeen    int
	correctPending bool
	correctIgnored int
	// 批 R 指定派单:本轮是否已派过 subagent(派过不再指定,避免
	// 强纠正变成重复派单指令);taskHint 是 plan 第一步或当前任务
	// 文本,供指定派单拟 prompt。两者只随轮次重置,转向放行不重置
	// dispatched——「本轮未派过」按整轮计。
	subagentDispatched bool
	taskHint           string
	// 批 V 硬闸补漏:写入后 shell 不全算验证(只认 verifyRe 词表,
	// 只读 shell 永远算探索,草稿写入不是探索通行证);探索预算累计制
	// (plan_update 减半、subagent 折扣不清零、整轮探索总量上限默认
	// 40);分析类任务转向出口含「直接给结论」;correct 去重按原因+级别
	// 计,不被步数变化的文案绕过。宿主慢路 bot_watch 同口径。
	//
	// 批 S 思考软预算:本轮累计思考/输出 token(UsageEvent 累计值)
	// 与已明示的降档档数;随轮次重置。
	reasoningTokens  int
	outputTokens     int
	downgradeNotches int
	// 注入去重:最近文案与连发次数。
	lastAlertText  string
	sameAlertCount int
}

// release 转向成功后放行:连续探索计数重置、工具面恢复、correct
// 计数清零。整轮总量 exploreTotal 不清(批 V 累计制),达总量上限
// 时由 observe 再次收窄,草稿写入不是探索通行证。
func (st *sessionState) release() {
	st.exploreSinceWrite = 0
	st.alertedExploreAt = 0
	st.narrowed = false
	st.gateDenied = 0
	st.correctPending = false
	st.correctIgnored = 0
}

// discount 折扣放行(plan_update/subagent):连续计数减半不清零,
// 工具面恢复但预算保留——「探索12→plan_update→再探索12」循环
// 每轮都更早撞闸,总量上限最终兜底。
func (st *sessionState) discount() {
	st.exploreSinceWrite /= 2
	st.alertedExploreAt = 0
	st.narrowed = false
	st.gateDenied = 0
	st.correctPending = false
	st.correctIgnored = 0
}

// analysisTask 判断当前任务是否分析/定位类:转向出口应含直接给
// 结论,写草稿不算转向完成。
func (st *sessionState) analysisTask() bool {
	for _, kw := range []string{"分析", "定位", "调研", "排查", "为什么", "原因"} {
		if strings.Contains(st.taskHint, kw) {
			return true
		}
	}
	return false
}

// tracker 是纯规则引擎:喂工具结果,产出待注入提示与硬闸判定。无 I/O,可单测回放。
type tracker struct {
	conf     config
	mu       sync.Mutex
	sessions map[string]*sessionState
}

func newTracker(conf config) *tracker {
	return &tracker{conf: conf.normalize(), sessions: map[string]*sessionState{}}
}

func (t *tracker) gateEnabled() bool {
	return t.conf.ExploreThreshold > 0 && !t.conf.DisableExploreGate
}

// state 取会话状态;轮次变化重置探索预算与硬闸(新一轮用户指令
// 不继承上一轮的收窄),plan 停滞计数保留跨轮。
func (t *tracker) state(sessionID, turnID string) *sessionState {
	st := t.sessions[sessionID]
	if st == nil {
		st = &sessionState{turnID: turnID}
		t.sessions[sessionID] = st
		return st
	}
	if turnID != "" && st.turnID != "" && turnID != st.turnID {
		st.release()
		st.exploreTotal = 0
		st.writes = 0
		st.verified = false
		st.pending = nil
		st.subagentDispatched = false
		st.earlyTools = 0
		st.earlyAlerted = false
		st.taskHint = ""
		st.reasoningTokens = 0
		st.outputTokens = 0
		st.downgradeNotches = 0
		st.lastAlertText = ""
		st.sameAlertCount = 0
		// correctSeen/narrowEpisodes 跨轮保留:历史里的旧 correct
		// 不在新一轮重复计数,收窄文案轮次也不回退造成同文。
	}
	if turnID != "" {
		st.turnID = turnID
	}
	return st
}

var writeTools = map[string]bool{"write_file": true, "edit_file": true}

// progressTools 是不计探索的推进型工具:plan 同步、委派、后台等待。
var progressTools = map[string]bool{
	"plan_set": true, "plan_update": true, "subagent": true,
	"background_wait": true, "background_status": true, "background_list": true,
}

// narrowAllowTools 是收窄后仍放行的工具面:plan(建/同步/看)、委派、
// 写入、向用户明示阻塞(ask/confirm/notify)、后台等待与取消。
// 完成/阻塞没有专用工具:完成靠 plan_update 带 evidence 收尾,
// 阻塞靠 plan_update 标 blocked 或 ask_user,都在放行面内。
// 验证型 run_shell/background_run 按参数另行放行(isVerifyShell)。
var narrowAllowTools = map[string]bool{
	"plan_set": true, "plan_update": true, "plan_show": true,
	"subagent": true, "edit_file": true, "write_file": true,
	"ask_user": true, "confirm": true, "notify_user": true,
	"background_wait": true, "background_status": true,
	"background_list": true, "background_cancel": true,
}

// neutralTools 不计探索也不算转向:向用户提问/通知、看 plan、停后台。
var neutralTools = map[string]bool{
	"ask_user": true, "confirm": true, "notify_user": true,
	"plan_show": true, "background_cancel": true,
	// tool_exec 是元工具:内层调用按真实工具名计数与判定,
	// 外层本身不重复计数;收窄时外层直接拒绝,提示改直调目标工具。
	"tool_exec": true,
}

// verifyRe 识别验证型 shell 命令(构建/测试/检查)。
var verifyRe = regexp.MustCompile(`(?i)\b(go\s+(test|build|vet)|npm\s+(test|run)|yarn\s+(test|build)|pnpm\s+(test|run)|cargo\s+(test|build|check)|pytest|dotnet\s+(test|build)|mvn\s+(test|verify)|gradle\w*\s+(test|build|check)|make\s+(test|check|build)|tsc|eslint|gofmt|staticcheck)\b`)

// isVerifyShell 判断一次 shell 调用是不是验证动作:只认构建/测试
// 词表(批 V)。写入后的只读 shell(Select-String/Get-Content/
// git log 等)永远算探索——草稿写入曾让硬闸永久失效。
func isVerifyShell(call tools.CallInfo, writes int) bool {
	if call.Name != "run_shell" && call.Name != "background_run" {
		return false
	}
	return verifyRe.Match(call.Args)
}

var planTools = map[string]bool{"plan_set": true, "plan_update": true}

// isExploreCall 分类:非写入/推进/中性/验证的调用都算探索
// (read_file/search_files/search_code/list_dir/只读 shell/skill/memory 检索等)。
func isExploreCall(call tools.CallInfo, writes int) bool {
	return !writeTools[call.Name] && !progressTools[call.Name] &&
		!neutralTools[call.Name] && !isVerifyShell(call, writes)
}

// exemptOrigin 子代理调用豁免计数与硬闸:派 subagent 本身就是转向,
// 子代理的调研不该被父会话的探索预算收窄(其会话独立计数会误伤
// 只读调研)。tool_exec 内层与根会话同口径,不豁免。
func exemptOrigin(origin string) bool {
	return strings.HasPrefix(origin, "subagent:")
}

// designatedDispatch 是批 R 指定派单文案:不给选项,直接指定下一次
// 调用就是 subagent 派 explore,prompt 按 plan 第一步/当前任务拟好
// 可照抄。宿主慢路 bot_watch 有同口径一份(两模块不互 import 插件
// 包,改一处须改另一处)。
func designatedDispatch(taskHint string) string {
	subject := strings.TrimSpace(taskHint)
	if subject == "" {
		subject = "当前任务"
	}
	return fmt.Sprintf("指定动作(不要再自己探索):下一次调用直接用 subagent 工具派 explore——agent=\"explore\",description=\"只读调研:%s\",prompt=\"只读调研并回报,不要改文件:%s。查清相关代码位置、调用链与已有约定,回报文件路径、关键结论与不确定点;需要查工作区外依赖源码(module cache 等)时在回报里明说,不要自己绕。\"。派单成功即转向、工具面自动恢复;拿到摘要后基于摘要落盘第一版,不要把探索搬回自己上下文重做。", clipHint(subject, 60), clipHint(subject, 200))
}

func clipHint(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// planHintFromArgs 从 plan_set/plan_update 参数里取第一步未完成步
// (内容+验收)作指定派单的 prompt 主题;解析不出返回空。
func planHintFromArgs(args json.RawMessage) string {
	var p struct {
		Steps []struct {
			Content    string `json:"content"`
			Status     string `json:"status"`
			Acceptance string `json:"acceptance"`
		} `json:"steps"`
		Step *struct {
			Content    string `json:"content"`
			Acceptance string `json:"acceptance"`
		} `json:"step"`
	}
	if json.Unmarshal(args, &p) != nil {
		return ""
	}
	for _, s := range p.Steps {
		if s.Status == "completed" || strings.TrimSpace(s.Content) == "" {
			continue
		}
		if s.Acceptance != "" {
			return s.Content + "(验收:" + s.Acceptance + ")"
		}
		return s.Content
	}
	return ""
}

// taskHintFromMessages 从 llm 请求历史提取指定派单主题:plan 注入
// 文本(# 当前计划)的第一步未完成步优先,其次最后一条真实用户
// 消息(排除宿主 correct 注入)。只取主题,不复制整段上下文。
func taskHintFromMessages(msgs []llm.Message) string {
	userText := ""
	for _, m := range msgs {
		for _, b := range m.Content {
			if b.Kind != llm.BlockText {
				continue
			}
			if strings.HasPrefix(b.Text, "# 当前计划") {
				for _, line := range strings.Split(b.Text, "\n") {
					line = strings.TrimSpace(line)
					// 形如「2. [~] 内容 | 验收: …」;跳过已完成 [x]。
					i := strings.Index(line, "] ")
					if i < 0 || strings.Contains(line, "[x]") {
						continue
					}
					if hint := strings.TrimSpace(line[i+2:]); hint != "" {
						return hint
					}
				}
			}
			if m.Role == llm.RoleUser && !strings.HasPrefix(b.Text, CorrectMarker) &&
				!strings.HasPrefix(b.Text, "【监听") && strings.TrimSpace(b.Text) != "" {
				userText = b.Text
			}
		}
	}
	return clipHint(userText, 200)
}

// noteTaskHint 记录本轮指定派单主题(请求历史提取);空不覆盖已有。
func (t *tracker) noteTaskHint(sessionID, turnID, hint string) {
	if strings.TrimSpace(hint) == "" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.state(sessionID, turnID).taskHint = hint
}

// check 是 tools Guard:收窄期间同步拒绝探索类调用,回可操作转向提示。
// 拒绝不是终止:放行面始终含 plan/写入/subagent/ask_user/验证。
func (t *tracker) check(_ context.Context, call tools.CallInfo) error {
	if exemptOrigin(call.Origin) || !t.gateEnabled() {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	st := t.state(call.SessionID, call.TurnID)
	if !st.narrowed || narrowAllowTools[call.Name] || isVerifyShell(call, st.writes) {
		return nil
	}
	st.gateDenied++
	msg := fmt.Sprintf("【探索预算硬闸】本轮已连续 %d 个工具步只探索未写入,工具面已收窄:这次 %s 被拒绝(第 %d 次被拒),不要换个探索工具重试。工具面只剩 subagent/plan_set/plan_update/edit_file/write_file/ask_user 与验证型 run_shell。先 plan_update 同步当前步与证据(无 plan 先 plan_set),再按下面转向;转向成功后自动恢复全部工具,任务不终止。",
		st.exploreSinceWrite, call.Name, st.gateDenied)
	if !st.subagentDispatched {
		// 批 R:本轮没派过就指定派单,不再给「或」选项——8 轮
		// subagent 0 次证明选项式文案会被直接跳过。
		msg += designatedDispatch(st.taskHint)
	} else {
		msg += "立即转向其一:plan_update 同步或标 blocked、edit_file/write_file 落盘第一版、ask_user 明示阻塞。"
	}
	if st.analysisTask() {
		msg += "这是分析类任务:直接用正文给出结论(证据+不确定点)也算转向完成,写草稿不算。"
	}
	return fmt.Errorf("%s", msg)
}

// noteCorrect 记录请求历史里宿主 correct 注入的累计数:新增即置
// 待观察,之后仍探索算被无视。历史被压缩导致计数回落时取最大值,
// 不重复计数同一条。
func (t *tracker) noteCorrect(sessionID, turnID string, seen int) {
	if seen <= 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	st := t.state(sessionID, turnID)
	if seen > st.correctSeen {
		st.correctSeen = seen
		st.correctPending = true
	}
}

// emitAlert 注入去重:同文连发超过上限抑制(返回 nil),变文案才再发。
func (st *sessionState) emitAlert(alert *Alert) *Alert {
	// 去重键按级别+原因计(批 V):文案带步数/次数每条都不同,
	// 按确切文案去重会被绕过(慢路 correct 注入 19 条的教训)。
	key := alert.Level + "|" + strings.Join(alert.Reasons, ",")
	if key == st.lastAlertText {
		if st.sameAlertCount >= maxSameAlertText {
			return nil
		}
		st.sameAlertCount++
	} else {
		st.lastAlertText = key
		st.sameAlertCount = 1
	}
	st.pending = alert
	return alert
}

// observe 记录一次工具结果;命中阈值时生成 pending 提示(下一次请求注入)。
func (t *tracker) observe(call tools.CallInfo, res tools.Result) *Alert {
	if exemptOrigin(call.Origin) {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	st := t.state(call.SessionID, call.TurnID)
	ok := res.Status == tools.StatusOK || res.Status == ""
	if call.Name == "subagent" && res.Status != tools.StatusDenied {
		st.subagentDispatched = true
	}
	if planTools[call.Name] && ok {
		if hint := planHintFromArgs(call.Args); hint != "" {
			st.taskHint = hint
		}
	}
	st.stepsSincePlan++
	if planTools[call.Name] && ok {
		st.planSeen = true
		st.stepsSincePlan = 0
		st.alertedPlanAt = 0
	}
	// 批 T 计数:探索/写入算任务步;验证/推进/中性不算(纯问答与
	// 验证阶段不误报),硬闸被拒冻结不数。判定在下方与其它信号合并。
	if (writeTools[call.Name] || isExploreCall(call, st.writes)) &&
		!(st.narrowed && res.Status == tools.StatusDenied) {
		st.earlyTools++
	}
	var reasons []string
	var lines []string
	level := "hint"
	switch {
	case writeTools[call.Name] && ok:
		st.writes++
		st.verified = false
		if st.analysisTask() {
			// 分析类任务写草稿不算转向完成(批 V):只折扣,
			// 出口是直接给结论。
			st.discount()
		} else {
			st.release()
		}
	case call.Name == "plan_set" && ok:
		st.release()
	case (call.Name == "plan_update" || call.Name == "subagent") && ok:
		// 批 V 累计制:plan_update 减半、subagent 折扣不清零。
		// 批 W 父预算扣减:subagent 探索按折扣额计入父总量,
		// 防派完继续自己考古把探索搬回父上下文。
		if call.Name == "subagent" {
			st.exploreTotal += 6
		}
		st.discount()
	case progressTools[call.Name]:
		// 后台等待类推进不计探索,也不解除收窄(等的是已委派的工作)。
	case isVerifyShell(call, st.writes):
		// 验证不计探索:跑测试验证不是扫描,连跑多少步都不误报。
		// 与宿主慢路 bot_watch 同口径。验证成功算转向,放行恢复。
		if ok {
			st.verified = true
			st.release()
		}
	case neutralTools[call.Name]:
		// 提问/通知/看 plan 不计探索,也不解除收窄。
	default:
		// 探索类。收窄期间被硬闸拒绝的探索冻结计数:拒绝本身是
		// 纠正信号,不再累积步数刷屏,也不算 correct 被无视的新证据。
		if st.narrowed && res.Status == tools.StatusDenied {
			break
		}
		st.exploreSinceWrite++
		st.exploreTotal++
		if st.correctPending {
			st.correctPending = false
			st.correctIgnored++
			if st.correctIgnored >= correctIgnoredLimit && t.gateEnabled() && !st.narrowed {
				st.narrowed = true
				st.narrowEpisodes++
				reasons = append(reasons, ReasonExploreOnly)
				level = "correct"
				line := fmt.Sprintf("【监听强纠正】宿主 correct 强纠正已被无视 %d 次仍在探索,工具面现已收窄(本轮第 %d 次):只许 plan_set/plan_update/subagent/edit_file/write_file/ask_user 与验证型 run_shell,探索类调用将被拒绝。先 plan_update 同步当前步与证据(无 plan 先 plan_set)再继续;转向成功自动恢复,不停轮。", st.correctIgnored, st.narrowEpisodes)
				if !st.subagentDispatched {
					line += designatedDispatch(st.taskHint)
				} else {
					line += "立即转向落盘/明示阻塞。"
				}
				lines = append(lines, line)
			}
		}
	}
	// 总量上限只在探索步触发:派单扣减本身不误报收窄,下一次探索才撞闸。
	totalCapped := t.conf.ExploreTotalCap > 0 && st.exploreTotal >= t.conf.ExploreTotalCap && isExploreCall(call, st.writes)
	if len(reasons) == 0 && t.conf.ExploreThreshold > 0 && (st.exploreSinceWrite >= t.conf.ExploreThreshold || totalCapped) {
		// 硬闸开启:达阈值即收窄并强纠正一次;关硬闸:旧阶梯
		// hint 后再探索 exploreWarningExtra 步升 warning。
		due := st.alertedExploreAt == 0 || (totalCapped && !st.narrowed) ||
			(!t.gateEnabled() && st.exploreSinceWrite >= st.alertedExploreAt+exploreWarningExtra)
		if due {
			warning := st.alertedExploreAt > 0
			st.alertedExploreAt = st.exploreSinceWrite
			reasons = append(reasons, ReasonExploreOnly)
			switch {
			case t.gateEnabled():
				st.narrowed = true
				st.narrowEpisodes++
				level = "correct"
				line := fmt.Sprintf("【监听强纠正】已连续 %d 个工具步只探索未写入,探索预算用尽,工具面现已收窄(本轮第 %d 次):只许 plan_set/plan_update/subagent/edit_file/write_file/ask_user 与验证型 run_shell,探索类调用将被拒绝并回转向提示。先 plan_update 同步当前步与证据(无 plan 先 plan_set)再继续;转向成功自动恢复全部工具,不停轮。", st.exploreSinceWrite, st.narrowEpisodes)
				if !st.subagentDispatched {
					line += designatedDispatch(st.taskHint)
				} else {
					line += "基于已有信息立即落盘第一版,或 ask_user 明示阻塞。"
				}
				lines = append(lines, line)
			case warning:
				level = "warning"
				lines = append(lines, fmt.Sprintf("【监听警告】已连续 %d 个工具步只探索未写入,提醒后仍未推进:立即先 plan_set 建计划(步骤带 acceptance),然后落盘第一版;确实被阻塞就明确说明阻塞,不要继续扫描。", st.exploreSinceWrite))
			default:
				lines = append(lines, fmt.Sprintf("已连续 %d 个工具步只探索未写入:基于已有信息立即落盘第一版,或派 subagent 并行调研,或直接给出结论,不要继续扫描。", st.exploreSinceWrite))
			}
			if st.writes > 0 && !st.verified {
				reasons = append(reasons, ReasonWriteUnverified)
				lines = append(lines, "本轮已有写入但未验证:先跑构建/测试确认,再继续改。")
			}
		}
	}
	if t.conf.PlanStaleSteps > 0 && st.planSeen && st.stepsSincePlan >= t.conf.PlanStaleSteps &&
		st.stepsSincePlan >= st.alertedPlanAt+t.conf.PlanStaleSteps {
		st.alertedPlanAt = st.stepsSincePlan
		reasons = append(reasons, ReasonPlanStale)
		lines = append(lines, fmt.Sprintf("plan 已 %d 步未更新:用 plan_update 同步进度与验收证据,或说明为何偏离计划。", st.stepsSincePlan))
	}
	if t.conf.PlanEarlySteps > 0 && !st.planSeen && !st.earlyAlerted &&
		st.earlyTools >= t.conf.PlanEarlySteps {
		// 只提醒不阻断,每轮一次;已有 plan(跨轮 planSeen)不提醒,
		// 续作回合靠 plan 停滞信号管同步,不在这里重复打扰。
		st.earlyAlerted = true
		reasons = append(reasons, ReasonPlanMissing)
		lines = append(lines, fmt.Sprintf("本轮前 %d 个工具还没有 plan:这是任务类回合,先 plan_set 建计划(每步写 acceptance)再继续,不要探索完才补;纯问答可忽略。", st.earlyTools))
	}
	if len(reasons) == 0 {
		return nil
	}
	return st.emitAlert(&Alert{
		SessionID: call.SessionID,
		Reasons:   reasons,
		Level:     level,
		Text:      "【监听提醒】" + strings.Join(lines, ""),
	})
}

// takePending 取走某会话待注入提示(注入一次即清,不重复打扰)。
func (t *tracker) takePending(sessionID string) *Alert {
	t.mu.Lock()
	defer t.mu.Unlock()
	st := t.sessions[sessionID]
	if st == nil || st.pending == nil {
		return nil
	}
	alert := st.pending
	st.pending = nil
	return alert
}

// Plugin 返回 watch-policy 插件:inject tools 注册硬闸 Guard。
func Plugin() contract.Plugin {
	return contract.Func(PolicyName, func(ctx contract.Context, cfg contract.Config) (contract.Dispose, error) {
		var conf config
		if err := cfg.Decode(&conf); err != nil {
			return nil, contract.Fail(contract.CodeInvalid, "watch-policy: 解析配置失败: %v", err)
		}
		reg, err := contract.Service[*tools.Registry](ctx, "tools")
		if err != nil {
			return nil, err
		}
		tr := newTracker(conf)
		// 硬闸走 Guard 同步拒绝(强制逻辑不走事件);Effect 托管,
		// 插件卸载/重载时撤销,不留旧 tracker 的闸。
		if _, err := ctx.Effect("explore-gate", func() (contract.Dispose, error) {
			return reg.Guard(tr.check)
		}); err != nil {
			return nil, err
		}
		// 批 S:每次模型调用后 agent-loop 广播本轮累计用量,思考
		// 软预算靠它计量(供应商不报 reasoning_tokens 时恒 0,不触发)。
		ctx.On(seamagent.EventUsage, func(_ context.Context, _ contract.Context, args []any) (any, error) {
			if len(args) > 0 {
				if ev, ok := args[0].(seamagent.UsageEvent); ok {
					tr.noteUsage(ev.SessionID, ev.TurnID, ev.Usage)
				}
			}
			return nil, nil
		})
		ctx.On(tools.EventResult, func(_ context.Context, _ contract.Context, args []any) (any, error) {
			if len(args) == 0 {
				return nil, nil
			}
			payload, ok := args[0].(map[string]any)
			if !ok {
				return nil, nil
			}
			call, _ := payload["call"].(tools.CallInfo)
			res, _ := payload["result"].(tools.Result)
			if alert := tr.observe(call, res); alert != nil {
				emitAlert(ctx, alert)
			}
			return nil, nil
		})
		ctx.OnWaterfall(llm.EventRequest, func(_ context.Context, _ contract.Context, input any, next contract.Next) (any, error) {
			if req, ok := input.(*llm.Request); ok && req != nil {
				// 数历史里宿主 correct 注入:新增一条即待观察是否被无视。
				seen := 0
				for _, m := range req.Messages {
					if m.Role != llm.RoleUser {
						continue
					}
					for _, b := range m.Content {
						if b.Kind == llm.BlockText && strings.HasPrefix(b.Text, CorrectMarker) {
							seen++
						}
					}
				}
				tr.noteCorrect(req.SessionID, req.TurnID, seen)
				tr.noteTaskHint(req.SessionID, req.TurnID, taskHintFromMessages(req.Messages))
				// 批 V 硬闸补漏:写入后 shell 不全算验证(只认 verifyRe 词表,
				// 只读 shell 永远算探索,草稿写入不是探索通行证);探索预算累计制
				// (plan_update 减半、subagent 折扣不清零、整轮探索总量上限默认
				// 40);分析类任务转向出口含「直接给结论」;correct 去重按原因+级别
				// 计,不被步数变化的文案绕过。宿主慢路 bot_watch 同口径。
				//
				// 批 S 思考软预算:超限后这一步起降档(只改这一次
				// 请求的档位覆盖,不动配置、不停轮);首次跨档时
				// 注入明示并上报宿主,模型与用户都看得见。
				if target, alert := tr.reasoningDowngrade(req.SessionID, req.TurnID); target != "" || alert != nil {
					if target != "" {
						req.ReasoningEffort = target
					}
					if alert != nil {
						req.Messages = append(req.Messages, llm.Message{
							Role:    llm.RoleSystem,
							Content: []llm.Block{{Kind: llm.BlockText, Text: alert.Text}},
						})
						emitAlert(ctx, alert)
					}
				}
				if alert := tr.takePending(req.SessionID); alert != nil {
					req.Messages = append(req.Messages, llm.Message{
						Role:    llm.RoleSystem,
						Content: []llm.Block{{Kind: llm.BlockText, Text: alert.Text}},
					})
				}
			}
			return next(input)
		})
		return nil, nil
	}).WithInject("tools")
}

// emitAlert 广播一次监听命中:进程内事件 + control/update 快路桥
// 上报宿主落盘展示,否则干预只注入模型、界面上看不到监听在陪跑。
func emitAlert(ctx contract.Context, alert *Alert) {
	ctx.Emit(EventAlert, *alert)
	if data, err := json.Marshal(control.WatchAlert{
		Reasons: alert.Reasons, Level: alert.Level, Text: alert.Text,
	}); err == nil {
		ctx.Emit(control.EventUpdate, control.Update{
			SessionID: alert.SessionID, Kind: control.UpdateWatchAlert, Data: data,
		})
	}
}
