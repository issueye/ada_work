// Package hostcaps 汇总 agent 对客户端可见的能力清单(工具名与已装插件 id)。
//
// 它是宿主入口(自研 RPC 的 hello)使用的同一份计算:每次 hello 现算
// (懒激活后工具面会变,启动快照会漏 on-demand 插件的工具),宿主只
// 消费它,不再各自维护一份。
package hostcaps

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/issueye/ada_go_v2/platform/kernel"
	"github.com/issueye/ada_go_v2/platform/plugin"
	seamcontrol "github.com/issueye/ada_go_v2/plugins/seam/control"
	seamtools "github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// pluginReadmeLimit 与技能正文的详情上限一致：README 只给详情页展示，不让文件
// 异常时把一次 hello 的响应撑成无界负载。
const pluginReadmeLimit = 128 << 10

// Caps 是能力清单。空列表表示「未枚举」,不是「不支持」。
type Caps = seamcontrol.ServerCaps

// Collect 只读服务(工具注册表)与装配快照(插件 fiber),不做业务判断:
// 工具是否可见由 tools 服务自己的 restrict 语义决定。技能是工作区数据,
// 由宿主自己扫描,不出现在这里——agent 不拥有技能。
//
// manifests 只用于补全插件明细(版本、描述、能力、依赖);nil 时仍能报告工具
// 明细与插件 id。已启用但尚未挂载的 on-demand 插件也列入插件明细(工具
// 明细为空,挂载后才知道它注册什么):它们是「待激活」不是「不存在」,
// 客户端的插件列表不能因为懒激活就少一截。其余插件以装配快照为准。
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
	toolOwners := groupPluginTools(out.ToolDetails)
	seen := make(map[string]bool, 32)
	appendPlugin := func(id string) {
		seen[id] = true
		out.Plugins = append(out.Plugins, id)
		detail := seamcontrol.CapPlugin{ID: id}
		if m := byID[id]; m != nil {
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
			detail.Tools = append([]string(nil), toolOwners[id]...)
			for _, s := range m.Skills {
				detail.Skills = append(detail.Skills, seamcontrol.CapPluginSkill{
					Name: s.Name, Description: s.Description,
				})
			}
			if m.Degradation != nil {
				detail.Degradation = &seamcontrol.CapPluginDegradation{
					Group: m.Degradation.Group, Name: m.Degradation.Name,
					Loss: m.Degradation.Loss, Order: m.Degradation.Order,
				}
			}
			detail.Readme = readPluginReadme(m.Dir)
		}
		out.PluginDetails = append(out.PluginDetails, detail)
	}
	for _, f := range app.Inspect().Fibers {
		if f.Plugin == "" || seen[f.Plugin] {
			continue
		}
		appendPlugin(f.Plugin)
	}
	// 懒激活待挂载插件:按清单顺序补进明细,顺序与装配计划一致性由
	// manifests 的传入顺序决定(宿主传的是计划同源的清单集合)。
	for _, m := range manifests {
		if m == nil || m.Disabled || m.Activation != "on-demand" || seen[m.ID] {
			continue
		}
		appendPlugin(m.ID)
	}
	return out
}

// groupPluginTools 按 source 归还每个插件的工具名；registry.List 已按名字排序。
// source 为空或不属于任何已装配插件时不归属，避免凭空把工具挂在别的插件上。
func groupPluginTools(details []seamcontrol.CapTool) map[string][]string {
	out := map[string][]string{}
	for _, t := range details {
		if t.Source == "" {
			continue
		}
		out[t.Source] = append(out[t.Source], t.Name)
	}
	return out
}

// readPluginReadme 读取可选的 README.md。文件缺失、读失败或超过上限都不让
// hello 失败：详情页可以少一段说明，但不能因此丢整个能力清单。
func readPluginReadme(dir string) string {
	if strings.TrimSpace(dir) == "" {
		return ""
	}
	f, err := os.Open(filepath.Join(dir, "README.md"))
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, pluginReadmeLimit))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}
