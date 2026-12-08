// Package hostcaps 汇总 agent 对客户端可见的能力清单(工具名与已装插件 id)。
//
// 它是两个宿主入口(ACP 的 initialize、RPC 的 hello)共用的同一份计算:
// 能力清单只在进程生命周期内算一次,两边各算一份必然漂移,而 S3 的
// 双跑等价性正是拿它做比对。
package hostcaps

import (
	"context"

	"github.com/issueye/ada_go_v2/platform/kernel"
	seamtools "github.com/issueye/ada_go_v2/plugins/seam/tools"
)

// Caps 是能力清单。空列表表示「未枚举」,不是「不支持」。
type Caps struct {
	Tools   []string `json:"tools"`
	Plugins []string `json:"plugins"`
}

// Collect 只读服务(工具注册表)与装配快照(插件 fiber),不做业务判断:
// 工具是否可见由 tools 服务自己的 restrict 语义决定。技能是工作区数据,
// 由宿主自己扫描,不出现在这里——agent 不拥有技能。
func Collect(ctx context.Context, app *kernel.App) Caps {
	out := Caps{Tools: make([]string, 0, 16), Plugins: make([]string, 0, 32)}
	if app == nil {
		return out
	}
	if raw, ok := app.Root().TryService("tools"); ok {
		if reg, ok := raw.(*seamtools.Registry); ok {
			if list, err := reg.List(ctx); err == nil {
				for _, t := range list {
					out.Tools = append(out.Tools, t.Name)
				}
			}
		}
	}
	for _, f := range app.Inspect().Fibers {
		if f.Plugin != "" {
			out.Plugins = append(out.Plugins, f.Plugin)
		}
	}
	return out
}
