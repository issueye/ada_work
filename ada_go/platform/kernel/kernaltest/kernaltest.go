// Package kernaltest 是测试装配 harness:测试需要一个真实内核
// 实例来挂载被测插件,但插件代码(包括测试)不许 import 内核本体;
// bridge/platform 测试同样走本包,使 kernel 本体 import 只剩组合根
// (guard 棘轮零容忍,只许 contract/schema)。测试装配属于组合根,
// 由本包代行:只转发 App 构造与诊断类型,不提供任何业务能力。
//
// 生产代码禁止 import 本包(guard 同步检查):它只服务 _test.go。
package kernaltest

import "github.com/issueye/ada_go_v2/platform/kernel"

// App 是内核实例(测试装配用)。
type App = kernel.App

// Options 是内核应用级配置。
type Options = kernel.Options

// Fiber 是插件实例具体类型;仅供需要诊断/experimental 面
// (Update/Touch/LastActive)的测试,常规断言应走 contract.Fiber。
type Fiber = kernel.Fiber

// Snapshot/FiberInfo/ServiceInfo/EffectInfo 是 Inspect 诊断快照类型。
type (
	Snapshot    = kernel.Snapshot
	FiberInfo   = kernel.FiberInfo
	ServiceInfo = kernel.ServiceInfo
	EffectInfo  = kernel.EffectInfo
)

// New 创建一个内核实例。测试用完应 Stop 或用 t.Cleanup 回收。
var New = kernel.New
