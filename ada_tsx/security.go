package tsx

// Security surface for running third-party plugin TSX (ada_tsx fork of
// mygo-tsx; upstream assumed the app's own trusted sources). Everything
// here is deny-by-default and explicitly granted by the Go host:
//
//   - a default per-realm memory cap (Options.MemoryLimit) and a default
//     per-turn execution timeout (Security.ExecTimeout), enforced with
//     moejs realm Interrupt so a dead loop is stopped, including by Close;
//   - dynamic code generation (eval, the Function family) disabled unless
//     Security.AllowDynamicCode is set (moejs DisableDynamicCode);
//   - host capabilities (clipboard, openURL, onShortcut, setTheme, toast,
//     announce) stubbed to throw unless granted in Security.Capabilities;
//   - BindOnly method-level allowlists for Go services (bridge.go), and
//     BindDispatch with a Go-side-bound CallerIdentity the plugin cannot
//     forge from JavaScript (below);
//   - module paths contained in the plugin root (internal/tsxbc/path.go).
//
// The host remains responsible for what it binds: Bind/Func expose exactly
// what the host passes, and a bound Go function runs with host privileges.

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/MoeForge/moejs/engine"
	"github.com/issueye/ada_tsx/internal/tsxbc"
)

// DefaultMemoryLimit caps a plugin realm's retained+allocated JS memory
// when Options.MemoryLimit is 0. A negative MemoryLimit removes the cap
// (trusted first-party code only).
const DefaultMemoryLimit int64 = 64 << 20

// DefaultExecTimeout bounds one top-level turn of plugin JavaScript
// (module evaluation, an exported call, an event/timer/effect callback and
// the promise jobs it drains) when Security.ExecTimeout is 0. A negative
// ExecTimeout removes the bound (trusted first-party code only). Time a
// turn spends waiting on async Go calls is not counted: the budget covers
// synchronous JS execution, and each promise continuation gets a fresh
// turn when it runs.
const DefaultExecTimeout = 5 * time.Second

// DefaultSoftBudget 是流畅预算(卡顿修复批5):一轮同步 JS 超过
// 它即经 Security.OnSlow 明示「慢插件」,但不打断——打断只在
// ExecTimeout 硬上限发生,降级为该组件错误占位,宿主与工具
// 不受影响(不停轮口径)。50ms 约 3 帧:正常渲染/回调远低于
// 它,超了就是用户能感知的掉帧。
const DefaultSoftBudget = 50 * time.Millisecond

// SlowTurn 是一轮超流畅预算的报告:Budget 为预算,Elapsed 为
// 报告时刻已跑时长(至少 Budget)。OnSlow 在定时器 goroutine
// 调用,宿主须自行投递回 UI 线程再碰界面。
type SlowTurn struct {
	Budget  time.Duration
	Elapsed time.Duration
}

var (
	// ErrExecTimeout is delivered (via moejs *engine.InterruptedError,
	// which unwraps to it) when a turn exceeds Security.ExecTimeout.
	ErrExecTimeout = errors.New("tsx: plugin execution timed out")
	// ErrSessionClosed is delivered to JavaScript still running when its
	// session (or the whole App) is closed.
	ErrSessionClosed = errors.New("tsx: session closed")
	// ErrCapabilityDenied is thrown to JavaScript that uses a host
	// capability the host did not grant, and returned by dispatch when
	// the authorizer refuses a method.
	ErrCapabilityDenied = errors.New("tsx: capability not granted")
	// ErrModulePathEscape reports a module path resolving outside the
	// plugin root.
	ErrModulePathEscape = tsxbc.ErrModulePathEscape
)

// Capabilities grants host capabilities to plugin code. The zero value
// grants nothing: the corresponding "mygo/ui" / "mygo/app" exports stay
// importable (so module linking does not break) but throw
// ErrCapabilityDenied when called, and a <Link url> renders without a
// click handler. Grant per plugin, at the level its manifest declared.
type Capabilities struct {
	// Clipboard allows clipboard.read / clipboard.write.
	Clipboard bool
	// OpenURL allows openURL() and clickable <Link url/href>.
	OpenURL bool
	// Shortcut allows onShortcut() global key bindings.
	Shortcut bool
	// Theme allows setTheme(). useTheme() (reading light/dark) is always
	// allowed: it reveals nothing beyond the current appearance.
	Theme bool
	// Toast allows toast() / toastAction().
	Toast bool
	// Announce allows announce() (screen-reader announcements).
	Announce bool
}

// Security configures the plugin sandbox of an App. The zero value is the
// safe default: default memory cap, default exec timeout, no dynamic
// code, no host capabilities.
type Security struct {
	// ExecTimeout bounds one synchronous turn of plugin JS; 0 means
	// DefaultExecTimeout, negative means unbounded.
	ExecTimeout time.Duration
	// SoftBudget 是流畅预算:一轮同步 JS 超过它经 OnSlow 明示
	// 但不打断;0 means DefaultSoftBudget, negative 关闭明示。
	SoftBudget time.Duration
	// OnSlow 收到超流畅预算的轮次报告(每轮至多一次,定时器
	// goroutine 调用)。nil 时不报告。
	OnSlow func(SlowTurn)
	// AllowDynamicCode permits eval and the Function / GeneratorFunction /
	// AsyncFunction constructors inside plugin code. Off by default:
	// plugin code is compiled ahead of time, so runtime code generation
	// only serves obfuscation. (The host's own App.Eval is unaffected;
	// it compiles on the Go side.)
	AllowDynamicCode bool
	// Capabilities grants host capabilities; see Capabilities.
	Capabilities Capabilities
	// Limits bounds mounted nodes, handlers, subscriptions and
	// timers per session; see Limits. Zero fields take defaults.
	Limits Limits
}

// Limits bounds per-session resource counts for plugin code. A zero
// field takes the default below; a negative field removes that bound
// (trusted first-party code only). Exceeding a bound throws
// ErrLimitExceeded to JavaScript instead of growing without limit:
// a plugin that renders 100k rows or leaks timers must fail visibly
// in its own slot, not take the host window with it.
type Limits struct {
	// MaxNodes bounds JSX nodes mounted at once in one session
	// (counted at __mount, released on reactive cleanup; headless
	// sessions without a UI scope count cumulatively).
	MaxNodes int
	// MaxHandlers bounds live handlers: onEvent listeners,
	// onShortcut bindings and callback props (onClick & friends).
	MaxHandlers int
	// MaxSubscriptions bounds live onEvent subscriptions.
	MaxSubscriptions int
	// MaxTimers bounds live setTimeout/setInterval timers.
	MaxTimers int
}

// Default per-session limits when Security.Limits fields are zero.
const (
	DefaultMaxNodes         = 20000
	DefaultMaxHandlers      = 4000
	DefaultMaxSubscriptions = 512
	DefaultMaxTimers        = 512
)

// ErrLimitExceeded is thrown to JavaScript that exceeds a Limits bound.
var ErrLimitExceeded = errors.New("tsx: plugin resource limit exceeded")

func limitOr(v, def int) int {
	if v == 0 {
		return def
	}
	return v
}

func (l Limits) maxNodes() int         { return limitOr(l.MaxNodes, DefaultMaxNodes) }
func (l Limits) maxHandlers() int      { return limitOr(l.MaxHandlers, DefaultMaxHandlers) }
func (l Limits) maxSubscriptions() int { return limitOr(l.MaxSubscriptions, DefaultMaxSubscriptions) }
func (l Limits) maxTimers() int        { return limitOr(l.MaxTimers, DefaultMaxTimers) }

// acquire counts one live resource against max (negative = unbounded)
// and returns its release func. The counter lives on the session.
func (s *session) acquire(counter *int, max int, what string) (func(), error) {
	s.limitMu.Lock()
	defer s.limitMu.Unlock()
	if max >= 0 && *counter >= max {
		return nil, fmt.Errorf("%w: %s (max %d per session)", ErrLimitExceeded, what, max)
	}
	*counter++
	released := false
	return func() {
		s.limitMu.Lock()
		defer s.limitMu.Unlock()
		if !released {
			released = true
			*counter--
		}
	}, nil
}

func (s *session) acquireNode() (func(), error) {
	return s.acquire(&s.limitNodes, s.app.opts.Security.Limits.maxNodes(), "mounted nodes")
}

func (s *session) acquireHandler() (func(), error) {
	return s.acquire(&s.limitHandlers, s.app.opts.Security.Limits.maxHandlers(), "handlers")
}

func (s *session) acquireSubscription() (func(), error) {
	return s.acquire(&s.limitSubs, s.app.opts.Security.Limits.maxSubscriptions(), "event subscriptions")
}

// checkTimerBound reports whether one more live timer fits. Timers
// are counted by the timers map itself (entries are removed on fire
// and on clear), so no separate counter can drift from reality.
func (s *session) checkTimerBound() error {
	max := s.app.opts.Security.Limits.maxTimers()
	if max < 0 {
		return nil
	}
	s.timerMu.Lock()
	defer s.timerMu.Unlock()
	if len(s.timers) >= max {
		return fmt.Errorf("%w: timers (max %d per session)", ErrLimitExceeded, max)
	}
	return nil
}

func (s Security) execTimeout() time.Duration {
	if s.ExecTimeout == 0 {
		return DefaultExecTimeout
	}
	return s.ExecTimeout
}

func (s Security) softBudget() time.Duration {
	if s.SoftBudget == 0 {
		return DefaultSoftBudget
	}
	return s.SoftBudget
}

func (o Options) effectiveMemoryLimit() int64 {
	if o.MemoryLimit == 0 {
		return DefaultMemoryLimit
	}
	if o.MemoryLimit < 0 {
		return 0 // moejs: 0 = no limit
	}
	return o.MemoryLimit
}

// --- Execution guard: per-turn timeout via realm Interrupt ---

// enterExec marks entry into plugin JS execution and returns the exit
// func. Only the outermost entry arms the timers; nested entries
// (a component mounting inside a handler, an effect inside a call) share
// the turn's budget. 两档(批5):流畅预算 SoftBudget 到期只经
// OnSlow 明示不打断;硬上限 ExecTimeout 到期 Interrupt 降级
// 该轮(组件错误占位),宿主不停轮。On outermost exit the timers
// are disarmed and any interrupt delivered is cleared so the next
// turn starts clean — unless the session closed meanwhile, in
// which case the interrupt stays and the realm remains stopped.
func (s *session) enterExec() func() {
	sec := s.app.opts.Security
	return s.enterExecBudget(sec.execTimeout(), sec.softBudget(), sec.OnSlow)
}

// enterExecLoad 是模块装载专用预算:大包解析/求值不按交互轮次
// 硬上限打断(慢机器上 1s 不够装载),硬上限取 max(ExecTimeout,
// 5s),且不报流畅预算——装载慢只在装载期一次性,明示走装载
// 错误/日志,不冒充运行期慢插件。
func (s *session) enterExecLoad() func() {
	hard := s.app.opts.Security.execTimeout()
	if hard >= 0 && hard < 5*time.Second {
		hard = 5 * time.Second
	}
	return s.enterExecBudget(hard, -1, nil)
}

func (s *session) enterExecBudget(timeout, soft time.Duration, onSlow func(SlowTurn)) func() {
	if timeout < 0 && (soft < 0 || onSlow == nil) {
		return func() {}
	}
	s.execMu.Lock()
	s.execDepth++
	if s.execDepth == 1 {
		s.execGen++
		gen := s.execGen
		s.execStart = time.Now()
		start := s.execStart
		if soft >= 0 && onSlow != nil && (timeout < 0 || soft < timeout) {
			s.softTimer = time.AfterFunc(soft, func() {
				s.execMu.Lock()
				live := s.execGen == gen && s.execDepth > 0 && !s.isClosed()
				s.execMu.Unlock()
				if live {
					onSlow(SlowTurn{Budget: soft, Elapsed: time.Since(start)})
				}
			})
		}
		if timeout >= 0 {
			s.execTimer = time.AfterFunc(timeout, func() {
				s.execMu.Lock()
				defer s.execMu.Unlock()
				// Fire only if this turn is still the armed one: exit
				// invalidates the generation under the same lock, so a
				// timer racing the end of a turn cannot interrupt the
				// next one.
				if s.execGen == gen && s.execDepth > 0 && !s.isClosed() {
					s.r.Interrupt(fmt.Errorf("%w after %s", ErrExecTimeout, timeout))
				}
			})
		}
	}
	s.execMu.Unlock()
	return func() {
		s.execMu.Lock()
		s.execDepth--
		if s.execDepth == 0 {
			s.execGen++
			if s.execTimer != nil {
				s.execTimer.Stop()
				s.execTimer = nil
			}
			if s.softTimer != nil {
				s.softTimer.Stop()
				s.softTimer = nil
			}
			if !s.isClosed() {
				s.r.ClearInterrupt()
			}
		}
		s.execMu.Unlock()
	}
}

// --- Capability stubs ---

// capFunc returns fn when granted, else a stub that throws
// ErrCapabilityDenied naming the capability, so plugin authors see an
// actionable error instead of a missing export.
func (s *session) capFunc(name string, granted bool, fn engine.NativeFunc) engine.NativeFunc {
	if granted {
		return fn
	}
	return func(_ *engine.Realm, _ engine.Value, _ []engine.Value) (engine.Value, error) {
		return engine.Undefined(), fmt.Errorf("%w: %s (grant it via Options.Security.Capabilities)", ErrCapabilityDenied, name)
	}
}

// --- Dispatch with a Go-side-bound caller identity ---

// CallerIdentity identifies the plugin on whose behalf a dispatch runs.
// It is created by the Go host and captured in the BindDispatch closure;
// JavaScript never sees it and cannot supply or alter it — a "caller" or
// "pluginId" field in JS arguments is just data for the method, never the
// identity the host checks. The zero value is invalid and BindDispatch
// refuses it.
type CallerIdentity struct {
	pluginID string
}

// NewCallerIdentity binds an identity for pluginID. Host-side only: call
// it with the id from the plugin's verified manifest, not with anything
// the plugin itself supplied at runtime.
func NewCallerIdentity(pluginID string) CallerIdentity {
	return CallerIdentity{pluginID: pluginID}
}

// PluginID returns the bound plugin id ("" for the zero value).
func (c CallerIdentity) PluginID() string { return c.pluginID }

// Valid reports whether the identity was bound by the host.
func (c CallerIdentity) Valid() bool { return c.pluginID != "" }

// DispatchFunc handles one host-service call from plugin code. caller is
// the identity bound at BindDispatch time; method and args come from
// JavaScript and are untrusted. ctx cancels when the session closes.
// The result is converted back to JS; an error rejects the promise.
// DispatchFunc runs on its own goroutine, never the UI thread.
type DispatchFunc func(ctx context.Context, caller CallerIdentity, method string, args []any) (any, error)

// DispatchAuthorizer re-checks one dispatch on the Go side before it
// runs — the seam where the host applies the plugin's declared
// ui.capabilities allowlist to (caller, method). Returning false rejects
// the call with ErrCapabilityDenied and DispatchFunc is not invoked.
type DispatchAuthorizer func(caller CallerIdentity, method string) bool

// DispatchOptions tunes BindDispatch.
type DispatchOptions struct {
	// Authorize, when set, must approve every (caller, method) pair.
	// When nil, every method the plugin names reaches DispatchFunc,
	// which must then do its own checking.
	Authorize DispatchAuthorizer
}

// BindDispatch exposes a host-service dispatch to plugin code as
// `import { name } from "mygo/go"` with one method:
//
//	await name.dispatch("service.method", arg1, ...)
//
// returning a Promise. The caller identity is bound here, on the Go side,
// per App (one App per plugin), so the host can re-verify it against the
// plugin's declared capabilities on every call without trusting any
// JavaScript-supplied identity. Panics on an empty name, an invalid
// caller, or a nil handler: those are host bugs and must fail loud rather
// than expose an unauthenticated dispatch.
func (a *App) BindDispatch(name string, caller CallerIdentity, fn DispatchFunc, opts ...DispatchOptions) *App {
	if name == "" {
		panic("tsx: BindDispatch requires a name")
	}
	if !caller.Valid() {
		panic("tsx: BindDispatch requires a caller identity bound by the host (NewCallerIdentity)")
	}
	if fn == nil {
		panic("tsx: BindDispatch requires a handler")
	}
	var authorize DispatchAuthorizer
	if len(opts) > 0 {
		authorize = opts[0].Authorize
	}
	bc := &boundCallable{
		name:     "dispatch",
		goName:   "Dispatch",
		async:    true,
		variadic: true,
		params:   []reflect.Type{reflect.TypeFor[string](), reflect.TypeFor[[]any]()},
		result:   reflect.TypeFor[any](),
		dispatch: true,
		fast: func(s *session, args []engine.Value) (engine.Value, error) {
			return s.dispatchCall(caller, authorize, fn, args)
		},
	}
	bs := &boundService{name: name, methods: []*boundCallable{bc}}
	defer a.bound() // after the unlock
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.services == nil {
		a.services = make(map[string]*boundService)
	}
	if _, exists := a.services[name]; exists {
		panic(fmt.Sprintf("tsx: service %q already bound", name))
	}
	a.services[name] = bs
	a.serviceOrder = append(a.serviceOrder, name)
	a.goModDirty = true
	return a
}

func (s *session) dispatchCall(caller CallerIdentity, authorize DispatchAuthorizer, fn DispatchFunc, args []engine.Value) (engine.Value, error) {
	if len(args) == 0 || !args[0].IsString() {
		return engine.Undefined(), errors.New("tsx: dispatch(method, ...args) requires a method string")
	}
	method := valueToString(s.r, args[0])
	if method == "" {
		return engine.Undefined(), errors.New("tsx: dispatch method must not be empty")
	}
	if authorize != nil && !authorize(caller, method) {
		return engine.Undefined(), fmt.Errorf("%w: %s may not call %q", ErrCapabilityDenied, caller.PluginID(), method)
	}
	converted := make([]any, 0, len(args)-1)
	for _, arg := range args[1:] {
		v, err := s.r.ToGoStrict(arg)
		if err != nil {
			return engine.Undefined(), fmt.Errorf("tsx: dispatch %q argument: %w", method, err)
		}
		converted = append(converted, v)
	}
	pObj := s.r.NewHostPromise()
	s.pendingAsync.Go(func() {
		var result any
		var callErr error
		func() {
			defer func() {
				if rec := recover(); rec != nil {
					callErr = fmt.Errorf("tsx: panic in dispatch %q: %v", method, rec)
				}
			}()
			result, callErr = fn(s.ctx, caller, method, converted)
		}()
		s.post(func() {
			if callErr != nil {
				_ = s.settlePromise(pObj, jsString(callErr.Error()), true)
				return
			}
			val, err := goToJS(s.r, result)
			if err != nil {
				_ = s.settlePromise(pObj, jsString(err.Error()), true)
				return
			}
			_ = s.settlePromise(pObj, val, false)
		})
	})
	return engine.ObjectValue(pObj), nil
}

// --- Method-level allowlists for Bind ---

// BindOnly is Bind with a method-level allowlist: only the named exported
// methods (Go name "Greet" or JS name "greet") are exposed to plugin
// code; every other method is invisible, as if it did not exist. Use it
// whenever the service object has methods the plugin must not reach.
// Panics on an empty allowlist or a name that matches no method, so a
// typo cannot silently expose nothing — or, worse, be mistaken for
// protection while Bind exposes everything.
func (a *App) BindOnly(svc any, methods ...string) *App {
	if err := a.bindServiceAllow("", svc, false, nonNilMethods(methods)); err != nil {
		panic(err)
	}
	return a
}

// BindAsOnly is BindOnly under an explicit module export name.
func (a *App) BindAsOnly(name string, svc any, methods ...string) *App {
	if err := a.bindServiceAllow(name, svc, false, nonNilMethods(methods)); err != nil {
		panic(err)
	}
	return a
}

// BindAsyncOnly is BindOnly with every allowed method exposed as an
// async Promise-returning function, like BindAsync.
func (a *App) BindAsyncOnly(svc any, methods ...string) *App {
	if err := a.bindServiceAllow("", svc, true, nonNilMethods(methods)); err != nil {
		panic(err)
	}
	return a
}

// nonNilMethods keeps an empty BindOnly allowlist empty-but-present, so
// it is rejected instead of being read as Bind's "expose all" nil.
func nonNilMethods(methods []string) []string {
	if methods == nil {
		return []string{}
	}
	return methods
}

// allowlistSet validates a BindOnly allowlist against the service's
// exported methods and returns the set of JS names to expose.
func allowlistSet(serviceName string, t reflect.Type, methods []string) (map[string]bool, error) {
	if len(methods) == 0 {
		return nil, fmt.Errorf("tsx: BindOnly %s requires at least one method name (use Bind to expose all methods of a trusted service)", serviceName)
	}
	byName := make(map[string]string) // Go or JS name -> JS name
	for i := 0; i < t.NumMethod(); i++ {
		m := t.Method(i)
		if !m.IsExported() {
			continue
		}
		js := camelCase(m.Name)
		byName[m.Name] = js
		byName[js] = js
	}
	allowed := make(map[string]bool, len(methods))
	for _, name := range methods {
		js, ok := byName[name]
		if !ok {
			return nil, fmt.Errorf("tsx: BindOnly %s: no exported method %q (have %s)", serviceName, name, strings.Join(sortedKeys(byName), ", "))
		}
		allowed[js] = true
	}
	return allowed, nil
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
