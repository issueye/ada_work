package bridge_test

import (
	"context"
	"encoding/json"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"testing"

	"github.com/issueye/ada_go_v2/platform/bridge"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
)

// TS 插件实现控制层：ctx.provide 一个只有 invoke(method, params) 的对象，
// bridge 负责把它包装成 kernel 中的 control.Invoker。
func TestTSControlService(t *testing.T) {
	art := buildArtifact(t, map[string]string{
		"plugin.ts": `
type Ctx = { provide: (name: string, value: unknown) => void }
export function apply(ctx: Ctx): void {
  ctx.provide("control", {
    invoke(method: string, params: any) {
      if (method === "session.create") return { id: "s1", title: params.title }
      if (method === "session.prompt") return { id: "t1", text: "echo:" + params.text }
      if (method === "session.list") return [{ id: "s1" }]
      if (method === "session.permission") return { optionId: "allow" }
      throw new Error("unsupported: " + method)
    },
  })
}`,
	})
	app := kernaltest.NewApp(t, kernaltest.Options{})
	p, err := bridge.New(bridge.Options{Name: "ts-control", Artifact: art})
	kernaltest.NoErr(t, err)
	mountReadyOK(t, app, p, nil)

	raw, err := app.Root().Service(control.ServiceName)
	if err != nil {
		t.Fatalf("control 服务未注册: %v", err)
	}
	inv, ok := raw.(control.Invoker)
	if !ok {
		t.Fatalf("control 服务类型不对: %T", raw)
	}
	var info control.SessionInfo
	err = invokeControl(inv, control.MethodSessionCreate, control.CreateRequest{Title: "demo"}, &info)
	if err != nil || info.ID != "s1" || info.Title != "demo" {
		t.Fatalf("TS control create 不符: %+v err=%v", info, err)
	}
	var turn control.TurnResult
	err = invokeControl(inv, control.MethodSessionPrompt, control.PromptRequest{SessionID: "s1", Text: "hi"}, &turn)
	if err != nil || turn.Text != "echo:hi" {
		t.Fatalf("TS control prompt 不符: %+v err=%v", turn, err)
	}
	var decision control.PermissionDecision
	err = invokeControl(inv, control.MethodSessionPermission, control.PermissionRequest{SessionID: "s1"}, &decision)
	if err != nil || decision.OptionID != "allow" {
		t.Fatalf("TS control permission 不符: %+v err=%v", decision, err)
	}
}

// invokeControl 按类型调 control.Invoker(生产已删 control.Client 门面)。
func invokeControl(inv control.Invoker, method string, params, out any) error {
	b, err := json.Marshal(params)
	if err != nil {
		return err
	}
	raw, err := inv.Invoke(context.Background(), method, b)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}
