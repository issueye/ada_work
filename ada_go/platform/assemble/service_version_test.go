package assemble_test

import (
	"strings"
	"testing"

	"github.com/issueye/ada_go_v2/platform/assemble"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/plugin"
)

// 服务版本门禁(插件 P1 件二):兼容通过、不兼容阻断点名、可选按缺失告警、
// 非法/未知声明阻断、旧清单(无版本字段)行为不变。

func TestPlanServiceVersionCompatible(t *testing.T) {
	provider := mf("fs-local", []string{"fs"}, nil, nil)
	provider.ProvideVersions = map[string]string{"fs": "2.1.0"}
	consumer := mf("consumer", nil, []string{"fs"}, nil)
	consumer.Inject.Versions = map[string]string{"fs": ">=2.0.0"}
	rep := assemble.Plan([]*plugin.Manifest{consumer, provider})
	if !rep.OK() {
		t.Fatalf("兼容版本应通过: %v", rep.Err())
	}
	if got := strings.Join(rep.Order, ","); got != "fs-local,consumer" {
		t.Fatalf("顺序不正确: %s", got)
	}

	// 未声明 provideVersions 的提供者按默认 1.0.0 判定。
	legacy := mf("legacy", []string{"fs"}, nil, nil)
	consumer1 := mf("consumer", nil, []string{"fs"}, nil)
	consumer1.Inject.Versions = map[string]string{"fs": ">=1.0.0"}
	if rep := assemble.Plan([]*plugin.Manifest{consumer1, legacy}); !rep.OK() {
		t.Fatalf("默认 1.0.0 应满足 >=1.0.0: %v", rep.Err())
	}
}

func TestPlanServiceVersionMismatchBlocks(t *testing.T) {
	provider := mf("fs-local", []string{"fs"}, nil, nil)
	provider.ProvideVersions = map[string]string{"fs": "1.4.0"}
	consumer := mf("consumer", nil, []string{"fs"}, nil)
	consumer.Inject.Versions = map[string]string{"fs": ">=2.0.0"}
	downstream := mf("downstream", nil, []string{"consumer-svc"}, nil)
	consumer.Provide = []string{"consumer-svc"}

	rep := assemble.Plan([]*plugin.Manifest{downstream, consumer, provider})
	if rep.OK() {
		t.Fatal("必需依赖版本不兼容应阻断计划")
	}
	var mismatch *assemble.Problem
	for i := range rep.Problems {
		if rep.Problems[i].Kind == assemble.ProblemVersionMismatch {
			mismatch = &rep.Problems[i]
		}
	}
	if mismatch == nil {
		t.Fatalf("应有 version-mismatch 问题: %+v", rep.Problems)
	}
	// 点名:消费者、服务、提供者、提供版本、要求约束。
	for _, want := range []string{"consumer", "fs", "fs-local", "1.4.0", ">=2.0.0"} {
		if !strings.Contains(mismatch.String(), want) {
			t.Fatalf("诊断应包含 %q: %s", want, mismatch)
		}
	}
	// 不半启动:消费者与级联下游都不进顺序,提供者本身可装配。
	for _, id := range rep.Order {
		if id == "consumer" || id == "downstream" {
			t.Fatalf("不兼容消费者/下游不应进入顺序: %v", rep.Order)
		}
	}
}

func TestPlanOptionalVersionMismatchWarnsAsMissing(t *testing.T) {
	provider := mf("telemetry-impl", []string{"telemetry"}, nil, nil)
	provider.ProvideVersions = map[string]string{"telemetry": "3.0.0"}
	consumer := mf("consumer", nil, nil, []string{"telemetry"})
	consumer.Inject.Versions = map[string]string{"telemetry": "<3.0.0"}

	rep := assemble.Plan([]*plugin.Manifest{consumer, provider})
	if !rep.OK() {
		t.Fatalf("可选依赖版本不兼容不应阻断: %v", rep.Err())
	}
	if len(rep.Warnings) != 1 {
		t.Fatalf("应有一条告警: %v", rep.Warnings)
	}
	for _, want := range []string{"consumer", "telemetry", "3.0.0", "<3.0.0", "按缺失处理"} {
		if !strings.Contains(rep.Warnings[0], want) {
			t.Fatalf("告警应包含 %q: %s", want, rep.Warnings[0])
		}
	}
	// 按缺失处理 = 不建立顺序边:消费者 id 更小,排在提供者之前也不算错序。
	// 这里只断言两者都在顺序里且无阻断;边不存在由顺序可为 consumer 在前证明。
	if len(rep.Order) != 2 {
		t.Fatalf("两者都应进入顺序: %v", rep.Order)
	}
}

func TestPlanInvalidVersionDeclarationBlocks(t *testing.T) {
	cases := map[string]func() []*plugin.Manifest{
		"非法约束": func() []*plugin.Manifest {
			provider := mf("p", []string{"fs"}, nil, nil)
			consumer := mf("c", nil, []string{"fs"}, nil)
			consumer.Inject.Versions = map[string]string{"fs": "^2.0.0"}
			return []*plugin.Manifest{provider, consumer}
		},
		"未知服务约束键": func() []*plugin.Manifest {
			consumer := mf("c", nil, []string{"fs"}, nil)
			consumer.Inject.Versions = map[string]string{"nope": ">=1.0.0"}
			return []*plugin.Manifest{mf("p", []string{"fs"}, nil, nil), consumer}
		},
		"非法提供版本": func() []*plugin.Manifest {
			provider := mf("p", []string{"fs"}, nil, nil)
			provider.ProvideVersions = map[string]string{"fs": "two"}
			return []*plugin.Manifest{provider, mf("c", nil, []string{"fs"}, nil)}
		},
		"未知服务版本键": func() []*plugin.Manifest {
			provider := mf("p", []string{"fs"}, nil, nil)
			provider.ProvideVersions = map[string]string{"nope": "1.0.0"}
			return []*plugin.Manifest{provider}
		},
	}
	for name, build := range cases {
		rep := assemble.Plan(build())
		if rep.OK() {
			t.Fatalf("%s 应阻断计划", name)
		}
		found := false
		for _, p := range rep.Problems {
			if p.Kind == assemble.ProblemInvalidVersion {
				found = true
			}
		}
		if !found {
			t.Fatalf("%s 应报 invalid-version: %+v", name, rep.Problems)
		}
	}
}

// 不兼容时 UpLazy 一个插件都不挂载(计划阻断在挂载之前)。
func TestUpLazyVersionMismatchMountsNothing(t *testing.T) {
	provider := mf("fs-local", []string{"fs"}, nil, nil)
	provider.ProvideVersions = map[string]string{"fs": "1.0.0"}
	consumer := mf("consumer", nil, []string{"fs"}, nil)
	consumer.Inject.Versions = map[string]string{"fs": ">=2.0.0"}
	ms := []*plugin.Manifest{provider, consumer}
	mounts := 0
	lookup := func(m *plugin.Manifest) (contract.Plugin, error) {
		mounts++
		return contract.Func(m.ID, func(ctx contract.Context, cfg contract.Config) (contract.Dispose, error) {
			return nil, nil
		}), nil
	}
	_, _, err := assemble.UpLazy(newApp(t), ms, assemble.Plan(ms), lookup)
	if err == nil || !strings.Contains(err.Error(), "version-mismatch") {
		t.Fatalf("UpLazy 应以 version-mismatch 失败: %v", err)
	}
	if mounts != 0 {
		t.Fatalf("不兼容时不应挂载任何插件,实际构造了 %d 个", mounts)
	}
}

// 声明与实际注册主版本不一致:装配期明示报错并回滚,不静默降级。
func TestUpLazyRegisteredVersionMismatchRollsBack(t *testing.T) {
	provider := mf("fs-local", []string{"fs"}, nil, nil)
	provider.ProvideVersions = map[string]string{"fs": "2.0.0"}
	consumer := mf("consumer", nil, []string{"fs"}, nil)
	consumer.Inject.Versions = map[string]string{"fs": ">=2.0.0"}
	ms := []*plugin.Manifest{provider, consumer}
	lookup := func(m *plugin.Manifest) (contract.Plugin, error) {
		id := m.ID
		return contract.Func(id, func(ctx contract.Context, cfg contract.Config) (contract.Dispose, error) {
			if id == "fs-local" {
				// 代码忘了 WithVersion(2):实际注册主版本 1。
				_, err := ctx.Provide("fs", id)
				return nil, err
			}
			return nil, nil
		}).WithInject(m.Inject.Required...).WithProvide(m.Provide...), nil
	}
	app := newApp(t)
	_, _, err := assemble.UpLazy(app, ms, assemble.Plan(ms), lookup)
	if err == nil {
		t.Fatal("注册版本与声明不一致应装配失败")
	}
	for _, want := range []string{"fs", "2.0.0"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("错误应点名 %q: %v", want, err)
		}
	}
	if got := len(app.Inspect().Services); got != 0 {
		t.Fatalf("失败后不应残留服务,实际 %d 个", got)
	}
}
