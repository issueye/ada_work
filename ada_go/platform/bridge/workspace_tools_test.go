package bridge_test

// workspace-helper 已迁到 TS:ada:workspace 提供只读的当前/绑定/列表查询,
// 输出只含 Info,不能泄露宿主根。

import (
	"context"
	"encoding/json"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/loader"
	"github.com/issueye/ada_go_v2/platform/plugin"
	workspacelocal "github.com/issueye/ada_go_v2/plugins/provider/workspace-local"
	seamtools "github.com/issueye/ada_go_v2/plugins/seam/tools"
	"github.com/issueye/ada_go_v2/plugins/seam/workspace"
)

func TestJSWorkspaceTools(t *testing.T) {
	alpha, beta := t.TempDir(), t.TempDir()
	app := kernaltest.New(kernaltest.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })
	mount := func(p contract.Plugin, cfg map[string]any) {
		t.Helper()
		if _, err := mountPlugin(t, app, p, contract.NewConfig(cfg)); err != nil {
			t.Fatalf("挂载 %s 失败: %v", p.Name(), err)
		}
	}
	mount(workspace.Plugin(), nil)
	mount(workspacelocal.Plugin(), map[string]any{
		"active": "alpha",
		"workspaces": []any{
			map[string]any{"id": "alpha", "root": alpha},
			map[string]any{"id": "beta", "root": beta},
		},
	})
	mount(seamtools.Plugin(), nil)

	manifest, err := plugin.Load("../../plugins/tool/workspace-helper")
	if err != nil {
		t.Fatalf("读取 workspace-helper 清单失败: %v", err)
	}
	lookup := loader.Lookup(loader.Options{Go: builtins.Plugins()})
	p, err := lookup(manifest)
	if err != nil {
		t.Fatalf("构造 workspace-helper 失败: %v", err)
	}
	f, err := mountPlugin(t, app, p, contract.NewConfig(nil))
	if err != nil {
		t.Fatalf("挂载 workspace-helper 失败: %v", err)
	}
	if err := f.Ready(context.Background()); err != nil {
		t.Fatalf("workspace-helper 未就绪: %v", err)
	}
	reg, err := contract.Service[*seamtools.Registry](app.Root(), "tools")
	if err != nil {
		t.Fatal(err)
	}

	call := func(ctx context.Context, name string) seamtools.Result {
		t.Helper()
		res, err := reg.Invoke(ctx, seamtools.CallInfo{Name: name, Args: json.RawMessage(`{}`)})
		if err != nil {
			t.Fatalf("调用 %s 失败: %v", name, err)
		}
		if res.Status != seamtools.StatusOK || len(res.Content) == 0 {
			t.Fatalf("%s 结果不符: %+v", name, res)
		}
		return res
	}

	type infoOut struct {
		Binding   string         `json:"binding"`
		Current   workspace.Info `json:"current"`
		Workspace workspace.Info `json:"workspace"`
	}

	// 有绑定时:current 是宿主当前工作区,workspace 是会话绑定的那个。
	bound := workspace.WithBinding(context.Background(), workspace.Binding{SessionID: "s1", Workspace: "beta"})
	res := call(bound, "workspace_info")
	if strings.Contains(res.Content[0].Text, alpha) || strings.Contains(res.Content[0].Text, beta) {
		t.Fatalf("工具结果泄露了宿主根: %s", res.Content[0].Text)
	}
	var got infoOut
	if err := json.Unmarshal([]byte(res.Content[0].Text), &got); err != nil {
		t.Fatalf("workspace_info 不是 JSON: %v\n%s", err, res.Content[0].Text)
	}
	if got.Binding != "beta" || got.Current.ID != "alpha" || got.Workspace.ID != "beta" {
		t.Fatalf("绑定信息不正确: %+v", got)
	}

	// 没有绑定时不出现 binding,current 与 workspace 相同。
	got = infoOut{}
	res = call(context.Background(), "workspace_info")
	if err := json.Unmarshal([]byte(res.Content[0].Text), &got); err != nil {
		t.Fatalf("workspace_info 不是 JSON: %v", err)
	}
	if got.Binding != "" || got.Current.ID != "alpha" || got.Workspace.ID != "alpha" {
		t.Fatalf("无绑定信息不正确: %+v", got)
	}

	// 列表返回两个工作区(只含 Info)。
	res = call(context.Background(), "workspace_list")
	var list []workspace.Info
	if err := json.Unmarshal([]byte(res.Content[0].Text), &list); err != nil {
		t.Fatalf("workspace_list 不是 JSON 数组: %v\n%s", err, res.Content[0].Text)
	}
	if len(list) != 2 || list[0].ID != "alpha" || list[1].ID != "beta" {
		t.Fatalf("工作区列表不正确: %+v", list)
	}
}
