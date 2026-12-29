// Package sdkgen 从 Go 侧契约与词表生成 @ada/sdk 的类型与参考文档。
//
// 为什么生成而不是手写:host 命名空间、caps 形态、信任等级、内核错误码、
// 服务版本声明字段都已有 Go 侧单一事实源(platform/caps 词表、
// kernel/contract、ada_plugin 清单形状)。手写 .d.ts 必然与它们分叉且
// 分叉时静默失效(拼错的命名空间在类型层看不出来)。生成物入仓,
// 门禁测试(sdkgen_test.go)重跑生成并逐字节比对,漂移即变红。
//
// 边界:本包只生成「词表与声明形状」这类可枚举契约;PluginContext 的
// 方法面、ada:* 模块签名仍是手写(index.d.ts / modules.d.ts),因为它们
// 对应 bridge 的 JS 包装,没有可枚举的 Go 词表。手写文件头有标注。
//
// 生成是确定性的:输入全部排序、无时间戳、无随机数,同源必同字节。
package sdkgen

import (
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"github.com/issueye/ada_go_v2/platform/caps"
	"github.com/issueye/ada_go_v2/platform/kernel/contract"
	"github.com/issueye/ada_go_v2/plugins/seam/control"
	"github.com/issueye/ada_go_v2/plugins/seam/tools"
	"github.com/issueye/ada_plugin"
)

//go:generate go run ../../cmd/ada-sdk-gen -out ../ts

// File 是一份生成物:Name 是 sdk/ts 目录内的文件名,Content 是完整字节。
type File struct {
	Name    string
	Content []byte
}

// kernelCodes 是 contract 错误码的全集。contract 是冻结面,不为生成器
// 新增枚举 API;这里逐个引用常量(值来自源),完整性由门禁测试解析
// contract/errors.go 核对——新增错误码而漏登记会在测试变红。
var kernelCodes = []contract.Code{
	contract.CodeInvalid,
	contract.CodeNotInjected,
	contract.CodeServiceMissing,
	contract.CodeServiceRegistered,
	contract.CodeNotProvider,
	contract.CodeEffectDisposed,
	contract.CodeFiberDisposed,
	contract.CodeFiberFailed,
	contract.CodePending,
	contract.CodeConfig,
	contract.CodeTimeout,
	contract.CodePanic,
	contract.CodeCycle,
}

// fiberStates 是 contract.State 的全集,字符串形态来自 State.String()。
var fiberStates = []contract.State{
	contract.Pending,
	contract.Loading,
	contract.Active,
	contract.Failed,
	contract.Unloading,
	contract.Disposed,
}

// sources 是生成输入的快照,全部已排序去重并校验过。
type sources struct {
	hostNamespaces []string
	capNamespaces  []string
	capForms       []string
	trustLevels    []string
	kernelCodes    []string
	fiberStates    []string
	// 宿主↔agent 共享词表(批 4,源 seam/control + seam/tools)。
	botEnvNames    []string
	execModes      []string
	reverseMethods []string
	toolTags       []string
	// capHosts: caps 命名空间 → 对应 host 命名空间(排序;空=无 host 入口)。
	capHosts map[string][]string
	// hostCaps: host 命名空间 → 对应 caps 命名空间(排序;空=纯 host 入口)。
	hostCaps map[string][]string
	// 清单/契约字段名(经反射核对源 struct,改名即生成失败而不是产出旧名)。
	manifestProvide         string
	manifestProvideVersions string
	manifestInject          string
	manifestCaps            string
	manifestHost            string
	manifestHostMethods     string
	manifestTrust           string
	manifestAssets          string
	assetName               string
	assetURL                string
	assetSHA256             string
	assetSize               string
	assetPath               string
	injectRequired          string
	injectOptional          string
	injectVersions          string
}

func loadSources() (*sources, error) {
	s := &sources{
		botEnvNames:    control.BotEnvNames(),
		execModes:      []string{control.ExecModeRobot, control.ExecModeAgent},
		reverseMethods: control.ReverseMethods(),
		toolTags:       []string{tools.TagWrite, tools.TagValidation, tools.TagPlan, tools.TagShell, tools.TagSubagent},
		hostNamespaces: sortedUnique(caps.HostNamespaces()),
		capNamespaces:  sortedUnique(caps.CapNamespaces()),
		capForms:       sortedUnique(caps.CapForms()),
		capHosts:       map[string][]string{},
		hostCaps:       map[string][]string{},
	}
	for _, level := range caps.TrustLevels() {
		s.trustLevels = append(s.trustLevels, string(level))
	}
	// 信任等级保持「由高到低」的语义顺序,不按字典序。
	s.trustLevels = unique(s.trustLevels)
	for _, code := range kernelCodes {
		s.kernelCodes = append(s.kernelCodes, string(code))
	}
	s.kernelCodes = sortedUnique(s.kernelCodes)
	if len(s.kernelCodes) != len(kernelCodes) {
		return nil, fmt.Errorf("sdkgen: kernel 错误码登记有重复")
	}
	for _, state := range fiberStates {
		s.fiberStates = append(s.fiberStates, state.String())
	}
	if len(unique(s.fiberStates)) != len(fiberStates) {
		return nil, fmt.Errorf("sdkgen: fiber 状态字符串有重复或未知值: %v", s.fiberStates)
	}

	// caps↔host 映射按形态逐个问词表再取并集。
	for _, ns := range s.capNamespaces {
		s.capHosts[ns] = nil
	}
	for _, form := range s.capForms {
		probe := probeCap(form)
		c, err := caps.Parse(probe)
		if err != nil {
			return nil, fmt.Errorf("sdkgen: cap 形态 %q 无法解析: %w", form, err)
		}
		hosts, ok := caps.HostNamespacesForCap(c)
		if !ok {
			return nil, fmt.Errorf("sdkgen: cap 形态 %q 的命名空间不在词表内", form)
		}
		ns := c.Namespace()
		s.capHosts[ns] = sortedUnique(append(s.capHosts[ns], hosts...))
	}
	for _, ns := range s.capNamespaces {
		if _, ok := s.capHosts[ns]; !ok {
			return nil, fmt.Errorf("sdkgen: caps 命名空间 %q 没有形态登记", ns)
		}
		for _, h := range s.capHosts[ns] {
			if !caps.ValidHostNamespace(h) || h == "*" {
				return nil, fmt.Errorf("sdkgen: caps %q 映射到词表外 host 命名空间 %q", ns, h)
			}
		}
	}
	for _, h := range s.hostNamespaces {
		mapped, ok := caps.CapsForHostNamespace(h)
		if !ok {
			return nil, fmt.Errorf("sdkgen: host 命名空间 %q 不在词表内", h)
		}
		s.hostCaps[h] = sortedUnique(mapped)
	}

	// 清单字段名从 ada_plugin 的 JSON 标签反射取得:源改名时生成跟随,
	// 字段被删时生成直接失败,不产出与清单对不上的类型。
	manifest := reflect.TypeOf(ada_plugin.PluginManifest{})
	inject := reflect.TypeOf(ada_plugin.Inject{})
	asset := reflect.TypeOf(ada_plugin.Asset{})
	fields := []struct {
		dst  *string
		typ  reflect.Type
		name string
	}{
		{&s.manifestProvide, manifest, "Provide"},
		{&s.manifestProvideVersions, manifest, "ProvideVersions"},
		{&s.manifestInject, manifest, "Inject"},
		{&s.manifestCaps, manifest, "Caps"},
		{&s.manifestHost, manifest, "Host"},
		{&s.manifestHostMethods, manifest, "HostMethods"},
		{&s.manifestTrust, manifest, "Trust"},
		{&s.manifestAssets, manifest, "Assets"},
		{&s.assetName, asset, "Name"},
		{&s.assetURL, asset, "URL"},
		{&s.assetSHA256, asset, "SHA256"},
		{&s.assetSize, asset, "Size"},
		{&s.assetPath, asset, "Path"},
		{&s.injectRequired, inject, "Required"},
		{&s.injectOptional, inject, "Optional"},
		{&s.injectVersions, inject, "Versions"},
	}
	for _, f := range fields {
		tag, err := jsonFieldName(f.typ, f.name)
		if err != nil {
			return nil, err
		}
		*f.dst = tag
	}

	// contract 值类型的字段存在性核对(生成的 KernelInject/ServiceSpec
	// 字段与之对应;字段改名/删除时生成失败,逼人同步生成器)。
	for _, check := range []struct {
		typ   reflect.Type
		names []string
	}{
		{reflect.TypeOf(contract.Inject{}), []string{"Names", "Optional", "MinVersion", "MaxVersion"}},
		{reflect.TypeOf(contract.ServiceSpec{}), []string{"Name", "Version", "Kind"}},
	} {
		for _, name := range check.names {
			if _, ok := check.typ.FieldByName(name); !ok {
				return nil, fmt.Errorf("sdkgen: %s 缺少字段 %s,生成器与 contract 已分叉", check.typ, name)
			}
		}
	}
	return s, nil
}

// Generate 产出全部生成物(按文件名排序)。纯函数:不读文件、不看时钟。
func Generate() ([]File, error) {
	s, err := loadSources()
	if err != nil {
		return nil, err
	}
	files := []File{
		{Name: "generated.d.ts", Content: []byte(s.renderTypes())},
		{Name: "reference.generated.md", Content: []byte(s.renderReference())},
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Name < files[j].Name })
	return files, nil
}

const generatedHeaderTS = `// Code generated by ada-sdk-gen. DO NOT EDIT.
//
// 本文件由 Go 侧契约与词表生成,勿手改:改源后重跑生成并提交生成物。
//   源: ada_go/platform/caps(词表) + ada_go/platform/kernel/contract
//       + ada_plugin(清单形状)
//   生成: 在 ada_go 目录执行 go generate ./sdk/sdkgen/
//         (或 go run ./cmd/ada-sdk-gen -out sdk/ts)
//   门禁: sdk/sdkgen 的测试重跑生成并逐字节比对,漂移变红。
// 手写部分在同目录 index.d.ts / modules.d.ts / shims.d.ts(文件头有标注)。
`

func (s *sources) renderTypes() string {
	var b strings.Builder
	b.WriteString(generatedHeaderTS)
	b.WriteString(`
/**
 * 内核契约大版本(contract.APIVersion)。破坏性变更升版并保留旧版适配;
 * 它与插件 version、服务版本、engines.ada 互不相关、独立演进。
 */
`)
	fmt.Fprintf(&b, "export type ContractAPIVersion = %d\n", contract.APIVersion)
	fmt.Fprintf(&b, `
/**
 * 单个监听器的执行上限(毫秒,contract.MaxListenerTimeout = %d)。
 * 超时只能「停止等待」,不能杀死宿主 goroutine;声明更大值会被截断到上限。
 */
export type ListenerTimeoutMs = number

/** 插件实例的生命周期状态(contract.State 的字符串形态)。 */
export type FiberState = %s

/**
 * 内核层错误码(contract.Code)。跨边界的错误必须带码,码值只许新增、
 * 不许改名或复用。seam 层错误码见手写的 AdaErrorCode。
 */
export type KernelErrorCode = %s

/**
 * host 白名单的全部合法命名空间(platform/caps 词表)。
 * 清单 host 字段只能写这里的名字(或通配 "*");未知命名空间在清单
 * 校验期报错。未声明 host = 零命名空间,不是全部开放。
 */
export type HostNamespace = %s

/** 清单 host 字段的一项:具体命名空间,或通配 "*" 表示全部开放。 */
export type HostGrant = HostNamespace | "*"

/** caps 的全部合法命名空间(platform/caps 词表)。 */
export type CapNamespace = %s

/**
 * caps 能力名(platform/caps 形态词表)。末尾自由段是模板段:
 * config.<name> / secrets.<name> / ui.<name>。
 * 类型只保证形态合法;是否被授予由 caps 授权表在调用点判定。
 */
export type Cap = %s

/**
 * caps 命名空间 → 对应的 host 命名空间。never 表示该 caps 没有 host
 * 对应入口(config 由 kernel 注入、ui 对应 ui.capabilities)。
 */
export interface CapHostNamespaces {
%s}

/** 信任等级(由高到低);能力必须满足最低信任要求。 */
export type TrustLevel = %s
`,
		contract.MaxListenerTimeout.Milliseconds(),
		union(s.fiberStates),
		union(s.kernelCodes),
		union(s.hostNamespaces),
		union(s.capNamespaces),
		capUnion(s.capForms),
		s.capHostFields(),
		union(s.trustLevels),
	)
	fmt.Fprintf(&b, `
/**
 * 服务版本:所提供服务契约的 semver(如 "2.1.0")。与插件自身的
 * version(发布版本)、contract.APIVersion 都无关。未声明时按
 * DefaultServiceVersion 计。
 */
export type ServiceVersion = string

/** 未声明 provideVersions 时服务的默认版本。 */
export type DefaultServiceVersion = %s

/**
 * 服务版本约束(如 ">=2.0.0",语法见 ada_go/platform/version)。
 * 必需依赖不兼容 → 装配计划阻断;可选依赖不兼容 → 告警并按缺失处理。
 */
export type VersionConstraint = string

/** 清单 %s:服务名 → 所提供服务的版本。键必须是 %s 里已声明的服务。 */
export type ProvideVersions = Record<string, ServiceVersion>

/** 清单 %s.%s:服务名 → 版本约束。键必须是已声明的必需/可选依赖。 */
export type InjectVersions = Record<string, VersionConstraint>

/** 清单 %s 段:依赖声明。必需缺失不装配,可选缺失只告警。 */
export interface InjectDeclaration {
  %s?: string[]
  %s?: string[]
  %s?: InjectVersions
}

/**
 * 清单的服务版本声明部分(其余清单字段不在 SDK 生成范围内)。
 * TS 插件 ctx.provide 按 %s 的主版本注册服务。
 */
export interface ServiceVersionDeclaration {
  %s?: string[]
  %s?: ProvideVersions
  %s?: InjectDeclaration
}

/**
 * 清单 %s 的一项:大文件资产声明。本体不进插件包,安装后按声明从
 * https 下载到插件目录内 %s;声明进组合摘要与安装同意(名称/大小/
 * 来源域名逐项展示),改声明即验签失败。%s 为 64 位小写 hex,
 * %s 为字节数(1..2GiB),%s 为插件目录内相对路径。
 */
export interface PluginAsset {
  %s: string
  %s: string
  %s: string
  %s: number
  %s: string
}

/**
 * 清单的权限声明部分:%s 约束 seam 调用链,%s 约束 TS 脚本能调到的
 * 宿主命名空间,两套词表管同一批资源的两个入口,对应关系见
 * CapHostNamespaces。%s 是 ada:host.invoke 可调的宿主反向方法
 * 白名单(精确名如 "bot.send",或尾部通配如 "memory.*";未声明 =
 * 零反向方法,内置插件也不例外)。%s 取值见 TrustLevel。
 * %s 是大文件资产声明(见 PluginAsset),非空同样触发安装同意。
 */
export interface ManifestPermissionDeclaration {
  %s?: Cap[]
  %s?: HostGrant[]
  %s?: string[]
  %s?: TrustLevel
  %s?: PluginAsset[]
}

/**
 * 内核层依赖声明(contract.Inject)的 TS 形态:清单 %s.%s 的约束在
 * 装配期投影为整数主版本的下/上界(minVersion 含、maxVersion 不含,
 * 缺省 = 无界)。精确 semver 判定只在装配计划,内核只做粗粒度门控。
 */
export interface KernelInject {
  names?: string[]
  optional?: string[]
  minVersion?: Record<string, number>
  maxVersion?: Record<string, number>
}

/**
 * 服务契约描述(contract.ServiceSpec):名字、整数主版本、形态。
 * kind 目前是自由字符串("value"/"object" 等),内核不解释。
 */
export interface ServiceSpec {
  name: string
  version: number
  kind?: string
}
`,
		strconv.Quote(ada_plugin.DefaultServiceVersion),
		s.manifestProvideVersions, s.manifestProvide,
		s.manifestInject, s.injectVersions,
		s.manifestInject,
		s.injectRequired, s.injectOptional, s.injectVersions,
		s.manifestProvideVersions,
		s.manifestProvide, s.manifestProvideVersions, s.manifestInject,
		s.manifestAssets, s.assetPath, s.assetSHA256, s.assetSize, s.assetPath,
		s.assetName, s.assetURL, s.assetSHA256, s.assetSize, s.assetPath,
		s.manifestCaps, s.manifestHost, s.manifestHostMethods, s.manifestTrust, s.manifestAssets,
		s.manifestCaps, s.manifestHost, s.manifestHostMethods, s.manifestTrust, s.manifestAssets,
		s.manifestInject, s.injectVersions,
	)
	fmt.Fprintf(&b, `
/**
 * 机器人身份环境变量(seam/control 词表,批 4):宿主按机器人注入,
 * bridge 白名单只放行这一组给 TS 插件读(process.env),密钥与
 * 路径不可见。写错名字读到 undefined,类型层先拦。
 */
export type BotEnvName = %s

/**
 * 对话模式(seam/control 词表,批 4):robot 机器人/agent AGENT,
 * 创建时定性固定。ada:session.current() 的 execMode 取值即此;
 * 旧值 detail/quiet 只在宿主迁移里出现,不进类型。
 */
export type ExecMode = %s

/**
 * 宿主反向方法(seam/control 词表,批 4):ada:host.invoke 的方法名
 * 全集(静态部分;host.pty.*/host.computer.* 动态族不在内)。
 * 清单 hostMethods 声明与 invoke 字面量都应落在这组名字里,
 * 内置插件的 invoke 字面量由 sdkgen 门禁扫描核对。
 */
export type HostReverseMethod = %s

/**
 * 工具语义 tag(seam/tools,批 4+下沉批B):ctx.tool 的 tags
 * 声明取值。write=会落盘改动,validation=跑验证(宿主汇报判定
 * 改动/验证段,未声明不猜);plan/shell/subagent=身份 tag
 * (agent 层记账认 tag 不认硬编码名)。
 */
export type ToolTag = %s
`, union(s.botEnvNames), union(s.execModes), union(s.reverseMethods), union(s.toolTags))
	return b.String()
}

func (s *sources) capHostFields() string {
	var b strings.Builder
	for _, ns := range s.capNamespaces {
		hosts := s.capHosts[ns]
		value := "never"
		if len(hosts) > 0 {
			value = union(hosts)
		}
		fmt.Fprintf(&b, "  %s: %s\n", ns, value)
	}
	return b.String()
}

const generatedHeaderMD = `<!-- Code generated by ada-sdk-gen. DO NOT EDIT. -->

# @ada/sdk 生成参考

本文件由 Go 侧契约与词表生成,勿手改:改源后在 ada_go 目录执行
` + "`go generate ./sdk/sdkgen/`" + ` 并提交生成物。源:
` + "`platform/caps`" + `(词表)、` + "`platform/kernel/contract`" + `、` + "`ada_plugin`" + `(清单形状)。
类型定义在同目录 ` + "`generated.d.ts`" + `;手写部分见 ` + "`index.d.ts`" + ` / ` + "`modules.d.ts`" + `。
`

func (s *sources) renderReference() string {
	var b strings.Builder
	b.WriteString(generatedHeaderMD)
	fmt.Fprintf(&b, `
## 契约版本

- contract.APIVersion = %d(破坏性变更升版;与插件 version、服务版本、engines.ada 独立演进)
- 单个监听器执行上限 = %d ms(声明更大值会被截断)
- 未声明 provideVersions 时服务默认版本 = %s

## host 命名空间(清单 host 白名单)

未声明 host = 零命名空间;"*" 表示全部开放。未知命名空间在清单校验期报错。

| 命名空间 | 对应 caps |
|---|---|
`, contract.APIVersion, contract.MaxListenerTimeout.Milliseconds(), ada_plugin.DefaultServiceVersion)
	for _, h := range s.hostNamespaces {
		fmt.Fprintf(&b, "| `%s` | %s |\n", h, codeList(s.hostCaps[h], "—(纯 host 入口)"))
	}
	b.WriteString(`
## caps 能力形态(清单 caps)

末尾 ` + "`.*`" + ` 是自由段(config.` + "`<name>`" + `、secrets.` + "`<name>`" + `、ui.` + "`<name>`" + `)。
最低信任是持有该能力所需的信任等级下限。

| 形态 | 对应 host | 最低信任 |
|---|---|---|
`)
	for _, form := range s.capForms {
		probe := probeCap(form)
		hosts, _ := caps.HostNamespacesForCap(caps.Cap(probe))
		fmt.Fprintf(&b, "| `%s` | %s | %s |\n",
			form, codeList(sortedUnique(hosts), "—"), caps.Requirement(caps.Cap(probe)))
	}
	fmt.Fprintf(&b, `
## 信任等级(由高到低)

%s

## 内核错误码(contract.Code)

%s

## 插件实例状态(contract.State)

%s

## 服务版本声明(清单字段)

- `+"`%s`"+`:服务名 → semver,键必须是 `+"`%s`"+` 里已声明的服务;未声明按 %s 计。
- `+"`%s.%s`"+`:服务名 → 版本约束(如 `+`">=2.0.0"`+`),键必须是已声明的必需/可选依赖。
- 必需依赖不兼容 → 装配计划阻断,不半启动;可选依赖不兼容 → 告警并按缺失处理。
- 精确 semver 判定在装配计划;内核运行时只做整数主版本下/上界门控
  (contract.Inject 的 MinVersion 含、MaxVersion 不含)。

## 大文件资产声明(清单 `+"`%s`"+`)

- 每项:`+"`%s`"+`(唯一名)、`+"`%s`"+`(仅 https)、`+"`%s`"+`(64 位小写 hex)、
  `+"`%s`"+`(字节数,1..2GiB)、`+"`%s`"+`(插件目录内相对路径)。
- 本体不进插件包,安装后按声明下载;声明进组合摘要与安装同意
  (名称/大小/来源域名逐项展示),改声明即验签失败。
`,
		codeList(s.trustLevels, "—"),
		codeList(s.kernelCodes, "—"),
		codeList(s.fiberStates, "—"),
		s.manifestProvideVersions, s.manifestProvide, ada_plugin.DefaultServiceVersion,
		s.manifestInject, s.injectVersions,
		s.manifestAssets, s.assetName, s.assetURL, s.assetSHA256, s.assetSize, s.assetPath,
	)
	return b.String()
}

// probeCap 把形态的自由段代入示例名,得到可被 caps.Parse 接受的能力名。
func probeCap(form string) string {
	if strings.HasSuffix(form, ".*") {
		return strings.TrimSuffix(form, "*") + "example"
	}
	return form
}

// capUnion 把 cap 形态渲染成 TS 联合类型:自由段形态用模板字面量类型。
func capUnion(forms []string) string {
	parts := make([]string, 0, len(forms))
	for _, form := range forms {
		if strings.HasSuffix(form, ".*") {
			parts = append(parts, "`"+strings.TrimSuffix(form, "*")+"${string}`")
		} else {
			parts = append(parts, strconv.Quote(form))
		}
	}
	return strings.Join(parts, " | ")
}

func union(values []string) string {
	parts := make([]string, 0, len(values))
	for _, v := range values {
		parts = append(parts, strconv.Quote(v))
	}
	return strings.Join(parts, " | ")
}

func codeList(values []string, empty string) string {
	if len(values) == 0 {
		return empty
	}
	parts := make([]string, 0, len(values))
	for _, v := range values {
		parts = append(parts, "`"+v+"`")
	}
	return strings.Join(parts, "、")
}

func jsonFieldName(typ reflect.Type, field string) (string, error) {
	f, ok := typ.FieldByName(field)
	if !ok {
		return "", fmt.Errorf("sdkgen: %s 缺少字段 %s,生成器与清单形状已分叉", typ, field)
	}
	name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
	if name == "" || name == "-" {
		return "", fmt.Errorf("sdkgen: %s.%s 没有 JSON 字段名", typ, field)
	}
	return name, nil
}

func sortedUnique(values []string) []string {
	out := unique(values)
	sort.Strings(out)
	return out
}

func unique(values []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, v := range values {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}
