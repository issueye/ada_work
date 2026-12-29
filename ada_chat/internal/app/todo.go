package app

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Todo 是会话级任务列表,对应 agent 的计划(ada_go 的 plan 事件或 RPC 的 plan 更新)。
//
// 它不是内存里的临时视图:随 Session 写进 state.json,宿主重启后仍能看到上一轮
// 的计划;agent 会话能 session/load 恢复时计划保留,恢复失败/新建会话时由
// ClearAgentDerived 清空——新会话里没有这些 plan 事件,继续展示会让 plan_show
// 与面板互相矛盾。
type Todo struct {
	Title string     `json:"title,omitempty"`
	Steps []TodoStep `json:"steps,omitempty"`
	// NextStepSeq 是下一个可发的新步序号(高水位+1):步被删后
	// 序号不回退,新步不复用已删步 id(评审低 12)。旧数据为 0,
	// 按现存最大序号推导;与 seam/plan Plan.NextStepSeq 同口径。
	NextStepSeq int       `json:"nextStepSeq,omitempty"`
	Updated     time.Time `json:"updated,omitempty"`
}

// TodoStep 是任务列表中的一步;状态值与 ada_go/RPC 对齐。
type TodoStep struct {
	// ID 是步的稳定 id(s1/s2…,与 seam/plan Step.ID 对齐):重排/
	// 改状态不丢身份,汇报证据与收件箱去重认它。旧数据无此字段,
	// 恢复/更新时按内容继承或补号,不改落盘真相格式。
	ID       string `json:"id,omitempty"`
	Content  string `json:"content"`
	Status   string `json:"status,omitempty"`   // pending | in_progress | blocked | completed
	Priority string `json:"priority,omitempty"` // high | medium | low
	// Acceptance/Evidence 与 ada_go seam/plan 对齐:验收标准与完成证据。
	Acceptance string `json:"acceptance,omitempty"`
	Evidence   string `json:"evidence,omitempty"`
	// BriefRefs 关联任务契约条目 id(D1/A1…),汇报逐项核对靠它追溯。
	BriefRefs []string `json:"briefRefs,omitempty"`
	// UpdatedAt 是这一步最近一次被 plan 更新改动(新增/状态/证据
	// 变化)的时刻,宿主在 BotTodo 里打。汇报只认本轮更新过的步,
	// 上一轮的完成步不冒充本轮契约证据。旧数据为零值,按旧步处理。
	UpdatedAt time.Time `json:"updatedAt,omitempty"`
}

// Counts 返回已完成数与总数,供界面显示 2/5 这类进度。
func (t *Todo) Counts() (done, total int) {
	if t == nil {
		return 0, 0
	}
	for _, step := range t.Steps {
		if step.Status == "completed" {
			done++
		}
	}
	return done, len(t.Steps)
}

// BotTodo 更新某一轮所属会话的任务列表。
//
// 事件只带 turn,不带 session id:turn 在 App 里已经记录了机器人与会话,
// 这与工具卡片/流式文本使用同一套路由。
func (a *App) BotTodo(botID, turn int, todo Todo) {
	a.apply(func() {
		m, s := a.botTurn(botID, turn)
		if s == nil {
			return
		}
		// 计划更新也是「agent 还在跑」的信号:重试状态到此清掉。
		m.clearRetry()
		oldTodo := s.Todo
		normalizeTodo(&todo)
		if todo.NextStepSeq < s.PlanNextStepSeq {
			// agent 会话重建后 plan 状态归零,显式步 id 从 s1
			// 重新发:低于宿主高水位、且不是旧计划同 id 同内容
			// 的步重映射到高水位之上,不复用旧步身份(收件箱
			// 去重/汇报证据认 id,复用会串旧步;批5)。
			remapRebuiltTodoStepIDs(oldTodo, &todo, s.PlanNextStepSeq)
			if todo.NextStepSeq < s.PlanNextStepSeq {
				todo.NextStepSeq = s.PlanNextStepSeq
			}
		}
		assignTodoStepIDs(oldTodo, &todo)
		if todo.NextStepSeq > s.PlanNextStepSeq {
			s.PlanNextStepSeq = todo.NextStepSeq
		}
		stampTodoSteps(oldTodo, &todo, a.now())
		if len(todo.Steps) == 0 {
			s.Todo = nil
		} else {
			todo.Updated = a.now()
			s.Todo = &todo
		}
		// plan 每步 checkpoint（批 B）：恢复点含计划进度与当前步。
		label := "计划更新"
		if s.Todo != nil {
			done, total := s.Todo.Counts()
			label = "计划 " + itoa(done) + "/" + itoa(total)
			for _, step := range s.Todo.Steps {
				if step.Status == "in_progress" {
					label += "，当前：" + step.Content
					break
				}
			}
		}
		a.recordRunCheckpoint(s, m, label)
		// plan 快照同步进任务工作台 plan.md（批 D）：新会话/压缩后
		// 靠它恢复已完成步与证据，不靠会话历史。
		a.syncWorkbenchPlan(s, nil)
		// 里程碑进收件箱（批 C）：计划确认/阻塞/关键产出，普通
		// 步骤推进不报；主会话空闲时消费轮汇报，忙碌时攒着。
		a.recordPlanInbox(s, m, oldTodo, s.Todo)
		a.persist()
		a.WakeMailboxConsumers()
	})
}

// BotUsage 记录某一轮所属会话的模型用量快照。
//
// 它只影响展示(输入框下方的缓存命中率/上下文占比),不参与模型请求;
// 用量为 nil 时什么也不做——供应商没报就保留上一轮的值,不显示假 0%。
func (a *App) BotUsage(botID, turn int, usage Usage) {
	a.applyUsage(botID, turn, usage, true)
}

// BotUsageLive 是生成过程中的用量快照:只更新内存与界面,不落盘。
// 一轮结束时 Supervisor 会再用最终结果调 BotUsage,把快照写进 state.json,
// 避免每跑一步模型都写一次状态文件。
func (a *App) BotUsageLive(botID, turn int, usage Usage) {
	a.applyUsage(botID, turn, usage, false)
}

func (a *App) applyUsage(botID, turn int, usage Usage, persist bool) {
	if usage.InputTokens == 0 && usage.OutputTokens == 0 && usage.CacheRead == 0 {
		return
	}
	a.apply(func() {
		m, s := a.botTurn(botID, turn)
		if s == nil {
			return
		}
		u := usage
		u.At = a.now()
		s.Usage = &u
		// 按轮快照:汇报/弹窗成本认这一轮自己的用量。已收尾的轮次
		// 不被迟到的用量事件改写(冻结值)。
		if m != nil && m.Streaming {
			snap := u
			m.Usage = &snap
			// 用量到了说明模型真跑起来了:统一继续/恢复入口确认消费。
			a.confirmPendingContinue(turn)
		}
		a.checkTurnBudget(s, turn)
		if persist {
			a.persist()
		}
	})
}

// SessionRPCID 返回 agent 侧会话 id;没有时返回空串。
func (a *App) SessionRPCID(sessionID int) string {
	if s := a.SessionByID(sessionID); s != nil {
		return s.RPCSessionID
	}
	return ""
}

// SetSessionRPCID 记录/清除 agent 侧会话 id 并落盘。
func (a *App) SetSessionRPCID(sessionID int, id string) {
	a.apply(func() {
		s := a.SessionByID(sessionID)
		if s == nil || s.RPCSessionID == id {
			return
		}
		s.RPCSessionID = id
		a.persist()
	})
}

// ClearAgentDerived 在 agent 会话重建后清掉派生展示状态。
//
// RPC 的会话在 agent 进程里;进程重启后优先 session/load 恢复,恢复失败才
// 新建会话。新会话没有旧的 plan 事实,不清掉会出现「右侧任务面板有计划、
// plan_show 却返回当前没有计划」的矛盾。用量同样属于旧会话,一并清掉。
func (a *App) ClearAgentDerived(sessionID int) {
	a.apply(func() {
		s := a.SessionByID(sessionID)
		if s == nil {
			return
		}
		if s.PreserveTodoOnRebuild {
			// 摘要压缩/撤销后的主动重建：plan 是任务状态不是旧上下文
			// 派生展示，保住；用量属于旧上下文，照常清。标记一次用完。
			s.PreserveTodoOnRebuild = false
			s.Usage = nil
			a.persist()
			return
		}
		if s.Todo == nil && s.Usage == nil {
			return
		}
		s.Todo = nil
		s.Usage = nil
		a.persist()
	})
}

// normalizeTodo 清洗 agent 输入:去空行、补默认值,并限制最多 50 步,
// 避免一个异常 agent 把整个对话区撑爆。
func normalizeTodo(t *Todo) {
	if t == nil {
		return
	}
	t.Title = strings.TrimSpace(t.Title)
	if len([]rune(t.Title)) > 100 {
		t.Title = string([]rune(t.Title)[:100])
	}
	out := make([]TodoStep, 0, len(t.Steps))
	for _, step := range t.Steps {
		content := strings.TrimSpace(step.Content)
		if content == "" {
			continue
		}
		status := strings.ToLower(strings.TrimSpace(step.Status))
		switch status {
		case "pending", "in_progress", "blocked", "completed":
		default:
			status = "pending"
		}
		priority := strings.ToLower(strings.TrimSpace(step.Priority))
		switch priority {
		case "high", "medium", "low":
		default:
			priority = "medium"
		}
		if len([]rune(content)) > 200 {
			content = string([]rune(content)[:200])
		}
		acc := strings.TrimSpace(step.Acceptance)
		if len([]rune(acc)) > 200 {
			acc = string([]rune(acc)[:200])
		}
		ev := strings.TrimSpace(step.Evidence)
		if len([]rune(ev)) > 300 {
			ev = string([]rune(ev)[:300])
		}
		id := strings.TrimSpace(step.ID)
		if !validTodoStepID(id) {
			id = "" // 形态不对不丢步,清掉后由 assignTodoStepIDs 补号
		}
		out = append(out, TodoStep{ID: id, Content: content, Status: status, Priority: priority, Acceptance: acc, Evidence: ev, BriefRefs: normalizeBriefRefs(step.BriefRefs), UpdatedAt: step.UpdatedAt})
		if len(out) >= 50 {
			break
		}
	}
	// 重复 id 只保留先出现者,后者清掉待补号:投影层不丢步,
	// 也不让两个步共用一个身份。
	seenID := map[string]bool{}
	for i := range out {
		if out[i].ID == "" {
			continue
		}
		if seenID[out[i].ID] {
			out[i].ID = ""
			continue
		}
		seenID[out[i].ID] = true
	}
	t.Steps = out
}

// validTodoStepID 与 seam/plan validStepID 同口径:1-32 位
// 字母/数字/-/_。
func validTodoStepID(id string) bool {
	if len(id) == 0 || len(id) > 32 {
		return false
	}
	for _, ch := range id {
		if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' ||
			ch >= '0' && ch <= '9' || ch == '-' || ch == '_') {
			return false
		}
	}
	return true
}

// assignTodoStepIDs 给缺 id 的步补稳定 id,与 seam/plan
// AssignStepIDs 同口径:按内容匹配旧计划同一步继承 id(旧数据
// 无 id 按位置 s<序号> 隐含继承),新步发超过已用最大序号的
// 新号,不复用已删步 id。old 为 nil(恢复旧数据)时按位置补号。
func assignTodoStepIDs(old, next *Todo) {
	if next == nil {
		return
	}
	used := map[string]bool{}
	maxN := 0
	if next.NextStepSeq-1 > maxN {
		maxN = next.NextStepSeq - 1
	}
	if old != nil && old.NextStepSeq-1 > maxN {
		maxN = old.NextStepSeq - 1
	}
	for _, st := range next.Steps {
		if st.ID != "" {
			used[st.ID] = true
			if n := todoStepIDNumber(st.ID); n > maxN {
				maxN = n
			}
		}
	}
	type prevStep struct {
		step  TodoStep
		id    string
		taken bool
	}
	var prevs []prevStep
	if old != nil {
		for i, st := range old.Steps {
			id := st.ID
			if id == "" {
				id = "s" + strconv.Itoa(i+1)
			}
			if n := todoStepIDNumber(id); n > maxN {
				maxN = n
			}
			prevs = append(prevs, prevStep{step: st, id: id})
		}
	}
	// 同内容多步重排时不能交换身份(评审低 12,复核残余批4):
	// 按状态/证据/验收/引用/优先级吻合度做全局最优匹配,
	// 不是逐行贪心——贪心首步会抢走次步唯一全吻合的旧步。
	// 权重=基础分(同内容宁可继承不发新号)+吻合度大权重
	// -位置位移惩罚(全同多步保持相对顺序)。
	score := func(a, b TodoStep) int {
		n := 0
		if a.Status == b.Status {
			n++
		}
		if a.Evidence == b.Evidence {
			n++
		}
		if a.Acceptance == b.Acceptance {
			n++
		}
		if strings.Join(a.BriefRefs, ",") == strings.Join(b.BriefRefs, ",") {
			n++
		}
		if a.Priority == b.Priority {
			n++
		}
		return n
	}
	inheritedByIndex := map[int]string{}
	{
		groups := map[string][]int{}
		var groupOrder []string
		for i := range next.Steps {
			if next.Steps[i].ID != "" {
				continue
			}
			c := next.Steps[i].Content
			if _, ok := groups[c]; !ok {
				groupOrder = append(groupOrder, c)
			}
			groups[c] = append(groups[c], i)
		}
		for _, content := range groupOrder {
			rows := groups[content]
			var cols []int
			for j := range prevs {
				if !prevs[j].taken && prevs[j].step.Content == content &&
					!used[prevs[j].id] {
					cols = append(cols, j)
				}
			}
			if len(cols) == 0 {
				continue
			}
			weights := make([][]int64, len(rows))
			for ri, i := range rows {
				weights[ri] = make([]int64, len(cols))
				for cj, j := range cols {
					disp := i - j
					if disp < 0 {
						disp = -disp
					}
					weights[ri][cj] = 500000 +
						int64(score(prevs[j].step, next.Steps[i]))*1000000 -
						int64(disp)*100 - int64(j)
				}
			}
			for ri, cj := range optimalStepMatch(weights) {
				if cj >= 0 {
					prevs[cols[cj]].taken = true
					inheritedByIndex[rows[ri]] = prevs[cols[cj]].id
				}
			}
		}
	}
	for i := range next.Steps {
		if next.Steps[i].ID != "" {
			continue
		}
		inherited := inheritedByIndex[i]
		if inherited == "" {
			for {
				maxN++
				if !used["s"+strconv.Itoa(maxN)] {
					break
				}
			}
			inherited = "s" + strconv.Itoa(maxN)
		}
		next.Steps[i].ID = inherited
		used[inherited] = true
	}
	if maxN+1 > next.NextStepSeq {
		next.NextStepSeq = maxN + 1
	}
}

// optimalStepMatch 求权重矩阵的全局最优指派(匈牙利算法,
// 步数 ≤50,O(n³) 足够):返回每行匹配的列号,无匹配为 -1。
// 贪心逐行挑最高分会交换身份(首行抢走次行唯一全吻合的旧
// 步),全局最优保证总吻合度最高;权重里的位置惩罚让全同
// 多步保持相对顺序,身份稳定。
func optimalStepMatch(weights [][]int64) []int {
	rows := len(weights)
	if rows == 0 {
		return nil
	}
	cols := len(weights[0])
	n := rows
	if cols > n {
		n = cols
	}
	// 补成方阵:虚拟行/列权重 0,真实匹配权重恒正(见调用方
	// 基础分),宁可匹配同内容旧步也不发新号。
	var maxW int64
	for _, row := range weights {
		for _, w := range row {
			if w > maxW {
				maxW = w
			}
		}
	}
	cost := func(i, j int) int64 { // 1-indexed
		if i > rows || j > cols {
			return maxW
		}
		return maxW - weights[i-1][j-1]
	}
	const inf = int64(1) << 60
	u := make([]int64, n+1)
	v := make([]int64, n+1)
	p := make([]int, n+1)   // p[j]=与列 j 匹配的行
	way := make([]int, n+1) // 增广路径回溯
	for i := 1; i <= n; i++ {
		p[0] = i
		j0 := 0
		minv := make([]int64, n+1)
		usedCol := make([]bool, n+1)
		for j := range minv {
			minv[j] = inf
		}
		for {
			usedCol[j0] = true
			i0, delta, j1 := p[j0], inf, 0
			for j := 1; j <= n; j++ {
				if usedCol[j] {
					continue
				}
				cur := cost(i0, j) - u[i0] - v[j]
				if cur < minv[j] {
					minv[j], way[j] = cur, j0
				}
				if minv[j] < delta {
					delta, j1 = minv[j], j
				}
			}
			for j := 0; j <= n; j++ {
				if usedCol[j] {
					u[p[j]] += delta
					v[j] -= delta
				} else {
					minv[j] -= delta
				}
			}
			j0 = j1
			if p[j0] == 0 {
				break
			}
		}
		for j0 != 0 {
			j1 := way[j0]
			p[j0] = p[j1]
			j0 = j1
		}
	}
	out := make([]int, rows)
	for i := range out {
		out[i] = -1
	}
	for j := 1; j <= cols; j++ {
		if p[j] >= 1 && p[j] <= rows {
			out[p[j]-1] = j - 1
		}
	}
	return out
}

func todoStepIDNumber(id string) int {
	if len(id) < 2 || id[0] != 's' {
		return 0
	}
	n, err := strconv.Atoi(id[1:])
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// remapRebuiltTodoStepIDs 把重建后 agent 重发的低序号显式
// s<n> 步 id 重映射到宿主高水位之上(批5):同 id 同内容是
// 同一步重报,保留身份;同 id 异内容/旧计划已清(ClearAgentDerived)
// 时是新步冒用旧号,发新号。非 s<n> 的自定义 id 不动。
func remapRebuiltTodoStepIDs(old, next *Todo, highWater int) {
	if next == nil || highWater <= 1 {
		return
	}
	oldContent := map[string]string{}
	if old != nil {
		for _, st := range old.Steps {
			if st.ID != "" {
				oldContent[st.ID] = st.Content
			}
		}
	}
	used := map[string]bool{}
	for _, st := range next.Steps {
		if st.ID != "" {
			used[st.ID] = true
		}
	}
	nextN := highWater
	for i := range next.Steps {
		id := next.Steps[i].ID
		n := todoStepIDNumber(id)
		if n == 0 || n >= highWater {
			continue
		}
		if content, ok := oldContent[id]; ok &&
			content == next.Steps[i].Content {
			continue
		}
		for {
			if !used["s"+strconv.Itoa(nextN)] {
				break
			}
			nextN++
		}
		delete(used, id)
		next.Steps[i].ID = "s" + strconv.Itoa(nextN)
		used[next.Steps[i].ID] = true
		nextN++
	}
	if nextN > next.NextStepSeq {
		next.NextStepSeq = nextN
	}
}

// stampTodoSteps 给本轮 plan 更新打步级时间戳:与旧 plan 同一步
// (id 相同,或旧数据无 id 时内容签名相同)且内容/状态/证据/引用/
// 验收都没变的步继承旧时间戳(没被本轮动过),新增或改动的步打
// now。汇报据此只认本轮的步(见 turnTodoSteps)。
func stampTodoSteps(old, next *Todo, now time.Time) {
	if next == nil {
		return
	}
	type sig struct {
		content, status, evidence, refs, acceptance string
	}
	sigOf := func(st TodoStep) sig {
		return sig{st.Content, st.Status, st.Evidence, strings.Join(st.BriefRefs, ","), st.Acceptance}
	}
	oldByID := map[string]TodoStep{}
	// 同签名多步按多重集逐个消费:只留首个会让同内容重排的
	// 第二步继承首步时间戳,本轮/旧轮判定串步。
	oldBySig := map[sig][]TodoStep{}
	if old != nil {
		for _, st := range old.Steps {
			if st.ID != "" {
				if _, dup := oldByID[st.ID]; !dup {
					oldByID[st.ID] = st
				}
			}
			oldBySig[sigOf(st)] = append(oldBySig[sigOf(st)], st)
		}
	}
	for i := range next.Steps {
		st := &next.Steps[i]
		prev, ok := TodoStep{}, false
		if st.ID != "" {
			prev, ok = oldByID[st.ID]
		}
		if !ok {
			if queue := oldBySig[sigOf(*st)]; len(queue) > 0 {
				prev, ok = queue[0], true
				oldBySig[sigOf(*st)] = queue[1:]
			}
		}
		if ok && sigOf(prev) == sigOf(*st) {
			// 原样带过的步继承旧戳(旧数据零戳保持零,等它真被
			// 改动才算本轮);agent 上报的时间戳一律不认。
			st.UpdatedAt = prev.UpdatedAt
		} else {
			st.UpdatedAt = now
		}
	}
}

// turnTodoSteps 返回本轮(turnStart 之后)更新过的 plan 步。turnStart
// 为零(旧数据/测试构造)时全量返回,保持旧口径;真实轮次 m.At
// 非零,上一轮的步不进本轮汇报核对。无时间上界的旧口径只作
// 兜底,真实判定走 turnTodoStepsFor 的轮次时间窗。
func turnTodoSteps(s *Session, turnStart time.Time) []TodoStep {
	return turnTodoStepsWindow(s, turnStart, time.Time{})
}

// turnTodoStepsFor 返回本轮时间窗内更新过的 plan 步（评审中 7）：
// 下界 m.At，上界取下一条消息时刻（后续轮次更新的步不归本轮，
// 防旧 AGENT 核对误报下一轮未完、或本轮未完被后续完成抹掉
// 漏报），无后续消息时取 m.At+m.Elapsed（收尾冻结耗时），
// 两者都无（旧数据/构造）才退回无上界旧口径。
func turnTodoStepsFor(s *Session, m *Message) []TodoStep {
	if m == nil {
		return nil
	}
	var end time.Time
	if s != nil {
		for i, msg := range s.Messages {
			if msg == m || (msg != nil && msg.ID == m.ID && msg.Role == m.Role) {
				for _, later := range s.Messages[i+1:] {
					if later != nil && !later.At.IsZero() {
						end = later.At
						break
					}
				}
				break
			}
		}
	}
	if end.IsZero() && !m.At.IsZero() && m.Elapsed > 0 {
		end = m.At.Add(m.Elapsed)
	}
	return turnTodoStepsWindow(s, m.At, end)
}

// turnTodoStepsWindow 是时间窗判定本体：[start, end] 内更新的步
// （end 为零表示无上界；上界含等号，收尾时刻的步仍归本轮）。
func turnTodoStepsWindow(s *Session, start, end time.Time) []TodoStep {
	if s == nil || s.Todo == nil {
		return nil
	}
	if start.IsZero() {
		return s.Todo.Steps
	}
	var out []TodoStep
	for _, st := range s.Todo.Steps {
		if st.UpdatedAt.IsZero() || st.UpdatedAt.Before(start) {
			continue
		}
		if !end.IsZero() && st.UpdatedAt.After(end) {
			continue
		}
		out = append(out, st)
	}
	return out
}

// canonicalBriefRef 把契约条目引用归一成条目 id 本身形态:
// 大写、去前导零(A01→A1,与 seam/plan、subagent-helper 同
// 口径,评审低 13);A0/D0 与非 D/A+数字形态不合法。
func canonicalBriefRef(r string) (string, bool) {
	up := strings.ToUpper(strings.TrimSpace(r))
	if len(up) < 2 || len(up) > 4 || (up[0] != 'D' && up[0] != 'A') {
		return "", false
	}
	n := 0
	for _, ch := range up[1:] {
		if ch < '0' || ch > '9' {
			return "", false
		}
		n = n*10 + int(ch-'0')
	}
	if n <= 0 {
		return "", false
	}
	return string(up[0]) + strconv.Itoa(n), true
}

// sanitizeInvalidRef 清洗形态不对的引用原文再进风险/报错:
// 换行与控制字符压成空格、限长,防原文伪造汇报行(评审低 13)。
func sanitizeInvalidRef(raw string) string {
	clean := strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, raw)
	clean = strings.Join(strings.Fields(clean), " ")
	if runes := []rune(clean); len(runes) > 48 {
		clean = string(runes[:48]) + "…"
	}
	return clean
}

// classifyBriefRefs 把契约条目引用分成形态合法(D/A+数字,归一
// 大写去前导零、去重,最多 8 个)与形态不对两组。形态不对的
// 不静默丢弃:调用方(任务图校验/BotTask 派单)据此明示,让
// 断链看得见;原文经 sanitizeInvalidRef 清洗限长且最多留
// 8 条+省略计数,不无限进汇报。宿主投影清洗
// (normalizeBriefRefs)才只取合法组——那条路上游 seam 已校验。
func classifyBriefRefs(refs []string) (valid, invalid []string) {
	seen := map[string]bool{}
	seenBad := map[string]bool{}
	omittedBad := 0
	addBad := func(bad string) {
		bad = sanitizeInvalidRef(bad)
		if bad == "" || seenBad[bad] {
			return
		}
		seenBad[bad] = true
		if len(invalid) >= 8 {
			omittedBad++
			return
		}
		invalid = append(invalid, bad)
	}
	for _, r := range refs {
		raw := strings.TrimSpace(r)
		if raw == "" {
			continue
		}
		canon, ok := canonicalBriefRef(raw)
		if !ok {
			addBad(raw)
			continue
		}
		if seen[canon] {
			continue
		}
		seen[canon] = true
		if len(valid) < 8 {
			valid = append(valid, canon)
		} else {
			// 超上限的合法引用也不静默消失,归到形态不对组明示。
			addBad(canon + "(超每步 8 个上限)")
		}
	}
	if omittedBad > 0 {
		invalid = append(invalid, "…另有 "+strconv.Itoa(omittedBad)+" 个形态不对的引用省略")
	}
	return valid, invalid
}

// normalizeBriefRefs 清洗契约条目引用:大写、去重、只留 D/A+数字形态、最多 8 个。
func normalizeBriefRefs(refs []string) []string {
	valid, _ := classifyBriefRefs(refs)
	return valid
}

// validateBriefRefs 是派单入口的严格口径:形态不对/超上限直接报错
// 并给出正确写法,不静默丢弃让汇报核对断链(与 seam/plan 同口径)。
func validateBriefRefs(refs []string) ([]string, error) {
	valid, invalid := classifyBriefRefs(refs)
	if len(invalid) > 0 {
		return nil, fmt.Errorf("briefRefs %q 形态不对,应为契约条目 id 如 \"A1\"、\"D1\",每步最多 8 个",
			strings.Join(invalid, "、"))
	}
	return valid, nil
}
