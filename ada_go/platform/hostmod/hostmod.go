// Package hostmod 是宿主模块注册表的 L2 基础设施插件:
// 提供 kernel 服务 host.modules,贡献者自注册 ada:* 宿主模块,
// bridge 在消费 TS 插件时按白名单裁剪并 dispatch。
//
// 为什么是基础设施而不是业务插件:注册表只承载机制(注册、门禁、
// 分发),不认识任何命名空间背后的业务;模块实现由贡献者自带。
// 只有 Go 内置代码能注册,TS 插件不能——这是信任边界。
//
// 贡献者发现(清单型耦合消除):贡献者包在 init 里调 MustRegister
// 自注册,本包不再枚举贡献者清单,也不 import 任何 plugins/*。
// Go 静态链接下「发现」的前提是包被链接进二进制:组合根
// platform/host/builtins 的 contributors_gen.go 以空白 import 拉入
// 全部贡献者包,该文件由 scripts/tools/hostmod-gen 扫描
// plugins/seam/*/hostmod 目录生成(勿手改),门禁测试核对生成物
// 与目录一致。新增宿主模块 = 新建贡献者包(自带 init 自注册)+
// 跑 go generate,不再改任何中心清单。
//
// 注册时机与 shim 收集:
//   - 注册:init 期自注册,DefaultRegistry 在 host.modules 服务
//     创建时把已注册贡献者按命名空间排序装入注册表,不依赖 seam
//     插件的 Apply 顺序;贡献者在调用时经 CallInfo.Services 查
//     自己的服务链,服务缺席/后卸载时调用报错。
//   - shim 收集:消费 TS 插件 Apply 时按注册表快照收集,经白名单
//     与可用性(依赖服务是否在场)裁剪。此后才注册的贡献者不会
//     补进已装配插件的模块表;已导入模块的 dispatch 动态可用。
package hostmod

import (
	"fmt"
	"sort"
	"sync"

	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_jsrt/pluginhost"
)

// ServiceName 是注册表服务在 kernel 里的名字。
const ServiceName = "host.modules"

// contributors 是 init 期自注册的贡献者表:命名空间 → 模块。
// 注册只发生在包初始化(单线程),但仍加锁以便测试与诊断安全读取。
var contributors = struct {
	mu      sync.RWMutex
	modules map[string]pluginhost.HostModule
}{modules: map[string]pluginhost.HostModule{}}

// Register 登记一个宿主模块贡献者。命名空间冲突直接报错——
// 两个贡献者抢同一命名空间时谁生效不能取决于 init 顺序。
func Register(m pluginhost.HostModule) error {
	if m == nil {
		return fmt.Errorf("hostmod: 不能注册 nil 贡献者")
	}
	ns := m.Namespace()
	contributors.mu.Lock()
	defer contributors.mu.Unlock()
	if _, ok := contributors.modules[ns]; ok {
		return fmt.Errorf("hostmod: 命名空间 %q 已被注册,不能重复贡献", ns)
	}
	// 借 pluginhost.Registry 的校验(命名空间形状/shim 非空)提前暴露,
	// 避免坏贡献者拖到装配期才失败。
	if err := pluginhost.NewRegistry().Register(m); err != nil {
		return err
	}
	contributors.modules[ns] = m
	return nil
}

// MustRegister 是 init 期的 Register:冲突/非法是编程错误,启动即暴露。
func MustRegister(m pluginhost.HostModule) {
	if err := Register(m); err != nil {
		panic(err)
	}
}

// Contributors 返回已自注册的贡献者(按命名空间排序,确定性)。
func Contributors() []pluginhost.HostModule {
	contributors.mu.RLock()
	defer contributors.mu.RUnlock()
	names := make([]string, 0, len(contributors.modules))
	for ns := range contributors.modules {
		names = append(names, ns)
	}
	sort.Strings(names)
	out := make([]pluginhost.HostModule, 0, len(names))
	for _, ns := range names {
		out = append(out, contributors.modules[ns])
	}
	return out
}

// DefaultRegistry 建一个装入全部已自注册贡献者的注册表。
// 它只由 host-modules 插件在提供 host.modules 服务时调用;
// preset 必须在 enable 清单里装 host-modules,bridge 不再兜底,
// 服务缺席时 TS 插件装配直接报错(见 bridge.Apply)。
// ada:env 是 pluginhost 自带的纯机制模块,在此显式装入;
// 其余贡献者靠 init 自注册 + 组合根空白 import 发现。
func DefaultRegistry() *pluginhost.Registry {
	reg := pluginhost.NewRegistry()
	modules := append([]pluginhost.HostModule{pluginhost.EnvModule()}, Contributors()...)
	for _, m := range modules {
		if err := reg.Register(m); err != nil {
			panic(err)
		}
	}
	return reg
}

// Plugin 返回提供 host.modules 服务的基础设施插件。
func Plugin() contract.Plugin {
	return contract.Func("host-modules", func(ctx contract.Context, _ contract.Config) (contract.Dispose, error) {
		_, err := ctx.Provide(ServiceName, DefaultRegistry(), contract.WithVersion(1), contract.WithKind("object"))
		return nil, err
	}).WithProvide(ServiceName)
}
