package cli

// 动态装配的宿主接线(批 G1+G2):把运行中装配、五级扫描层与
// consent 记录交给 assemble.Activator,供 plugin_activate 工具
// 经 ada:host.invoke 的 plugin.activate 在本进程执行。
//
// 为什么接线在这里:扫描层路径(ADA_RPC_PLUGIN_DIRS)与机器人
// 数据目录只有宿主知道,工具在 agent 进程里拿不到;与
// plugin_scaffold 落点注入同一口径。preset 不参与:机器人
// preset 是全机器人共享的发布数据,外部插件靠扫描层重新发现
// 持久化(见 assemble.Activator 文件头)。

import (
	"fmt"
	"io"

	"github.com/issueye/ada_go_v2/platform/assemble"
	"github.com/issueye/ada_go_v2/platform/plugin"
)

// buildActivator 构造动态激活器。没有扫描层注入时仍构造:
// 激活请求会明示「不在扫描层内」并列出层,而不是工具不存在。
func buildActivator(mounted *mountedAssembly, manifests []*plugin.Manifest, getenv func(string) string, errOut io.Writer) (*assemble.Activator, error) {
	var dirs []plugin.ScopedDir
	if getenv != nil {
		parsed, err := plugin.ParseScopedDirs(getenv("ADA_RPC_PLUGIN_DIRS"))
		if err != nil {
			return nil, fmt.Errorf("ADA_RPC_PLUGIN_DIRS: %w", err)
		}
		dirs = parsed
	}
	return assemble.NewActivator(mounted.app, mounted.lookup, assemble.ActivatorOptions{
		Dirs:      dirs,
		Manifests: manifests,
		Deferred:  mounted.deferred,
		Logf: func(format string, args ...any) {
			fmt.Fprintf(errOut, format+"\n", args...)
		},
	})
}

// manifestsFn 给 hello 现算用:动态激活后清单集合会变。
func manifestsFn(a *assemble.Activator) func() []*plugin.Manifest {
	if a == nil {
		return nil
	}
	return a.Manifests
}
