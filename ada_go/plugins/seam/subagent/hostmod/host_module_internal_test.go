package hostmod

// 检查器批6:运行期快照聚合子会话计划投影,随 details
// planSteps 透出;没建计划为空。

import (
	"context"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/plugins/seam/subagent"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

func TestLivePlanStepsSnapshot(t *testing.T) {
	live := newSubagentLive(time.Now(), "researcher", "核查", "m")
	if snap := live.snapshotLocked(); len(snap.planSteps) != 0 {
		t.Fatalf("没建计划快照应为空: %+v", snap.planSteps)
	}
	live.apply(context.Background(), tools.CallInfo{}, nil, subagent.Update{
		Kind: "plan",
		PlanSteps: []subagent.PlanStep{
			{ID: "s1", Content: "盘点", Status: "completed"},
			{ID: "s2", Content: "汇总", Status: "in_progress"},
		},
	})
	snap := live.snapshotLocked()
	if len(snap.planSteps) != 2 || snap.planSteps[1].Status != "in_progress" {
		t.Fatalf("快照应带最新计划: %+v", snap.planSteps)
	}
	// 后续计划全量替换,不叠加旧步。
	live.apply(context.Background(), tools.CallInfo{}, nil, subagent.Update{
		Kind: "plan",
		PlanSteps: []subagent.PlanStep{
			{ID: "s1", Content: "盘点", Status: "completed"},
			{ID: "s2", Content: "汇总", Status: "completed"},
		},
	})
	if snap = live.snapshotLocked(); len(snap.planSteps) != 2 ||
		snap.planSteps[1].Status != "completed" {
		t.Fatalf("计划应全量替换: %+v", snap.planSteps)
	}
}

// 对接审计批:派发对接字段(briefRefs/expectedOutput/taskId
// 等)随进度快照与完成回送透出,不只在工具结果 details 里
// 被首个快照冲掉。
func TestLiveDispatchFieldsInDetails(t *testing.T) {
	live := newSubagentLive(time.Now(), "execute", "T9 核查", "m")
	live.briefRefs = []string{"D1", "A1"}
	live.expectedOutput = "结论+逐项核对"
	live.taskID = "T9"
	live.role = "executor"
	live.dependsOn = []string{"T8"}
	live.joinCondition = "T8 完成"
	m := live.dispatchFields(map[string]any{"status": "running"})
	if refs, _ := m["briefRefs"].([]string); len(refs) != 2 || refs[0] != "D1" {
		t.Fatalf("briefRefs 应透出: %v", m["briefRefs"])
	}
	if m["expectedOutput"] != "结论+逐项核对" || m["taskId"] != "T9" ||
		m["role"] != "executor" || m["joinCondition"] != "T8 完成" {
		t.Fatalf("派发字段应透出: %v", m)
	}
	if deps, _ := m["dependsOn"].([]string); len(deps) != 1 || deps[0] != "T8" {
		t.Fatalf("dependsOn 应透出: %v", m["dependsOn"])
	}
}
