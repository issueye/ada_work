// Package hostmod 是 ada:workspace 的贡献者:shim 与方法实现随
// seam/workspace 一起维护,bridge 不再认识 workspace 命名空间。
// 住 seam 的子包是为了守住「seam 包只放类型/错误/事件名」
// (AGENTS §5.1)。只做只读查询:工作区根的切换属于宿主/用户,
// 不暴露成脚本能力;输出只含 seam 的 Info,绝不包含 Target.Host。
package hostmod

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/issueye/ada_go_v2/platform/hostmod"
	"github.com/issueye/ada_go_v2/plugins/seam/workspace"
	"github.com/issueye/ada_jsrt/pluginhost"
)

// init 自注册:贡献者声明自己,中心清单不再枚举(见 platform/hostmod)。
func init() { hostmod.MustRegister(HostModule()) }

// HostModule 返回 ada:workspace 的宿主模块贡献。
// workspace 服务缺席时模块不进模块表(静态 import 失败),与迁移前一致。
func HostModule() pluginhost.HostModule {
	return pluginhost.Module{
		NS: "workspace",
		ShimJS: `const host = globalThis.__adaHost;
export function info() { return JSON.parse(host.dispatch("workspace", "info", "{}")); }
export function list() { return JSON.parse(host.dispatch("workspace", "list", "{}")); }
`,
		AvailableWhen: func(lookup pluginhost.ServiceLookup) bool {
			_, ok := lookup(workspace.ServiceName)
			return ok
		},
		New: func(pluginhost.Consumer) (pluginhost.Instance, error) {
			return pluginhost.CallFunc(call), nil
		},
	}
}

// infoOutput 是 ada:workspace.info() 的稳定输出;binding 只在有绑定时出现。
type infoOutput struct {
	Binding   string         `json:"binding,omitempty"`
	Current   workspace.Info `json:"current"`
	Workspace workspace.Info `json:"workspace"`
}

func service(info pluginhost.CallInfo) (workspace.Service, error) {
	var chain *workspace.Chain
	if info.Services != nil {
		if v, ok := info.Services(workspace.ServiceName); ok {
			chain, _ = v.(*workspace.Chain)
		}
	}
	if chain == nil {
		return nil, fmt.Errorf("workspace 服务不可用:请挂载 seam-workspace 与 workspace provider")
	}
	return chain.Get()
}

func call(ctx context.Context, info pluginhost.CallInfo, method string, _ []byte) ([]byte, error) {
	svc, err := service(info)
	if err != nil {
		return nil, err
	}
	switch method {
	case "info":
		current, err := svc.Current(ctx)
		if err != nil {
			return nil, err
		}
		out := infoOutput{Current: current, Workspace: current}
		if b, ok := workspace.BindingFrom(ctx); ok {
			// 绑定未知时直接报错,不静默回退到当前工作区。
			bound, gerr := svc.Get(ctx, b.Workspace)
			if gerr != nil {
				return nil, gerr
			}
			out.Binding = string(b.Workspace)
			out.Workspace = bound
		}
		body, err := json.Marshal(out)
		if err != nil {
			return nil, fmt.Errorf("ada:workspace.info 编码失败: %w", err)
		}
		return body, nil
	case "list":
		list, err := svc.List(ctx)
		if err != nil {
			return nil, err
		}
		body, err := json.Marshal(list)
		if err != nil {
			return nil, fmt.Errorf("ada:workspace.list 编码失败: %w", err)
		}
		return body, nil
	default:
		return nil, fmt.Errorf("ada:workspace 没有方法 %q", method)
	}
}
