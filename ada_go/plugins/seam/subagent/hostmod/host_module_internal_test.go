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
