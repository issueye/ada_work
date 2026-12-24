package bridge_test

// 后台监听(ctx.on + background):事件到达立即返回,处理在插件自己的 JS
// 运行时上按任务预算执行。守住的契约见 docs/ts-background.md。

import (
	"context"
	"encoding/json"
	"github.com/issueye/ada_go_v2/platform/kernel/kernaltest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/platform/host/builtins"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/loader"
	"github.com/issueye/ada_go_v2/platform/plugin"
)

const backgroundPluginSource = `
type Ctx = {
  log: (m: string) => void
  on: (e: string, h: (p: any) => any, o?: { background?: boolean; timeoutMs?: number }) => void
  emit: (e: string, p: any) => void
}

function pause(ms: number): Promise<void> {
  return new Promise<void>((resolve) => { setTimeout(() => resolve(), ms) })
}

export async function apply(ctx: Ctx): Promise<void> {
  ctx.on("test/bg", async (payload: any) => {
    await pause(120)
    ctx.emit("test/bg-done", { got: payload })
  }, { background: true, timeoutMs: 5000 })

  ctx.on("test/bg-slow", async () => {
    await pause(2000)
    ctx.emit("test/bg-slow-done", { ok: true })
  }, { background: true, timeoutMs: 30 })
}
`

// newBackgroundPlugin 装配一个注册了后台监听的 TS 插件。
func newBackgroundPlugin(t *testing.T) *kernaltest.App {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "plugin.json"), `{
  "id": "bg-helper",
  "name": "background helper (script)",
  "version": "0.1.0",
  "kind": "ts",
  "entry": "plugin.ts"
}`)
	writeFile(t, filepath.Join(dir, "plugin.ts"), backgroundPluginSource)

	app := kernaltest.New(kernaltest.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })

	manifest, err := plugin.Load(dir)
	if err != nil {
		t.Fatalf("读取清单失败: %v", err)
	}
	lookup := loader.Lookup(loader.Options{Go: builtins.Plugins()})
	p, err := lookup(manifest)
	if err != nil {
		t.Fatalf("构造插件失败: %v", err)
	}
	f, err := mountPlugin(t, app, p, contract.NewConfig(nil))
	if err != nil {
		t.Fatalf("挂载插件失败: %v", err)
	}
	if err := f.Ready(context.Background()); err != nil {
		t.Fatalf("插件未就绪: %v", err)
	}
	return app
}

// TestBackgroundListenerRunsAfterEventReturns 验证:
// 事件派发不被 120ms 的处理阻塞(返回远快于处理时长),处理完成后才发完成事件。
func TestBackgroundListenerRunsAfterEventReturns(t *testing.T) {
	app := newBackgroundPlugin(t)

	done := make(chan string, 1)
	app.Root().On("test/bg-done", func(_ context.Context, _ contract.Context, args []any) (any, error) {
		raw, _ := json.Marshal(args)
		select {
		case done <- string(raw):
		default:
		}
		return nil, nil
	})

	start := time.Now()
	app.Root().Emit("test/bg", map[string]any{"n": 7, "text": "hi"})
	elapsed := time.Since(start)
	if elapsed > 100*time.Millisecond {
		t.Fatalf("事件派发被后台处理阻塞了 %s", elapsed)
	}

	select {
	case got := <-done:
		if !strings.Contains(got, `"n":7`) || !strings.Contains(got, `"hi"`) {
			t.Fatalf("后台任务没有拿到原始载荷: %s", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("后台任务没有在预算内完成")
	}
}

// TestBackgroundListenerTimeout 验证 timeoutMs 会中断任务:
// 2s 的处理器配 30ms 预算,完成事件不应出现,且应用能正常停掉(不挂死)。
func TestBackgroundListenerTimeout(t *testing.T) {
	app := newBackgroundPlugin(t)

	fired := make(chan struct{}, 1)
	app.Root().On("test/bg-slow-done", func(_ context.Context, _ contract.Context, _ []any) (any, error) {
		select {
		case fired <- struct{}{}:
		default:
		}
		return nil, nil
	})

	app.Root().Emit("test/bg-slow")
	select {
	case <-fired:
		t.Fatal("超时的后台任务不应继续发完成事件")
	case <-time.After(500 * time.Millisecond):
	}
}
