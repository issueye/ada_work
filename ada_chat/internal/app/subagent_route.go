package app

// 批3 路由判断:生成中/后台子代理运行时用户再发,先判定去向
// 并在输入区上方 chip 明示,可改道。规则优先、可解释(每条
// 判定带 Reason)。去阻塞口径:生成中再发默认 steer——注入
// 当前轮(steerMain,下一步读到)或发给运行中子代理,不再
// 「去向不明确保守排队」;不确定也 steer,chip 明示默认目标
// 与可改道(改道里保留排队/新任务/直答)。只有明说等结果
// (queueWait)与用户改道选排队时才排队。
//
// 去向:
//   - steerMain:插话注入当前轮(session/inject,下一步读到);
//   - steer:补充纠正 → 送达对应运行中子代理;
//   - continue:指名已结束子代理 → 续聊同一子会话(主轮忙时
//     插话注入请当前轮续派,不排队等主轮结束);
//   - newTask:新独立任务 → 空闲新一轮(忙时默认 steerMain,
//     当前轮无关时应异步派发,见 Send 插话文案);
//   - direct:简单问答 → 空闲新一轮直答(忙时 steerMain);
//   - queueWait:明说依赖子任务结果 → 排队绑定 taskId;
//   - queue:仅用户改道选择 → 生成中排队/空闲新轮。
//
// 判定只在「父轮生成中或有活跃子代理」时介入;完全空闲且无
// 子代理时不判定(普通发送),chip 不出现。

import (
	"encoding/json"
	"strings"
)

// RouteKind 是路由去向种类。
type RouteKind string

const (
	RouteSteerMain RouteKind = "steerMain"
	RouteSteer     RouteKind = "steer"
	RouteContinue  RouteKind = "continue"
	RouteNewTask   RouteKind = "newTask"
	RouteDirect    RouteKind = "direct"
	RouteQueueWait RouteKind = "queueWait"
	RouteQueue     RouteKind = "queue"
)

// RouteDecision 是一次路由判定:去向+目标坐标+可解释理由。
// SessionID/Draft 绑定判定上下文,草稿变化后改道失效。
type RouteDecision struct {
	Kind      RouteKind
	SessionID int
	Draft     string
	// 目标子代理坐标(steer/continue/queueWait)。
	Turn           int
	ToolID         string
	ChildSessionID string
	TaskKey        string // queueWait 绑定键(taskId 优先,否则卡片 id)
	Title          string // 目标子任务名(chip 展示)
	Reason         string
	// Overridden 标记用户改道选择(chip 展示「已改道」)。
	Overridden bool
}

// Label 是 chip 主文案:去向一句话。
func (d RouteDecision) Label() string {
	switch d.Kind {
	case RouteSteerMain:
		return "插话注入当前轮 · 下一步读到"
	case RouteSteer:
		return "发给运行中的「" + d.Title + "」"
	case RouteContinue:
		return "续聊已结束的「" + d.Title + "」"
	case RouteNewTask:
		return "新任务 · 新一轮派发"
	case RouteDirect:
		return "直接回答 · 不派子代理"
	case RouteQueueWait:
		return "等「" + d.Title + "」完成后发送"
	case RouteQueue:
		return "排队 · 本轮结束后发送"
	}
	return string(d.Kind)
}

// routeSubagent 是判定用的子代理摘要(从卡片折算,不依赖 UI 投影)。
type routeSubagent struct {
	turn    int
	toolID  string
	childID string
	taskID  string
	title   string
	agent   string
	active  bool
}

// hasReachableSubagent 廉价预检会话里有没有可达(活跃)
// 子代理:与 routeSubagentsOf 的 reachable 同口径,但只
// 对 running 卡解码 details 判 async,其余卡零解码。
func (a *App) hasReachableSubagent(s *Session) bool {
	for _, m := range s.Messages {
		if m == nil {
			continue
		}
		for _, c := range m.Tools {
			if c == nil || c.State != ToolRunning ||
				!strings.EqualFold(c.Name, "subagent") {
				continue
			}
			if !c.LiveSubagent && !m.Streaming {
				d, ok := subagentDetailsOf(c)
				if !ok || !d.Subagent.Async {
					continue
				}
			}
			if a.steerUnreachable(s.ID, m.ID, c.ID) {
				continue
			}
			return true
		}
	}
	return false
}

func (a *App) routeSubagentsOf(s *Session) []routeSubagent {
	var out []routeSubagent
	seen := map[string]int{}
	for _, m := range s.Messages {
		if m == nil {
			continue
		}
		for _, c := range m.Tools {
			if c == nil || !strings.EqualFold(c.Name, "subagent") {
				continue
			}
			d, _ := subagentDetailsOf(c)
			var args struct {
				Agent       string `json:"agent"`
				Description string `json:"description"`
				TaskID      string `json:"taskId"`
			}
			_ = json.Unmarshal([]byte(c.Args), &args)
			// 可达性与真实运行对齐:光卡片 running 不算——
			// 父轮已结束又非异步/Live 的是落盘残留僵尸卡,
			// steer 已明确未送达的也排除,路由条不把去向
			// 定给发不通的子代理(改道新一轮/其它活跃)。
			reachable := c.State == ToolRunning &&
				(c.LiveSubagent || d.Subagent.Async || m.Streaming) &&
				!a.steerUnreachable(s.ID, m.ID, c.ID)
			// childID/title 与 subagentChildID/subagentLabel
			// 同口径,但复用上面已解码的 d/args,不再对同一
			// 张卡重复 Unmarshal(批1)。
			title := "子任务"
			if desc := strings.TrimSpace(args.Description); desc != "" {
				title = Clip(desc, 80)
			} else if ag := strings.TrimSpace(args.Agent); ag != "" {
				title = ag + " 子任务"
			}
			r := routeSubagent{
				turn: m.ID, toolID: c.ID,
				childID: strings.TrimSpace(d.Subagent.ChildSessionID),
				taskID:  firstNonEmptyStr(d.Subagent.TaskID, args.TaskID),
				title:   title,
				agent:   firstNonEmptyStr(d.Subagent.Agent, args.Agent),
				active:  reachable,
			}
			key := r.childID
			if key == "" {
				key = "call:" + c.ID
			}
			if i, ok := seen[key]; ok {
				out[i] = r
			} else {
				seen[key] = len(out)
				out = append(out, r)
			}
		}
	}
	return out
}

var (
	routeCorrectionMarks = []string{
		"不对", "不是这样", "改成", "改为", "补充一下", "再补充", "另外注意",
		"注意一下", "别忘了", "不要用", "别用", "停下", "先别", "纠正",
		"更正", "应该是", "换成", " instead", "actually",
	}
	routeDependMarks = []string{
		"等它", "等结果", "完成后", "等子任务", "基于结果", "拿到结果",
		"汇合", "合并结果", "汇总后", "等它回来", "它回来后",
	}
	routeContinueMarks = []string{
		"继续", "追问", "接着", "再问", "续聊", " follow up",
	}
	routeTaskMarks = []string{
		"帮我", "请", "实现", "修复", "写一个", "做一个", "分析", "调查",
		"检查", "评审", "重构", "添加", "新增", "优化", "排查", "生成",
	}
)

// RouteFor 判定当前草稿的去向（输入区 chip 预览）。
// show=false 表示不介入(空闲且无活跃子代理,或草稿为空/
// 带图),普通发送。批 2 起真正去向由发送消费者在消费时
// 用 routeForText 重判，chip 只是发送前预览同一判定。
func (a *App) RouteFor() (RouteDecision, bool) {
	if len(a.DraftImages) > 0 {
		return RouteDecision{}, false
	}
	return a.routeForText(a.Current(), a.Draft)
}

// routeForText 是路由判定本体：给定会话与文本按当前状态
// 判定去向（改道选择绑定草稿文本，消费者传已受理文本
// 同样命中）。
func (a *App) routeForText(s *Session, draft string) (RouteDecision, bool) {
	text := strings.TrimSpace(draft)
	if s == nil || s.BotID == 0 || text == "" {
		return RouteDecision{}, false
	}
	if compactRunning(s) {
		return RouteDecision{Kind: RouteQueue, SessionID: s.ID, Draft: text,
			Reason: "摘要压缩中,排队等压缩完成后自动发送,不注入摘要轮"}, true
	}
	if a.routeOverride != nil && a.routeOverride.SessionID == s.ID &&
		a.routeOverride.Draft == text &&
		// 改道选的 steer 目标已明确不可达时改道失效,按
		// 真实可达性重判,不拿旧选择反复撞发送失败。
		!(a.routeOverride.Kind == RouteSteer &&
			a.steerUnreachable(s.ID, a.routeOverride.Turn, a.routeOverride.ToolID)) {
		return *a.routeOverride, true
	}
	busy := s.Running()
	if !busy && !a.hasReachableSubagent(s) {
		// 空闲且无可达子代理:不介入。先廉价预检再决定
		// 是否全量折算子代理摘要(批1:草稿非空时每帧/
		// 每键都走这里,长历史下全量解码 details 是卡顿源;
		// 预检只对 running 卡解码判 async)。
		return RouteDecision{}, false
	}
	subs := a.routeSubagentsOf(s)
	var active, done []routeSubagent
	for _, r := range subs {
		if r.active {
			active = append(active, r)
		} else if r.childID != "" {
			done = append(done, r)
		}
	}
	if !busy && len(active) == 0 {
		return RouteDecision{}, false
	}
	d := RouteDecision{SessionID: s.ID, Draft: text}
	lower := strings.ToLower(text)

	// 指名匹配:标题/档案名出现在文本里(标题至少 3 字防误撞)。
	match := func(list []routeSubagent) *routeSubagent {
		for i := range list {
			r := &list[i]
			if len([]rune(r.title)) >= 3 && strings.Contains(text, r.title) {
				return r
			}
			if r.taskID != "" && strings.Contains(text, r.taskID) {
				return r
			}
		}
		return nil
	}
	containsAny := func(marks []string) bool {
		for _, mark := range marks {
			if strings.Contains(lower, strings.ToLower(mark)) {
				return true
			}
		}
		return false
	}

	// 1. 依赖结果:明说等完成再发,绑定对应子任务;未指名
	// 默认绑定最近活跃的,chip 明示可改道(这是用户明说等,
	// 不是保守排队)。
	if len(active) > 0 && containsAny(routeDependMarks) {
		target := match(active)
		uncertain := false
		if target == nil {
			target = &active[len(active)-1]
			uncertain = len(active) > 1
		}
		d.Kind, d.Turn, d.ToolID, d.ChildSessionID, d.Title =
			RouteQueueWait, target.turn, target.toolID, target.childID, target.title
		d.TaskKey = firstNonEmptyStr(target.taskID, target.toolID)
		if uncertain {
			d.Reason = "提到等子任务结果但未指名,先绑定最近运行中的子任务完成后发送;点 chip 可改道"
		} else {
			d.Reason = "提到等子任务结果,排队绑定完成后自动发送;点 chip 可改道"
		}
		return d, true
	}
	// 2. 补充纠正:steer 对应运行中子代理。多个活跃且指名
	// 不清时不排队等:默认发给最近活跃的子代理,chip 明示
	// 不确定与可改道选其它目标/排队。
	if len(active) > 0 && containsAny(routeCorrectionMarks) {
		target := match(active)
		uncertain := false
		if target == nil {
			target = &active[len(active)-1]
			uncertain = len(active) > 1
		}
		d.Kind, d.Turn, d.ToolID, d.ChildSessionID, d.Title =
			RouteSteer, target.turn, target.toolID, target.childID, target.title
		if uncertain {
			d.Reason = "补充/纠正口吻但未指名,先发给最近运行中的子代理;点 chip 可改道其它目标或排队"
		} else {
			d.Reason = "补充/纠正口吻,送达运行中的子代理下一步读到;点 chip 可改道"
		}
		return d, true
	}
	// 3. 指名已结束子代理+继续口吻:续聊同一子会话。
	if target := match(done); target != nil && containsAny(routeContinueMarks) {
		d.Kind, d.Turn, d.ToolID, d.ChildSessionID, d.Title =
			RouteContinue, target.turn, target.toolID, target.childID, target.title
		d.Reason = "指名已结束子任务并要求继续,续聊同一子会话带上下文"
		return d, true
	}
	// 4. 简单问答:短句+问号/疑问词且无任务动词。空闲直答
	// 不派;生成中插话注入当前轮下一步直答,不排队等整轮。
	if isSimpleQuestion(text) && !containsAny(routeTaskMarks) {
		if busy {
			d.Kind, d.Turn = RouteSteerMain, currentTurnID(s)
			d.Reason = "简单问答,插话注入当前轮下一步直接回答;点 chip 可改道排队/新一轮"
		} else {
			d.Kind = RouteDirect
			d.Reason = "简单问答,新一轮直接回答不派子代理;点 chip 可改道"
		}
		return d, true
	}
	// 5. 新独立任务:任务动词或长文本。空闲新一轮派发;生成
	// 中默认插话注入当前轮——与本轮相关就并入,无关由当前
	// 轮异步派发子代理(插话文案明示),不排队占会话;chip
	// 可改道排队等本轮结束再新开一轮。
	if containsAny(routeTaskMarks) || len([]rune(text)) >= 40 {
		if busy {
			d.Kind, d.Turn = RouteSteerMain, currentTurnID(s)
			d.Reason = "新任务,先插话注入当前轮:相关并入、无关异步派发后台;点 chip 可改道排队"
		} else {
			d.Kind = RouteNewTask
			d.Reason = "新独立任务,新一轮处理(机器人模式异步派发);点 chip 可改道"
		}
		return d, true
	}
	// 6. 不确定默认 steer,不保守排队:生成中注入当前轮;
	// 主轮空闲但后台子代理运行时发给最近活跃子代理。chip
	// 明示不确定,改道保留排队/新任务/直答。
	if busy {
		d.Kind, d.Turn = RouteSteerMain, currentTurnID(s)
		d.Reason = "去向不明确,先插话注入当前轮下一步读到;点 chip 可改道排队/新任务"
		return d, true
	}
	target := &active[len(active)-1]
	d.Kind, d.Turn, d.ToolID, d.ChildSessionID, d.Title =
		RouteSteer, target.turn, target.toolID, target.childID, target.title
	d.Reason = "去向不明确,先发给最近运行中的子代理;点 chip 可改道新一轮/排队"
	return d, true
}

// isSimpleQuestion 判定简单问答:带问号或疑问词且较短。
func isSimpleQuestion(text string) bool {
	if len([]rune(text)) > 60 {
		return false
	}
	if strings.ContainsAny(text, "?？") {
		return true
	}
	for _, mark := range []string{"是什么", "多少", "为什么", "怎么", "哪", "吗", "呢"} {
		if strings.Contains(text, mark) && len([]rune(text)) <= 30 {
			return true
		}
	}
	return false
}

// currentTurnID 是当前生成轮的 assistant 消息 id(steerMain
// 目标坐标);不在生成时为 0。
func currentTurnID(s *Session) int {
	if s == nil || len(s.Messages) == 0 {
		return 0
	}
	last := s.Messages[len(s.Messages)-1]
	if last.Role == RoleAssistant && last.Streaming {
		return last.ID
	}
	return 0
}

// RouteOptions 列出可改道的全部去向(chip 展开行):每个活跃
// 子代理 steer/等完成、最近已结束续聊、新任务/直答/排队。
func (a *App) RouteOptions() []RouteDecision {
	s := a.Current()
	text := strings.TrimSpace(a.Draft)
	if s == nil || text == "" {
		return nil
	}
	base := RouteDecision{SessionID: s.ID, Draft: text, Overridden: true}
	var out []RouteDecision
	if s.Running() {
		d := base
		d.Kind, d.Turn = RouteSteerMain, currentTurnID(s)
		d.Reason = "改道:插话注入当前轮"
		out = append(out, d)
	}
	subs := a.routeSubagentsOf(s)
	for _, r := range subs {
		if !r.active {
			continue
		}
		d := base
		d.Kind, d.Turn, d.ToolID, d.ChildSessionID, d.Title =
			RouteSteer, r.turn, r.toolID, r.childID, r.title
		d.Reason = "改道:发给运行中的子代理"
		out = append(out, d)
		d = base
		d.Kind, d.Turn, d.ToolID, d.ChildSessionID, d.Title =
			RouteQueueWait, r.turn, r.toolID, r.childID, r.title
		d.TaskKey = firstNonEmptyStr(r.taskID, r.toolID)
		d.Reason = "改道:等该子任务完成后发送"
		out = append(out, d)
	}
	// 已结束只列最近 2 个续聊,展开行不刷屏。
	doneCount := 0
	for i := len(subs) - 1; i >= 0 && doneCount < 2; i-- {
		r := subs[i]
		if r.active || r.childID == "" {
			continue
		}
		d := base
		d.Kind, d.Turn, d.ToolID, d.ChildSessionID, d.Title =
			RouteContinue, r.turn, r.toolID, r.childID, r.title
		d.Reason = "改道:续聊已结束子会话"
		out = append(out, d)
		doneCount++
	}
	for _, kind := range []RouteKind{RouteNewTask, RouteDirect, RouteQueue} {
		d := base
		d.Kind = kind
		d.Reason = "改道:" + d.Label()
		out = append(out, d)
	}
	return out
}

// SetRouteOverride 记录用户改道选择;只对当前草稿有效。
func (a *App) SetRouteOverride(d RouteDecision) {
	cp := d
	cp.Overridden = true
	a.routeOverride = &cp
}

// ClearRouteOverride 清除改道(发送后/切会话)。
func (a *App) ClearRouteOverride() { a.routeOverride = nil }
