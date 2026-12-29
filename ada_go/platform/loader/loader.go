// Package loader 是 L2 装载层:把清单变成可挂载的 contract.Plugin。
//
// 它只负责「按 kind 选路」:
//   - go 插件从宿主注册表取(Go 插件必须编译进宿主,CLI 无法动态加载 .so);
//   - ts 插件从 Artifact 反序列化,或从目录里的源码现场编译。
//
// 它不做依赖排序(assemble.Plan),也不做事务与回滚(assemble.UpLazy)。
package loader

import (
	"fmt"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/issueye/ada_go_v2/platform/bridge"
	"github.com/issueye/ada_go_v2/platform/hostmod"
	"github.com/issueye/ada_go_v2/platform/kernel/schema"
	"github.com/issueye/ada_go_v2/platform/plugin"
	"github.com/issueye/ada_go_v2/platform/version"
	"github.com/issueye/ada_jsrt/compile"
	"github.com/issueye/ada_plugin"
)

// Options 控制装载行为。
type Options struct {
	// Go 是 kind=go 的注册表:插件 id → 构造函数。
	// 找不到时返回明确错误——「静默跳过」会让产品少装插件却看不出来。
	Go map[string]func() contract.Plugin
	// Logf 接收 TS 插件 ctx.log 的输出。
	Logf func(format string, args ...any)
	// Compile 覆盖 TS 源码编译选项。
	Compile compile.Options
	// CPUBudget 是 TS 插件单次调用的 CPU 忙碌预算(宿主策略):
	// 零值取 bridge 默认 30s,负值表示不限。见 bridge.Options.CPUBudget。
	CPUBudget time.Duration
}

// sourceExts 是会被当作 TS 源码收集的扩展名。
var sourceExts = map[string]bool{
	".ts": true, ".tsx": true, ".js": true, ".jsx": true, ".mjs": true,
}

// Lookup 返回一个按清单选路的装配查找函数。
//
// 返回值在类型上与 assemble.Lookup 一致(未命名函数类型),可直接传入 assemble.UpLazy,
// 这样装配层不需要知道 compile/bridge 的存在。
func Lookup(opts Options) func(m *plugin.Manifest) (contract.Plugin, error) {
	return func(m *plugin.Manifest) (contract.Plugin, error) {
		switch m.Kind {
		case "go":
			mk, ok := opts.Go[m.ID]
			if !ok {
				return nil, fmt.Errorf("loader: go 插件 %q 没有注册实现(Go 插件必须编译进宿主)", m.ID)
			}
			if mk == nil {
				return nil, fmt.Errorf("loader: go 插件 %q 的构造函数为 nil", m.ID)
			}
			return mk(), nil
		case "ts":
			artifact, err := LoadArtifact(m, opts)
			if err != nil {
				return nil, err
			}
			cfgSchema, err := loadConfigSchema(m)
			if err != nil {
				return nil, err
			}
			pool := 0
			if m.Runtime != nil {
				pool = m.Runtime.Pool
			}
			// host/hostMethods 未声明即零命名空间/零反向方法,内置插件
			// 也不例外:声明覆盖由 catalog 门禁静态扫描守住,不设兼容名单。
			// TS 插件的机制依赖服务(hostmod.ServiceName,ada:* 宿主
			// 模块注册表):声明为可选 inject 只为装配排序——提供者
			// (清单 mechanismFor:["ts"])在场时先于 TS 插件 Apply;
			// 不在场时 bridge Apply 明确报错,而不是让插件 pending
			// 到超时才发现 preset 漏装。服务名只在 hostmod 定义一份。
			optional := append([]string{}, m.Inject.Optional...)
			if !slices.Contains(optional, hostmod.ServiceName) && !slices.Contains(m.Inject.Required, hostmod.ServiceName) {
				optional = append(optional, hostmod.ServiceName)
			}
			// host 命名空间的可用性依赖同名服务在场(ada:fs 需 fs 服务):
			// 声明为可选 inject 只为 epoch——服务后装配/重载时本插件
			// 跟着重载,模块表按新可用性重收集,而不是在服务缺席时
			// Apply 失败后永久卡在 failed。清单没写 inject 也成立;
			// 计划期顺序边由 assemble.Plan 按同一口径建立。
			for _, ns := range m.Host {
				if ns == "*" || slices.Contains(optional, ns) || slices.Contains(m.Inject.Required, ns) {
					continue
				}
				optional = append(optional, ns)
			}
			events := &bridge.EventAllow{}
			if m.Events != nil {
				events.Waterfall = append([]string(nil), m.Events.Waterfall...)
				events.Emit = append([]string(nil), m.Events.Emit...)
			}
			return bridge.New(bridge.Options{Name: m.ID, Artifact: artifact, Logf: opts.Logf, Events: events,
				Inject:       contract.Inject{Names: m.Inject.Required, Optional: optional, MinVersion: injectMinVersions(m), MaxVersion: injectMaxVersions(m)},
				ConfigSchema: cfgSchema, HostAllow: m.Host, HostMethods: m.HostMethods, Pool: pool, CPUBudget: opts.CPUBudget,
				ProvideVersions: provideMajors(m)})
		case "ui":
			return nil, fmt.Errorf("loader: 插件 %q 只有界面(kind=ui),没有 agent 实现;它只能装给桌面宿主", m.ID)
		default:
			return nil, fmt.Errorf("loader: 插件 %q 的 kind %q 未知", m.ID, m.Kind)
		}
	}
}

// loadConfigSchema 读取插件目录里可选的 config.schema.json。
//
// 文件名是约定(设计文档 plugin-kernel-design §12.4):schema 属于清单的一部分,
// 但内联进 plugin.json 会让清单又长又难校验;独立文件可同时给 TS 类型生成复用。
// 文件不存在 = 该插件不校验配置;存在但不可解析则必须让装配失败,不能静默忽略。
func loadConfigSchema(m *plugin.Manifest) (*schema.Schema, error) {
	path := filepath.Join(m.Dir, "config.schema.json")
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("loader: 读取插件 %q 的配置 schema 失败: %w", m.ID, err)
	}
	s, err := schema.Parse(data)
	if err != nil {
		return nil, fmt.Errorf("loader: 插件 %q 的 config.schema.json 无效: %w", m.ID, err)
	}
	return s, nil
}

// LoadArtifact 取得 TS 插件的编译产物:优先读 artifact 文件,否则现场编译源码。
func LoadArtifact(m *plugin.Manifest, opts Options) (*compile.Artifact, error) {
	if m.Artifact != "" {
		path := m.Artifact
		if !filepath.IsAbs(path) {
			path = filepath.Join(m.Dir, path)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("loader: 读取插件 %q 的 Artifact %s 失败: %w", m.ID, path, err)
		}
		artifact, err := compile.ParseArtifact(data)
		if err != nil {
			return nil, fmt.Errorf("loader: 插件 %q 的 Artifact 无效: %w", m.ID, err)
		}
		return artifact, nil
	}

	if m.Entry == "" {
		return nil, fmt.Errorf("loader: ts 插件 %q 既没有 artifact 也没有 entry", m.ID)
	}
	if m.Dir == "" {
		return nil, fmt.Errorf("loader: ts 插件 %q 缺少来源目录(清单是内联构造的?)", m.ID)
	}
	sources, err := CollectSources(m.Dir)
	if err != nil {
		return nil, err
	}
	artifact, err := compile.Build(m.ID, m.Entry, sources, opts.Compile)
	if err != nil {
		return nil, fmt.Errorf("loader: 编译插件 %q 失败: %w", m.ID, err)
	}
	return artifact, nil
}

// CollectSources 收集目录下的插件源码(相对路径用 `/` 分隔)。
//
// 跳过 node_modules、隐藏目录与 ui/ UI 产物目录:它们是依赖树或界面,
// 不是 agent 后端的源码;把 ui/ 算进 Artifact 会让同一份包的后端摘要随界面变化。
func CollectSources(dir string) (map[string]string, error) {
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if p != dir && (name == "node_modules" || strings.HasPrefix(name, ".") || name == "ui") {
				return filepath.SkipDir
			}
			if p != dir {
				if _, err := os.Stat(filepath.Join(p, ada_plugin.ArtifactName)); err == nil {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if !sourceExts[strings.ToLower(filepath.Ext(p))] {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(rel)] = string(data)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("loader: 扫描目录 %s 失败: %w", dir, err)
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("loader: 目录 %s 下没有任何 TS/JS 源码", dir)
	}
	return files, nil
}

// injectMinVersions 把清单 inject.versions 约束投影成内核的整数主版本地板。
//
// 精确 semver 判定在 assemble.Plan;内核这道粗筛防的是运行时实际注册
// 版本低于声明下限(必需依赖停 pending、可选依赖按缺失处理,与 plan 口径一致)。
// 排除类约束(!=)没有地板,不投影。清单已过 plugin.Validate,这里解析失败
// 只可能是代码构造的清单——跳过该条,plan 的 invalid-version 会先行点名。
func injectMinVersions(m *plugin.Manifest) map[string]int {
	var out map[string]int
	for name, raw := range m.Inject.Versions {
		c, err := version.ParseConstraint(raw)
		if err != nil {
			continue
		}
		if major, ok := c.FloorMajor(); ok && major > 1 {
			if out == nil {
				out = map[string]int{}
			}
			out[name] = major
		}
	}
	return out
}

// provideMajors 把清单 provideVersions 投影成主版本表,供 bridge 注册时 WithVersion。
func provideMajors(m *plugin.Manifest) map[string]int {
	if len(m.ProvideVersions) == 0 {
		return nil
	}
	out := make(map[string]int, len(m.ProvideVersions))
	for name, raw := range m.ProvideVersions {
		if v, err := version.Parse(raw); err == nil && v.Major > 0 {
			out[name] = v.Major
		}
	}
	return out
}

// injectMaxVersions 把清单约束的上界投影成内核 MaxVersion(不含上界),
// 使可选依赖的版本不兼容在运行时也按缺失处理,不把不兼容版本递给消费者。
func injectMaxVersions(m *plugin.Manifest) map[string]int {
	var out map[string]int
	for name, raw := range m.Inject.Versions {
		c, err := version.ParseConstraint(raw)
		if err != nil {
			continue
		}
		if major, ok := c.CeilMajor(); ok && major > 0 {
			if out == nil {
				out = map[string]int{}
			}
			out[name] = major
		}
	}
	return out
}
