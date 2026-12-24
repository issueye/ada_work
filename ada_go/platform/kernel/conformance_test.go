package kernel_test

// 内核实现跑 contract 一致性套件(接口冻结第四批):套件只经
// contract 接口断言冻结语义,这里只做 App 到 Harness 的适配。
// 原 kernel_*_test.go 保留:它们覆盖回归细节、Inspect 诊断面与
// experimental 形状(不在契约里);冻结语义以 conformance 为准,
// 语义变更先改套件。principal 两例已完全迁入套件,不再双份维护。

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/issueye/ada_go_v2/platform/kernel"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/kernel/contract/conformance"
)

type appHarness struct{ app *kernel.App }

func (h appHarness) Plugin(p contract.Plugin, cfg contract.Config) (contract.Fiber, error) {
	return h.app.Plugin(p, cfg)
}
func (h appHarness) Root() contract.Context { return h.app.Root() }
func (h appHarness) Stop(ctx context.Context) error {
	return h.app.Stop(ctx)
}
func (h appHarness) ReclaimIdle(ctx context.Context, ttl time.Duration, now time.Time) ([]string, error) {
	return h.app.ReclaimIdle(ctx, ttl, now)
}
func (h appHarness) ListenerCount() int { return h.app.ListenerCount() }
func (h appHarness) EffectCount() int   { return h.app.EffectCount() }

func newHarness(t *testing.T) appHarness {
	t.Helper()
	a := kernel.New(kernel.Options{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = a.Stop(ctx)
	})
	return appHarness{app: a}
}

func TestContractConformance(t *testing.T) {
	conformance.Run(t, func(t *testing.T) conformance.Harness { return newHarness(t) })
}

func TestContractConformanceExperimental(t *testing.T) {
	conformance.RunExperimental(t, func(t *testing.T) conformance.ExperimentalHarness {
		return newHarness(t)
	})
}
