package subagentlocal

// 检查器批6:子会话 plan 事件投影到宿主 Update——只认
// ada:plan 盖的 Source,伪造/坏载荷不进检查器。

import (
	"encoding/json"
	"testing"

	planseam "github.com/issueye/ada_go_v2/plugins/seam/plan"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
)

func planEvent(source string) session.Event {
	data, _ := json.Marshal(planseam.Plan{Steps: []planseam.Step{
		{ID: "s1", Content: "盘点现状", Status: planseam.StatusCompleted},
		{ID: "s2", Content: "整理结论", Status: planseam.StatusInProgress},
		{ID: "s3", Content: "回送汇报"},
	}})
	return session.Event{
		Type: planseam.EventUpdated, Source: source, Data: data,
	}
}

func TestUpdateOfPlanEvent(t *testing.T) {
	u, ok := updateOf(planEvent(planseam.EventSource), "child-1")
	if !ok || u.Kind != "plan" || len(u.PlanSteps) != 3 {
		t.Fatalf("plan 事件应投影为 plan 更新: %+v ok=%v", u, ok)
	}
	if u.PlanSteps[0].Status != "completed" ||
		u.PlanSteps[1].Status != "in_progress" ||
		u.PlanSteps[2].Status != "pending" ||
		u.PlanSteps[1].Content != "整理结论" {
		t.Fatalf("计划步骤投影不对: %+v", u.PlanSteps)
	}
	// Source 不对(伪造)与坏载荷都不投影。
	if _, ok := updateOf(planEvent("plugin:plan"), "child-1"); ok {
		t.Fatal("非 ada:plan Source 的计划事件不应投影")
	}
	bad := planEvent(planseam.EventSource)
	bad.Data = []byte("{坏")
	if _, ok := updateOf(bad, "child-1"); ok {
		t.Fatal("坏计划载荷不应投影")
	}
}
