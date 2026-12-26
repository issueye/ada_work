package app

// bot_watch.go 是单机器人直聊的慢路监听:watch 循环每 tick 顺带扫描
// 正在运行的普通会话(非编排任务),信号与编排 watch 共用原因码词表。
//
// 快路在 agent 进程内:agent-loop guard(错误连击/熔断)+ watch-policy
// 插件(探索/plan 停滞注入)。慢路在宿主:跨会话可见、干预阶梯
// hint→warning→强纠正、事件落盘供机器人页回看。
//
// 原则(Jessica 定):单机器人直聊监听永不停轮——监听是陪跑纠偏,
// 让机器人回主线持续任务直到完成,不是终止对话。所有干预都是注入
// 纠正后继续生成;停轮只剩用户手动停止与 agent-loop 熔断(最后防线,
// 与监听无关)。编排 watch 同样从不停轮:它提醒 leader 并可选 steer
// 注入任务回合,区别只是干预对象与通道。
// 每机器人可关(Bot.WatchOff);全局开关与编排 watch 共用 WatchConfig。

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// 单机器人监听原因码(与编排 watch 的 idle/long/tool-failures 并列)。
const (
	WatchReasonExploreOnly = "explore-only"
	WatchReasonPlanStale   = "plan-stale"
	// WatchReasonPlanMissing 是快路 plan 前置提醒(批 T),宿主慢路不产出。
	WatchReasonPlanMissing     = "plan-missing"
	WatchReasonRepeatedCall    = "repeated-call"
	WatchReasonWriteUnverified = "write-unverified"
	WatchReasonContextHigh     = "context-high"
	// WatchReasonReasoningBudget 是快路思考软预算超限(批 S),宿主慢路不产出。
	WatchReasonReasoningBudget = "reasoning-budget"
)

// 慢路阈值:快路 12 步硬闸收窄工具面;慢路 16 步介入。
// 阶梯 hint→warning→correct(强纠正),任何原因都不停轮:验证阶段
// 误报、任务 3/4 时被 paused 终止的教训后,paused 阶梯整删。
const (
	botWatchExploreThreshold = 16
	// botWatchExploreTotalCap 整轮探索总量上限,与快路 exploreTotalCap 同口径(批 V)。
	botWatchExploreTotalCap = 40
	botWatchErrorStreak     = 3
	botWatchContextPercent  = 85
	botWatchCooldown        = 2 * time.Minute
	botWatchMaxEvents       = 50
)

// BotWatchEvent 是一次单机器人监听干预记录,随会话落盘。
type BotWatchEvent struct {
	At      time.Time `json:"at"`
	Level   string    `json:"level"` // hint / warning / correct(旧落盘 paused 兼容展示)
	Reasons []string  `json:"reasons,omitempty"`
	Text    string    `json:"text"`
	// Source 是干预来源:快路(watch-policy 进程内)/ 慢路(宿主扫描)。
	// 旧落盘事件为空,展示时按慢路计。
	Source string `json:"source,omitempty"`
}

// botWatchState 是单会话的干预阶梯状态(内存,不落盘;回合结束即清)。
type botWatchState struct {
	level   int
	lastAt  time.Time
	lastKey string
	// 同文去重:同一文案最多注入 2 次,之后变文案(批 Q;真实会话
	// correct 同文注入 20 次被无视,刷屏不产生新信息)。
	lastText string
	sameText int
	corrects int
	// correctKey/correctSame 是 correct 去重上限(批 V):同原因集
	// correct 最多注入 2 次,文案带步数变化不绕过。
	correctKey  string
	correctSame int
}

// botWatchSignals 是从当前回合工具序列算出的信号快照。
type botWatchSignals struct {
	exploreSinceWrite int
	exploreTotal      int
	errorStreak       int
	errorCategory     string
	repeatedFailed    int
	writes            int
	verified          bool
	contextPercent    int
	// subagentDispatched 是本轮是否已派过 subagent(批 R 指定派单
	// 前提:没派过才指定派 explore,派过不再重复指定)。
	subagentDispatched bool
}

var botWatchErrCodeRe = regexp.MustCompile(`\bE[A-Z]{3,}\b`)

// botWatchVerifyRe 识别验证型 shell 命令(构建/测试/检查):跑验证是
// 推进不是探索,连跑多少步都不累计探索计数。快路 watch-policy 同口径。
var botWatchVerifyRe = regexp.MustCompile(`(?i)\b(go\s+(test|build|vet)|npm\s+(test|run)|yarn\s+(test|build)|pnpm\s+(test|run)|cargo\s+(test|build|check)|pytest|dotnet\s+(test|build)|mvn\s+(test|verify)|gradle\w*\s+(test|build|check)|make\s+(test|check|build)|tsc|eslint|gofmt|staticcheck)\b`)

// botWatchProgressTool 是不计探索的推进型工具:plan 同步、委派、后台等待。
var botWatchProgressTool = map[string]bool{
	"plan_set": true, "plan_update": true, "subagent": true,
	"background_wait": true, "background_status": true, "background_list": true,
}

// botWatchIsVerifyShell 判断一次 shell 调用是不是验证动作:只认
// 构建/测试词表(批 V,与快路同口径)。写入后的只读 shell 永远
// 算探索,草稿写入不是探索通行证。
func botWatchIsVerifyShell(name, args string, writes int) bool {
	if name != "run_shell" && name != "background_run" {
		return false
	}
	return botWatchVerifyRe.MatchString(args)
}

// botWatchNeutralTool 不计探索也不算转向,与快路 neutralTools 同口径。
var botWatchNeutralTool = map[string]bool{
	"ask_user": true, "confirm": true, "notify_user": true,
	"plan_show": true, "background_cancel": true, "tool_exec": true,
}

func botWatchScanSignals(s *Session) botWatchSignals {
	var sig botWatchSignals
	if s == nil || len(s.Messages) == 0 {
		return sig
	}
	if s.Usage != nil && s.Usage.ContextWindow > 0 {
		sig.contextPercent = s.Usage.ContextUsed * 100 / s.Usage.ContextWindow
	}
	last := s.Messages[len(s.Messages)-1]
	if last.Role != RoleAssistant {
		return sig
	}
	failedKeys := map[string]int{}
	streakCat := ""
	for _, tc := range last.Tools {
		if tc == nil {
			continue
		}
		if tc.Name == "subagent" {
			sig.subagentDispatched = true
		}
		if tc.State == ToolRunning {
			continue
		}
		failed := tc.State == ToolFailed
		// 批 V 累计制与快路同口径:写入/plan_set 重置连续计数,
		// plan_update/subagent 减半不清零,总量 exploreTotal 不清;
		// 只读 shell 永远算探索,中性工具不计。
		switch {
		case !failed && (tc.Name == "write_file" || tc.Name == "edit_file"):
			sig.writes++
			sig.verified = false
			sig.exploreSinceWrite = 0
		case tc.Name == "plan_set" && !failed:
			sig.exploreSinceWrite = 0
		case (tc.Name == "plan_update" || tc.Name == "subagent") && !failed:
			sig.exploreSinceWrite /= 2
			if tc.Name == "subagent" {
				sig.exploreTotal += 6 // 批 W 父预算扣减,与快路同口径
			}
		case botWatchIsVerifyShell(tc.Name, tc.Args, sig.writes):
			sig.verified = true
			if !failed {
				sig.exploreSinceWrite = 0
			}
		case botWatchProgressTool[tc.Name] || botWatchNeutralTool[tc.Name]:
			// 后台等待/提问/看 plan 不计探索。
		default:
			sig.exploreSinceWrite++
			sig.exploreTotal++
		}
		if failed {
			cat := botWatchErrCodeRe.FindString(tc.Result)
			if cat == "" {
				cat = "error"
			}
			if cat == streakCat {
				sig.errorStreak++
			} else {
				streakCat = cat
				sig.errorStreak = 1
			}
			sig.errorCategory = cat
			key := tc.Name + "\x00" + tc.Args
			failedKeys[key]++
			if failedKeys[key] > sig.repeatedFailed {
				sig.repeatedFailed = failedKeys[key]
			}
		} else {
			streakCat = ""
			sig.errorStreak = 0
		}
	}
	return sig
}

// botWatchReasons 由信号判定原因码;纯函数,便于回放测试。
func botWatchReasons(s *Session, sig botWatchSignals, now time.Time, cfg WatchConfig) []string {
	var reasons []string
	if sig.errorStreak >= botWatchErrorStreak {
		reasons = append(reasons, WatchReasonToolFailures)
	}
	if sig.repeatedFailed >= 2 {
		reasons = append(reasons, WatchReasonRepeatedCall)
	}
	if sig.exploreSinceWrite >= botWatchExploreThreshold || sig.exploreTotal >= botWatchExploreTotalCap {
		reasons = append(reasons, WatchReasonExploreOnly)
		if sig.writes > 0 && !sig.verified {
			reasons = append(reasons, WatchReasonWriteUnverified)
		}
	}
	if s != nil && s.Todo != nil {
		done, total := s.Todo.Counts()
		if total > 0 && done < total && !s.Todo.Updated.IsZero() &&
			now.Sub(s.Todo.Updated) >= cfg.LongAlert {
			reasons = append(reasons, WatchReasonPlanStale)
		}
	}
	if sig.contextPercent >= botWatchContextPercent {
		reasons = append(reasons, WatchReasonContextHigh)
	}
	if s != nil && !s.Updated.IsZero() && now.Sub(s.Updated) >= cfg.IdleAlert {
		reasons = append(reasons, WatchReasonIdle)
	}
	return reasons
}

func botWatchText(bot *Bot, sess *Session, sig botWatchSignals, reasons []string, level string) string {
	var sb strings.Builder
	// 【监听·correct】前缀与快路 watch-policy 的 CorrectMarker 共用
	// 词表:快路据此数 correct 被无视次数,无视 2 次升级收窄工具面。
	fmt.Fprintf(&sb, "【监听·%s】%s", level, bot.Name)
	parts := []string{}
	for _, r := range reasons {
		switch r {
		case WatchReasonToolFailures:
			parts = append(parts, fmt.Sprintf("工具同类失败连击 %d 次(%s)", sig.errorStreak, sig.errorCategory))
		case WatchReasonRepeatedCall:
			parts = append(parts, fmt.Sprintf("相同失败调用重复 %d 次", sig.repeatedFailed))
		case WatchReasonExploreOnly:
			parts = append(parts, fmt.Sprintf("连续 %d 步只探索未写入", sig.exploreSinceWrite))
		case WatchReasonWriteUnverified:
			parts = append(parts, "写后未验证")
		case WatchReasonPlanStale:
			parts = append(parts, "plan 长时间未更新")
		case WatchReasonContextHigh:
			parts = append(parts, fmt.Sprintf("上下文已用 %d%%", sig.contextPercent))
		case WatchReasonIdle:
			parts = append(parts, "长时间无新活动")
		default:
			parts = append(parts, r)
		}
	}
	sb.WriteString(":" + strings.Join(parts, "；") + "。")
	switch level {
	case "hint":
		sb.WriteString("请换策略推进:核对参数/原文、落盘第一版或派 subagent,不要原样重试。")
	case "warning":
		sb.WriteString("再次提醒:立即换策略并回报当前进度与下一步。")
	case "correct":
		// 强纠正:不终止,给具体主线下一步,注入后继续生成。
		sb.WriteString("强纠正(不终止任务,继续推进):")
		sb.WriteString(botWatchNextStep(sess, reasons))
		// 批 R 指定派单:探索超阈值且本轮未派过 subagent 时,不再
		// 给「或派 subagent」选项,指定立即派 explore 并拟好 prompt。
		// 宿主自动派单评估后不做(档案配置在 preset、自动派不进
		// 工具卡看板不可见、摘要注入运行中回合无通道),降级为
		// 指定动作+快路硬闸收窄工具面。
		if !sig.subagentDispatched {
			for _, r := range reasons {
				if r == WatchReasonExploreOnly {
					sb.WriteString(botWatchDesignatedDispatch(sess))
					break
				}
			}
		}
	}
	sb.WriteString("(宿主监听自动注入,不是用户消息。)")
	return sb.String()
}

// botWatchNextStep 给强纠正的具体主线下一步:plan 剩余步优先,
// 再按原因给换策略动作;真阻塞时明示标 blocked 而不是停下。
func botWatchNextStep(sess *Session, reasons []string) string {
	// 批 T correct 与 plan 联动:先同步 plan 再继续转向动作,
	// 硬闸放行面本就含 plan_set/plan_update,不停轮。
	parts := []string{"先 plan_update 同步当前步与证据(无 plan 先 plan_set)再继续"}
	if sess != nil && sess.Todo != nil {
		done, total := sess.Todo.Counts()
		var remain []string
		for _, step := range sess.Todo.Steps {
			if step.Status != "completed" && len(remain) < 3 {
				remain = append(remain, step.Content)
			}
		}
		if total > 0 && len(remain) > 0 {
			parts = append(parts, fmt.Sprintf("回到主线 plan(%d/%d 已完成),下一步:%s",
				done, total, strings.Join(remain, " → ")))
		}
	}
	for _, r := range reasons {
		switch r {
		case WatchReasonRepeatedCall, WatchReasonToolFailures:
			parts = append(parts, "相同失败不要原样重试:先读原文/核对参数与环境,换工具或换做法再落一刀")
		case WatchReasonExploreOnly:
			parts = append(parts, "停止探索,先 plan_set 或落盘第一版再迭代")
		case WatchReasonWriteUnverified:
			parts = append(parts, "先跑验证确认已写改动,再继续下一步")
		case WatchReasonPlanStale:
			parts = append(parts, "plan_update 同步真实进度,已完成步带 evidence 标记")
		case WatchReasonContextHigh:
			parts = append(parts, "优先收尾当前步并落盘,细节写进文件/plan 不要堆上下文")
		}
	}
	parts = append(parts, "若确实阻塞,plan_update 标 blocked 并说明缺什么,然后做能做的部分,不要停下等裁决")
	return strings.Join(parts, "；") + "。"
}

// botWatchDesignatedDispatch 是批 R 指定派单文案:指定下一次调用
// 直接用 subagent 派 explore,prompt 按 plan 第一步(或当前任务)
// 拟好可照抄。快路 watch-policy 有同口径一份,改一处须改另一处。
func botWatchDesignatedDispatch(sess *Session) string {
	subject := ""
	if sess != nil && sess.Todo != nil {
		for _, step := range sess.Todo.Steps {
			if step.Status == "completed" || strings.TrimSpace(step.Content) == "" {
				continue
			}
			subject = step.Content
			if step.Acceptance != "" {
				subject += "(验收:" + step.Acceptance + ")"
			}
			break
		}
	}
	if subject == "" && sess != nil {
		for i := len(sess.Messages) - 1; i >= 0; i-- {
			m := sess.Messages[i]
			if m != nil && m.Role == RoleUser && strings.TrimSpace(m.Text) != "" &&
				!strings.HasPrefix(m.Text, "【监听") {
				subject = m.Text
				break
			}
		}
	}
	subject = strings.Join(strings.Fields(subject), " ")
	if subject == "" {
		subject = "当前任务"
	}
	clip := func(s string, n int) string {
		if r := []rune(s); len(r) > n {
			return string(r[:n]) + "…"
		}
		return s
	}
	return fmt.Sprintf("指定动作(不要再自己探索):下一次调用直接用 subagent 工具派 explore——agent=\"explore\",description=\"只读调研:%s\",prompt=\"只读调研并回报,不要改文件:%s。查清相关代码位置、调用链与已有约定,回报文件路径、关键结论与不确定点;需要查工作区外依赖源码(module cache 等)时在回报里明说,不要自己绕。\"。派单成功即转向、快路硬闸自动恢复工具面;拿到摘要后基于摘要落盘第一版,不要把探索搬回自己上下文重做。", clip(subject, 60), clip(subject, 200))
}

// scanBotSessions 是慢路一次扫描+干预;只在 UI 线程调用。
// 返回本次干预次数(测试断言用)。
func (a *App) scanBotSessions(now time.Time, cfg WatchConfig) int {
	if a == nil || !cfg.Enabled {
		return 0
	}
	if a.botWatchStates == nil {
		a.botWatchStates = map[int]*botWatchState{}
	}
	acted := 0
	for _, s := range a.Sessions {
		if s == nil || s.Archived || s.TaskID != 0 || s.BotID == 0 {
			continue // 编排任务会话归 leader watch,不重复监听
		}
		bot := a.BotByID(s.BotID)
		if bot == nil || bot.WatchOff {
			continue
		}
		if !s.Running() {
			delete(a.botWatchStates, s.ID) // 回合结束阶梯清零
			continue
		}
		sig := botWatchScanSignals(s)
		reasons := botWatchReasons(s, sig, now, cfg)
		if len(reasons) == 0 {
			continue
		}
		st := a.botWatchStates[s.ID]
		if st == nil {
			st = &botWatchState{}
			a.botWatchStates[s.ID] = st
		}
		// 原因集变化不重置阶梯:explore 后叠加 idle 是同一场停滞的加重,不是新问题。
		st.lastKey = strings.Join(reasons, ",")
		if !st.lastAt.IsZero() && now.Sub(st.lastAt) < botWatchCooldown {
			continue
		}
		st.level++
		st.lastAt = now
		// 阶梯 hint→warning→correct(强纠正);任何信号都不停轮,
		// 强纠正注入具体下一步后继续生成,阶梯封顶 correct;同文
		// 最多 2 次后变文案,被无视 2 次由快路硬闸收窄工具面。
		level := "hint"
		if st.level == 2 {
			level = "warning"
		} else if st.level >= 3 {
			level = "correct"
		}
		// 批 V correct 去重上限:同原因集 correct 最多注入 2 次。
		// 文案带步数每条都不同,按确切文案去重会被绕过(19 条教训);
		// 超限后快路硬闸已收窄工具面,慢路不再刷屏。
		if level == "correct" {
			key := strings.Join(reasons, ",")
			if key == st.correctKey {
				if st.correctSame >= 2 {
					continue
				}
				st.correctSame++
			} else {
				st.correctKey = key
				st.correctSame = 1
			}
			st.corrects++
		}
		text := botWatchText(bot, s, sig, reasons, level)
		// 同文去重:同一文案最多注入 2 次;再犯变文案明示次数与
		// 硬闸收窄,不再同文刷屏。lastText 存原文案,变文案每次数
		// 不同,保证任一确切文案 ≤2 次。
		if text == st.lastText {
			st.sameText++
			if st.sameText > 2 {
				text = fmt.Sprintf("%s(第 %d 次强纠正,同文不再重复:快路探索预算硬闸已收窄工具面,请按被拒提示转向 plan/落盘/subagent/ask_user,不要继续探索。)", text, st.corrects)
			}
		} else {
			st.lastText = text
			st.sameText = 1
		}
		s.WatchEvents = append(s.WatchEvents, BotWatchEvent{At: now, Level: level, Reasons: reasons, Text: text, Source: "慢路"})
		if len(s.WatchEvents) > botWatchMaxEvents {
			s.WatchEvents = s.WatchEvents[len(s.WatchEvents)-botWatchMaxEvents:]
		}
		_ = a.InsertContext(s.ID, text, "监听")
		acted++
	}
	if acted > 0 {
		a.persist()
	}
	return acted
}

// SetBotWatch 开关单个机器人的监听(机器人页内联开关)。
func (a *App) SetBotWatch(botID int, on bool) error {
	bot := a.BotByID(botID)
	if bot == nil {
		return fmt.Errorf("机器人不存在")
	}
	bot.WatchOff = !on
	a.persist()
	return nil
}

// BotWatchEvents 返回某机器人最近的监听事件(跨其会话,新→旧,最多 limit 条)。
func (a *App) BotWatchEvents(botID, limit int) []BotWatchEvent {
	if limit <= 0 {
		limit = 10
	}
	var out []BotWatchEvent
	for _, s := range a.Sessions {
		if s == nil || s.BotID != botID {
			continue
		}
		out = append(out, s.WatchEvents...)
	}
	// 按时间倒序(事件量小,插入排序足够)。
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].At.After(out[j-1].At); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// NoteWatchAlert 记录快路(watch-policy)干预事件:经 control/update
// 桥回宿主,落盘进该会话 WatchEvents 与慢路合并展示。
// 与最近一条同级同文重复时去重(快慢两路可能报同一场停滞)。
func (a *App) NoteWatchAlert(botID, turn int, level string, reasons []string, text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	if level == "" {
		level = "hint"
	}
	if level == "paused" {
		level = "correct" // paused 阶梯已删,旧上报按强纠正计
	}
	a.apply(func() {
		_, s := a.botTurn(botID, turn)
		if s == nil {
			return
		}
		if n := len(s.WatchEvents); n > 0 {
			last := s.WatchEvents[n-1]
			if last.Level == level && last.Text == text {
				return
			}
		}
		s.WatchEvents = append(s.WatchEvents, BotWatchEvent{
			At: a.now(), Level: level, Reasons: reasons, Text: text, Source: "快路",
		})
		if len(s.WatchEvents) > botWatchMaxEvents {
			s.WatchEvents = s.WatchEvents[len(s.WatchEvents)-botWatchMaxEvents:]
		}
		a.persist()
	})
}

// WatchPanelBot 是监听面板里一个机器人的开关行。
type WatchPanelBot struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	WatchOff bool   `json:"watchOff"`
	Running  bool   `json:"running"`
}

// WatchPanelEvent 是跨机器人事件流的一条(带机器人名与来源)。
type WatchPanelEvent struct {
	BotName string    `json:"botName"`
	At      time.Time `json:"at"`
	Level   string    `json:"level"`
	Reasons []string  `json:"reasons,omitempty"`
	Text    string    `json:"text"`
	Source  string    `json:"source"`
}

// WatchPanelInfo 是监听面板的整页快照:开关汇总、阈值口径、事件流。
// 阈值是展示口径(快路 preset 可改,面板明示默认值),不冒充实时配置。
type WatchPanelInfo struct {
	GlobalEnabled bool              `json:"globalEnabled"`
	Bots          []WatchPanelBot   `json:"bots"`
	Events        []WatchPanelEvent `json:"events"`
	Thresholds    []string          `json:"thresholds"`
	Ladder        []string          `json:"ladder"`
}

// WatchPanelInfo 组装监听面板快照;事件跨机器人新→旧,最多 50 条。
func (a *App) WatchPanelInfo() WatchPanelInfo {
	info := WatchPanelInfo{
		GlobalEnabled: WatchConfigFromPrefs(a.Prefs, nil).Enabled,
		Thresholds: []string{
			"快路 watch-policy:连续 12 步只探索未写入 → 探索预算硬闸收窄工具面(只许 plan/subagent/写入/ask_user/验证,探索类调用被拒回转向提示),转向成功自动恢复(preset exploreThreshold 可改,disableExploreGate 可关硬闸只留软提示)",
			"快路 plan 前置:任务类回合前 3 个工具(探索/写入)无 plan → hint 提醒先 plan_set,不阻断(preset planEarlySteps 可改,已有 plan 不重复提醒)",
			"快路 plan 停滞:plan 建立后 40 步未更新 → hint(preset planStaleSteps 可改)",
			"慢路宿主扫描:16 步只探索 / 工具同类失败连击 3 / 相同失败调用重复 / 上下文 ≥85% / 长时间无活动",
			"完成判定:工具 ≥8 次零写入零 plan 打回;无正文收尾打回一次,仍空明示中断",
		},
		Ladder: []string{
			"原则:单机器人监听永不停轮——陪跑纠偏让机器人回主线持续任务直到完成,干预全部是注入后继续生成",
			"hint:注入纠正提示(参数对照/落盘第一版/派 subagent)",
			"warning:要求换策略并回报进度与下一步",
			"correct 强纠正:先 plan_update 同步当前步与证据(无 plan 先 plan_set)再继续,带 plan 剩余步与具体换策略动作注入,继续推进;真阻塞标 blocked 做能做的部分。同文最多注入 2 次后变文案;被无视 2 次快路升级收窄工具面(硬闸),不停轮。探索超阈值且本轮未派过 subagent 时强纠正指定立即派 explore(prompt 按 plan 第一步拟好可照抄),硬闸拒绝文案同样指定;宿主不自动派单(看板不可见/无注入通道),靠指定动作+收窄工具面",
			"停轮只剩用户手动停止与 agent-loop 熔断(同工具同类失败连击的最后防线,附续跑快照),监听不触发停轮;编排 watch 同样不停轮,只提醒 leader/steer 注入",
		},
	}
	names := map[int]string{}
	for _, b := range a.Bots {
		if b == nil {
			continue
		}
		names[b.ID] = b.Name
		running := false
		for _, s := range a.Sessions {
			if s != nil && s.BotID == b.ID && s.Running() {
				running = true
				break
			}
		}
		info.Bots = append(info.Bots, WatchPanelBot{ID: b.ID, Name: b.Name, WatchOff: b.WatchOff, Running: running})
	}
	for _, s := range a.Sessions {
		if s == nil || s.BotID == 0 {
			continue
		}
		for _, ev := range s.WatchEvents {
			src := ev.Source
			if src == "" {
				src = "慢路"
			}
			info.Events = append(info.Events, WatchPanelEvent{
				BotName: names[s.BotID], At: ev.At, Level: ev.Level,
				Reasons: ev.Reasons, Text: ev.Text, Source: src,
			})
		}
	}
	for i := 1; i < len(info.Events); i++ {
		for j := i; j > 0 && info.Events[j].At.After(info.Events[j-1].At); j-- {
			info.Events[j], info.Events[j-1] = info.Events[j-1], info.Events[j]
		}
	}
	if len(info.Events) > 50 {
		info.Events = info.Events[:50]
	}
	if info.Bots == nil {
		info.Bots = []WatchPanelBot{}
	}
	if info.Events == nil {
		info.Events = []WatchPanelEvent{}
	}
	return info
}
