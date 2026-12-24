package jsrt_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/issueye/ada_jsrt/compile"
	"github.com/issueye/ada_jsrt/jsrt"
)

// TestBrokenRuntimeFailsFast 守住「运行时被判损坏后不能再排一次长队」。
//
// 宿主函数阻塞在不可中断的 Go 代码里:中断只能停 JS,停不了正在跑的 Go 调用,
// 第一次调用在宽限期后报 ErrBroken。此后 worker 可能还卡着,后续调用必须
// 立刻失败;否则每个调用都要排队等到自己的超时,和「运行时已损坏」互相掩盖。
func TestBrokenRuntimeFailsFast(t *testing.T) {
	release := make(chan struct{})
	art, err := compile.Build("broken", "plugin.ts", map[string]string{
		"plugin.ts": `
export async function run(path: string): Promise<string> {
  return __adaHost.dispatch("fs", "read", JSON.stringify({ path }));
}
`,
	}, compile.Options{})
	if err != nil {
		t.Fatalf("构建 Artifact 失败: %v", err)
	}
	rt, err := jsrt.New(context.Background(), jsrt.Options{
		Artifact: art,
		Host: jsrt.Host{
			Dispatch: func(context.Context, string, string, string) (string, error) {
				<-release
				return "ok", nil
			},
		},
	})
	if err != nil {
		t.Fatalf("装配失败: %v", err)
	}
	t.Cleanup(func() {
		close(release)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = rt.Close(ctx)
	})

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := rt.Call(ctx, "run", "/x"); !errors.Is(err, jsrt.ErrBroken) {
		t.Fatalf("第一次超时应判运行时损坏,实际 %v", err)
	}

	// worker 还卡在宿主函数里:损坏状态必须马上给出,而不是排到 worker 后面。
	ctx2, cancel2 := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel2()
	start := time.Now()
	_, err = rt.Call(ctx2, "run", "/y")
	elapsed := time.Since(start)
	if !errors.Is(err, jsrt.ErrBroken) {
		t.Fatalf("损坏后的调用应报 ErrBroken,实际 %v", err)
	}
	if elapsed > 500*time.Millisecond {
		t.Fatalf("损坏后的调用仍排队等了 %s", elapsed)
	}
}
