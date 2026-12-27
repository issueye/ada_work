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
	// State: done/failed/running/blocked(依赖失败)/waiting(依赖未完成)/ready
	State string
}

// TaskGraph 从一轮消息的 subagent 工具记录重建任务图。没声明
// taskId 的子任务用序号兜底 id(T1/T2…,避开本轮已声明的 id,不与
// 声明撞车),无依赖声明时图退化为平行节点列表,旧记录兼容。
// 重复声明的 taskId 两个节点都保留(不静默覆盖),依赖解析认先
// 声明的那个,重复本身由 TaskGraphProblems 进风险。
func TaskGraph(m *Message) []TaskNode {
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
	// 先扫一遍收集已声明 id:兜底序号避开它们,免得没声明的子任务
	// 抢了后面声明的 taskId 再被报成「重复」。
	type call struct {
		c    *ToolCall
		args rawArgs
	}
	var calls []call
	declared := map[string]bool{}
	for _, c := range m.Tools {
		if c == nil || strings.ToLower(c.Name) != "subagent" {
			continue
		}
		var args rawArgs
		_ = json.Unmarshal([]byte(c.Args), &args)
		if id := strings.TrimSpace(args.TaskID); id != "" {
			declared[id] = true
		}
		calls = append(calls, call{c, args})
	}
	var nodes []TaskNode
	byID := map[string]int{}
	used := map[string]bool{}
	n := 0
	for _, cl := range calls {
		n++
		id := strings.TrimSpace(cl.args.TaskID)
		if id == "" {
			k := n
			for declared["T"+itoa(k)] || used["T"+itoa(k)] {
				k++
			}
			id = "T" + itoa(k) // 复用 migrate.go 的 itoa
		}
		used[id] = true
		refs, invalid := classifyBriefRefs(cl.args.BriefRefs)
		node := TaskNode{ID: id, Label: subagentLabel(cl.c), BriefRefs: refs, InvalidRefs: invalid,
			Expected: strings.TrimSpace(cl.args.Expected), JoinCondition: strings.TrimSpace(cl.args.JoinCondition)}
		seenDep := map[string]bool{}
		for _, d := range cl.args.DependsOn {
			// 自依赖不静默丢弃:留下来由校验进风险。
			if d = strings.TrimSpace(d); d != "" && !seenDep[d] {
				seenDep[d] = true
				node.DependsOn = append(node.DependsOn, d)
			}
		}
		switch cl.c.State {
		case ToolDone:
			node.State = "done"
		case ToolFailed:
			node.State = "failed"
		case ToolRunning:
			node.State = "running"
		default:
			node.State = "ready"
		}
		if _, dup := byID[id]; !dup {
			byID[id] = len(nodes) // 重复 id 依赖解析认先声明者,不覆盖
		}
		nodes = append(nodes, node)
	}
	// 依赖状态修正:未派/运行中的节点若依赖失败→blocked,依赖未完成→waiting。
	for i := range nodes {
		if nodes[i].State == "done" || nodes[i].State == "failed" {
			continue
		}
		for _, dep := range nodes[i].DependsOn {
			j, ok := byID[dep]
			if !ok || j == i {
				nodes[i].State = "waiting"
				continue
			}
			if nodes[j].State == "failed" || nodes[j].State == "blocked" {
				nodes[i].State = "blocked"
				break
			}
			if nodes[j].State != "done" {
				nodes[i].State = "waiting"
			}
		}
	}
	return nodes
}

// TaskGraphProblems 校验任务图:重复 taskId、未知/自依赖、依赖环、
// briefRefs 形态不对或悬空(brief 非 nil 时对照契约条目;brief 为
// nil 无从判定悬空,只报形态)、被失败依赖阻塞。返回人话问题清单
// 进汇报风险,不硬拦、不停轮。
func TaskGraphProblems(nodes []TaskNode, brief *TaskBrief) []string {
	ids := map[string]int{}
	labels := map[string][]string{}
	for _, n := range nodes {
		ids[n.ID]++
		labels[n.ID] = append(labels[n.ID], n.Label)
	}
	var problems []string
	// 重复 taskId:两个节点都还在图里,但 dependsOn 指向谁不明确。
	var dupIDs []string
	for id, count := range ids {
		if count > 1 {
			dupIDs = append(dupIDs, id)
		}
	}
	sort.Strings(dupIDs)
	for _, id := range dupIDs {
		problems = append(problems, "子任务 taskId 重复："+id+" 声明了 "+itoa(ids[id])+
			" 次（"+strings.Join(labels[id], "、")+"），dependsOn 指向不明确，请改用唯一 taskId 重派")
	}
	var briefIDs map[string]bool
	if brief != nil {
		briefIDs = map[string]bool{}
		for _, it := range brief.items() {
			briefIDs[strings.ToUpper(it.ID)] = true
		}
	}
	seen := map[string]bool{}
	add := func(p string) {
		if !seen[p] {
			seen[p] = true
			problems = append(problems, p)
		}
	}
	for _, n := range nodes {
		for _, dep := range n.DependsOn {
			switch {
			case dep == n.ID:
				add("子任务 " + n.ID + "（" + n.Label + "）依赖自己，汇合条件永远满足不了")
			case ids[dep] == 0:
				add("子任务 " + n.ID + " 依赖未声明的 " + dep)
			}
		}
		for _, bad := range n.InvalidRefs {
			add("子任务 " + n.ID + " 的 briefRefs「" + bad + "」形态不对，应为契约条目 id 如 A1/D1，核对不会认它")
		}
		if briefIDs != nil {
			for _, ref := range n.BriefRefs {
				if !briefIDs[ref] {
					add("子任务 " + n.ID + " 的 briefRefs 引用不存在的契约条目 " + ref + "，核对不会认它")
				}
			}
		}
		if n.State == "blocked" {
			add("子任务 " + n.ID + "（" + n.Label + "）被失败的依赖阻塞，汇合条件未满足")
		}
	}
	// 环检测(DFS 三色)。重复 id 的依赖取并集,不让后声明者覆盖先者;
	// 自依赖已单独报,不再重复报成环。
	deps := map[string][]string{}
	for _, n := range nodes {
		for _, dep := range n.DependsOn {
			if dep != n.ID {
				deps[n.ID] = append(deps[n.ID], dep)
			}
		}
	}
	color := map[string]int{}
	var visit func(string) bool
	visit = func(id string) bool {
		color[id] = 1
		for _, dep := range deps[id] {
			if ids[dep] == 0 {
				continue
			}
			if color[dep] == 1 {
				return true
			}
			if color[dep] == 0 && visit(dep) {
				return true
			}
		}
		color[id] = 2
		return false
	}
	names := make([]string, 0, len(ids))
	for id := range ids {
		names = append(names, id)
	}
	sort.Strings(names)
	for _, id := range names {
		if color[id] == 0 && visit(id) {
			problems = append(problems, "子任务依赖成环，涉及 "+id+"，请拆环后重派")
			break
		}
	}
	return problems
}

// TaskGraphLines 把任务图拼成人话行(弹窗/看板/汇报共用):状态、
// 依赖、契约条目、预期产出、汇合条件都呈现,不只剩 id+标题。
func TaskGraphLines(nodes []TaskNode) []string {
	stateText := map[string]string{
		"done": "已完成", "failed": "失败", "running": "运行中",
		"blocked": "被依赖阻塞", "waiting": "等依赖", "ready": "待派",
	}
	var lines []string
	for _, n := range nodes {
		line := n.ID + " " + n.Label + "（" + stateText[n.State] + "）"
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

const taskGraphPreamble = "\n【子任务任务图】多个子任务有先后/汇合关系时,派单带 taskId(如 T1/T2,本轮唯一)、dependsOn(依赖的 taskId)、" +
	"briefRefs(关联契约条目 id,如 A1/D1)、expectedOutput(预期产出)、joinCondition(汇合条件:依赖都回什么才继续)。先派无依赖的并行跑," +
	"依赖完成且汇合条件满足后再派下游;依赖失败先汇报已收集并明示被阻塞的下游,不要假装汇合完成。"
