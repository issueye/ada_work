package retrospectdriver_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/platform/kernel"
	retrospectdriver "github.com/issueye/ada_go_v2/plugins/core/retrospect-driver"
	seamagent "github.com/issueye/ada_go_v2/plugins/seam/agent"
	"github.com/issueye/ada_go_v2/plugins/seam/session"
)

// fakeService 记录驱动调用回顾服务的次数与载荷。
type fakeService struct {
	mu    sync.Mutex
	calls []seamagent.TurnEndEvent
}

func (f *fakeService) Call(ctx context.Context, method string, args ...any) (any, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if method != "review" {
		return nil, nil
	}
	if len(args) > 0 {
		if ev, ok := args[0].(seamagent.TurnEndEvent); ok {
			f.calls = append(f.calls, ev)
		}
	}
	return map[string]any{"action": "skip"}, nil
}

func (f *fakeService) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func mount(t *testing.T, app *kernel.App, p kernel.Plugin) {
	t.Helper()
	f, err := app.Plugin(p, kernel.NewConfig(nil))
	if err != nil {
		t.Fatalf("挂载插件失败: %v", err)
	}
	if err := f.Ready(context.Background()); err != nil {
		t.Fatalf("插件未就绪: %v", err)
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("等待回顾调用超时")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// 一轮正常结束后,驱动把回顾交给服务,并且监听器本身立刻返回。
func TestTurnEndTriggersReview(t *testing.T) {
	app := kernel.New(kernel.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })

	fake := &fakeService{}
	mount(t, app, kernel.Func("fake-retrospect", func(ctx *kernel.Context, cfg kernel.Config) (kernel.Dispose, error) {
		return ctx.Provide("retrospect", fake)
	}))
	mount(t, app, retrospectdriver.Plugin())

	app.Root().EmitContext(context.Background(), seamagent.EventTurnEnd, seamagent.TurnEndEvent{
		SessionID: "s1", TurnID: "turn-1", State: string(session.TurnDone),
		UserText: "以后回答都用中文", AssistantText: "好的,记住了",
	})
	waitFor(t, func() bool { return fake.count() == 1 })
}

// 中止的一轮没有可回顾的结论:驱动必须跳过,不能把错误当教训记下来。
func TestAbortedTurnIsSkipped(t *testing.T) {
	app := kernel.New(kernel.Options{})
	t.Cleanup(func() { _ = app.Stop(context.Background()) })

	fake := &fakeService{}
	mount(t, app, kernel.Func("fake-retrospect", func(ctx *kernel.Context, cfg kernel.Config) (kernel.Dispose, error) {
		return ctx.Provide("retrospect", fake)
	}))
	mount(t, app, retrospectdriver.Plugin())

	app.Root().EmitContext(context.Background(), seamagent.EventTurnEnd, seamagent.TurnEndEvent{
		SessionID: "s1", TurnID: "turn-1", State: string(session.TurnAborted),
	})
	time.Sleep(100 * time.Millisecond)
	if fake.count() != 0 {
		t.Fatalf("中止的一轮不应触发回顾,实际 %d 次", fake.count())
	}
}
