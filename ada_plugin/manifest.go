// Package ada_plugin 的清单契约:plugin.json 的并集字段与两侧校验器。
//
// 为什么是一份并集而不是两份 struct:同一份 plugin.json 要同时被 ada_go(agent 运行时)
// 与 ada_t(桌面渲染)解析。两份 struct 必然在字段上分叉,而两边都开
// DisallowUnknownFields,分叉的字段就变成「这份清单对方解析失败」——
// 每多一个字段,就多一处只能靠字段互斥来维持的假统一(ADR 0027)。
//
// 语义校验不合并:依赖 ada_go 的 caps/version 词表的规则留在它的包装层
// (ada_go/platform/plugin),本包只做两侧都能判定的形状规则。
package ada_plugin

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

// Inject 是依赖声明:服务名。必需缺失 → 不装配;可选缺失 → 只告警。
type Inject struct {
	Required []string `json:"required,omitempty"`
	Optional []string `json:"optional,omitempty"`
	// Versions 是服务版本约束:服务名 → 约束串(如 ">=2.0.0",语法见
	// ada_go/platform/version;本包只做形状校验,约束解析在 ada_go 侧)。
	// 键必须是 Required 或 Optional 里已声明的服务——给未声明的服务写约束
	// 是作者笔误,校验期报错,不静默忽略。缺省(无此字段)= 不约束版本,
	// 旧清单行为不变。必需依赖不兼容 → 装配计划阻断;可选依赖不兼容 →
	// 告警并按缺失处理(不使用不兼容版本),见 ada_go/docs/version.md。
	Versions map[string]string `json:"versions,omitempty"`
}

// DefaultServiceVersion 是未声明 provideVersions 时服务的默认版本。
//
// 与内核注册默认值对齐:contract.ServiceSpec.Version 缺省为整数主版本 1,
// 清单层把它写成 semver "1.0.0"。旧清单(没有 provideVersions)因此
// 全部按 1.0.0 参与版本判定,行为与加版本字段之前一致。
const DefaultServiceVersion = "1.0.0"

// PluginPathPlaceholder 在技能路径里代表「插件目录的绝对路径」。
//
// 清单要随发布包换机器,写死绝对路径就不可移植;而运行时又必须用绝对路径
// 才能读到文件。占位符把这两件事分开:清单里写 ${PLUGIN_PATH}/skills/x/SKILL.md,
// 装载时展开成真实的绝对路径。
const PluginPathPlaceholder = "${PLUGIN_PATH}"

// 技能作用域的路径占位符。宿主在装配期把它们展开成**绝对路径**——
// 技能这一层不再有虚拟根(/workspace、/host 之类),凡是写到清单或配置里的
// 位置都只用这几个名字,便于换机器、换工作区。
//
// 默认位置(都在 .ada 下,与工作区里其它运行时状态同一处):
//
//	${GLOBAL_PATH}     <配置目录>/.ada/skills
//	${BOT_PATH}        <家目录>/bots/<机器人 id>/skills
//	${LEADER_PATH}       <家目录>/bots/<leader id>/orchestration/skills
//	${WORKSPACE_PATH}  <项目目录>/.ada/skills(跟着仓库走的项目技能)
//
// 展开由宿主做(只有它知道目录在哪):见 ada_go/platform/host/cli 的
// expandSkillPlaceholders。这里只声明名字与「允许出现在技能路径里」这件事。
const (
	GlobalPathPlaceholder    = "${GLOBAL_PATH}"
	WorkspacePathPlaceholder = "${WORKSPACE_PATH}"
	BotPathPlaceholder       = "${BOT_PATH}"
	LeaderPathPlaceholder    = "${LEADER_PATH}"
)

// SkillPathPlaceholders 是技能路径允许使用的全部占位符(含插件目录)。
func SkillPathPlaceholders() []string {
	return []string{
		PluginPathPlaceholder,
		GlobalPathPlaceholder,
		WorkspacePathPlaceholder,
		BotPathPlaceholder,
		LeaderPathPlaceholder,
	}
}

// Skill 是插件自带的技能声明。
//
// 三个字段就是全部:名称、描述、路径。技能文件按 SKILL.md 的惯例放在插件包的
// skills/ 目录下,但不强制——Path 指向哪个文件就读哪个。
//
// Path 必须是**绝对路径**,或以上面的占位符开头(展开后即绝对路径)。
// 不允许裸相对路径:那会让人以为相对于工作区,而实际相对于插件目录,
// 两种直觉指向不同文件,是排查噩梦。
type Skill struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Path        string `json:"path"`
}

// ResolvePath 把技能路径展开成绝对路径。pluginDir 是插件目录。
//
// 只展开 ${PLUGIN_PATH}:作用域占位符(${GLOBAL_PATH} 等)要宿主给目录,
// 由宿主在装配期先展开(ada_go/platform/host/cli/expandSkillPlaceholders),
// 再交给这里收尾。
// 替换后仍要求是绝对路径。返回的路径已 Clean,但不做 EvalSymlinks
// (读取时会走宿主的 fs 边界检查)。
func (s Skill) ResolvePath(pluginDir string) (string, error) {
	raw := strings.TrimSpace(s.Path)
	if raw == "" {
		return "", fmt.Errorf("技能 %q 没有声明 path", s.Name)
	}
	if strings.Contains(raw, PluginPathPlaceholder) {
		if strings.TrimSpace(pluginDir) == "" {
			return "", fmt.Errorf("技能 %q 用了 %s,但插件目录未知", s.Name, PluginPathPlaceholder)
		}
		raw = strings.ReplaceAll(raw, PluginPathPlaceholder, pluginDir)
	}
	raw = filepath.FromSlash(raw)
	if !filepath.IsAbs(raw) {
		// 插件目录可能是相对路径(从相对路径 Load 进来的)。此时把结果转成绝对路径:
		// 契约要求运行时用绝对路径,而不是要求调用方一定传绝对目录。
		abs, err := filepath.Abs(raw)
		if err != nil {
			return "", fmt.Errorf("技能 %q 的 path 必须是绝对路径或以 %s 开头,得到 %q",
				s.Name, PluginPathPlaceholder, s.Path)
		}
		raw = abs
	}
	return filepath.Clean(raw), nil
}

// PluginManifest 是 plugin.json 的并集模型。
//
// 字段分三组:通用字段(两侧都读)、legacy 字段(只有 ada_t 为了兼容旧清单而读,
// agent 侧出现即拒绝)、辅助字段(Dir/Raw 等,不来自 JSON)。
// JSON 标签沿用原两份 struct 的并集,其中 inject/kind 保留必现写法,
// 以免 ada_go 生成的内置清单字节发生变化。
type PluginManifest struct {
	// Generated 是生成物标记:内置 Go 插件清单由 builtins-dump 从注册表生成,
	// 文件首字段写明 DO NOT EDIT;手写清单(TS/UI)不带此字段。解析时忽略其值。
	Generated string `json:"$generated,omitempty"`
	// —— 通用字段 ——
	ID          string   `json:"id"`
	Name        string   `json:"name,omitempty"`
	Version     string   `json:"version"`
	Kind        string   `json:"kind"` // go | ts | ui;空=旧清单(仅 ada_t 兼容)
	Description string   `json:"description,omitempty"`
	Publisher   string   `json:"publisher,omitempty"`
	Entry       string   `json:"entry,omitempty"`
	Artifact    string   `json:"artifact,omitempty"`
	Inject      Inject   `json:"inject"`
	Provide     []string `json:"provide,omitempty"`
	// ProvideVersions 是所提供服务的版本声明:服务名 → semver(如 "2.1.0")。
	// 键必须是 Provide 里已声明的服务;未声明的服务按 DefaultServiceVersion
	// (1.0.0)计。服务版本是「这个服务契约」的版本,与插件自身的 Version
	// (发布版本)、内核契约 contract.APIVersion 都无关,三者独立演进。
	ProvideVersions map[string]string `json:"provideVersions,omitempty"`
	// MechanismFor 声明本插件是某类插件的机制依赖提供者:装配计划
	// 给它到全部该 kind 插件加顺序边(提供者先装配),消费者清单
	// 不必逐个声明 inject。例:host-modules 提供 host.modules 注册表,
	// mechanismFor:["ts"] 表示全部 TS 插件装配前它必须在场。
	// 这是通用扩展点:assemble 不认识任何具体服务名,只认这份声明。
	// 提供者缺席时不阻断计划(消费者装配时明确报错),与可选依赖同口径。
	MechanismFor []string `json:"mechanismFor,omitempty"`
	Caps         []string `json:"caps,omitempty"`
	// Host 是 TS 插件允许使用的宿主命名空间白名单(fs/shell/secrets/plan/session/
	// llm/prompt/tools/workspace/sched/subagent/jobs/host/ask/net/env)。
	// 缺省(nil)表示未声明——零命名空间;显式给出(含空数组)只开放列出的命名空间,
	// "*" 表示全部开放。由 ada_go 的 bridge 在装配时裁剪 __adaHost 与 ada:* 模块。
	Host []string `json:"host,omitempty"`
	// HostMethods 是 TS 插件经 ada:host.invoke 可调的宿主反向方法白名单:
	// 精确方法名(bot.send)或尾部通配前缀(memory.*、bot.task.*)。
	// 未声明 = 零反向方法,含内置插件在内一律如此,不设兼容名单;
	// dispatch 前按此校验,未声明的方法 EDENIED 拒绝。它与
	// ui.capabilities 同属「宿主服务调用白名单」,不进 caps
	// (caps 约束 seam 调用链,不是宿主反向方法)。
	HostMethods []string          `json:"hostMethods,omitempty"`
	Trust       string            `json:"trust,omitempty"`
	Engines     map[string]string `json:"engines,omitempty"`
	Config      map[string]any    `json:"config,omitempty"`
	Disabled    bool              `json:"disabled,omitempty"`
	Activation  string            `json:"activation,omitempty"`
	Digest      string            `json:"digest,omitempty"`
	// Runtime 是 TS 插件的运行时选项(pool 等)。缺省 = 单 Runtime。
	Runtime *RuntimeSpec `json:"runtime,omitempty"`
	// Stateless 是作者承诺:插件没有模块级可变状态、不写 ctx.store / jobs。
	// 只有 stateless:true 的 TS 插件才能声明 runtime.pool > 1。
	Stateless bool `json:"stateless,omitempty"`
	// UI 是可选的前端功能包声明;kind=ui 时必填,ts/go 插件可带一段 ui。
	// ui.capabilities 是桌面宿主服务白名单,不进入 caps.Parse。
	UI *Spec `json:"ui,omitempty"`
	// Skills 是插件自带的技能;技能文件放插件包 skills/ 下,由宿主装载成
	// 模型可见的技能(与工作区里的技能同一套清单)。
	Skills []Skill `json:"skills,omitempty"`
	// Degradation 是插件自声明的降级登记(下沉批0):本插件缺失/
	// 停用时宿主应明示失去什么。Group 是降级组(如 robot-mode),
	// Loss 是一句话损失,Name 是展示名(缺省用清单 name/id),
	// Order 是组内明示顺序(缺省 0,同序按 id)。未声明 = 缺失
	// 不进降级明示(普通插件缺失本就不该报机器人模式降级);
	// 声明只影响明示,不授予任何权限、不改变装配——状态真相
	// 仍由宿主按实际装配核对,插件不能靠声明伪造在场。
	Degradation *Degradation `json:"degradation,omitempty"`
	// Events 是 TS 插件的事件改写/广播声明(下沉批0):waterfall
	// 是可改写/短路的中间件注册,emit 是广播派发。两者都能
	// 影响其它插件与宿主看到的事实(waterfall 改请求/工具调用,
	// emit 可伪造 control/update 等观察事件),属权限面:
	// 第三方插件注册未声明事件在 bridge 装配期被拒,声明新增
	// 触发 consent 重新同意。未声明 = 零 waterfall/emit。
	// ctx.on 只观察不改写,不进本声明。仅 kind=ts:Go 插件
	// 编译进宿主属可信代码,声明了也无从校验,写了报错。
	Events *EventDecl `json:"events,omitempty"`
	// Assets 是大文件资产声明:本体不进插件包,安装后按声明从 https
	// 下载到插件目录内 Path(哈希/大小在声明里,进组合摘要与安装同意)。
	// 形状校验见 assets.go;下载与落盘在安装侧。
	Assets []Asset `json:"assets,omitempty"`

	// —— legacy 字段(仅 ada_t 兼容旧清单;agent 侧一律拒绝) ——
	//
	// 第一组与第二组同名不同义:新清单的 entry 是后端入口,旧清单的 entry 是组件名;
	// 顶层 capabilities/slots 是旧清单的 ui 声明,已在 Normalize 里折进 UI 段。
	Deps         []string `json:"deps,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
	Slots        []Slot   `json:"slots,omitempty"`
	SHA256       string   `json:"sha256,omitempty"`
	Signature    string   `json:"signature,omitempty"`

	// —— 辅助(不序列化) ——
	Dir        string `json:"-"` // 清单所在目录,加载器回填
	Raw        []byte `json:"-"` // 清单原文,验签用
	Legacy     bool   `json:"-"` // 旧清单(kind 缺省)
	normalized bool   `json:"-"` // Normalize 只做一次
}

// Degradation 是 degradation 段:插件自声明「我不在时失去什么」。
// 它是展示/明示数据,不是权限面:不进 consent 比较(声明本身
// 不扩大权力;真正改写请求的能力由 events 声明另行同意)。
type Degradation struct {
	Group string `json:"group"`
	Name  string `json:"name,omitempty"`
	Loss  string `json:"loss"`
	Order int    `json:"order,omitempty"`
}

// EventDecl 是 events 段:waterfall/emit 事件名逐项声明,
// 不许通配——同意的对象是具体事件,通配等于全开放。
type EventDecl struct {
	Waterfall []string `json:"waterfall,omitempty"`
	Emit      []string `json:"emit,omitempty"`
}

var (
	idPattern      = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)
	versionPattern = regexp.MustCompile(`^\d+\.\d+\.\d+([-+][0-9A-Za-z.-]+)?$`)
	depPattern     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)
	// hostNamespacePattern 约束 host 白名单条目:小写命名空间,或通配 "*"。
	hostNamespacePattern = regexp.MustCompile(`^(\*|[a-z][a-z0-9-]*)$`)
	// hostMethodPattern 约束 hostMethods 条目:点分方法名(段为字母开头、
	// 字母数字续,如 bot.task.stopSession),通配只允许尾部 ".*";
	// 裸 "*"、中段通配、空段一律非法——全开放不是一种声明。
	eventNamePattern  = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9._/-]*$`)
	hostMethodPattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]*(\.[A-Za-z][A-Za-z0-9]*)*(\.\*)?$`)
)

// Normalize 把旧清单折算成 ui 段,并标记 Legacy。
//
// 旧清单没有 kind,entry 是组件名,slots/capabilities 在顶层;新清单把这三样
// 搬进 ui 段,顶层 entry 让给后端入口(plugin.ts)——同名字段语义不同,
// 所以必须以 kind 是否存在来分界,不能猜。
func (m *PluginManifest) Normalize() {
	if m.normalized {
		return
	}
	m.normalized = true
	if m.Kind != "" {
		m.Legacy = false
		return
	}
	m.Legacy = true
	m.UI = &Spec{
		APIVersion:   APIVersion,
		Dir:          ".",
		Entry:        m.Entry,
		Slots:        append([]Slot(nil), m.Slots...),
		Capabilities: append([]string(nil), m.Capabilities...),
	}
}

// UIEntry 返回入口组件名(两种清单都适用)。
func (m *PluginManifest) UIEntry() string {
	if m.UI != nil {
		return m.UI.Entry
	}
	return m.Entry
}

// UIDir 返回 UI 产物目录:旧清单与清单同目录,新清单默认 "ui"。
func (m *PluginManifest) UIDir() string {
	if m.Legacy {
		return "."
	}
	if m.UI != nil {
		return m.UI.UIDir()
	}
	return "."
}

// UISlots 返回槽位贡献(两种清单都适用)。
func (m *PluginManifest) UISlots() []Slot {
	if m.UI != nil {
		return m.UI.Slots
	}
	return m.Slots
}

// UICapabilities 返回桌面宿主服务白名单。注意这不是 agent 侧的 caps:
// 后者是资源授权(seam 调用),这里是宿主服务(host.*)的调用白名单。
func (m *PluginManifest) UICapabilities() []string {
	if m.UI != nil {
		return m.UI.Capabilities
	}
	return m.Capabilities
}

// IsUIOnly 报告插件是否只有界面、没有 agent 后端。
func (m *PluginManifest) IsUIOnly() bool { return m.Kind == "ui" || m.Legacy }

// Allows 报告清单是否声明了某个宿主服务能力。支持分段通配:
// "host.*" 匹配 "host.bots.list","*" 匹配全部。
func (m *PluginManifest) Allows(capability string) bool {
	if m == nil {
		return false
	}
	for _, c := range m.UICapabilities() {
		if c == capability || wildcardMatch(c, capability) {
			return true
		}
	}
	return false
}

// AllowsCall 报告是否允许调用 service.method。
func (m *PluginManifest) AllowsCall(service, method string) bool {
	return m.Allows(service + "." + strings.TrimPrefix(method, service+"."))
}

// DigestHex 返回不带 "sha256:" 前缀的旧摘要串(旧清单签名消息体)。
func (m *PluginManifest) DigestHex() string {
	return strings.TrimPrefix(m.SHA256, "sha256:")
}

// ValidateAgent 是 agent 侧(ada_go)的形状校验,不含 caps/version 语义:
//
// 那两条规则依赖 ada_go 的 caps 与 version 词表,放进独立 module 会制造第二真相源,
// 所以由 ada_go/platform/plugin.Validate 在调用本方法之后再校验(ADR 0027 §2.3)。
//
// legacy 字段在这里出现即拒绝:agent 清单不许写旧清单的 deps/capabilities/slots/sha256/signature,
// 否则同一份文件在两个运行时里会走两条不同的解释路径。
func (m *PluginManifest) ValidateAgent() error {
	if m == nil {
		return fmt.Errorf("plugin: 清单为 nil")
	}
	legacy := []string{}
	if len(m.Deps) > 0 {
		legacy = append(legacy, "deps")
	}
	if len(m.Capabilities) > 0 {
		legacy = append(legacy, "capabilities")
	}
	if len(m.Slots) > 0 {
		legacy = append(legacy, "slots")
	}
	if m.SHA256 != "" {
		legacy = append(legacy, "sha256")
	}
	if m.Signature != "" {
		legacy = append(legacy, "signature")
	}
	if len(legacy) > 0 {
		return fmt.Errorf("plugin %s: agent 清单不允许 legacy 字段 %v(旧清单只由桌面侧兼容)", m.ID, legacy)
	}
	if !idPattern.MatchString(m.ID) {
		return fmt.Errorf("plugin: 非法插件 id %q(kebab-case,≤64)", m.ID)
	}
	if !versionPattern.MatchString(m.Version) {
		return fmt.Errorf("plugin %s: version 必须是 semver,得到 %q", m.ID, m.Version)
	}
	switch m.Kind {
	case "go":
	case "ts":
		if m.Entry == "" && m.Artifact == "" {
			return fmt.Errorf("plugin %s: kind=ts 时必须声明 entry 或 artifact", m.ID)
		}
	case "ui":
		// 纯 UI 插件没有 agent 后端:不允许 entry/artifact,依赖也必须为空。
		if m.Entry != "" || m.Artifact != "" {
			return fmt.Errorf("plugin %s: kind=ui 时不能声明 entry/artifact(UI 插件没有 agent 后端)", m.ID)
		}
		if len(m.Inject.Required) > 0 || len(m.Inject.Optional) > 0 || len(m.Inject.Versions) > 0 {
			return fmt.Errorf("plugin %s: kind=ui 时 inject 必须为空(UI 插件不参与 agent 装配)", m.ID)
		}
		if m.UI == nil {
			return fmt.Errorf("plugin %s: kind=ui 时必须声明 ui 段", m.ID)
		}
	default:
		return fmt.Errorf("plugin %s: kind 必须是 go、ts 或 ui,得到 %q", m.ID, m.Kind)
	}
	if err := m.validateServiceVersions(); err != nil {
		return err
	}
	if err := m.validateMechanismFor(); err != nil {
		return err
	}
	hostSeen := map[string]bool{}
	for _, name := range m.Host {
		if name == "" {
			return fmt.Errorf("plugin %s: host 里不能有空命名空间", m.ID)
		}
		if name == "*" && len(m.Host) > 1 {
			return fmt.Errorf("plugin %s: host 含 \"*\" 时不能再列其它命名空间", m.ID)
		}
		if !hostNamespacePattern.MatchString(name) {
			return fmt.Errorf("plugin %s: host 命名空间 %q 非法(只允许小写字母、数字与连字符,或 \"*\")", m.ID, name)
		}
		if hostSeen[name] {
			return fmt.Errorf("plugin %s: host 重复声明了 %q", m.ID, name)
		}
		hostSeen[name] = true
	}
	if err := m.validateHostMethods(); err != nil {
		return err
	}
	if err := m.validateSkills(); err != nil {
		return err
	}
	if err := m.validateAssets(); err != nil {
		return err
	}
	if err := m.validateDegradation(); err != nil {
		return err
	}
	if err := m.validateEvents(); err != nil {
		return err
	}
	if m.Runtime != nil {
		if m.Runtime.Pool < 0 {
			return fmt.Errorf("plugin %s: runtime.pool 不能为负,得到 %d", m.ID, m.Runtime.Pool)
		}
		if m.Runtime.Pool > MaxRuntimePool {
			return fmt.Errorf("plugin %s: runtime.pool 不能超过 %d,得到 %d", m.ID, MaxRuntimePool, m.Runtime.Pool)
		}
		if m.Runtime.Pool > 1 {
			if m.Kind != "ts" {
				return fmt.Errorf("plugin %s: 只有 kind=ts 支持 runtime.pool > 1", m.ID)
			}
			if !m.Stateless {
				return fmt.Errorf("plugin %s: runtime.pool > 1 需要 stateless:true(无模块级可变状态、不写 ctx.store/jobs)", m.ID)
			}
		}
	}
	// ui 段只做形状校验;它**不再要求** caps 里声明 ui。
	//
	// 之前那条要求(`带 ui 段 ⇒ caps 含 ui`)把两件正交的事绑在一起:
	// caps 是**资源授权**(assemble 会按它卡信任等级,ui 要求 verified),而 ui 段是
	// **界面存在性**。绑在一起的后果是「插件目录里放界面」与「能被 agent preset 装配」
	// 互斥——磁盘上的 TS/Go 插件一律 third-party,于是带 ui 段就无法装配。
	// 而 caps["ui"] 的本意(安装同意页提示)并不需要这条耦合:同意页读的是 ui 段本身。
	// 见 ADR 0027 §8。
	if m.UI != nil {
		if err := m.UI.Validate(); err != nil {
			return fmt.Errorf("plugin %s: ui 段非法: %w", m.ID, err)
		}
	}
	if m.Digest != "" && !IsDigest(m.Digest) {
		return fmt.Errorf("plugin %s: digest 必须是 sha256:<64 位十六进制>,得到 %q", m.ID, m.Digest)
	}
	switch m.Activation {
	case "", "startup", "on-demand":
	default:
		return fmt.Errorf("plugin %s: activation 非法(只允许 startup/on-demand),得到 %q", m.ID, m.Activation)
	}
	for name := range m.Engines {
		if name != "ada" {
			return fmt.Errorf("plugin %s: engines 目前只支持 ada,得到 %q", m.ID, name)
		}
	}
	return nil
}

// MaxRuntimePool 是 runtime.pool 的上限:每个 slot 一个 moejs Runtime(独立全局与堆)。
const MaxRuntimePool = 8

// RuntimeSpec 是 TS 插件的运行时选项。
type RuntimeSpec struct {
	// Pool 是 worker 槽位数:1(或 0)= 单 Runtime;>1 需要 stateless:true。
	// 每个 slot 独立 apply、独立全局与堆;工具调用按轮询派到各 slot 并发执行;
	// 事件监听与服务方法始终走 slot 0;无状态插件的工具与 waterfall 分派到各槽位。
	Pool int `json:"pool,omitempty"`
}

// ValidateUI 是桌面侧(ada_t)的形状校验:旧清单归一 + ui 段规则。
//
// 与 ValidateAgent 的差异是**语义,不是严格性**:这里允许没有 ui 段的后端插件
// (桌面用 UI != nil 过滤,不靠解析失败来分类),但仍拒绝出现不该出现的字段。
func (m *PluginManifest) ValidateUI() error {
	if m == nil {
		return fmt.Errorf("plugin: 清单为 nil")
	}
	m.Normalize()
	if !idPattern.MatchString(m.ID) {
		return fmt.Errorf("plugin: 非法插件 id %q(kebab-case,≤64)", m.ID)
	}
	if !versionPattern.MatchString(m.Version) {
		return fmt.Errorf("plugin %s: version 必须是 semver,得到 %q", m.ID, m.Version)
	}
	switch m.Kind {
	case "ui":
		if m.Entry != "" || m.Artifact != "" {
			return fmt.Errorf("plugin %s: kind=ui 时不能声明 entry/artifact", m.ID)
		}
		if len(m.Inject.Required) > 0 || len(m.Inject.Optional) > 0 || len(m.Inject.Versions) > 0 {
			return fmt.Errorf("plugin %s: kind=ui 时 inject 必须为空", m.ID)
		}
		if m.UI == nil {
			return fmt.Errorf("plugin %s: kind=ui 时必须声明 ui 段", m.ID)
		}
	case "ts":
		if m.Entry == "" && m.Artifact == "" {
			return fmt.Errorf("plugin %s: kind=ts 时必须声明 entry 或 artifact", m.ID)
		}
	case "go":
	case "":
		// 旧清单(Legacy)没有 kind,已在 Normalize 里折成 ui 段。
	default:
		return fmt.Errorf("plugin %s: kind 必须是 ui/ts/go,得到 %q", m.ID, m.Kind)
	}
	if m.UI != nil {
		if err := m.UI.Validate(); err != nil {
			return err
		}
		// 桌面侧与 agent 侧同一口径:caps 与 ui 段正交,不在这里互相要求(ADR 0027 §8)。
	}
	if err := m.validateServiceVersions(); err != nil {
		return err
	}
	if err := m.validateMechanismFor(); err != nil {
		return err
	}
	if err := m.validateAssets(); err != nil {
		return err
	}
	if err := m.validateDegradation(); err != nil {
		return err
	}
	if err := m.validateEvents(); err != nil {
		return err
	}
	seenDeps := map[string]bool{}
	for _, d := range m.Deps {
		if d == m.ID {
			return fmt.Errorf("plugin %s: deps 不能包含自己", m.ID)
		}
		if !depPattern.MatchString(d) {
			return fmt.Errorf("plugin %s: 非法依赖 id %q", m.ID, d)
		}
		if seenDeps[d] {
			return fmt.Errorf("plugin %s: 依赖 %q 重复", m.ID, d)
		}
		seenDeps[d] = true
	}
	if m.SHA256 != "" {
		h := strings.TrimPrefix(m.SHA256, "sha256:")
		if len(h) != 64 || !isHex(h) {
			return fmt.Errorf("plugin %s: sha256 必须是 64 位十六进制", m.ID)
		}
	}
	if m.Digest != "" && !IsDigest(m.Digest) {
		return fmt.Errorf("plugin %s: digest 必须是 sha256:<64 位十六进制>", m.ID)
	}
	return nil
}

// ProvideVersion 返回服务 name 的声明版本;未声明时为 DefaultServiceVersion。
func (m *PluginManifest) ProvideVersion(name string) string {
	if v := strings.TrimSpace(m.ProvideVersions[name]); v != "" {
		return v
	}
	return DefaultServiceVersion
}

// validateHostMethods 是 hostMethods 声明的形状校验(agent 侧):
// 只有 TS 插件能经 ada:host.invoke 调反向方法,go/ui 声明了也调不到,
// 写了就是作者误解,校验期报错;声明了方法却没在 host 开 "host"
// 命名空间同样调不到(ada:host 模块会被白名单裁掉),一并报错。
func (m *PluginManifest) validateHostMethods() error {
	if len(m.HostMethods) == 0 {
		return nil
	}
	if m.Kind != "ts" {
		return fmt.Errorf("plugin %s: 只有 kind=ts 能声明 hostMethods(反向方法经 ada:host.invoke 调用),得到 kind=%q", m.ID, m.Kind)
	}
	seen := map[string]bool{}
	for _, method := range m.HostMethods {
		if !hostMethodPattern.MatchString(method) {
			return fmt.Errorf("plugin %s: hostMethods 条目 %q 非法(点分方法名如 bot.send,通配只允许尾部 .* 如 memory.*)", m.ID, method)
		}
		if seen[method] {
			return fmt.Errorf("plugin %s: hostMethods 重复声明了 %q", m.ID, method)
		}
		seen[method] = true
	}
	for _, ns := range m.Host {
		if ns == "host" || ns == "*" {
			return nil
		}
	}
	return fmt.Errorf("plugin %s: 声明了 hostMethods 但 host 未包含 \"host\" 命名空间,ada:host 模块会被白名单裁掉", m.ID)
}

// HostMethodAllowed 报告 declared(hostMethods 声明)是否放行反向方法
// method:精确条目只放行同名方法,尾部通配条目(memory.*)放行该
// 前缀下的任意深度方法(memory.search、memory.a.b),但不放行前缀
// 本身(memory)。未声明(nil/空)= 零反向方法。这是 dispatch 门禁与
// 内置插件声明覆盖门禁共用的唯一匹配口径,不另设第二套通配语义。
func HostMethodAllowed(declared []string, method string) bool {
	for _, pattern := range declared {
		if pattern == method {
			return true
		}
		if prefix, ok := strings.CutSuffix(pattern, ".*"); ok &&
			strings.HasPrefix(method, prefix+".") {
			return true
		}
	}
	return false
}

// validateMechanismFor 是 mechanismFor 声明的形状校验(两侧共用):
// 值只能是已知 kind、不重复,且声明者必须真的提供服务——
// 没有 provide 的机制声明是作者笔误,校验期报错不静默忽略。
func (m *PluginManifest) validateMechanismFor() error {
	seen := map[string]bool{}
	for _, kind := range m.MechanismFor {
		switch kind {
		case "go", "ts", "ui":
		default:
			return fmt.Errorf("plugin %s: mechanismFor 只能是 go/ts/ui,得到 %q", m.ID, kind)
		}
		if seen[kind] {
			return fmt.Errorf("plugin %s: mechanismFor 重复声明了 %q", m.ID, kind)
		}
		seen[kind] = true
	}
	if len(m.MechanismFor) > 0 && len(m.Provide) == 0 {
		return fmt.Errorf("plugin %s: mechanismFor 声明者必须在 provide 里声明所提供的服务", m.ID)
	}
	return nil
}

// validateServiceVersions 是服务版本声明的形状校验(两侧共用):
// 键必须落在已声明的 provide / inject 名单内,值非空,provide 版本是 semver 形状。
// 约束串的语法解析依赖 ada_go 的 version 词表,不在本包(ADR 0027 §2.3)。
func (m *PluginManifest) validateServiceVersions() error {
	provided := map[string]bool{}
	for _, name := range m.Provide {
		provided[name] = true
	}
	for name, v := range m.ProvideVersions {
		if !provided[name] {
			return fmt.Errorf("plugin %s: provideVersions 给未在 provide 声明的服务 %q 写了版本", m.ID, name)
		}
		if !versionPattern.MatchString(strings.TrimSpace(v)) {
			return fmt.Errorf("plugin %s: 服务 %q 的 provideVersions 必须是 semver,得到 %q", m.ID, name, v)
		}
	}
	injected := map[string]bool{}
	for _, name := range m.Inject.Required {
		injected[name] = true
	}
	for _, name := range m.Inject.Optional {
		injected[name] = true
	}
	for name, c := range m.Inject.Versions {
		if !injected[name] {
			return fmt.Errorf("plugin %s: inject.versions 给未在 inject 声明的服务 %q 写了约束", m.ID, name)
		}
		if strings.TrimSpace(c) == "" {
			return fmt.Errorf("plugin %s: 服务 %q 的 inject.versions 约束不能为空", m.ID, name)
		}
	}
	return nil
}

// String 便于日志与报告。
func (m *PluginManifest) String() string {
	return fmt.Sprintf("%s@%s(%s)", m.ID, m.Version, m.Kind)
}

func hasCapability(caps []string, want string) bool {
	for _, c := range caps {
		if c == want {
			return true
		}
	}
	return false
}

// validateSkills 校验技能声明:名称必填、路径要么是绝对路径、要么用已知占位符开头。
func (m *PluginManifest) validateSkills() error {
	seen := map[string]bool{}
	for i, s := range m.Skills {
		name := strings.TrimSpace(s.Name)
		if name == "" {
			return fmt.Errorf("plugin %s: 第 %d 个技能缺少 name", m.ID, i+1)
		}
		if seen[strings.ToLower(name)] {
			return fmt.Errorf("plugin %s: 技能名 %q 重复", m.ID, name)
		}
		seen[strings.ToLower(name)] = true
		raw := strings.TrimSpace(s.Path)
		if raw == "" {
			return fmt.Errorf("plugin %s: 技能 %q 缺少 path", m.ID, name)
		}
		if bad := unknownPlaceholder(raw); bad != "" {
			return fmt.Errorf("plugin %s: 技能 %q 的 path 用了未知占位符 %s(可用:%s)",
				m.ID, name, bad, strings.Join(SkillPathPlaceholders(), " "))
		}
		if hasSkillPlaceholder(raw) {
			// 占位符成立;具体展开留给装载时(那时才知道目录)。
			continue
		}
		if !filepath.IsAbs(filepath.FromSlash(raw)) {
			return fmt.Errorf(
				"plugin %s: 技能 %q 的 path 必须是绝对路径或以以下之一开头 %s,得到 %q",
				m.ID, name, strings.Join(SkillPathPlaceholders(), " "), s.Path)
		}
	}
	return nil
}

// hasSkillPlaceholder 报告路径里是否出现了允许的技能占位符。
func hasSkillPlaceholder(p string) bool {
	for _, ph := range SkillPathPlaceholders() {
		if strings.Contains(p, ph) {
			return true
		}
	}
	return false
}

// unknownPlaceholder 找出路径里 ${...} 形式的、不在允许集合里的占位符。
//
// 不这样查的话,拼错的占位符(如 ${WORKSPACE_PATHS})会被当成绝对路径之外的
// 相对路径,报一句「必须是绝对路径」,读的人很难意识到是名字写错了。
func unknownPlaceholder(p string) string {
	rest := p
	for {
		start := strings.Index(rest, "${")
		if start < 0 {
			return ""
		}
		rest = rest[start:]
		end := strings.Index(rest, "}")
		if end < 0 {
			return ""
		}
		got := rest[:end+1]
		known := false
		for _, ph := range SkillPathPlaceholders() {
			if got == ph {
				known = true
				break
			}
		}
		if !known {
			return got
		}
		rest = rest[end+1:]
	}
}

// validateDegradation 是 degradation 段的形状校验(两侧共用):
// group 必须是 kebab-case 组名,loss 必填且限长——明示文案
// 进界面横幅与模型 preamble,无界长文会挤占两者;order 只
// 决定组内明示顺序,不许负数制造「排最前」的隐含优先级。
func (m *PluginManifest) validateDegradation() error {
	if m.Degradation == nil {
		return nil
	}
	d := m.Degradation
	if !idPattern.MatchString(strings.TrimSpace(d.Group)) {
		return fmt.Errorf("plugin %s: degradation.group 必须是 kebab-case 组名,得到 %q", m.ID, d.Group)
	}
	if strings.TrimSpace(d.Loss) == "" {
		return fmt.Errorf("plugin %s: degradation.loss 不能为空(声明降级必须写清失去什么)", m.ID)
	}
	if len([]rune(d.Loss)) > 200 {
		return fmt.Errorf("plugin %s: degradation.loss 超过 200 字,明示文案应一句话写清", m.ID)
	}
	if len([]rune(d.Name)) > 64 {
		return fmt.Errorf("plugin %s: degradation.name 超过 64 字", m.ID)
	}
	if d.Order < 0 || d.Order > 10000 {
		return fmt.Errorf("plugin %s: degradation.order 必须在 0..10000,得到 %d", m.ID, d.Order)
	}
	return nil
}

// validateEvents 是 events 段形状校验(两侧共用):仅 TS 插件,
// 事件名逐项合法不重复不通配。运行期注册校验在 bridge:
// 注册未声明事件直接报错,不静默放行也不静默丢弃。
func (m *PluginManifest) validateEvents() error {
	if m.Events == nil {
		return nil
	}
	if m.Kind != "ts" {
		return fmt.Errorf("plugin %s: 只有 kind=ts 能声明 events(waterfall/emit 经 bridge 注册校验),得到 kind=%q", m.ID, m.Kind)
	}
	for _, group := range []struct {
		name  string
		items []string
	}{{"waterfall", m.Events.Waterfall}, {"emit", m.Events.Emit}} {
		seen := map[string]bool{}
		for _, ev := range group.items {
			if !eventNamePattern.MatchString(ev) || len(ev) > 128 {
				return fmt.Errorf("plugin %s: events.%s 条目 %q 非法(事件名如 llm/request,不许通配)", m.ID, group.name, ev)
			}
			if seen[ev] {
				return fmt.Errorf("plugin %s: events.%s 重复声明了 %q", m.ID, group.name, ev)
			}
			seen[ev] = true
		}
	}
	return nil
}
