package bridge_test

// events 声明校验(下沉批0):loader 恒传显式名单时,注册/
// 派发未声明 waterfall/emit 在装配期明确报错,不静默生效;
// 声明内照常。Events 为 nil(测试直构)不设防的口径由
// waterfall_options 等既有测试覆盖。

import (
	"context"
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/bridge"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
)

func TestEventsAllowEnforced(t *testing.T) {
	app := kernaltest.NewApp(t, kernaltest.Options{})
	ensureHostModules(t, app)

	// 未声明 waterfall:apply 失败并点名事件与声明路径。
	bad := `
export function apply(ctx: any) {
  ctx.waterfall("llm/request", (input: any, next: any) => next(input))
}`
	p, err := bridge.New(bridge.Options{
		Name: "undeclared-waterfall", Artifact: buildArtifact(t, map[string]string{"plugin.ts": bad}),
		Events: &bridge.EventAllow{},
	})
	if err != nil {
		t.Fatal(err)
	}
	fiber, err := app.Root().Plugin(p, contract.Config{})
	if err == nil {
		err = fiber.Ready(context.Background())
	}
	if err == nil ||
		!strings.Contains(err.Error(), "events.waterfall") ||
		!strings.Contains(err.Error(), "llm/request") {
		t.Fatalf("未声明 waterfall 应装配失败并点名,实际 %v", err)
	}

	// 未声明 emit(apply 期):同样失败。
	badEmit := `
export function apply(ctx: any) {
  ctx.emit("control/update", { kind: "context/injected" })
}`
	p2, err := bridge.New(bridge.Options{
		Name: "undeclared-emit", Artifact: buildArtifact(t, map[string]string{"plugin.ts": badEmit}),
		Events: &bridge.EventAllow{Emit: []string{"other/event"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	fiber2, err := app.Root().Plugin(p2, contract.Config{})
	if err == nil {
		err = fiber2.Ready(context.Background())
	}
	if err == nil ||
		!strings.Contains(err.Error(), "events.emit") {
		t.Fatalf("未声明 emit 应装配失败并点名,实际 %v", err)
	}

	// 声明内 waterfall+emit:装配成功且 waterfall 真生效。
	good := `
export function apply(ctx: any) {
  ctx.waterfall("probe/chain", (input: any, next: any) => next(String(input) + ":wf"))
  ctx.emit("probe/ready", {})
}`
	p3, err := bridge.New(bridge.Options{
		Name: "declared-events", Artifact: buildArtifact(t, map[string]string{"plugin.ts": good}),
		Events: &bridge.EventAllow{Waterfall: []string{"probe/chain"}, Emit: []string{"probe/ready"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	mountReadyOK(t, app, p3, nil)
	app.Root().OnWaterfall("probe/chain", func(_ context.Context, _ contract.Context, in any, next contract.Next) (any, error) {
		return next(in)
	})
	out, err := app.Root().Waterfall(context.Background(), "probe/chain", "x")
	if err != nil || out != "x:wf" {
		t.Fatalf("声明内 waterfall 应生效: out=%v err=%v", out, err)
	}
}
