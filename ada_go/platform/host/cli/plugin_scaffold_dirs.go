package cli

// plugin_scaffold 的落点注入:把宿主给的四层插件目录交给 plugin-helper。
//
// 为什么需要它:等级落点(全局/编排/项目/机器人)的真实路径只有宿主
// 知道(ADA_RPC_PLUGIN_DIRS),工具在 agent 进程里拿不到;不注入时
// plugin_scaffold 只能猜路径或写进没人装配的目录。注入后工具按
// level 解析落点,缺席的层明示不可用。
//
// 同时把四层目录并入 fs-local 的读/写白名单:落点多在工作区外
// (家目录/配置目录),ada:fs 靠白名单放行;只放这四层目录本身,
// 不放它们的父目录(家目录根上还有记忆/任务等清单)。

import (
	"path/filepath"
	"strings"

	"github.com/issueye/ada_go_v2/platform/plugin"
)

// applyPluginScaffoldDirs 解析 ADA_RPC_PLUGIN_DIRS 并注入 plugin-helper
// 的 config.scaffoldDirs(等级词 → 目录),同时扩 fs-local 白名单。
// 必须在 applySkillScopes 之后调用:它会重写 readRoots/writeRoots,
// 这里在其结果上追加而不是覆盖。解析失败只告警不阻断启动——
// loadExtraPlugins 已经对同一变量报过错并阻断,这里走到说明格式合法。
func applyPluginScaffoldDirs(manifests []*plugin.Manifest, getenv func(string) string, warnf func(string, ...any)) {
	if getenv == nil {
		return
	}
	dirs, err := plugin.ParseScopedDirs(getenv("ADA_RPC_PLUGIN_DIRS"))
	if err != nil {
		if warnf != nil {
			warnf("解析插件目录失败,plugin_scaffold 落点不可用: %v", err)
		}
		return
	}
	if len(dirs) == 0 {
		return
	}
	scaffoldDirs := map[string]any{}
	roots := make([]string, 0, len(dirs))
	for _, d := range dirs {
		// 同等级多目录时先到者胜,与装配裁决同口径;落点只认第一份。
		if _, dup := scaffoldDirs[string(d.Scope)]; dup {
			continue
		}
		scaffoldDirs[string(d.Scope)] = filepath.ToSlash(d.Dir)
		roots = append(roots, d.Dir)
	}
	for _, m := range manifests {
		if m == nil {
			continue
		}
		switch m.ID {
		case "plugin-helper":
			setManifestConfig(m, "scaffoldDirs", scaffoldDirs)
		case "fs-local":
			for _, key := range []string{"readRoots", "writeRoots"} {
				setManifestConfig(m, key, appendRoots(m.Config[key], roots))
			}
		}
	}
}

// appendRoots 把 roots 并入已有白名单(可能是 []string 或 []any),
// 去重且保持原有顺序;空项丢弃。
func appendRoots(existing any, roots []string) []string {
	out := make([]string, 0, len(roots)+4)
	seen := map[string]bool{}
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] {
			return
		}
		seen[p] = true
		out = append(out, p)
	}
	switch v := existing.(type) {
	case []string:
		for _, p := range v {
			add(p)
		}
	case []any:
		for _, item := range v {
			if p, ok := item.(string); ok {
				add(p)
			}
		}
	}
	for _, p := range roots {
		add(p)
	}
	return out
}
