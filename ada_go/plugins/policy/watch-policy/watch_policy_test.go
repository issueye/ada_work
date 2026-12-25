package watchpolicy

import (
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/plugins/seam/tools"
)

func okResult() tools.Result { return tools.Result{Status: tools.StatusOK} }

// 只探索不写入达到阈值注入纠正;写入后重置;提示只注入一次。
func TestExploreOnlyAlert(t *testing.T) {
	tr := newTracker(config{ExploreThreshold: 4, PlanStaleSteps: -1})
	call := tools.CallInfo{Name: "read_file", SessionID: "s1"}
	for i := 0; i < 3; i++ {
		if a := tr.observe(call, okResult()); a != nil {
			t.Fatalf("未达阈值不应提醒: %+v", a)
		}
	}
	a := tr.observe(call, okResult())
	if a == nil || !strings.Contains(a.Text, "只探索未写入") {
		t.Fatalf("达阈值应提醒: %+v", a)
	}
	if got := tr.takePending("s1"); got == nil {
		t.Fatal("pending 应可取走注入")
	}
	if got := tr.takePending("s1"); got != nil {
		t.Fatal("提示只注入一次")
	}
	tr.observe(tools.CallInfo{Name: "write_file", SessionID: "s1"}, okResult())
	for i := 0; i < 3; i++ {
		if a := tr.observe(call, okResult()); a != nil {
			t.Fatalf("写入后计数应重置: %+v", a)
		}
	}
	// 写后未验证随探索提醒一并指出。
	a = tr.observe(call, okResult())
	if a == nil || !strings.Contains(a.Text, "未验证") {
		t.Fatalf("应指出写后未验证: %+v", a)
	}
}

// plan 停滞提醒;plan_update 后重置。
func TestPlanStaleAlert(t *testing.T) {
	tr := newTracker(config{ExploreThreshold: -1, PlanStaleSteps: 3})
	tr.observe(tools.CallInfo{Name: "plan_set", SessionID: "s"}, okResult())
	read := tools.CallInfo{Name: "read_file", SessionID: "s"}
	tr.observe(read, okResult())
	tr.observe(read, okResult())
	a := tr.observe(read, okResult())
	if a == nil || a.Reasons[0] != ReasonPlanStale {
		t.Fatalf("plan 停滞应提醒: %+v", a)
	}
	tr.observe(tools.CallInfo{Name: "plan_update", SessionID: "s"}, okResult())
	if a := tr.observe(read, okResult()); a != nil {
		t.Fatalf("更新后不应立刻再提醒: %+v", a)
	}
}

// 批 N:默认阈值 12;hint 后再探索 8 步升 warning 强制先 plan_set。
func TestExploreDefaultThresholdAndWarningEscalation(t *testing.T) {
	tr := newTracker(config{PlanStaleSteps: -1})
	if tr.conf.ExploreThreshold != 12 {
		t.Fatalf("默认 explore 阈值应为 12,实际 %d", tr.conf.ExploreThreshold)
	}
	call := tools.CallInfo{Name: "read_file", SessionID: "s"}
	var a *Alert
	for i := 0; i < 12; i++ {
		a = tr.observe(call, okResult())
	}
	if a == nil || a.Level != "hint" {
		t.Fatalf("12 步应 hint: %+v", a)
	}
	for i := 0; i < 7; i++ {
		if got := tr.observe(call, okResult()); got != nil {
			t.Fatalf("hint 后 8 步内不应重复: %+v", got)
		}
	}
	a = tr.observe(call, okResult())
	if a == nil || a.Level != "warning" || !strings.Contains(a.Text, "plan_set") {
		t.Fatalf("hint 后再探索 8 步应 warning 强制 plan_set: %+v", a)
	}
	// 写入重置阶梯。
	tr.observe(tools.CallInfo{Name: "write_file", SessionID: "s"}, okResult())
	for i := 0; i < 11; i++ {
		if got := tr.observe(call, okResult()); got != nil {
			t.Fatalf("写入后应重新计数: %+v", got)
		}
	}
}
