package plan_test

import (
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/plugins/seam/plan"
)

// briefRefs 关联任务契约条目:归一去重、文本渲染、形态不对报错、
// 旧事件无字段照常解码。
func TestPlanBriefRefs(t *testing.T) {
	p, err := plan.Normalize(plan.Plan{Steps: []plan.Step{
		{Content: "修退出", Acceptance: "无残留", BriefRefs: []string{"a1", "D1", "A1"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Steps[0].BriefRefs) != 2 || p.Steps[0].BriefRefs[0] != "A1" {
		t.Fatalf("briefRefs 应大写去重: %v", p.Steps[0].BriefRefs)
	}
	if !strings.Contains(plan.Text(p), "契约: A1,D1") {
		t.Fatalf("plan 文本应带契约引用: %s", plan.Text(p))
	}
	if _, err := plan.Normalize(plan.Plan{Steps: []plan.Step{
		{Content: "x", BriefRefs: []string{"验收1"}},
	}}); err == nil || !strings.Contains(err.Error(), "briefRefs") {
		t.Fatalf("形态不对的 briefRefs 应报错: %v", err)
	}
	old, err := plan.Decode([]byte(`{"steps":[{"content":"旧步","status":"pending"}]}`))
	if err != nil || len(old.Steps[0].BriefRefs) != 0 {
		t.Fatalf("旧事件应兼容: %+v %v", old, err)
	}
}

// 批C:步稳定 id——Normalize 补号/重复与形态报错;AssignStepIDs
// 按内容继承(重排不丢)、新步不复用已删 id、旧数据隐含 id 继承;
// Text 呈现 id;旧 JSON 无 id 兼容。
func TestPlanStepStableIDs(t *testing.T) {
	p, err := plan.Normalize(plan.Plan{Steps: []plan.Step{
		{Content: "写代码"}, {Content: "跑测试", ID: "verify"}, {Content: "上线"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if p.Steps[0].ID != "s1" || p.Steps[1].ID != "verify" || p.Steps[2].ID != "s2" {
		t.Fatalf("缺 id 应补最小未用 s 号: %+v", p.Steps)
	}
	if !strings.Contains(plan.Text(p), "id: s1") || !strings.Contains(plan.Text(p), "id: verify") {
		t.Fatalf("plan 文本应呈现步 id: %s", plan.Text(p))
	}
	if _, err := plan.Normalize(plan.Plan{Steps: []plan.Step{
		{Content: "a", ID: "s1"}, {Content: "b", ID: "s1"},
	}}); err == nil || !strings.Contains(err.Error(), "重复") {
		t.Fatalf("重复 id 应报错: %v", err)
	}
	if _, err := plan.Normalize(plan.Plan{Steps: []plan.Step{
		{Content: "a", ID: "步 1"},
	}}); err == nil || !strings.Contains(err.Error(), "形态不对") {
		t.Fatalf("形态不对的 id 应报错: %v", err)
	}
	// 重排+删步+加步:同内容继承原 id,新步发新号不复用已删 s2。
	prev := plan.Plan{Steps: []plan.Step{
		{ID: "s1", Content: "写代码"}, {ID: "s2", Content: "跑测试"}, {ID: "s3", Content: "上线"},
	}}
	next := plan.AssignStepIDs(plan.Plan{Steps: []plan.Step{
		{Content: "上线"}, {Content: "写代码"}, {Content: "写文档"},
	}}, prev)
	if next.Steps[0].ID != "s3" || next.Steps[1].ID != "s1" || next.Steps[2].ID != "s4" {
		t.Fatalf("应按内容继承、新步不复用已删 id: %+v", next.Steps)
	}
	// 旧数据无 id:按位置隐含 id 继承。
	legacy := plan.AssignStepIDs(plan.Plan{Steps: []plan.Step{
		{Content: "跑测试"}, {Content: "写代码"},
	}}, plan.Plan{Steps: []plan.Step{{Content: "写代码"}, {Content: "跑测试"}}})
	if legacy.Steps[0].ID != "s2" || legacy.Steps[1].ID != "s1" {
		t.Fatalf("旧数据应按位置隐含 id 继承: %+v", legacy.Steps)
	}
	old, err := plan.Decode([]byte(`{"steps":[{"content":"旧步"}]}`))
	if err != nil || old.Steps[0].ID != "" {
		t.Fatalf("旧事件无 id 应兼容: %+v %v", old, err)
	}
}

// 低12/13:删步后序号高水位不回退;同内容重排不交换身份;
// briefRefs A01 归一 A1、A0 报错。
func TestPlanStepIDHighWaterAndBriefRefCanonical(t *testing.T) {
	prev := plan.Plan{Steps: []plan.Step{
		{ID: "s1", Content: "甲"},
	}, NextStepSeq: 4} // s2/s3 已删,高水位 4
	next := plan.AssignStepIDs(plan.Plan{Steps: []plan.Step{
		{ID: "s1", Content: "甲"}, {Content: "新步"},
	}}, prev)
	if next.Steps[1].ID != "s4" || next.NextStepSeq != 5 {
		t.Fatalf("新步不应复用已删序号: %+v next=%d", next.Steps, next.NextStepSeq)
	}
	reorder := plan.AssignStepIDs(plan.Plan{Steps: []plan.Step{
		{Content: "测试", Status: plan.StatusPending},
		{Content: "测试", Status: plan.StatusCompleted, Evidence: "go test 通过"},
	}}, plan.Plan{Steps: []plan.Step{
		{ID: "s1", Content: "测试", Status: plan.StatusCompleted, Evidence: "go test 通过"},
		{ID: "s2", Content: "测试", Status: plan.StatusPending},
	}})
	if reorder.Steps[0].ID != "s2" || reorder.Steps[1].ID != "s1" {
		t.Fatalf("同内容重排不应交换身份: %+v", reorder.Steps)
	}
	// 复核残余批4 贪心反例:首步与 s1 吻合 3、s2 吻合 2,
	// 次步与 s1 全吻合、s2 全不吻合;全局最优首步 s2、次步
	// s1,贪心会交换身份。
	optimal := plan.AssignStepIDs(plan.Plan{Steps: []plan.Step{
		{Content: "测试", Status: plan.StatusCompleted,
			Evidence: "go test 通过", Acceptance: "全绿",
			Priority: plan.PriorityLow},
		{Content: "测试", Status: plan.StatusCompleted,
			Evidence: "go test 通过", Acceptance: "全绿",
			BriefRefs: []string{"D1"}, Priority: plan.PriorityHigh},
	}}, plan.Plan{Steps: []plan.Step{
		{ID: "s1", Content: "测试", Status: plan.StatusCompleted,
			Evidence: "go test 通过", Acceptance: "全绿",
			BriefRefs: []string{"D1"}, Priority: plan.PriorityHigh},
		{ID: "s2", Content: "测试", Status: plan.StatusPending,
			Priority: plan.PriorityLow},
	}})
	if optimal.Steps[0].ID != "s2" || optimal.Steps[1].ID != "s1" {
		t.Fatalf("同内容应全局最优匹配不交换身份: %+v", optimal.Steps)
	}
	p, err := plan.Normalize(plan.Plan{Steps: []plan.Step{
		{Content: "a", BriefRefs: []string{"A01", "a1", "D02"}},
	}})
	if err != nil || len(p.Steps[0].BriefRefs) != 2 || p.Steps[0].BriefRefs[0] != "A1" {
		t.Fatalf("A01 应归一 A1 去重: %+v %v", p.Steps, err)
	}
	if _, err := plan.Normalize(plan.Plan{Steps: []plan.Step{
		{Content: "a", BriefRefs: []string{"A0"}},
	}}); err == nil {
		t.Fatal("A0 应报错")
	}
}
