// Package hostcaps 汇总 agent 对客户端可见的能力清单(工具名与已装插件 id)。
//
// 它是宿主入口(自研 RPC 的 hello)使用的同一份计算:能力清单只在进程生命周期
// 内算一次,宿主只消费它,不再各自维护一份。
package hostcaps

import (
	"context"

	"github.com/issueye/ada_go_v2/platform/kernel"
	"github.com/issueye/ada_go_v2/platform/plugin"
	seamcontrol "github.com/issueye/ada_go_v2/plugins/seam/control"
	seamtools "github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// Caps 是能力清单。空列表表示「未枚举」,不是「不支持」。
type Caps = seamcontrol.ServerCaps

// Collect 只读服务(工具注册表)与装配快照(插件 fiber),不做业务判断:
// 工具是否可见由 tools 服务自己的 restrict 语义决定。技能是工作区数据,
// 由宿主自己扫描,不出现在这里——agent 不拥有技能。
//
// manifests 只用于补全插件明细(版本、描述、能力、依赖);nil 时仍能报告工具
// 明细与插件 id。它们不参与「装没装」的判断——装配快照才是事实来源。
func Collect(ctx context.Context, app *kernel.App, manifests ...*plugin.Manifest) Caps {
	out := Caps{Tools: make([]string, 0, 16), Plugins: make([]string, 0, 32)}
	if app == nil {
		return out
	}
	byID := make(map[string]*plugin.Manifest, len(manifests))
	for _, m := range manifests {
		if m != nil {
			byID[m.ID] = m
		}
	}
	if raw, ok := app.Root().TryService("tools"); ok {
		if reg, ok := raw.(*seamtools.Registry); ok {
			if list, err := reg.List(ctx); err == nil {
				for _, t := range list {
					out.Tools = append(out.Tools, t.Name)
					detail := seamcontrol.CapTool{
						Name: t.Name, Summary: t.Summary, ReadOnly: t.ReadOnly,
						TimeoutMs: t.Timeout.Milliseconds(), Source: t.Source,
					}
					if len(t.Tags) > 0 {
						detail.Tags = append([]string(nil), t.Tags...)
					}
					if t.Input != nil {
						detail.Input = t.Input.Raw()
					}
					out.ToolDetails = append(out.ToolDetails, detail)
				}
			}
		}
	}
	seen := make(map[string]bool, 32)
	for _, f := range app.Inspect().Fibers {
		if f.Plugin == "" || seen[f.Plugin] {
			continue
		}
		seen[f.Plugin] = true
		out.Plugins = append(out.Plugins, f.Plugin)
		detail := seamcontrol.CapPlugin{ID: f.Plugin}
		if m := byID[f.Plugin]; m != nil {
			detail.Name = m.Name
			detail.Version = m.Version
			detail.Kind = m.Kind
			detail.Description = m.Description
			detail.Publisher = m.Publisher
			detail.Trust = m.Trust
			detail.Caps = append([]string(nil), m.Caps...)
			detail.Provide = append([]string(nil), m.Provide...)
			detail.Requires = append([]string(nil), m.Inject.Required...)
			detail.Optional = append([]string(nil), m.Inject.Optional...)
		}
		out.PluginDetails = append(out.PluginDetails, detail)
	}
	return out
}
