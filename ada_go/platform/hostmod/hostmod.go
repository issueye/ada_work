// Package hostmod 是宿主模块注册表的 L2 基础设施插件:
// 提供 kernel 服务 host.modules,贡献者在装配期往里注册
// ada:* 宿主模块,bridge 在消费 TS 插件时按白名单裁剪并 dispatch。
//
// 为什么是基础设施而不是业务插件:注册表只承载机制(注册、门禁、
// 分发),不认识任何命名空间背后的业务;模块实现由贡献者自带
// (env/sched 样板 + 第二批无状态、第三批有状态 seam 模块)。本包只列贡献者
// 构造函数的清单——与 builtins 列插件清单同理,清单不是耦合:
// shim 与实现都在贡献者包里,加模块不改 bridge。
// 只有 Go 内置代码能注册,TS 插件不能——这是信任边界。
//
// 注册时机与 shim 收集(第二批定版):
//   - 注册:静态预注册。DefaultRegistry 在 host.modules 服务创建时
//     就把全部内置贡献者注册好,不依赖 seam
//     插件的 Apply 顺序;贡献者在调用时经 CallInfo.Services 查
//     自己的服务链,服务缺席/后卸载时调用报错。
//   - shim 收集:消费 TS 插件 Apply 时按注册表快照收集,经白名单
//     与可用性(依赖服务是否在场)裁剪。此后才注册的贡献者不会
//     补进已装配插件的模块表;已导入模块的 dispatch 动态可用。
package hostmod

import (
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/platform/sched"
	askhost "github.com/issueye/ada_go_v2/plugins/seam/ask/hostmod"
	fshost "github.com/issueye/ada_go_v2/plugins/seam/fs/hostmod"
	hosthost "github.com/issueye/ada_go_v2/plugins/seam/host/hostmod"
	llmhost "github.com/issueye/ada_go_v2/plugins/seam/llm/hostmod"
	planhost "github.com/issueye/ada_go_v2/plugins/seam/plan/hostmod"
	prompthost "github.com/issueye/ada_go_v2/plugins/seam/prompts/hostmod"
	secretshost "github.com/issueye/ada_go_v2/plugins/seam/secrets/hostmod"
	sessionhost "github.com/issueye/ada_go_v2/plugins/seam/session/hostmod"
	shellhost "github.com/issueye/ada_go_v2/plugins/seam/shell/hostmod"
	subagenthost "github.com/issueye/ada_go_v2/plugins/seam/subagent/hostmod"
	toolshost "github.com/issueye/ada_go_v2/plugins/seam/tools/hostmod"
	workspacehost "github.com/issueye/ada_go_v2/plugins/seam/workspace/hostmod"
	"github.com/issueye/ada_jsrt/pluginhost"
)

// ServiceName 是注册表服务在 kernel 里的名字。
const ServiceName = "host.modules"

// DefaultRegistry 建一个预注册全部内置贡献者的注册表。
// 它只由 host-modules 插件在提供 host.modules 服务时调用;
// preset 必须在 enable 清单里装 host-modules,bridge 不再兜底,
// 服务缺席时 TS 插件装配直接报错(见 bridge.Apply)。
func DefaultRegistry() *pluginhost.Registry {
	reg := pluginhost.NewRegistry()
	// 内置贡献者注册失败是编程错误(命名空间写死),装配期直接暴露。
	for _, m := range []pluginhost.HostModule{
		pluginhost.EnvModule(),
		sched.HostModule(),
		askhost.HostModule(),
		planhost.HostModule(),
		workspacehost.HostModule(),
		secretshost.HostModule(),
		fshost.HostModule(),
		llmhost.HostModule(),
		sessionhost.HostModule(),
		prompthost.HostModule(),
		shellhost.ShellModule(),
		shellhost.JobsModule(),
		toolshost.HostModule(),
		subagenthost.HostModule(),
		hosthost.HostModule(),
	} {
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
