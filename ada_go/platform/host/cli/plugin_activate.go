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
	"strings"

	"github.com/issueye/ada_go_v2/platform/assemble"
	"github.com/issueye/ada_go_v2/platform/plugin"
)

// consentStoreFor 推导 consent 记录位置并建存储。推导失败
// (如显式路径非绝对)返回 error;推导不出位置时 path 为空,
// 权限扩大 fail-closed,无权限面插件不受影响。
func consentStoreFor(getenv func(string) string) (*assemble.ConsentStore, error) {
	var dirs []plugin.ScopedDir
	if getenv != nil {
		parsed, err := plugin.ParseScopedDirs(getenv("ADA_RPC_PLUGIN_DIRS"))
		if err != nil {
			return nil, fmt.Errorf("ADA_RPC_PLUGIN_DIRS: %w", err)
		}
		dirs = parsed
	}
	path, err := assemble.ConsentPathFor(getenv, dirs)
	if err != nil {
		return nil, err
	}
	return assemble.NewConsentStore(path), nil
}

// applyConsentStartupGate 启动装配前的 consent 门禁(批 G2):
// pending/rejected/已同意后扩大了权限面的外部插件禁用,重启
// 不能绕过拒绝。记录损坏时 fail-closed:禁用全部外部插件
// (内置照常,机器人不砖),并明示修复办法。
func applyConsentStartupGate(manifests []*plugin.Manifest, getenv func(string) string, errOut io.Writer) *assemble.ConsentStore {
	store, err := consentStoreFor(getenv)
	if err != nil {
		fmt.Fprintln(errOut, "consent 记录位置无效:", err)
		return assemble.NewConsentStore("")
	}
	if _, err := store.ApplyStartupGate(manifests, func(format string, args ...any) {
		fmt.Fprintf(errOut, format+"\n", args...)
	}); err != nil {
		fmt.Fprintln(errOut, "consent 记录不可用,外部插件全部禁用(fail-closed):", err)
		for _, m := range manifests {
			if m == nil || m.Dir == "" {
				continue
			}
			if scope, ok := plugin.SourceScope(m); ok && scope != plugin.ScopeBuiltin {
				m.Disabled = true
			}
		}
	}
	return store
}

// userDisabledSet 解析用户停用集(与 envOverrides 同一 env)。
func userDisabledSet(getenv func(string) string) map[string]bool {
	out := map[string]bool{}
	if getenv == nil {
		return out
	}
	for _, id := range strings.Split(getenv("ADA_RPC_DISABLE_PLUGINS"), ",") {
		if id = strings.TrimSpace(id); id != "" {
			out[id] = true
		}
	}
	return out
}

// buildActivator 构造动态激活器。没有扫描层注入时仍构造:
// 激活请求会明示「不在扫描层内」并列出层,而不是工具不存在。
func buildActivator(mounted *mountedAssembly, manifests []*plugin.Manifest, getenv func(string) string, errOut io.Writer, store *assemble.ConsentStore) (*assemble.Activator, error) {
	var dirs []plugin.ScopedDir
	if getenv != nil {
		parsed, err := plugin.ParseScopedDirs(getenv("ADA_RPC_PLUGIN_DIRS"))
		if err != nil {
			return nil, fmt.Errorf("ADA_RPC_PLUGIN_DIRS: %w", err)
		}
		dirs = parsed
	}
	return assemble.NewActivator(mounted.app, mounted.lookup, assemble.ActivatorOptions{
		Dirs:         dirs,
		Manifests:    manifests,
		Deferred:     mounted.deferred,
		Consent:      store,
		UserDisabled: userDisabledSet(getenv),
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
