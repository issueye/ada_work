package app

import (
	"encoding/json"
	"sort"
	"strings"
)

// TaskNode 是子任务任务图的一个节点:派单时模型声明 taskId/dependsOn/
// briefRefs/expectedOutput/joinCondition,宿主从工具记录重建图并算状态。
// 调度口径:依赖未完成的节点不该被派(模型按 preamble 先派无依赖的,
// 汇合条件满足后再派下游);宿主负责校验(重复 taskId/未知依赖/环/
// briefRefs 悬空/被失败依赖阻塞)与可见性,不硬拦工具、不停轮。
//
// 批 E 会话级合并口径(SessionTaskGraph):taskId 在会话内唯一标识
// 一个节点,不再是「本轮唯一」——
//
//   - 跨轮引用:本轮 dependsOn 直接写上轮声明的 taskId 即可,不必
//     重声明上游;上游在会话图里,依赖按其最新状态判定,不再报
//     「依赖未声明」。
//   - 跨轮重声明同一 taskId = 更新/重试同一节点(不是重复):标签与
//     状态认最新一轮声明;dependsOn/briefRefs/expectedOutput/
//     joinCondition 只在最新声明非空时覆盖,留空表示未重申、保留
//     旧值,不静默清掉依赖关系。节点位置认首次出现,不随更新漂移。
//   - 同一轮内重复声明同一 taskId:派发未启动的失败(schema/
//     未知档案/只读拦截等,子代理根本没跑)不建节点,同轮重试
//     只留成功那次,不报重复(派发修复批2);前次已失败/中断的
//     同 id 重派合并为更新同一节点。两个都真跑起来的同 id 仍
//     是真重复:都保留、依赖认先声明者、进汇报风险。
//   - 没声明 taskId 的子任务无法跨轮认领:每轮各算一个节点,宿主
//     给会话内唯一的 U<n> 兜底 id(避开会话里所有已声明 id),
//     明示「未声明」;它不与任何已声明节点合并。
//   - 状态合并:节点原始状态认最新声明(done/failed/running/
//     ready),blocked/waiting 在合并图上按依赖现算;上轮已完成、
//     本轮未重声明的节点保持已完成,下游依赖视为已满足;重声明
//     为运行中(重试)则下游重新等依赖。
type TaskNode struct {
	ID        string
	Label     string
	DependsOn []string
	// BriefRefs 是派单声明关联的契约条目 id(形态合法组,大写去重);
	// InvalidRefs 是形态不对的引用原文,不静默丢弃,进风险明示。
	BriefRefs     []string
	InvalidRefs   []string
	Expected      string
	JoinCondition string
	// State: done/failed/running/interrupted(轮次已结束仍 running)/blocked(依赖失败)/waiting(依赖未完成)/ready
	State string
	// Declared 表示 taskId 是模型声明的(false=宿主兜底 id,
	// 不参与跨轮合并认领)。
	Declared bool
	// TurnID/TurnSeq 是最近一次声明所在轮:消息 id 与会话内
	// assistant 轮次序号(1 起;单轮图 TurnSeq=0 表示未知)。
	TurnID  int
	TurnSeq int
	// Turns 是该节点被声明过的轮数(跨轮更新次数+1;同轮重复
	// 声明只算一轮)。
	Turns int
	// rawState 是最新声明的原始工具状态,blocked/waiting 由
	// resolveTaskStates 在图上现算,不落进原始状态免得跨轮
	// 合并时把派生状态当事实带走。
	rawState string
}

// parseTaskNodes 解析一轮消息的 subagent 工具记录为原始节点:
// 已声明 taskId 原样保留,未声明 ID 留空由调用方按口径兜底
// (单轮图 T<n>、会话图 U<n>)。状态只记原始工具状态,依赖派生
// 状态由 resolveTaskStates 统一算。
func parseTaskNodes(m *Message) []TaskNode {
	if m == nil {
		return nil
	}
	type rawArgs struct {
		Description   string   `json:"description"`
		TaskID        string   `json:"taskId"`
		DependsOn     []string `json:"dependsOn"`
		BriefRefs     []string `json:"briefRefs"`
		Expected      string   `json:"expectedOutput"`
		JoinCondition string   `json:"joinCondition"`
	}
	var nodes []TaskNode
	for _, c := range m.Tools {
		if c == nil || strings.ToLower(c.Name) != "subagent" {
			continue
		}
		var args rawArgs
		_ = json.Unmarshal([]byte(c.Args), &args)
		refs, invalid := classifyBriefRefs(args.BriefRefs)
		node := TaskNode{
			ID: strings.TrimSpace(args.TaskID), Label: subagentLabel(c),
			BriefRefs: refs, InvalidRefs: invalid,
			Expected: strings.TrimSpace(args.Expected), JoinCondition: strings.TrimSpace(args.JoinCondition),
			Declared: strings.TrimSpace(args.TaskID) != "",
			TurnID:   m.ID, Turns: 1,
		}
		seenDep := map[string]bool{}
		for _, d := range args.DependsOn {
			// 自依赖不静默丢弃:留下来由校验进风险。
			if d = strings.TrimSpace(d); d != "" && !seenDep[d] {
				seenDep[d] = true
				node.DependsOn = append(node.DependsOn, d)
			}
		}
		switch c.State {
		case ToolDone:
			node.rawState = "done"
		case ToolFailed:
			node.rawState = "failed"
		case ToolRunning:
			// 所在轮次已结束(不再 Streaming)而工具卡仍是
			// running:子任务不会自己回来收尾,按中断待续派
			// 处理,不永久显示运行中、也不建议「勿重复派」。
			// 例外是弹窗续聊真运行(LiveSubagent,批3):父轮
			// 已结束但子会话正在跑,误判 interrupted 会建议
			// 续派致同一子会话并发,必须认 running 勿重复派。
			if m.Streaming || c.LiveSubagent {
				node.rawState = "running"
			} else {
				node.rawState = "interrupted"
			}
		default:
			node.rawState = "ready"
		}
		node.State = node.rawState
		// 派发未启动不建节点:参数/schema/档案校验失败时子代理
		// 根本没跑,记成节点会让同轮重试报 taskId 重复、依赖
		// 指向一个不存在的任务。认失败结果的校验类标记且无
		// 子会话 details;真跑过又失败的保留 failed 节点。
		if c.State == ToolFailed && !strings.Contains(c.Details, "childSessionId") &&
			(strings.Contains(c.Result, "ESCHEMA") ||
				strings.Contains(c.Result, "未知子代理档案") ||
				strings.Contains(c.Result, "只读档案") ||
				strings.Contains(c.Result, "prompt 不能为空") ||
				strings.Contains(c.Result, "role 不合法")) {
			continue
		}
		// 同轮同 taskId 重试合并:前次失败/中断、这次重派视为
		// 更新同一节点(位置认首次),不留两个节点报重复。
		if node.Declared {
			merged := false
			for i := range nodes {
				if nodes[i].Declared && nodes[i].ID == node.ID &&
					(nodes[i].rawState == "failed" || nodes[i].rawState == "interrupted") {
					nodes[i] = node
					merged = true
					break
				}
			}
			if merged {
				continue
			}
		}
		nodes = append(nodes, node)
	}
	return nodes
}

// resolveTaskStates 在图上现算依赖派生状态:已完成/已失败认原始
// 状态不动;其余节点依赖失败或被阻塞→blocked,依赖缺失/自依赖/
// 未完成→waiting,依赖都完成则认原始状态(running/ready)。迭代
// 到不动点,下游排在上游前面时阻塞也能传导,不认声明顺序。
// 依赖解析认同 id 先出现者(同轮重复时与校验口径一致)。
func resolveTaskStates(nodes []TaskNode) {
	byID := map[string]int{}
	for i := range nodes {
		if _, dup := byID[nodes[i].ID]; !dup {
			byID[nodes[i].ID] = i
		}
	}
	for pass := 0; pass <= len(nodes); pass++ {
		changed := false
		for i := range nodes {
			if nodes[i].rawState == "done" || nodes[i].rawState == "failed" {
				if nodes[i].State != nodes[i].rawState {
					nodes[i].State = nodes[i].rawState
					changed = true
				}
				continue
			}
			state := nodes[i].rawState
			for _, dep := range nodes[i].DependsOn {
				j, ok := byID[dep]
				if !ok || j == i {
					if state != "blocked" {
						state = "waiting"
					}
					continue
				}
				if nodes[j].State == "failed" || nodes[j].State == "blocked" {
					state = "blocked"
					break
				}
				if nodes[j].State != "done" && state != "blocked" {
					state = "waiting"
				}
			}
			if nodes[i].State != state {
				nodes[i].State = state
				changed = true
			}
		}
		if !changed {
			break
		}
	}
}

// TaskGraph 从一轮消息的 subagent 工具记录重建任务图。没声明
// taskId 的子任务用序号兜底 id(T1/T2…,避开本轮已声明的 id,不与
// 声明撞车),无依赖声明时图退化为平行节点列表,旧记录兼容。
// 重复声明的 taskId 两个节点都保留(不静默覆盖),依赖解析认先
// 声明的那个,重复本身由 TaskGraphProblems 进风险。
// 跨轮口径见 SessionTaskGraph;本函数只看一轮,汇报/弹窗的会话
// 口径走 SessionTaskGraphThrough。
func TaskGraph(m *Message) []TaskNode {
	nodes := parseTaskNodes(m)
	if len(nodes) == 0 {
		return nil
	}
	declared := map[string]bool{}
	for _, n := range nodes {
		if n.Declared {
			declared[n.ID] = true
		}
	}
	used := map[string]bool{}
	for i := range nodes {
		if nodes[i].Declared {
			used[nodes[i].ID] = true
			continue
		}
		k := i + 1
		for declared["T"+itoa(k)] || used["T"+itoa(k)] {
			k++
		}
		nodes[i].ID = "T" + itoa(k)
		used[nodes[i].ID] = true
	}
	resolveTaskStates(nodes)
	return nodes
}

// sessionGraphMessages 展开会话消息供任务图合并:压缩卡
// (Compact done)的 Original 原文按原顺序展开在卡的位置,
// 卡本身不计一轮(摘要无子任务,计入会让后续轮次标号漂移);
// 原文里的旧压缩卡递归展开——其 Original 已被剥时改展开
// GraphSkeleton 任务图骨架(批3:二次压缩/分支克隆剥原文
// 不丢节点)。按消息 id 去重:原文与保留段意外重叠时同一轮
// 只算一次,不重复派生节点。压缩后图与压缩前同口径——已完成
// 节点不丢、下游依赖不悬空、未声明 U 标号不漂移。
func sessionGraphMessages(s *Session) []*Message {
	if s == nil {
		return nil
	}
	seen := map[int]bool{}
	var out []*Message
	var walk func(msgs []*Message)
	walk = func(msgs []*Message) {
		for _, m := range msgs {
			if m == nil {
				continue
			}
			if m.Compact != nil && m.Compact.State == CompactDone &&
				(len(m.Compact.Original) > 0 || len(m.Compact.GraphSkeleton) > 0) {
				if len(m.Compact.Original) > 0 {
					walk(m.Compact.Original)
				} else {
					walk(m.Compact.GraphSkeleton)
				}
				continue
			}
			if m.ID != 0 {
				if seen[m.ID] {
					continue
				}
				seen[m.ID] = true
			}
			out = append(out, m)
		}
	}
	walk(s.Messages)
	return out
}

// SessionTaskGraph 把整个会话各轮的子任务按 taskId 合并成一张
// 会话级任务图(合并口径见 TaskNode 注释)。看板与下一轮
// preamble 的调度建议认它;无子任务返回 nil。
func SessionTaskGraph(s *Session) []TaskNode {
	return SessionTaskGraphThrough(s, nil)
}

// SessionTaskGraphThrough 合并到 through 这一轮为止(含)的会话
// 任务图:汇报/弹窗回看旧轮次时只认当时已声明的节点,不被后续
// 轮次的更新改写历史口径。through 为 nil 合并全会话;through
// 不在会话消息里时退回单轮图 TaskGraph(through),不假装合并。
func SessionTaskGraphThrough(s *Session, through *Message) []TaskNode {
	if s == nil {
		return nil
	}
	type turnMsg struct {
		m   *Message
		seq int
	}
	var turns []turnMsg
	declaredIDs := map[string]bool{}
	seq := 0
	found := through == nil
	for _, m := range sessionGraphMessages(s) {
		if m == nil || m.Role != RoleAssistant {
			continue
		}
		seq++
		turns = append(turns, turnMsg{m, seq})
		for _, n := range parseTaskNodes(m) {
			if n.Declared {
				declaredIDs[n.ID] = true
			}
		}
		if through != nil && m.ID == through.ID {
			found = true
			break
		}
	}
	if !found {
		return TaskGraph(through)
	}
	var nodes []TaskNode
	usedUndeclared := map[string]bool{}
	undeclaredSeq := 0
	indexOf := func(id string) int {
		for i := range nodes {
			if nodes[i].Declared && nodes[i].ID == id {
				return i
			}
		}
		return -1
	}
	for _, tm := range turns {
		turnNodes := parseTaskNodes(tm.m)
		groups := map[string][]TaskNode{}
		for _, n := range turnNodes {
			if n.Declared {
				groups[n.ID] = append(groups[n.ID], n)
			}
		}
		handled := map[string]bool{}
		for _, n := range turnNodes {
			if !n.Declared {
				for {
					undeclaredSeq++
					id := "U" + itoa(undeclaredSeq)
					if !declaredIDs[id] && !usedUndeclared[id] {
						usedUndeclared[id] = true
						n.ID = id
						break
					}
				}
				n.TurnSeq = tm.seq
				nodes = append(nodes, n)
				continue
			}
			if handled[n.ID] {
				continue
			}
			handled[n.ID] = true
			group := groups[n.ID]
			at := indexOf(n.ID)
			if len(group) == 1 {
				fresh := group[0]
				fresh.TurnSeq = tm.seq
				if at < 0 {
					nodes = append(nodes, fresh)
					continue
				}
				// 上一轮同轮重复留下的多余节点在本轮单声明时
				// 塌缩掉:只留先声明者位置更新,旧重复不再报。
				kept := make([]TaskNode, 0, len(nodes))
				for i, x := range nodes {
					if x.Declared && x.ID == n.ID && i != at {
						continue
					}
					kept = append(kept, x)
				}
				nodes = kept
				at = indexOf(n.ID)
				old := nodes[at]
				fresh.Turns = old.Turns + 1
				if len(fresh.DependsOn) == 0 {
					fresh.DependsOn = old.DependsOn
				}
				if len(fresh.BriefRefs) == 0 && len(fresh.InvalidRefs) == 0 {
					fresh.BriefRefs, fresh.InvalidRefs = old.BriefRefs, old.InvalidRefs
				}
				if fresh.Expected == "" {
					fresh.Expected = old.Expected
				}
				if fresh.JoinCondition == "" {
					fresh.JoinCondition = old.JoinCondition
				}
				nodes[at] = fresh
				continue
			}
			// 同轮重复:旧节点(若有)被本轮这组取代,整组保留在
			// 旧位置(无旧节点则追加),重复进风险;之后单声明
			// 一轮即合并回一个。
			priorTurns := 0
			if at >= 0 {
				priorTurns = nodes[at].Turns
				kept := make([]TaskNode, 0, len(nodes))
				for _, x := range nodes {
					if !(x.Declared && x.ID == n.ID) {
						kept = append(kept, x)
					}
				}
				nodes = kept
				if at > len(nodes) {
					at = len(nodes)
				}
			} else {
				at = len(nodes)
			}
			for i := range group {
				group[i].TurnSeq = tm.seq
				group[i].Turns = priorTurns + 1
			}
			tail := append([]TaskNode(nil), nodes[at:]...)
			nodes = append(nodes[:at], group...)
			nodes = append(nodes, tail...)
		}
	}
	if len(nodes) == 0 {
		return nil
	}
	resolveTaskStates(nodes)
	return nodes
}

// TaskGraphProblems 校验任务图:重复 taskId、未知/自依赖、依赖环、
// briefRefs 形态不对或悬空(brief 非 nil 时对照契约条目;brief 为
// nil 无从判定悬空,只报形态)、被失败依赖阻塞。返回人话问题清单
// 进汇报风险,不硬拦、不停轮。
func TaskGraphProblems(nodes []TaskNode, brief *TaskBrief) []string {
	return taskGraphProblems(nodes, brief, 0)
}

// SessionTaskGraphProblems 是会话合并图的汇报风险口径:结构问题
// 按合并图判定(跨轮引用上轮 taskId 不再报未声明),但只报与
// focus 这一轮有关的问题——本轮声明/更新的节点、或被本轮失败
// 依赖新阻塞的节点。旧轮次已报过的问题不每轮重复刷风险,
// 现状由 preamble 调度建议与看板持续可见。focus 为 nil 时全报。
func SessionTaskGraphProblems(s *Session, focus *Message) []string {
	nodes := SessionTaskGraphThrough(s, focus)
	if focus == nil {
		return taskGraphProblems(nodes, nil, 0)
	}
	return taskGraphProblems(nodes, focus.Brief, focus.ID)
}

// taskGraphProblems 是校验实现;focusTurn 非 0 时只报与该轮有关
// 的问题(见 SessionTaskGraphProblems),0 表示全报(单轮图口径)。
func taskGraphProblems(nodes []TaskNode, brief *TaskBrief, focusTurn int) []string {
	ids := map[string]int{}
	labels := map[string][]string{}
	turnOf := map[string]int{}
	for _, n := range nodes {
		ids[n.ID]++
		labels[n.ID] = append(labels[n.ID], n.Label)
		if _, ok := turnOf[n.ID]; !ok {
			turnOf[n.ID] = n.TurnID
		}
	}
	focused := func(n TaskNode) bool {
		return focusTurn == 0 || n.TurnID == focusTurn
	}
	var problems []string
	var dupIDs []string
	for id, count := range ids {
		if count > 1 && (focusTurn == 0 || turnOf[id] == focusTurn) {
			dupIDs = append(dupIDs, id)
		}
	}
	sort.Strings(dupIDs)
	for _, id := range dupIDs {
		problems = append(problems, "子任务 taskId 重复："+id+" 声明了 "+itoa(ids[id])+
			" 次（"+strings.Join(labels[id], "、")+"），dependsOn 指向不明确，请改用唯一 taskId 重派")
	}
	var briefIDs map[string]bool
	supersededBy := map[string]string{}
	if brief != nil {
		briefIDs = map[string]bool{}
		for _, it := range brief.items() {
			briefIDs[strings.ToUpper(it.ID)] = true
			if it.SupersededBy != "" {
				supersededBy[strings.ToUpper(it.ID)] = it.SupersededBy
			}
		}
	}
	seen := map[string]bool{}
	add := func(p string) {
		if !seen[p] {
			seen[p] = true
			problems = append(problems, p)
		}
	}
	// InvalidRefs 上限原先只按单节点计(每节点 ≤9),节点数无界
	// 时问题列表总量无界,汇报风险段可被刷爆;总量封顶,超出
	// 只报省略计数(批5)。
	const invalidRefsProblemCap = 16
	invalidShown, invalidOmitted := 0, 0
	for _, n := range nodes {
		if focused(n) {
			for _, dep := range n.DependsOn {
				switch {
				case dep == n.ID:
					add("子任务 " + n.ID + "（" + n.Label + "）依赖自己，汇合条件永远满足不了")
				case ids[dep] == 0:
					add("子任务 " + n.ID + " 依赖未声明的 " + dep)
				}
			}
			for _, bad := range n.InvalidRefs {
				if invalidShown >= invalidRefsProblemCap {
					invalidOmitted++
					continue
				}
				invalidShown++
				add("子任务 " + n.ID + " 的 briefRefs「" + bad + "」形态不对，应为契约条目 id 如 A1/D1，核对不会认它")
			}
			if briefIDs != nil {
				for _, ref := range n.BriefRefs {
					if by, ok := supersededBy[ref]; ok {
						// 与 plan 步同口径(评审低 12):关联已被取代
						// 的旧条目进风险,核对以新条目为准。
						add("子任务 " + n.ID + " 的 briefRefs 关联已被取代的契约条目 " + ref + "，核对以 " + by + " 为准，请改关联 " + by)
					} else if !briefIDs[ref] {
						add("子任务 " + n.ID + " 的 briefRefs 引用不存在的契约条目 " + ref + "，核对不会认它")
					}
				}
			}
		}
		if n.State == "interrupted" && focused(n) {
			if n.Declared {
				add("子任务 " + n.ID + "（" + n.Label + "）所在轮次已结束但工具仍标记运行中，已按中断待续派处理，请续派同一子会话或同 taskId 重派")
			} else {
				// U<n> 是宿主兜底 id 不是声明(评审低 13):照它
				// 重派不会与本节点合并,别建议同 taskId。
				add("子任务 " + n.ID + "（" + n.Label + "，未声明 taskId）所在轮次已结束但工具仍标记运行中，已按中断待续派处理，请续派同一子会话；重派请新声明 taskId（兜底 id " + n.ID + " 重派不会合并）")
			}
		}
		if n.State == "blocked" {
			// 传递阻塞也要报(评审低 13):本轮失败 A 阻塞旧 B、
			// B 又阻塞 C 时,C 的直接依赖不在本轮,但阻塞源头在
			// 本轮——沿依赖链传递找本轮节点。
			relevant := focused(n) || blockedByFocusTurn(nodes, n, turnOf, focusTurn)
			if relevant {
				add("子任务 " + n.ID + "（" + n.Label + "）被失败的依赖阻塞，汇合条件未满足")
			}
		}
	}
	if invalidOmitted > 0 {
		problems = append(problems, "另有 "+itoa(invalidOmitted)+
			" 个子任务 briefRefs 形态不对已省略（总量上限 "+itoa(invalidRefsProblemCap)+" 条），应为契约条目 id 如 A1/D1，核对不会认它们")
	}
	// 环检测:Tarjan 强连通分量,所有环都报(评审低 13:只报
	// 第一个环会漏掉其它环)。重复 id 的依赖取并集,不让后声明
	// 者覆盖先者;自依赖已单独报,不再重复报成环。focus 口径
	// 下只报含本轮节点的环。
	deps := map[string][]string{}
	for _, n := range nodes {
		for _, dep := range n.DependsOn {
			if dep != n.ID && ids[dep] > 0 {
				deps[n.ID] = append(deps[n.ID], dep)
			}
		}
	}
	names := make([]string, 0, len(ids))
	for id := range ids {
		names = append(names, id)
	}
	sort.Strings(names)
	index := map[string]int{}
	low := map[string]int{}
	onStack := map[string]bool{}
	var stack []string
	counter := 0
	var strongConnect func(string)
	strongConnect = func(v string) {
		index[v], low[v] = counter, counter
		counter++
		stack = append(stack, v)
		onStack[v] = true
		for _, w := range deps[v] {
			if _, seen := index[w]; !seen {
				strongConnect(w)
				if low[w] < low[v] {
					low[v] = low[w]
				}
			} else if onStack[w] && index[w] < low[v] {
				low[v] = index[w]
			}
		}
		if low[v] != index[v] {
			return
		}
		var scc []string
		for {
			w := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			onStack[w] = false
			scc = append(scc, w)
			if w == v {
				break
			}
		}
		if len(scc) < 2 {
			return
		}
		sort.Strings(scc)
		relevant := focusTurn == 0
		for _, member := range scc {
			if turnOf[member] == focusTurn {
				relevant = true
			}
		}
		if relevant {
			add("子任务依赖成环，涉及 " + strings.Join(scc, "、") + "，请拆环后重派")
		}
	}
	for _, id := range names {
		if _, seen := index[id]; !seen {
			strongConnect(id)
		}
	}
	return problems
}

// blockedByFocusTurn 沿依赖链传递判定:节点任一祖先依赖是
// 本轮声明/更新的,本轮失败造成的传递阻塞就与本轮有关。
func blockedByFocusTurn(nodes []TaskNode, n TaskNode, turnOf map[string]int, focusTurn int) bool {
	if focusTurn == 0 {
		return true
	}
	byID := map[string]TaskNode{}
	for _, x := range nodes {
		if _, dup := byID[x.ID]; !dup {
			byID[x.ID] = x
		}
	}
	seen := map[string]bool{}
	queue := append([]string(nil), n.DependsOn...)
	for len(queue) > 0 {
		dep := queue[0]
		queue = queue[1:]
		if seen[dep] {
			continue
		}
		seen[dep] = true
		if turnOf[dep] == focusTurn {
			return true
		}
		if up, ok := byID[dep]; ok {
			queue = append(queue, up.DependsOn...)
		}
	}
	return false
}

// TaskGraphLines 把任务图拼成人话行(弹窗/看板/汇报共用):状态、
// 依赖、契约条目、预期产出、汇合条件都呈现,不只剩 id+标题。
// 会话合并图另带最近声明轮次与未声明标记,合并来源可见。
func TaskGraphLines(nodes []TaskNode) []string {
	stateText := map[string]string{
		"done": "已完成", "failed": "失败", "running": "运行中",
		"blocked": "被依赖阻塞", "waiting": "等依赖", "ready": "待派",
		"interrupted": "已中断待续派",
	}
	var lines []string
	for _, n := range nodes {
		line := n.ID + " " + n.Label + "（" + stateText[n.State] + "）"
		if !n.Declared && n.TurnSeq > 0 {
			line += "·未声明 taskId"
		}
		if n.TurnSeq > 0 {
			line += "·第" + itoa(n.TurnSeq) + "轮"
			if n.Turns > 1 {
				line += "更新"
			}
		}
		if len(n.DependsOn) > 0 {
			line += " 依赖 " + strings.Join(n.DependsOn, "、")
		}
		if len(n.BriefRefs) > 0 {
			line += "；契约 " + strings.Join(n.BriefRefs, ",")
		}
		if n.Expected != "" {
			line += "；预期：" + Clip(n.Expected, 60)
		}
		if n.JoinCondition != "" {
			line += "；汇合：" + Clip(n.JoinCondition, 60)
		}
		lines = append(lines, line)
	}
	return lines
}

// taskGraphAdviceCap 是调度建议里逐个点名的非完成节点上限:
// 长会话图再大,preamble/续跑提示也不无限膨胀,超出明示省略数。
const taskGraphAdviceCap = 12

// TaskGraphAdvice 按合并图现状拼调度建议(下一轮 preamble 与
// 续跑提示共用一份口径):已完成勿重派、失败先续派/重试、
// 被阻塞先解依赖、可立即派的点名、等依赖的别抢跑。图为空或
// 全部已完成时返回空——没什么要调度的就不占上下文。只建议
// 不硬拦:模型仍可按新信息改派,宿主不拒绝工具、不停轮。
func TaskGraphAdvice(nodes []TaskNode) string {
	if len(nodes) == 0 {
		return ""
	}
	var done, failed, failedUndeclared, blocked, ready, waiting, running, interrupted, interruptedUndeclared []string
	for _, n := range nodes {
		tag := n.ID + "「" + Clip(n.Label, 30) + "」"
		switch n.State {
		case "done":
			done = append(done, n.ID)
		case "failed":
			if n.Declared {
				failed = append(failed, tag)
			} else {
				failedUndeclared = append(failedUndeclared, tag)
			}
		case "blocked":
			blocked = append(blocked, tag+"依赖 "+strings.Join(n.DependsOn, "、"))
		case "ready":
			ready = append(ready, tag)
		case "waiting":
			waiting = append(waiting, tag+"依赖 "+strings.Join(n.DependsOn, "、"))
		case "running":
			running = append(running, tag)
		case "interrupted":
			if n.Declared {
				interrupted = append(interrupted, tag)
			} else {
				interruptedUndeclared = append(interruptedUndeclared, tag)
			}
		}
	}
	if len(failed)+len(failedUndeclared)+len(blocked)+len(ready)+len(waiting)+len(running)+len(interrupted)+len(interruptedUndeclared) == 0 {
		return ""
	}
	joinCap := func(items []string, cap int) string {
		if len(items) <= cap {
			return strings.Join(items, "；")
		}
		return strings.Join(items[:cap], "；") + "；…另有 " + itoa(len(items)-cap) + " 个省略"
	}
	var parts []string
	budget := taskGraphAdviceCap
	take := func(items []string) []string {
		if len(items) > budget {
			items = items[:budget]
		}
		budget -= len(items)
		return items
	}
	if len(done) > 0 {
		parts = append(parts, "已完成勿重派："+joinCap(done, taskGraphAdviceCap))
	}
	if items := take(failed); len(items) > 0 {
		parts = append(parts, "失败待处理（优先 childSessionId 续派同一子会话或同 taskId 重派重试）："+joinCap(items, len(items)))
	}
	if items := take(failedUndeclared); len(items) > 0 {
		// 未声明节点的 U<n> 是宿主兜底 id(评审低 13):照它重派
		// 不会合并,建议续派子会话或新声明 taskId 重派。
		parts = append(parts, "失败待处理·未声明 taskId（优先 childSessionId 续派同一子会话；重派请新声明 taskId，兜底 U id 重派不会合并）："+joinCap(items, len(items)))
	}
	if items := take(blocked); len(items) > 0 {
		parts = append(parts, "被失败依赖阻塞（先解依赖再派，不要假装汇合完成）："+joinCap(items, len(items)))
	}
	if items := take(ready); len(items) > 0 {
		parts = append(parts, "依赖已满足可立即派："+joinCap(items, len(items)))
	}
	if items := take(waiting); len(items) > 0 {
		parts = append(parts, "等依赖未完成别抢跑："+joinCap(items, len(items)))
	}
	if items := take(interrupted); len(items) > 0 {
		parts = append(parts, "已中断待续派（所在轮次已结束，不要当运行中等待，优先 childSessionId 续派同一子会话或同 taskId 重派）："+joinCap(items, len(items)))
	}
	if items := take(interruptedUndeclared); len(items) > 0 {
		parts = append(parts, "已中断待续派·未声明 taskId（不要当运行中等待，优先 childSessionId 续派同一子会话；重派请新声明 taskId，兜底 U id 重派不会合并）："+joinCap(items, len(items)))
	}
	if items := take(running); len(items) > 0 {
		parts = append(parts, "运行中勿重复派："+joinCap(items, len(items)))
	}
	if omitted := len(failed) + len(failedUndeclared) + len(blocked) + len(ready) + len(waiting) + len(running) + len(interrupted) + len(interruptedUndeclared) - (taskGraphAdviceCap - budget); omitted > 0 {
		parts = append(parts, "另有 "+itoa(omitted)+" 个未完成节点省略点名，看板任务图可见全量")
	}
	return "调度建议：" + strings.Join(parts, "。") + "。"
}

// taskGraphPreambleFor 拼机器人模式任务图 preamble 段:静态口径
// + 本会话合并图现状与调度建议(有图才带现状,首轮不占上下文)。
// 现状只带非完成节点逐行 + 已完成 id 清单,长会话不无限膨胀。
func taskGraphPreambleFor(s *Session) string {
	nodes := SessionTaskGraph(s)
	if len(nodes) == 0 {
		return taskGraphPreamble
	}
	var doneIDs []string
	var open []TaskNode
	for _, n := range nodes {
		if n.State == "done" {
			doneIDs = append(doneIDs, n.ID)
		} else {
			open = append(open, n)
		}
	}
	var b strings.Builder
	b.WriteString(taskGraphPreamble)
	b.WriteString("\n【本会话任务图现状】宿主按 taskId 跨轮合并（状态认最新声明、留空字段保留旧值）：")
	if len(doneIDs) > 0 {
		shown := doneIDs
		if len(shown) > taskGraphAdviceCap {
			shown = shown[:taskGraphAdviceCap]
		}
		b.WriteString("\n已完成：" + strings.Join(shown, "、"))
		if len(doneIDs) > len(shown) {
			b.WriteString("…另有 " + itoa(len(doneIDs)-len(shown)) + " 个")
		}
	}
	lines := TaskGraphLines(open)
	if len(lines) > taskGraphAdviceCap {
		lines = append(lines[:taskGraphAdviceCap],
			"…另有 "+itoa(len(open)-taskGraphAdviceCap)+" 个未完成节点省略，看板可见全量")
	}
	for _, line := range lines {
		b.WriteString("\n- " + line)
	}
	if advice := TaskGraphAdvice(nodes); advice != "" {
		b.WriteString("\n" + advice)
	}
	return b.String()
}

const taskGraphPreamble = "\n【子任务任务图】多个子任务有先后/汇合关系时,派单带 taskId(如 T1/T2,本会话内唯一)、dependsOn(依赖的 taskId,可直接引用上轮声明的,不必重声明上游)、" +
	"briefRefs(关联契约条目 id,如 A1/D1)、expectedOutput(预期产出)、joinCondition(汇合条件:依赖都回什么才继续)。先派无依赖的并行跑," +
	"依赖完成且汇合条件满足后再派下游;依赖失败先汇报已收集并明示被阻塞的下游,不要假装汇合完成。" +
	"跨轮重声明同一 taskId 视为更新/重试同一节点(状态认最新声明,dependsOn 等字段留空保留旧值);同一轮内不要重复声明同一 taskId。"
