// Package plugin 是 M3 的清单层:plugin.json 的解析与校验。
//
// 它只做「读清单 + 校验」:装载、签名、capability 分别属于 assemble 与 M5。
// 清单是数据契约(AGENTS P4「组合即产品」):产品差异靠它表达,不靠代码分支。
//
// 清单字段与形状校验在独立 module github.com/issueye/ada_plugin 里(并集 struct,
// 与脚本运行时共用,ADR 0027);本包保留加载入口与只有 agent 侧才有的语义校验
// (caps/version/trust),因为这些词表属于 ada_go,不能下推到被它依赖的 module。
package plugin

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/issueye/ada_go_v2/platform/caps"
	"github.com/issueye/ada_go_v2/platform/version"
	"github.com/issueye/ada_plugin"
)

// 错误码:跨边界传递的错误必须带码,调用方才能区分「清单坏了」与「读不到文件」。
const (
	CodeIO       = "EPLUGINIO"
	CodeManifest = "EPLUGINMANIFEST"
)

// Error 是清单层的错误。
type Error struct {
	Code   string
	Plugin string // 已知插件 id 时填上,便于定位
	Msg    string
}

func (e *Error) Error() string {
	if e.Plugin != "" {
		return fmt.Sprintf("%s: %s: %s", e.Code, e.Plugin, e.Msg)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Msg)
}

// Inject 声明依赖。必需缺失 → 不装配(plan 报错);可选缺失 → 照常装配(plan 只告警)。
type Inject = ada_plugin.Inject

// Manifest 是 plugin.json 的并集模型(与 ada_t 共用一份定义,见 ADR 0027)。
// 未知字段一律报错:清单是契约,拼错的字段如果被静默忽略,作者会以为它生效了。
type Manifest = ada_plugin.PluginManifest

// HostMethodAllowed 报告 hostMethods 声明是否放行反向方法 method
// (口径见 ada_plugin.HostMethodAllowed,门禁与 dispatch 共用一份)。
func HostMethodAllowed(declared []string, method string) bool {
	return ada_plugin.HostMethodAllowed(declared, method)
}

// Skill 是插件自带技能的声明(名称/描述/路径)。
type Skill = ada_plugin.Skill

// Asset 是大文件资产声明(下载来源/哈希/大小/落点,见 ada_plugin/assets.go)。
type Asset = ada_plugin.Asset

// PluginPathPlaceholder 在技能路径里代表插件目录的绝对路径。
const PluginPathPlaceholder = ada_plugin.PluginPathPlaceholder

// 技能作用域的路径占位符:全局 / 机器人(家目录)/ 编排(leader 家目录)/ 项目目录。
// 宿主展开成绝对路径,技能这一层不再有虚拟根;契约见 ada_plugin.SkillPathPlaceholders。
const (
	GlobalPathPlaceholder    = ada_plugin.GlobalPathPlaceholder
	WorkspacePathPlaceholder = ada_plugin.WorkspacePathPlaceholder
	BotPathPlaceholder       = ada_plugin.BotPathPlaceholder
	LeaderPathPlaceholder    = ada_plugin.LeaderPathPlaceholder
)

// Parse 解析一份清单。dir 用于回填来源目录(可为空)。
func Parse(data []byte, dir string) (*Manifest, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var m Manifest
	if err := dec.Decode(&m); err != nil {
		return nil, &Error{Code: CodeManifest, Msg: fmt.Sprintf("解析失败: %v", err)}
	}
	m.Dir = dir
	if err := Validate(&m); err != nil {
		return nil, err
	}
	return &m, nil
}

// Validate 校验 agent 侧清单:先跑共用的形状规则,再跑只有 ada_go 才有的语义规则。
//
// 之所以是包级函数而不是方法:Manifest 是 ada_plugin 的别名,方法定义在那里;
// 这里只叠加依赖 ada_go 词表的部分,避免把 caps/version 复制进独立 module。
func Validate(m *Manifest) error {
	if m == nil {
		return &Error{Code: CodeManifest, Msg: "清单为 nil"}
	}
	fail := func(format string, args ...any) error {
		return &Error{Code: CodeManifest, Plugin: m.ID, Msg: fmt.Sprintf(format, args...)}
	}
	if err := m.ValidateAgent(); err != nil {
		return &Error{Code: CodeManifest, Plugin: m.ID, Msg: err.Error()}
	}

	// caps/version/trust 词表在 ada_go 里,形状校验(ValidateAgent)不覆盖它们。
	seen := map[string]bool{}
	for _, name := range m.Provide {
		if strings.TrimSpace(name) == "" {
			return fail("provide 里不能有空服务名")
		}
		if seen[name] {
			return fail("provide 重复声明了 %q", name)
		}
		seen[name] = true
	}

	req := map[string]bool{}
	for _, name := range m.Inject.Required {
		if strings.TrimSpace(name) == "" {
			return fail("inject.required 里不能有空服务名")
		}
		if req[name] {
			return fail("inject.required 重复声明了 %q", name)
		}
		req[name] = true
		if seen[name] {
			return fail("同时 provide 和 require %q:这是自依赖,装配期必然成环", name)
		}
	}
	if m.Trust != "" && !caps.ValidTrust(caps.Trust(m.Trust)) {
		return fail("trust 非法(只允许 builtin/official/verified/third-party),得到 %q", m.Trust)
	}
	// 服务版本:形状(键落在 provide/inject 名单内)已由 ada_plugin 校验,
	// 这里解析 semver 与约束语法——非法形式报错,不做「尽量理解」(同 engines 口径)。
	for name, v := range m.ProvideVersions {
		if _, err := version.Parse(v); err != nil {
			return fail("服务 %q 的 provideVersions 非法: %v", name, err)
		}
	}
	for name, constraint := range m.Inject.Versions {
		if _, err := version.ParseConstraint(constraint); err != nil {
			return fail("服务 %q 的 inject.versions 约束非法: %v", name, err)
		}
	}
	for name, constraint := range m.Engines {
		if name != "ada" {
			return fail("engines 目前只支持 ada,得到 %q", name)
		}
		if _, err := version.ParseConstraint(constraint); err != nil {
			return fail("engines.ada 约束非法: %v", err)
		}
	}
	for _, spec := range m.Caps {
		if _, err := caps.Parse(spec); err != nil {
			return fail("caps 非法: %v", err)
		}
	}
	// host 词表与 caps 同源登记(platform/caps):拼错/未知命名空间
	// 必须报错,不能静默当成「没声明这个能力」——作者会以为它生效了。
	for _, ns := range m.Host {
		if !caps.ValidHostNamespace(ns) {
			return fail("host 命名空间 %q 未知(合法值: %s,或 \"*\")", ns, strings.Join(caps.HostNamespaces(), "/"))
		}
	}
	opt := map[string]bool{}
	for _, name := range m.Inject.Optional {
		if strings.TrimSpace(name) == "" {
			return fail("inject.optional 里不能有空服务名")
		}
		if opt[name] {
			return fail("inject.optional 重复声明了 %q", name)
		}
		if req[name] {
			return fail("服务 %q 不能同时出现在 required 与 optional 里", name)
		}
		opt[name] = true
	}
	return nil
}

// ApplySourceTrust 把「磁盘来源」的信任降到 third-party。
//
// 只对非 Go 插件生效:Go 插件代码已编译进宿主,其 trust 由内置注册表/宿主编译决定;
// TS 插件的 trust 不能由 plugin.json 自述提升(否则可以自称 builtin 拿 exec)。
func ApplySourceTrust(m *Manifest) {
	if m == nil {
		return
	}
	if m.Kind != "go" {
		m.Trust = string(caps.TrustThirdParty)
	}
}

// Load 读取 dir/plugin.json。
func Load(dir string) (*Manifest, error) {
	path := filepath.Join(dir, "plugin.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, &Error{Code: CodeIO, Msg: fmt.Sprintf("读取 %s 失败: %v", path, err)}
	}
	return Parse(data, dir)
}

// LoadDir 扫描 root 下的插件目录(每个子目录一份 plugin.json),按 id 排序返回。
//
// 接受三种形态:
//   - root 自身有 plugin.json:当作单插件目录;
//   - root 的直接子目录各有 plugin.json:当作「插件目录集合」;
//   - root 的直接子目录都没有清单(是分类目录,如 plugins/seam、plugins/provider):
//     再下探一层,当作「分类目录集合」。
//
// 只下探一层:再深就不是插件目录而是目录树,容易把依赖或示例里的清单误装进来。
//
// 从磁盘加载的 TS 插件一律降为 third-party:清单里的 trust 是自述,
// 真正的 trust 只能由安装来源(签名/仓库/内置注册表)给出。
func LoadDir(root string) ([]*Manifest, error) {
	if _, err := os.Stat(filepath.Join(root, "plugin.json")); err == nil {
		m, err := Load(root)
		if err != nil {
			return nil, err
		}
		ApplySourceTrust(m)
		return []*Manifest{m}, nil
	}
	ms, err := loadChildren(root)
	if err != nil {
		return nil, err
	}
	if len(ms) > 0 {
		return ms, nil
	}

	// 分类目录:子目录自身不是插件目录,再下探一层。
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, &Error{Code: CodeIO, Msg: fmt.Sprintf("读取目录 %s 失败: %v", root, err)}
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		sub, err := loadChildren(filepath.Join(root, e.Name()))
		if err != nil {
			return nil, err
		}
		ms = append(ms, sub...)
	}
	if len(ms) == 0 {
		return nil, &Error{Code: CodeIO, Msg: fmt.Sprintf("目录 %s 下没有找到任何 plugin.json", root)}
	}
	sort.Slice(ms, func(i, j int) bool { return ms[i].ID < ms[j].ID })
	return ms, nil
}

// loadChildren 读取 root 的直接子目录里的插件清单(不递归)。
func loadChildren(root string) ([]*Manifest, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, &Error{Code: CodeIO, Msg: fmt.Sprintf("读取目录 %s 失败: %v", root, err)}
	}
	var out []*Manifest
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join(root, e.Name())
		if _, err := os.Stat(filepath.Join(dir, "plugin.json")); err != nil {
			continue // 不是插件目录,跳过
		}
		m, err := Load(dir)
		if err != nil {
			return nil, err
		}
		ApplySourceTrust(m)
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}
