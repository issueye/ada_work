package plugins

// ada_tsx 装载路由(批3 源码装载 + 批4 删旧层):真 TSX 源码插件
// 不先打包也能装载——scaffold 生成的新插件激活即出现,内置插件随仓
// 源码装载;分发打包(ada pack)产 format 3 产物,摘要绑定签名。两条
// 形态安全面与 consent 口径一致(uiRuntime=ada_tsx/api2、capabilities
// 逐调用复核、限额按信任),产物摘要只绑定签名分发,不决定能不能跑。
//
// 路由口径(loadManifest/loadBuiltinDir/rescan 共用),legacy 一律
// 明示拒绝不留过渡路径:
//   - 旧清单(无 kind/顶层 slots)或内嵌 sha256/signature → 拒绝,
//     需改新清单并重新打包签名;
//   - ui 目录有 ui.manifest.json:format 3 → 产物装载(校验摘要),
//     其它 format → 拒绝,需用 ada pack 重新打包并重新签名;
//   - 否则组件源码含旧 ada_t 模板标记 → 拒绝,需按 ada_tsx 作者面
//     重写(见技能 plugin-authoring 的 tsx 参考)并重新打包签名;
//   - 否则真 TSX 源码 → 源码装载(内存 BuildBundle,组件表全部入口)。

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/issueye/ada_plugin"
	"github.com/issueye/ada_t/plugin"
	tsx "github.com/issueye/ada_tsx"
)

// tsxRoute 是插件的 ada_tsx 装载形态。
type tsxRoute int

const (
	tsxRouteNone     tsxRoute = iota // 无界面段(不装载)
	tsxRouteArtifact                 // format 3 产物
	tsxRouteSource                   // 真 TSX 源码
)

// legacyUIMarkers 是旧 ada_t 模板语法标记(与 ada check 的作者面
// 扫描同集,见 ada_go/platform/check):出现任一即明示拒绝,不把旧
// 语法喂给 ada_tsx 编译器报一堆看不懂的错,也不再走旧运行时。
var legacyUIMarkers = []string{
	"ada:surface", "export const template", "a-bind:", "a-if=",
	"a-for=", "a-model", "a-on:", "ctx.api", "ctx.toast",
	"ctx.theme", "ctx.on(",
}

// routeTSX 判定插件的装载形态;legacy 形态返回明示拒绝错误。
func routeTSX(dir string, m *plugin.Manifest) (tsxRoute, error) {
	if m == nil || m.UI == nil {
		return tsxRouteNone, nil
	}
	if m.Legacy || m.SHA256 != "" || m.Signature != "" {
		return tsxRouteNone, fmt.Errorf("插件 %s 是旧清单形态(无 kind/顶层 slots/内嵌 sha256·signature),已失效:请改成 kind+ui 段新清单,组件按 ada_tsx 作者面重写后用 ada pack 重新打包并重新签名", m.ID)
	}
	uiDir := filepath.Join(dir, m.UIDir())
	if format, err := ada_plugin.ProbeArtifactFormat(uiDir); err != nil {
		return tsxRouteNone, fmt.Errorf("插件 %s 的 UI 产物清单无效: %w", m.ID, err)
	} else if format != 0 {
		if format != ada_plugin.ArtifactFormat {
			return tsxRouteNone, fmt.Errorf("插件 %s 的 UI 产物 format %d 已失效(当前 %d):请用 ada pack 重新打包并重新签名,旧签名不再有效", m.ID, format, ada_plugin.ArtifactFormat)
		}
		return tsxRouteArtifact, nil
	}
	if marker := legacyUIMarker(uiDir); marker != "" {
		return tsxRouteNone, fmt.Errorf("插件 %s 的 UI 源码用了旧 ada_t 模板语法 %q,已失效:请按 ada_tsx 作者面重写(见技能 plugin-authoring 的 tsx 参考),再用 ada pack 重新打包并重新签名", m.ID, marker)
	}
	if _, err := tsxComponentModules(uiDir, m); err != nil {
		return tsxRouteNone, fmt.Errorf("插件 %s: %w", m.ID, err)
	}
	return tsxRouteSource, nil
}

// legacyUIMarker 扫描 ui 目录源码,返回命中的第一个旧模板语法标记。
func legacyUIMarker(uiDir string) string {
	legacy := ""
	_ = filepath.WalkDir(uiDir, func(path string, d os.DirEntry, err error) error {
		if err != nil || legacy != "" {
			return nil
		}
		if d.IsDir() {
			if d.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		switch strings.ToLower(filepath.Ext(d.Name())) {
		case ".ts", ".tsx", ".js", ".jsx":
		default:
			return nil
		}
		data, rerr := os.ReadFile(path)
		if rerr != nil {
			return nil
		}
		src := string(data)
		for _, marker := range legacyUIMarkers {
			if strings.Contains(src, marker) {
				legacy = marker
				return nil
			}
		}
		return nil
	})
	return legacy
}

// tsxComponentModules 按清单组件表在 uiDir 里定位每个组件的入口
// 模块(与 ada pack 同口径:组件名 X 对应递归唯一的 X.tsx)。
func tsxComponentModules(uiDir string, m *plugin.Manifest) (map[string]string, error) {
	names := map[string]bool{}
	if m.UI.Entry != "" {
		names[m.UI.Entry] = true
	}
	for _, c := range m.UI.Components {
		names[c] = true
	}
	for _, s := range m.UI.Slots {
		if s.Component != "" {
			names[s.Component] = true
		}
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("ui 段没有 entry/components")
	}
	found := map[string][]string{}
	err := filepath.WalkDir(uiDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if d.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		base := d.Name()
		ext := filepath.Ext(base)
		if ext != ".tsx" && ext != ".jsx" {
			return nil
		}
		name := strings.TrimSuffix(base, ext)
		if !names[name] {
			return nil
		}
		rel, rerr := filepath.Rel(uiDir, path)
		if rerr != nil {
			return rerr
		}
		found[name] = append(found[name], filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	var missing []string
	for name := range names {
		mods := found[name]
		switch {
		case len(mods) == 0:
			missing = append(missing, name)
		case len(mods) > 1:
			sort.Strings(mods)
			return nil, fmt.Errorf("组件 %s 在 ui 目录有多份源码(%s)", name, strings.Join(mods, ", "))
		default:
			out[name] = mods[0]
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return nil, fmt.Errorf("组件 %s 的源码不存在(期望 %s 下有 %s.tsx)",
			strings.Join(missing, "/"), uiDir, strings.Join(missing, ".tsx / "))
	}
	return out, nil
}

// resolveTSXBundle 按路由产出 bundle 与组件→入口模块表:
// 产物路径校验 format 3 摘要/限额/ ui.digest;源码路径内存编译
// (ui.digest 是打包签名对象,源码装载不核对它)。
func (h *Host) resolveTSXBundle(dir string, m *plugin.Manifest, route tsxRoute) ([]byte, map[string]string, error) {
	uiDir := filepath.Join(dir, m.UIDir())
	trust, _ := h.trustOf(m)
	lim := ada_plugin.LimitsForTrust(trust)
	switch route {
	case tsxRouteArtifact:
		artifact, err := ada_plugin.Verify(uiDir)
		if err != nil {
			return nil, nil, fmt.Errorf("UI 产物无效: %w", err)
		}
		if m.UI.Digest != "" && m.UI.Digest != artifact.Digest {
			return nil, nil, fmt.Errorf("ui.digest 与产物不符(清单 %s,实际 %s)", m.UI.Digest, artifact.Digest)
		}
		if err := lim.CheckArtifact(artifact); err != nil {
			return nil, nil, err
		}
		if err := h.verifyArtifactTrust(dir, m, artifact); err != nil {
			return nil, nil, err
		}
		bundle, err := os.ReadFile(filepath.Join(uiDir, ada_plugin.BundleName))
		if err != nil {
			return nil, nil, fmt.Errorf("读取 bundle 失败: %w", err)
		}
		components := map[string]string{}
		for _, c := range artifact.Components {
			components[c.Name] = c.Module
		}
		return bundle, components, nil
	case tsxRouteSource:
		if h.trust.RequirePrebuilt && !IsBuiltinUI(m.ID) {
			if _, indexed := h.trust.Index[m.ID]; !indexed {
				return nil, nil, fmt.Errorf("插件 %s 只有源码、没有 format 3 预编译产物(信任策略要求预编译+签名):请用 ada pack 打包并签名", m.ID)
			}
		}
		components, err := tsxComponentModules(uiDir, m)
		if err != nil {
			return nil, nil, err
		}
		var entries []string
		for name, mod := range components {
			if name != m.UI.Entry {
				entries = append(entries, mod)
			}
		}
		sort.Strings(entries)
		bundle, err := tsx.BuildBundle(tsx.BuildOptions{
			Dir:            uiDir,
			Entry:          components[m.UI.Entry],
			Entries:        entries,
			VirtualExports: tsx.PluginVirtualExports(),
		})
		if err != nil {
			return nil, nil, fmt.Errorf("编译 UI 源码失败: %w", err)
		}
		if int64(len(bundle)) > lim.MaxArtifactBytes && lim.MaxArtifactBytes > 0 {
			return nil, nil, fmt.Errorf("UI bundle %d 字节超过信任等级 %s 限额 %d", len(bundle), trust, lim.MaxArtifactBytes)
		}
		return bundle, components, nil
	default:
		return nil, nil, fmt.Errorf("插件 %s 不是 ada_tsx 形态", m.ID)
	}
}
