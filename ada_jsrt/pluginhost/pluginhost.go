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

// CallInfo 是单次 dispatch 的机制信息:谁在调、属于哪个会话、
// 以什么主体。业务归因(轮次、工具范围等)不进这里,由贡献者从
// ctx 或自己的服务链补全。
type CallInfo struct {
	PluginID  string
	SessionID string
	Principal string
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

// OptInModule 是可选接口:声明该命名空间在清单未声明 host 时
// 也不默认开放(新能力 opt-in,旧插件不自动继承)。
type OptInModule interface {
	OptIn() bool
}

// Module 是 HostModule 的函数式适配器,供贡献者少写样板。
type Module struct {
	NS     string
	ShimJS string
	// OptInNamespace 为 true 时,清单未声明 host 的插件拿不到本模块。
	OptInNamespace bool
	New            func(consumer Consumer) (Instance, error)
}

func (m Module) Namespace() string { return m.NS }
func (m Module) Shim() string      { return m.ShimJS }
func (m Module) OptIn() bool       { return m.OptInNamespace }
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
//   - allow 为 nil(未声明):旧行为全部开放,opt-in 命名空间除外;
//   - 含 "*":全部开放(含 opt-in);
//   - 显式列表(含空):只开放列出的。
func Allowed(allow []string, namespace string, optIn bool) bool {
	if allow == nil {
		return !optIn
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

	mu        sync.Mutex
	instances map[string]Instance
	closed    bool
}

// Open 为消费插件开一个会话。allow 是清单 host 白名单(nil=未声明)。
func (r *Registry) Open(consumer Consumer, allow []string) *Session {
	return &Session{
		reg: r, consumer: consumer, allow: allow,
		instances: map[string]Instance{},
	}
}

// Modules 返回本会话可导入的 ada:* 模块 shim(命名空间 → 源码),
// 已按白名单裁剪:未授权模块不进入模块表,静态 import 直接失败。
func (s *Session) Modules() map[string]string {
	out := map[string]string{}
	for _, ns := range s.reg.Namespaces() {
		m, ok := s.reg.lookup(ns)
		if !ok || !s.allowed(m) {
			continue
		}
		out["ada:"+ns] = m.Shim()
	}
	return out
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
