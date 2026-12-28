package app

// 批3 路由判断:生成中/后台子代理运行时用户再发,先判定去向
// 并在输入区上方 chip 明示,可改道。规则优先、可解释(每条
// 判定带 Reason),不确定时保守排队/新轮,不误 steer。
//
// 五类去向:
//   - steer:补充纠正 → 送达对应运行中子代理;
//   - continue:指名已结束子代理 → 续聊同一子会话;
//   - newTask:新独立任务 → 新一轮(机器人模式由编排者异步派发);
//   - direct:简单问答 → 新一轮直答(不派子代理的口径进 preamble);
//   - queueWait:依赖子任务结果 → 排队绑定 taskId,完成触发;
//   - queue:保守默认 → 生成中排队/空闲新轮,不猜。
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

func routeSubagentsOf(s *Session) []routeSubagent {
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
			r := routeSubagent{
				turn: m.ID, toolID: c.ID, childID: subagentChildID(c),
				taskID: firstNonEmptyStr(d.Subagent.TaskID, args.TaskID),
				title:  subagentLabel(c),
				agent:  firstNonEmptyStr(d.Subagent.Agent, args.Agent),
				active: c.State == ToolRunning,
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

// RouteFor 判定当前草稿的去向。show=false 表示不介入
// (空闲且无活跃子代理,或草稿为空/带图),普通发送。
func (a *App) RouteFor() (RouteDecision, bool) {
	s := a.Current()
	text := strings.TrimSpace(a.Draft)
	if s == nil || s.BotID == 0 || s.TaskID != 0 || text == "" || len(a.DraftImages) > 0 {
		return RouteDecision{}, false
	}
	if a.routeOverride != nil && a.routeOverride.SessionID == s.ID &&
		a.routeOverride.Draft == text {
		return *a.routeOverride, true
	}
	subs := routeSubagentsOf(s)
	var active, done []routeSubagent
	for _, r := range subs {
		if r.active {
			active = append(active, r)
		} else if r.childID != "" {
			done = append(done, r)
		}
	}
	busy := s.Running()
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

	// 1. 依赖结果:等完成再发,绑定对应子任务。
	if len(active) > 0 && containsAny(routeDependMarks) {
		target := match(active)
		if target == nil && len(active) == 1 {
			target = &active[0]
		}
		if target != nil {
			d.Kind, d.Turn, d.ToolID, d.ChildSessionID, d.Title =
				RouteQueueWait, target.turn, target.toolID, target.childID, target.title
			d.TaskKey = firstNonEmptyStr(target.taskID, target.toolID)
			d.Reason = "提到等子任务结果,排队绑定完成后自动发送"
			return d, true
		}
	}
	// 2. 补充纠正:steer 对应运行中子代理。多个活跃且指名
	// 不清时不猜,落保守排队(chip 可改道选目标)。
	if len(active) > 0 && containsAny(routeCorrectionMarks) {
		target := match(active)
		if target == nil && len(active) == 1 {
			target = &active[0]
		}
		if target != nil {
			d.Kind, d.Turn, d.ToolID, d.ChildSessionID, d.Title =
				RouteSteer, target.turn, target.toolID, target.childID, target.title
			d.Reason = "补充/纠正口吻,送达运行中的子代理下一步读到"
			return d, true
		}
		d.Kind = RouteQueue
		d.Reason = "像补充纠正但有多个运行中子代理且未指名,不猜目标;点 chip 可改道"
		return d, true
	}
	// 3. 指名已结束子代理+继续口吻:续聊同一子会话。
	if target := match(done); target != nil && containsAny(routeContinueMarks) {
		d.Kind, d.Turn, d.ToolID, d.ChildSessionID, d.Title =
			RouteContinue, target.turn, target.toolID, target.childID, target.title
		d.Reason = "指名已结束子任务并要求继续,续聊同一子会话带上下文"
		return d, true
	}
	// 4. 简单问答:短句+问号/疑问词且无任务动词,直答不派。
	if isSimpleQuestion(text) && !containsAny(routeTaskMarks) {
		d.Kind = RouteDirect
		d.Reason = "简单问答,新一轮直接回答不派子代理"
		return d, true
	}
	// 5. 新独立任务:任务动词或长文本,新一轮派发。
	if containsAny(routeTaskMarks) || len([]rune(text)) >= 40 {
		d.Kind = RouteNewTask
		d.Reason = "新独立任务,新一轮处理(机器人模式异步派发)"
		return d, true
	}
	// 6. 保守默认:生成中排队;空闲但后台运行时新轮,不误 steer。
	d.Kind = RouteQueue
	if busy {
		d.Reason = "去向不明确,保守排队本轮结束后发送;点 chip 可改道"
	} else {
		d.Reason = "去向不明确,保守新一轮发送不误发给子代理;点 chip 可改道"
	}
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
	subs := routeSubagentsOf(s)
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
