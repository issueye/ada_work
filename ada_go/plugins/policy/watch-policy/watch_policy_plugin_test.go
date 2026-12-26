package watchpolicy_test

import (
	"context"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	watchpolicy "github.com/issueye/ada_go_v2/plugins/policy/watch-policy"
	seamtools "github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// 批 Q 集成:硬闸经 tools Guard 真拒绝探索调用,转向工具放行,
// 被拒结果不终止回合(模型拿到 denied 结果继续转向)。
func TestPluginExploreGateThroughRegistry(t *testing.T) {
	app := kernaltest.NewApp(t, kernaltest.Options{})
	defer func() { _ = app.Stop(context.Background()) }()
	kernaltest.Mount(t, app, seamtools.Plugin(), nil)
	kernaltest.Mount(t, app, watchpolicy.Plugin(), map[string]any{"exploreThreshold": 3, "planStaleSteps": -1})
	reg := kernaltest.Service[*seamtools.Registry](t, app, "tools")
	calls := map[string]int{}
	for _, name := range []string{"read_file", "plan_set", "write_file"} {
		n := name
		_, err := reg.Register(seamtools.ToolDef{
			Name: n,
			Handler: func(context.Context, seamtools.CallInfo) (seamtools.Result, error) {
				calls[n]++
				return seamtools.Result{Status: seamtools.StatusOK}, nil
			},
		})
		kernaltest.NoErr(t, err)
	}
	ctx := context.Background()
	call := seamtools.CallInfo{Name: "read_file", SessionID: "s", TurnID: "t1"}
	for i := 0; i < 3; i++ {
		res, err := reg.Invoke(ctx, call)
		if err != nil || res.Status != seamtools.StatusOK {
			t.Fatalf("预算内探索应放行: %+v %v", res, err)
		}
	}
	res, err := reg.Invoke(ctx, call)
	if err != nil {
		t.Fatalf("被拒应是 denied 结果而非错误(不停轮): %v", err)
	}
	if res.Status != seamtools.StatusDenied || calls["read_file"] != 3 {
		t.Fatalf("超阈值探索应被 Guard 拒绝且不执行: %+v calls=%v", res, calls)
	}
	if len(res.Content) == 0 || !strings.Contains(res.Content[0].Text, "探索预算硬闸") {
		t.Fatalf("拒绝文案应给转向提示: %+v", res.Content)
	}
	// 转向 plan_set 放行,之后探索恢复。
	res, err = reg.Invoke(ctx, seamtools.CallInfo{Name: "plan_set", SessionID: "s", TurnID: "t1"})
	if err != nil || res.Status != seamtools.StatusOK {
		t.Fatalf("收窄后 plan_set 应放行: %+v %v", res, err)
	}
	res, err = reg.Invoke(ctx, call)
	if err != nil || res.Status != seamtools.StatusOK || calls["read_file"] != 4 {
		t.Fatalf("转向后探索应恢复: %+v %v calls=%v", res, err, calls)
	}
}
