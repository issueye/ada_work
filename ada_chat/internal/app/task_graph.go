package app

import (
	"encoding/json"
	"sort"
	"strings"
)

// TaskNode 是子任务任务图的一个节点:派单时模型声明 taskId/dependsOn/
// expectedOutput/joinCondition,宿主从工具记录重建图并算状态。
// 调度口径:依赖未完成的节点不该被派(模型按 preamble 先派无依赖的,
// 汇合条件满足后再派下游);宿主负责校验(未知依赖/环/被失败依赖
// 阻塞)与可见性,不硬拦工具、不停轮。
type TaskNode struct {
	ID            string
	Label         string
	DependsOn     []string
	Expected      string
	JoinCondition string
	// State: done/failed/running/blocked(依赖失败)/waiting(依赖未完成)/ready
	State string
}

// TaskGraph 从一轮消息的 subagent 工具记录重建任务图。没声明
// taskId 的子任务用序号兜底 id(T1/T2…),无依赖声明时图退化为
// 平行节点列表,旧记录兼容。
func TaskGraph(m *Message) []TaskNode {
	if m == nil {
		return nil
	}
	var nodes []TaskNode
	byID := map[string]int{}
	n := 0
	for _, c := range m.Tools {
		if c == nil || strings.ToLower(c.Name) != "subagent" {
			continue
		}
		n++
		var args struct {
			Description   string   `json:"description"`
			TaskID        string   `json:"taskId"`
			DependsOn     []string `json:"dependsOn"`
			Expected      string   `json:"expectedOutput"`
			JoinCondition string   `json:"joinCondition"`
		}
		_ = json.Unmarshal([]byte(c.Args), &args)
		id := strings.TrimSpace(args.TaskID)
		if id == "" {
			id = "T" + itoa(n) // 复用 migrate.go 的 itoa
		}
		node := TaskNode{ID: id, Label: subagentLabel(c),
			Expected: strings.TrimSpace(args.Expected), JoinCondition: strings.TrimSpace(args.JoinCondition)}
		for _, d := range args.DependsOn {
			if d = strings.TrimSpace(d); d != "" && d != id {
				node.DependsOn = append(node.DependsOn, d)
			}
		}
		switch c.State {
		case ToolDone:
			node.State = "done"
		case ToolFailed:
			node.State = "failed"
		case ToolRunning:
			node.State = "running"
		default:
			node.State = "ready"
		}
		byID[id] = len(nodes)
		nodes = append(nodes, node)
	}
	// 依赖状态修正:未派/运行中的节点若依赖失败→blocked,依赖未完成→waiting。
	for i := range nodes {
		if nodes[i].State == "done" || nodes[i].State == "failed" {
			continue
		}
		for _, dep := range nodes[i].DependsOn {
			j, ok := byID[dep]
			if !ok {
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

// TaskGraphProblems 校验任务图:未知依赖、依赖环、被失败依赖阻塞。
// 返回人话问题清单进汇报风险,不硬拦。
func TaskGraphProblems(nodes []TaskNode) []string {
	ids := map[string]bool{}
	for _, n := range nodes {
		ids[n.ID] = true
	}
	var problems []string
	for _, n := range nodes {
		for _, dep := range n.DependsOn {
			if !ids[dep] {
				problems = append(problems, "子任务 "+n.ID+" 依赖未声明的 "+dep)
			}
		}
		if n.State == "blocked" {
			problems = append(problems, "子任务 "+n.ID+"（"+n.Label+"）被失败的依赖阻塞，汇合条件未满足")
		}
	}
	// 环检测(DFS 三色)。
	deps := map[string][]string{}
	for _, n := range nodes {
		deps[n.ID] = n.DependsOn
	}
	color := map[string]int{}
	var visit func(string) bool
	visit = func(id string) bool {
		color[id] = 1
		for _, dep := range deps[id] {
			if !ids[dep] {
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
	names := make([]string, 0, len(nodes))
	for _, n := range nodes {
		names = append(names, n.ID)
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

// TaskGraphLines 把任务图拼成人话行(弹窗/看板/汇报共用)。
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
		if n.JoinCondition != "" {
			line += "；汇合：" + Clip(n.JoinCondition, 60)
		}
		lines = append(lines, line)
	}
	return lines
}

const taskGraphPreamble = "\n【子任务任务图】多个子任务有先后/汇合关系时,派单带 taskId(如 T1/T2)、dependsOn(依赖的 taskId)、" +
	"expectedOutput(预期产出)、joinCondition(汇合条件:依赖都回什么才继续)。先派无依赖的并行跑," +
	"依赖完成且汇合条件满足后再派下游;依赖失败先汇报已收集并明示被阻塞的下游,不要假装汇合完成。"
