// Package plan 是会话级计划的契约:步骤、状态、优先级、事件名与文本渲染。
//
// 计划不是内存状态:每次变更写成 session 事件(EventUpdated),因此
// fork/resume/replay 都能恢复;core/plan 插件经 llm/request 把最新计划尾注入请求(下沉批C),宿主通过
// control.Update{Kind:EventUpdated} 更新任务面板。
package plan

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// EventUpdated 是计划变更的 session 事件类型。
//
// 插件自有事件必须 Ignorable=true(seam-api §4.3),旧读取器才能继续打开会话。
const EventUpdated = "plugin:plan/updated"

// EventSource 是 EventUpdated 的唯一合法来源:ada:plan 宿主
// 实现写入时盖此 Source。消费端验 Type 的同时验 Source,
// 防取 id=plan 的外部插件经 ada:session.append 伪造计划
// 事件(与 session.BriefAmendSource 同口径)。
const EventSource = "bridge/plan"

// Status 是步骤状态,取值与 RPC PlanEntryStatus 对齐。
type Status string

const (
	StatusPending    Status = "pending"
	StatusInProgress Status = "in_progress"
	StatusCompleted  Status = "completed"
	// StatusBlocked 是等外部条件/用户裁决;看板单列,完成判定按未完成计。
	StatusBlocked Status = "blocked"
)

// Priority 是步骤优先级,取值与 RPC PlanEntryPriority 对齐。
type Priority string

const (
	PriorityHigh   Priority = "high"
	PriorityMedium Priority = "medium"
	PriorityLow    Priority = "low"
)

// 计划边界:过大的计划既挤占上下文,也无法稳定展示。
const (
	MaxSteps       = 50
	MaxContentRune = 200
	MaxTitleRune   = 100
	// MaxAcceptanceRune / MaxEvidenceRune 限制验收与证据长度:够写命令与结果,不挤占上下文。
	MaxAcceptanceRune = 200
	MaxEvidenceRune   = 300
)

// Step 是计划中的一步。
type Step struct {
	// ID 是这一步的稳定 id(s1/s2…或模型自选的短标识):plan_update
	// 可按 id 更新,重排/改状态不丢身份。旧事件无此字段照常解码,
	// Normalize/AssignStepIDs 补号(见下),不改落盘真相格式。
	ID       string   `json:"id,omitempty"`
	Content  string   `json:"content"`
	Status   Status   `json:"status,omitempty"`
	Priority Priority `json:"priority,omitempty"`
	// Acceptance 是这一步的验收标准(怎么算做完);Evidence 是完成证据
	// (跑过的命令+结果/改动文件)。完成判定靠它们核对,不靠模型自报。
	Acceptance string `json:"acceptance,omitempty"`
	Evidence   string `json:"evidence,omitempty"`
	// BriefRefs 关联机器人模式任务契约条目 id(D1/A1…):汇报逐项
	// 核对靠它把 plan 证据追溯到契约条目。旧事件无此字段照常解码。
	BriefRefs []string `json:"briefRefs,omitempty"`
}

// Plan 是一个会话的计划。
type Plan struct {
	Title string `json:"title,omitempty"`
	Steps []Step `json:"steps"`
	// NextStepSeq 是下一个可发的新步序号(高水位+1):步被删后
	// 序号不回退,新步不复用已删步 id(评审低 12)。旧事件为 0,
	// 按现存最大序号推导;旧读取器忽略未知字段。
	NextStepSeq int `json:"nextStepSeq,omitempty"`
}

// Valid 判断状态是否是已定义值。
func (s Status) Valid() bool {
	switch s {
	case StatusPending, StatusInProgress, StatusCompleted, StatusBlocked:
		return true
	}
	return false
}

// Valid 判断优先级是否是已定义值。
func (p Priority) Valid() bool {
	switch p {
	case PriorityHigh, PriorityMedium, PriorityLow:
		return true
	}
	return false
}

// Decode 解析事件载荷;不做补默认值。
func Decode(raw json.RawMessage) (Plan, error) {
	var p Plan
	if err := json.Unmarshal(raw, &p); err != nil {
		return Plan{}, fmt.Errorf("plan: 解析失败: %w", err)
	}
	return p, nil
}

// Encode 编码事件载荷。
func Encode(p Plan) json.RawMessage {
	b, _ := json.Marshal(p)
	return b
}

// Normalize 校验并补默认值:空状态 → pending,空优先级 → medium。
func Normalize(p Plan) (Plan, error) {
	p.Title = strings.TrimSpace(p.Title)
	if len([]rune(p.Title)) > MaxTitleRune {
		return Plan{}, fmt.Errorf("计划标题不能超过 %d 个字符", MaxTitleRune)
	}
	if len(p.Steps) == 0 {
		return Plan{}, fmt.Errorf("计划至少需要一个步骤")
	}
	if len(p.Steps) > MaxSteps {
		return Plan{}, fmt.Errorf("计划最多 %d 步", MaxSteps)
	}
	for i := range p.Steps {
		s := &p.Steps[i]
		s.Content = strings.TrimSpace(s.Content)
		if s.Content == "" {
			return Plan{}, fmt.Errorf("第 %d 步内容为空", i+1)
		}
		if len([]rune(s.Content)) > MaxContentRune {
			return Plan{}, fmt.Errorf("第 %d 步内容不能超过 %d 个字符", i+1, MaxContentRune)
		}
		if s.Status == "" {
			s.Status = StatusPending
		}
		if !s.Status.Valid() {
			return Plan{}, fmt.Errorf("第 %d 步状态非法: %s", i+1, s.Status)
		}
		s.Acceptance = strings.TrimSpace(s.Acceptance)
		if len([]rune(s.Acceptance)) > MaxAcceptanceRune {
			return Plan{}, fmt.Errorf("第 %d 步验收标准不能超过 %d 个字符", i+1, MaxAcceptanceRune)
		}
		s.Evidence = strings.TrimSpace(s.Evidence)
		if len([]rune(s.Evidence)) > MaxEvidenceRune {
			return Plan{}, fmt.Errorf("第 %d 步证据不能超过 %d 个字符", i+1, MaxEvidenceRune)
		}
		refs, err := normalizeBriefRefs(i, s.BriefRefs)
		if err != nil {
			return Plan{}, err
		}
		s.BriefRefs = refs
		if s.Priority == "" {
			s.Priority = PriorityMedium
		}
		if !s.Priority.Valid() {
			return Plan{}, fmt.Errorf("第 %d 步优先级非法: %s", i+1, s.Priority)
		}
		s.ID = strings.TrimSpace(s.ID)
		if s.ID != "" && !validStepID(s.ID) {
			return Plan{}, fmt.Errorf("第 %d 步 id %q 形态不对,应为 1-32 位字母/数字/-/_ 短标识", i+1, s.ID)
		}
	}
	// id 重复直接报错,不静默覆盖让 plan_update 指向不明确;
	// 缺 id 的步补最小未用 s<序号>(有上一版计划时先经
	// AssignStepIDs 按内容继承,补号只兜底无上下文路径)。
	used := map[string]bool{}
	for i := range p.Steps {
		id := p.Steps[i].ID
		if id == "" {
			continue
		}
		if used[id] {
			return Plan{}, fmt.Errorf("第 %d 步 id %q 与前面重复,plan 步 id 必须唯一", i+1, id)
		}
		used[id] = true
	}
	next := 1
	if p.NextStepSeq > next {
		next = p.NextStepSeq
	}
	for i := range p.Steps {
		if n := stepIDNumber(p.Steps[i].ID); n >= next {
			next = n + 1
		}
	}
	for i := range p.Steps {
		if p.Steps[i].ID != "" {
			continue
		}
		for used["s"+strconv.Itoa(next)] {
			next++
		}
		p.Steps[i].ID = "s" + strconv.Itoa(next)
		used[p.Steps[i].ID] = true
		next++
	}
	if next > p.NextStepSeq {
		p.NextStepSeq = next
	}
	return p, nil
}

// validStepID 判断步 id 形态:1-32 位字母/数字/-/_。
func validStepID(id string) bool {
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

// stepIDNumber 取 s<数字> 形态 id 的数字,其它形态返回 0。
func stepIDNumber(id string) int {
	if len(id) < 2 || id[0] != 's' {
		return 0
	}
	n, err := strconv.Atoi(id[1:])
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// AssignStepIDs 给 next 里缺 id 的步补稳定 id:先按内容匹配 prev
// 同一步继承其 id(重排/改状态/改证据不丢身份;prev 是无 id 的旧
// 数据时按其位置 s<序号> 视为隐含 id 继承),匹配不到的新步发
// 超过 prev 与 next 已用最大序号的新号,不复用已删步的 id。
// 模型显式给的 id 原样保留(重复由 Normalize 报错)。
func AssignStepIDs(next, prev Plan) Plan {
	used := map[string]bool{}
	maxN := 0
	if next.NextStepSeq-1 > maxN {
		maxN = next.NextStepSeq - 1
	}
	if prev.NextStepSeq-1 > maxN {
		maxN = prev.NextStepSeq - 1
	}
	for _, st := range next.Steps {
		if id := strings.TrimSpace(st.ID); id != "" {
			used[id] = true
			if n := stepIDNumber(id); n > maxN {
				maxN = n
			}
		}
	}
	type prevStep struct {
		step  Step
		id    string
		taken bool
	}
	prevs := make([]prevStep, 0, len(prev.Steps))
	for i, st := range prev.Steps {
		id := strings.TrimSpace(st.ID)
		if id == "" {
			id = "s" + strconv.Itoa(i+1) // 旧数据隐含 id:位置序号
		}
		if n := stepIDNumber(id); n > maxN {
			maxN = n
		}
		prevs = append(prevs, prevStep{step: st, id: id})
	}
	// 同内容多步重排时不能交换身份(评审低 12,复核残余批4):
	// 按状态/证据/验收/引用/优先级吻合度做全局最优匹配,
	// 不是逐行贪心——贪心首步会抢走次步唯一全吻合的旧步。
	// 权重=基础分(同内容宁可继承不发新号)+吻合度大权重
	// -位置位移惩罚(全同多步保持相对顺序)。
	score := func(a, b Step) int {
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
			c := strings.TrimSpace(next.Steps[i].Content)
			if _, ok := groups[c]; !ok {
				groupOrder = append(groupOrder, c)
			}
			groups[c] = append(groups[c], i)
		}
		for _, content := range groupOrder {
			rows := groups[content]
			var cols []int
			for j := range prevs {
				if !prevs[j].taken && strings.TrimSpace(prevs[j].step.Content) == content &&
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
	return next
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

// Text 把计划渲染成模型可读文本:状态用 [ ]/[~]/[!]/[x] 标记,高优先级额外标注。
func Text(p Plan) string {
	var b strings.Builder
	b.WriteString("# 当前计划")
	if p.Title != "" {
		b.WriteString(": ")
		b.WriteString(p.Title)
	}
	b.WriteString("\n")
	for i, s := range p.Steps {
		marker := "[ ]"
		switch s.Status {
		case StatusInProgress:
			marker = "[~]"
		case StatusBlocked:
			marker = "[!]"
		case StatusCompleted:
			marker = "[x]"
		}
		fmt.Fprintf(&b, "%d. %s %s", i+1, marker, s.Content)
		if s.Priority == PriorityHigh {
			b.WriteString(" (high)")
		}
		if s.Acceptance != "" {
			b.WriteString(" | 验收: " + s.Acceptance)
		}
		if s.Evidence != "" {
			b.WriteString(" | 证据: " + s.Evidence)
		}
		if len(s.BriefRefs) > 0 {
			b.WriteString(" | 契约: " + strings.Join(s.BriefRefs, ","))
		}
		if s.ID != "" {
			b.WriteString(" | id: " + s.ID)
		}
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// MaxBriefRefs 是每步最多关联的契约条目数。
const MaxBriefRefs = 8

// normalizeBriefRefs 校验契约条目引用:D/A+数字,归一成条目 id
// 本身形态(大写、去前导零 A01→A1,与宿主 classifyBriefRefs、
// subagent-helper 同口径,评审低 13)、去重,最多 MaxBriefRefs
// 个。形态不对直接报错并给出正确写法,不静默丢弃让汇报核对断链。
func normalizeBriefRefs(step int, refs []string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, r := range refs {
		up := strings.ToUpper(strings.TrimSpace(r))
		valid := len(up) >= 2 && len(up) <= 4 && (up[0] == 'D' || up[0] == 'A')
		n := 0
		if valid {
			for _, ch := range up[1:] {
				if ch < '0' || ch > '9' {
					valid = false
					break
				}
				n = n*10 + int(ch-'0')
			}
		}
		if !valid || n <= 0 {
			return nil, fmt.Errorf("第 %d 步 briefRefs %q 形态不对,应为契约条目 id 如 \"A1\"、\"D1\"", step+1, r)
		}
		canon := string(up[0]) + strconv.Itoa(n)
		if !seen[canon] {
			seen[canon] = true
			out = append(out, canon)
		}
	}
	if len(out) > MaxBriefRefs {
		return nil, fmt.Errorf("第 %d 步 briefRefs 最多 %d 个", step+1, MaxBriefRefs)
	}
	return out, nil
}
