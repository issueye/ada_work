// Package pluginhost 是宿主模块的反转注册机制:注册表 + 调用时动态
// dispatch + 按命名空间的白名单门禁。
//
// 为什么反转:旧形态下每个 ada:* 宿主模块都要在 bridge 里加 shim、加
// Host 字段、import 对应 seam,bridge 因此成为业务耦合中心。本包只提供
// 机制——贡献者(seam/provider 的 Go 插件,或纯机制模块)自带 shim 与
// 方法实现并注册进来;bridge 只把注册表接到 JS 运行时,不认识任何
// 命名空间背后的业务。
//
// 本包不含业务词汇:命名空间、方法名、payload 形状都由贡献者定义,
// 跨界只走 JSON。信任边界:只有宿主的 Go 代码能 Register,JS 插件
// 只能经 dispatch 调用,且受消费插件清单 host 白名单约束。
package pluginhost

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// Consumer 是消费宿主模块的插件身份(按它实例化模块、隔离状态)。
type Consumer struct {
	PluginID string
}

// ServiceLookup 按名查宿主服务(bridge 接到 kernel 的 TryService)。
// 贡献者在调用时经它取自己的 seam 服务链,而不是在注册时闭包捕获:
// 注册时机(静态预注册)与服务装配时机解耦,服务后装/卸载都能在
// 调用时如实反映(缺席即报错),不留捕获了旧链的僵尸引用。
type ServiceLookup func(name string) (any, bool)

// CallInfo 是单次 dispatch 的机制信息:谁在调、属于哪个会话、
// 以什么主体、是否处于消费插件 apply 阶段,以及服务查找口。
// 嵌套调用归因只用机制字段表达:CallID 是外层调用的 id,
// CallAttrs 是宿主给的键值坐标(如 turnId/stepId/origin),
// 键的含义由贡献者与宿主约定,本包不认识业务词汇。
// CallAttrs 非 nil 表示本次 dispatch 发生在一次外层调用之内。
type CallInfo struct {
	PluginID  string
	SessionID string
	Principal string
	// CallID 是外层调用 id(不在外层调用里时为空);
	// 贡献者据此把内层进度/审计对齐到外层卡片。
	CallID string
	// CallAttrs 是外层调用的机制坐标键值;nil 表示不在外层调用里。
	CallAttrs map[string]string
	// Applying 为 true 表示调用发生在消费插件 apply 期间;
	// 只允许 apply 期注册的贡献者(如 ada:prompt.section)据此拒绝运行期调用。
	Applying bool
	// Services 是服务查找口;nil 表示宿主没有提供(贡献者应按服务缺席报错)。
	Services ServiceLookup
}

// Instance 是一个宿主模块对某个消费插件的实例。
// Call 的 payload 与返回值都是 JSON 文本;Dispose 在消费插件卸载时调用。
type Instance interface {
	Call(ctx context.Context, call CallInfo, method string, payload []byte) ([]byte, error)
	Dispose(ctx context.Context) error
}

// HostModule 是一个可注册的宿主模块贡献。
type HostModule interface {
	// Namespace 是白名单单位,与清单 host 字段同名,如 "env"。
	Namespace() string
	// Shim 是 ada:<namespace> 的 JS 模块源码,贡献者自带;
	// 它只能经 globalThis.__adaHost.dispatch 回到宿主。
	Shim() string
	// NewInstance 按消费插件建实例;无状态模块可返回共享实现。
	NewInstance(consumer Consumer) (Instance, error)
}

// OptInModule 是可选接口:声明该命名空间是新能力 opt-in——
// 兼容期旧名单(LegacyHostNamespaces)不包含它,只有显式声明才开放。
type OptInModule interface {
	OptIn() bool
}

// AvailableModule 是可选接口:声明该模块在当前装配下是否可导入。
// shim 收集发生在消费 TS 插件 Apply 时(注册表快照),贡献者可按
// 依赖服务是否在场决定模块进不进模块表——保留「服务缺席时静态
// import 失败」的旧语义;dispatch 仍在调用时动态查服务,服务后
// 卸载时调用报错而不是用到旧引用。lookup 为 nil 时不做可用性裁剪。
type AvailableModule interface {
	Available(lookup ServiceLookup) bool
}

// Permissions 是贡献者为消费插件声明的运行时文件权限(node:fs 挂载)。
// 形状是机制词汇(根/挂载点/读写/路径白名单),不含业务:bridge 把它
// 翻译成 jsrt.Permissions,不认识背后的策略。nil 表示不开放。
type Permissions struct {
	Root  string
	Mount string
	Cwd   string
	Write bool
	Allow []string
}

// PermissionModule 是可选接口:贡献者按当前装配决定 node:fs 权限。
// 例如 fs 贡献者在策略链上有装饰器时返回 nil,逼脚本走 ada:fs,
// 避免 node:fs 成为绕过策略的第二条通道。
type PermissionModule interface {
	Permissions(ctx context.Context, lookup ServiceLookup) *Permissions
}

// Module 是 HostModule 的函数式适配器,供贡献者少写样板。
type Module struct {
	NS     string
	ShimJS string
	// OptInNamespace 为 true 时,清单未声明 host 的插件拿不到本模块。
	OptInNamespace bool
	// AvailableWhen 非 nil 时决定模块是否进入消费插件的模块表(见 AvailableModule)。
	AvailableWhen func(lookup ServiceLookup) bool
	// PermissionsWhen 非 nil 时声明运行时文件权限(见 PermissionModule)。
	PermissionsWhen func(ctx context.Context, lookup ServiceLookup) *Permissions
	New             func(consumer Consumer) (Instance, error)
}

func (m Module) Namespace() string { return m.NS }
func (m Module) Shim() string      { return m.ShimJS }
func (m Module) OptIn() bool       { return m.OptInNamespace }
func (m Module) Available(lookup ServiceLookup) bool {
	return m.AvailableWhen == nil || m.AvailableWhen(lookup)
}
func (m Module) Permissions(ctx context.Context, lookup ServiceLookup) *Permissions {
	if m.PermissionsWhen == nil {
		return nil
	}
	return m.PermissionsWhen(ctx, lookup)
}
func (m Module) NewInstance(c Consumer) (Instance, error) {
	if m.New == nil {
		return nil, fmt.Errorf("pluginhost: 模块 %q 没有实例构造函数", m.NS)
	}
	return m.New(c)
}

// CallFunc 是 Instance 的函数式适配器;Dispose 为空操作。
type CallFunc func(ctx context.Context, call CallInfo, method string, payload []byte) ([]byte, error)

func (f CallFunc) Call(ctx context.Context, call CallInfo, method string, payload []byte) ([]byte, error) {
	return f(ctx, call, method, payload)
}
func (f CallFunc) Dispose(context.Context) error { return nil }

var namespacePattern = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

// Registry 是宿主模块注册表。注册只发生在装配期(Go 代码),
// dispatch 在调用时查表,因此注册与消费的先后顺序无关。
type Registry struct {
	mu      sync.RWMutex
	modules map[string]HostModule
}

func NewRegistry() *Registry {
	return &Registry{modules: map[string]HostModule{}}
}

// Register 注册一个宿主模块;命名空间冲突直接报错——
// 两个贡献者抢同一命名空间时谁生效不能取决于注册顺序。
func (r *Registry) Register(m HostModule) error {
	if m == nil {
		return errors.New("pluginhost: 不能注册 nil 模块")
	}
	ns := strings.TrimSpace(m.Namespace())
	if !namespacePattern.MatchString(ns) {
		return fmt.Errorf("pluginhost: 非法命名空间 %q(小写字母开头,含数字与连字符)", m.Namespace())
	}
	if strings.TrimSpace(m.Shim()) == "" {
		return fmt.Errorf("pluginhost: 模块 %q 没有 shim 源码", ns)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.modules[ns]; ok {
		return fmt.Errorf("pluginhost: 命名空间 %q 已被注册,不能重复贡献", ns)
	}
	r.modules[ns] = m
	return nil
}

// Namespaces 返回已注册命名空间(排序,诊断用)。
func (r *Registry) Namespaces() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.modules))
	for ns := range r.modules {
		out = append(out, ns)
	}
	sort.Strings(out)
	return out
}

func (r *Registry) lookup(ns string) (HostModule, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	m, ok := r.modules[ns]
	return m, ok
}

// Allowed 判断白名单是否放行某命名空间,语义与清单 host 字段一致:
//   - allow 为 nil(未声明):零命名空间——第三方插件必须显式声明 host,
//     未声明不继承任何宿主能力(optIn 参数保留给兼容期旧名单的构造,
//     不再影响未声明的判定);
//   - 含 "*":全部开放(含 opt-in);
//   - 显式列表(含空):只开放列出的。
func Allowed(allow []string, namespace string, optIn bool) bool {
	if allow == nil {
		return false
	}
	for _, name := range allow {
		if name == "*" || name == namespace {
			return true
		}
	}
	return false
}

// Session 是一个消费插件对注册表的视图:白名单已裁剪,
// 实例按命名空间懒建、随 Close 释放。
type Session struct {
	reg      *Registry
	consumer Consumer
	allow    []string
	lookup   ServiceLookup

	mu        sync.Mutex
	instances map[string]Instance
	closed    bool
}

// Open 为消费插件开一个会话。allow 是清单 host 白名单(nil=未声明,零命名空间)。
func (r *Registry) Open(consumer Consumer, allow []string) *Session {
	return r.OpenWithLookup(consumer, allow, nil)
}

// OpenWithLookup 同 Open,另带服务查找口:shim 收集时做可用性裁剪,
// dispatch 时填进 CallInfo.Services 供贡献者调用时取服务链。
func (r *Registry) OpenWithLookup(consumer Consumer, allow []string, lookup ServiceLookup) *Session {
	return &Session{
		reg: r, consumer: consumer, allow: allow, lookup: lookup,
		instances: map[string]Instance{},
	}
}

// Modules 返回本会话可导入的 ada:* 模块 shim(命名空间 → 源码),
// 已按白名单与可用性裁剪:未授权或依赖服务缺席的模块不进入模块表,
// 静态 import 直接失败。快照时机是消费插件 Apply:此后注册的贡献者
// 不会补进已装配插件的模块表(与旧 bridge 按服务在场决定模块一致);
// 已导入模块的 dispatch 则在调用时动态查服务。
func (s *Session) Modules() map[string]string {
	out := map[string]string{}
	for _, ns := range s.reg.Namespaces() {
		m, ok := s.reg.lookup(ns)
		if !ok || !s.allowed(m) {
			continue
		}
		if s.lookup != nil {
			if a, ok := m.(AvailableModule); ok && !a.Available(s.lookup) {
				continue
			}
		}
		out["ada:"+ns] = m.Shim()
	}
	return out
}

// Permissions 收集贡献者声明的运行时文件权限(第一个非 nil,按
// 命名空间序)。不按白名单裁剪:node:fs 挂载与 host 白名单是两条
// 独立语义,迁移前 bridge 也不按白名单关 node:fs,保持不变。
func (s *Session) Permissions(ctx context.Context) *Permissions {
	if s.lookup == nil {
		return nil
	}
	for _, ns := range s.reg.Namespaces() {
		m, ok := s.reg.lookup(ns)
		if !ok {
			continue
		}
		if pm, ok := m.(PermissionModule); ok {
			if perms := pm.Permissions(ctx, s.lookup); perms != nil {
				return perms
			}
		}
	}
	return nil
}

func (s *Session) allowed(m HostModule) bool {
	optIn := false
	if o, ok := m.(OptInModule); ok {
		optIn = o.OptIn()
	}
	return Allowed(s.allow, m.Namespace(), optIn)
}

// Dispatch 把一次 JS 调用分发到命名空间的实例。
// 门禁在这里再查一遍:脚本绕过 shim 直调 dispatch 也不能越过白名单。
func (s *Session) Dispatch(ctx context.Context, call CallInfo, namespace, method string, payload []byte) ([]byte, error) {
	m, ok := s.reg.lookup(namespace)
	if !ok {
		return nil, fmt.Errorf("宿主模块 %q 未注册", namespace)
	}
	if !s.allowed(m) {
		return nil, fmt.Errorf("宿主模块 %q 未被清单 host 白名单授权", namespace)
	}
	inst, err := s.instance(m)
	if err != nil {
		return nil, err
	}
	if call.PluginID == "" {
		call.PluginID = s.consumer.PluginID
	}
	if call.Services == nil {
		call.Services = s.lookup
	}
	return inst.Call(ctx, call, method, payload)
}

func (s *Session) instance(m HostModule) (Instance, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, errors.New("pluginhost: 会话已关闭(消费插件已卸载)")
	}
	if inst, ok := s.instances[m.Namespace()]; ok {
		return inst, nil
	}
	inst, err := m.NewInstance(s.consumer)
	if err != nil {
		return nil, fmt.Errorf("pluginhost: 模块 %q 实例化失败: %w", m.Namespace(), err)
	}
	if inst == nil {
		return nil, fmt.Errorf("pluginhost: 模块 %q 返回 nil 实例", m.Namespace())
	}
	s.instances[m.Namespace()] = inst
	return inst, nil
}

// Close 释放本会话建过的全部实例(消费插件卸载时调用),幂等。
func (s *Session) Close(ctx context.Context) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	instances := s.instances
	s.instances = map[string]Instance{}
	s.mu.Unlock()

	names := make([]string, 0, len(instances))
	for ns := range instances {
		names = append(names, ns)
	}
	sort.Strings(names)
	var errs []error
	for _, ns := range names {
		if err := instances[ns].Dispose(ctx); err != nil {
			errs = append(errs, fmt.Errorf("pluginhost: 模块 %q 释放失败: %w", ns, err))
		}
	}
	return errors.Join(errs...)
}
