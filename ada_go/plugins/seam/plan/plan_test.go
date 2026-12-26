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
