package tsx

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"unicode"

	"github.com/MoeForge/moejs/engine"
	"github.com/egoist/mygo/ui"
)

var (
	contextType = reflect.TypeFor[context.Context]()
	errorType   = reflect.TypeFor[error]()
)

// boundService holds a pre-analyzed Go service struct and its exported methods.
type boundService struct {
	name    string
	typ     reflect.Type
	methods []*boundCallable
}

// boundCallable represents a Go function or method exposed to JavaScript.
type boundCallable struct {
	name     string // JS name (camelCase for methods, exact for standalone funcs)
	goName   string // Go method name (for .d.ts generation)
	async    bool   // true when first param is context.Context or explicitly async
	hasCtx   bool
	native   engine.NativeFunc // optional direct fast-path NativeFunc
	fast     func(s *session, args []engine.Value) (engine.Value, error)
	fn       reflect.Value
	fnType   reflect.Type
	params   []reflect.Type
	variadic bool
	result   reflect.Type
	hasErr   bool
	dispatch bool // BindDispatch: d.ts signature is (method, ...args) => Promise<any>
}

// boundSignal bridges a Go *ui.Signal[T] directly into moejs so Go and TSX
// share the exact same reactive signal node with zero IPC.
type boundSignal struct {
	name   string
	goType reflect.Type
	get    func(r *engine.Realm) (engine.Value, error)
	set    func(r *engine.Realm, v engine.Value) error
	update func(r *engine.Realm, fn *engine.Object) error
}

// Bind exposes all exported methods of each Go service to TypeScript under
// "mygo/go" (and globalThis.go). For plugin code prefer BindOnly: Bind
// exposes every exported method, including ones added to the service
// later.
//
// Methods without a leading context.Context parameter run synchronously at
// near-Go speed (~sub-microsecond overhead). Methods taking context.Context as
// their first parameter run on a goroutine and return a JS Promise that settles
// on the UI main thread and cancels if the window closes.
func (a *App) Bind(services ...any) *App {
	for _, svc := range services {
		if err := a.bindServiceAllow("", svc, false, nil); err != nil {
			panic(err)
		}
	}
	return a
}

// BindAs exposes a Go service under an explicit module export name.
func (a *App) BindAs(name string, svc any) *App {
	if err := a.bindServiceAllow(name, svc, false, nil); err != nil {
		panic(err)
	}
	return a
}

// BindAsync exposes all exported methods of each Go service as non-blocking
// async Promise-returning functions (even those without context.Context).
func (a *App) BindAsync(services ...any) *App {
	for _, svc := range services {
		if err := a.bindServiceAllow("", svc, true, nil); err != nil {
			panic(err)
		}
	}
	return a
}

// bindServiceAllow binds a service; a non-nil allowlist (BindOnly)
// restricts exposure to the named methods.
func (a *App) bindServiceAllow(name string, svc any, forceAsync bool, allowlist []string) error {
	v := reflect.ValueOf(svc)
	if !v.IsValid() {
		return errors.New("tsx: cannot bind nil service")
	}
	t := v.Type()
	base := t
	if base.Kind() == reflect.Pointer {
		base = base.Elem()
	}
	if name == "" {
		name = base.Name()
	}
	if name == "" {
		return errors.New("tsx: unnamed service type; use BindAs")
	}

	var allowed map[string]bool
	if allowlist != nil {
		var err error
		allowed, err = allowlistSet(name, t, allowlist)
		if err != nil {
			return err
		}
	}
	bs := &boundService{name: name, typ: t}
	for i := 0; i < t.NumMethod(); i++ {
		m := t.Method(i)
		if !m.IsExported() {
			continue
		}
		if allowed != nil && !allowed[camelCase(m.Name)] {
			continue // not allowlisted: invisible to plugin code
		}
		mv := v.Method(i)
		bc, err := analyzeCallable(camelCase(m.Name), m.Name, mv, forceAsync)
		if err != nil {
			return fmt.Errorf("tsx: %s.%s: %w", name, m.Name, err)
		}
		bs.methods = append(bs.methods, bc)
	}

	defer a.bound() // after the unlock
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.services == nil {
		a.services = make(map[string]*boundService)
	}
	if _, exists := a.services[name]; exists {
		return fmt.Errorf("tsx: service %q already bound", name)
	}
	a.services[name] = bs
	a.serviceOrder = append(a.serviceOrder, name)
	a.goModDirty = true
	return nil
}

// Func binds a standalone Go function to "mygo/go" under name.
//
// Pass a moejs.NativeFunc for the absolute lowest overhead, or any Go function
// (common signatures use zero-reflection fast paths; functions taking
// context.Context as their first argument run asynchronously on a goroutine
// and return a JS Promise).
func (a *App) Func(name string, fn any) *App {
	if err := a.bindFunc(name, fn, false); err != nil {
		panic(err)
	}
	return a
}

// AsyncFunc binds a standalone Go function to run on a goroutine and return a
// JS Promise.
func (a *App) AsyncFunc(name string, fn any) *App {
	if err := a.bindFunc(name, fn, true); err != nil {
		panic(err)
	}
	return a
}

func (a *App) bindFunc(name string, fn any, forceAsync bool) error {
	if name == "" {
		return errors.New("tsx: function name cannot be empty")
	}
	if fn == nil {
		return fmt.Errorf("tsx: cannot bind nil function %q", name)
	}
	var bc *boundCallable
	if nf, ok := fn.(engine.NativeFunc); ok && !forceAsync {
		bc = &boundCallable{
			name:   name,
			goName: name,
			native: nf,
		}
	} else if fast := fastFuncDispatcher(fn); fast != nil && !forceAsync {
		rv := reflect.ValueOf(fn)
		var err error
		bc, err = analyzeCallable(name, name, rv, false)
		if err != nil {
			return err
		}
		bc.fast = fast
	} else {
		rv := reflect.ValueOf(fn)
		if rv.Kind() != reflect.Func {
			return fmt.Errorf("tsx: Func %q expects a function, got %T", name, fn)
		}
		var err error
		bc, err = analyzeCallable(name, name, rv, forceAsync)
		if err != nil {
			return err
		}
	}

	defer a.bound() // after the unlock
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.funcs == nil {
		a.funcs = make(map[string]*boundCallable)
	}
	if _, exists := a.funcs[name]; !exists {
		a.funcOrder = append(a.funcOrder, name)
	}
	a.funcs[name] = bc
	a.goModDirty = true
	return nil
}

// BindFunc0 registers a zero-argument Go function with zero reflection overhead.
func BindFunc0[R any](a *App, name string, fn func() R) *App {
	defer a.bound() // after the unlock
	a.mu.Lock()
	defer a.mu.Unlock()
	a.registerFastFuncLocked(name, reflect.TypeOf(fn), func(s *session, _ []engine.Value) (engine.Value, error) {
		return goToJS(s.r, fn())
	})
	return a
}

// BindFunc1 registers a 1-argument Go function with zero reflection overhead.
func BindFunc1[A, R any](a *App, name string, fn func(A) R) *App {
	defer a.bound() // after the unlock
	a.mu.Lock()
	defer a.mu.Unlock()
	a.registerFastFuncLocked(name, reflect.TypeOf(fn), func(s *session, args []engine.Value) (engine.Value, error) {
		var arg0 engine.Value = engine.Undefined()
		if len(args) > 0 {
			arg0 = args[0]
		}
		a0, err := jsToGoTyped[A](s.r, arg0)
		if err != nil {
			return engine.Undefined(), err
		}
		return goToJS(s.r, fn(a0))
	})
	return a
}

// BindFunc2 registers a 2-argument Go function with zero reflection overhead.
func BindFunc2[A, B, R any](a *App, name string, fn func(A, B) R) *App {
	defer a.bound() // after the unlock
	a.mu.Lock()
	defer a.mu.Unlock()
	a.registerFastFuncLocked(name, reflect.TypeOf(fn), func(s *session, args []engine.Value) (engine.Value, error) {
		a0, err := jsToGoTyped[A](s.r, engine.Arg(args, 0))
		if err != nil {
			return engine.Undefined(), err
		}
		a1, err := jsToGoTyped[B](s.r, engine.Arg(args, 1))
		if err != nil {
			return engine.Undefined(), err
		}
		return goToJS(s.r, fn(a0, a1))
	})
	return a
}

// BindFuncErr1 registers a 1-argument Go function returning (R, error) with zero reflection overhead.
func BindFuncErr1[A, R any](a *App, name string, fn func(A) (R, error)) *App {
	defer a.bound() // after the unlock
	a.mu.Lock()
	defer a.mu.Unlock()
	a.registerFastFuncLocked(name, reflect.TypeOf(fn), func(s *session, args []engine.Value) (engine.Value, error) {
		a0, err := jsToGoTyped[A](s.r, engine.Arg(args, 0))
		if err != nil {
			return engine.Undefined(), err
		}
		res, err := fn(a0)
		if err != nil {
			return engine.Undefined(), err
		}
		return goToJS(s.r, res)
	})
	return a
}

// BindFuncErr2 registers a 2-argument Go function returning (R, error) with zero reflection overhead.
func BindFuncErr2[A, B, R any](a *App, name string, fn func(A, B) (R, error)) *App {
	defer a.bound() // after the unlock
	a.mu.Lock()
	defer a.mu.Unlock()
	a.registerFastFuncLocked(name, reflect.TypeOf(fn), func(s *session, args []engine.Value) (engine.Value, error) {
		a0, err := jsToGoTyped[A](s.r, engine.Arg(args, 0))
		if err != nil {
			return engine.Undefined(), err
		}
		a1, err := jsToGoTyped[B](s.r, engine.Arg(args, 1))
		if err != nil {
			return engine.Undefined(), err
		}
		res, err := fn(a0, a1)
		if err != nil {
			return engine.Undefined(), err
		}
		return goToJS(s.r, res)
	})
	return a
}

func (a *App) registerFastFuncLocked(name string, fnType reflect.Type, fast func(s *session, args []engine.Value) (engine.Value, error)) {
	bc := &boundCallable{
		name:   name,
		goName: name,
		fast:   fast,
		fnType: fnType,
	}
	for i := 0; i < fnType.NumIn(); i++ {
		bc.params = append(bc.params, fnType.In(i))
	}
	if fnType.NumOut() >= 1 {
		if fnType.Out(0) == errorType {
			bc.hasErr = true
		} else {
			bc.result = fnType.Out(0)
			if fnType.NumOut() == 2 && fnType.Out(1) == errorType {
				bc.hasErr = true
			}
		}
	}
	if a.funcs == nil {
		a.funcs = make(map[string]*boundCallable)
	}
	if _, exists := a.funcs[name]; !exists {
		a.funcOrder = append(a.funcOrder, name)
	}
	a.funcs[name] = bc
	a.goModDirty = true
}

// BindSignal exposes a Go *ui.Signal[T] to TSX so Go and TSX read and write
// the exact same reactive signal with zero IPC overhead.
//
// In TSX:
//
//	import { useSignal } from "mygo/go"
//	const [count, setCount] = useSignal<number>("count")
func BindSignal[T comparable](a *App, name string, sig *ui.Signal[T]) *App {
	if name == "" {
		panic("tsx: signal name cannot be empty")
	}
	if sig == nil {
		panic("tsx: cannot bind nil signal")
	}
	bs := &boundSignal{
		name:   name,
		goType: reflect.TypeFor[T](),
		get: func(r *engine.Realm) (engine.Value, error) {
			return goToJS(r, sig.Get())
		},
		set: func(r *engine.Realm, v engine.Value) error {
			gv, err := jsToGoTyped[T](r, v)
			if err != nil {
				return err
			}
			sig.Set(gv)
			return nil
		},
		update: func(r *engine.Realm, fn *engine.Object) error {
			cur := ui.Untrack(sig.Get)
			curJS, err := goToJS(r, cur)
			if err != nil {
				return err
			}
			nextJS, err := r.CallObject(fn, engine.Undefined(), []engine.Value{curJS})
			if err != nil {
				return err
			}
			gv, err := jsToGoTyped[T](r, nextJS)
			if err != nil {
				return err
			}
			sig.Set(gv)
			return nil
		},
	}

	defer a.bound() // after the unlock
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.signals == nil {
		a.signals = make(map[string]*boundSignal)
	}
	if _, exists := a.signals[name]; !exists {
		a.signalOrder = append(a.signalOrder, name)
	}
	a.signals[name] = bs
	if name == "theme" {
		if sig, ok := any(sig).(*ui.Signal[string]); ok {
			a.themeSig = sig
		}
	}
	a.goModDirty = true
	return a
}

// Emit sends an event to all TSX `onEvent(event, handler)` subscribers across
// all active sessions. Safe to call from any goroutine.
func (a *App) Emit(event string, payload any) {
	a.mu.RLock()
	sessions := make([]*session, 0, len(a.sessions))
	for s := range a.sessions {
		sessions = append(sessions, s)
	}
	a.mu.RUnlock()

	for _, s := range sessions {
		sess := s
		sess.post(func() {
			sess.dispatchEvent(event, payload)
		})
	}
}

// On subscribes in Go to events emitted from TSX via `emit(event, payload)`.
// Returns an unsubscribe function.
func (a *App) On(event string, fn func(payload any)) func() {
	a.mu.Lock()
	if a.eventHandlers == nil {
		a.eventHandlers = make(map[string]map[int]func(any))
	}
	if a.eventHandlers[event] == nil {
		a.eventHandlers[event] = make(map[int]func(any))
	}
	a.nextEventID++
	id := a.nextEventID
	a.eventHandlers[event][id] = fn
	a.mu.Unlock()

	return func() {
		a.mu.Lock()
		if m := a.eventHandlers[event]; m != nil {
			delete(m, id)
		}
		a.mu.Unlock()
	}
}

func (a *App) notifyGoListeners(event string, payload any) {
	a.mu.RLock()
	m := a.eventHandlers[event]
	if len(m) == 0 {
		a.mu.RUnlock()
		return
	}
	fns := make([]func(any), 0, len(m))
	for _, fn := range m {
		fns = append(fns, fn)
	}
	a.mu.RUnlock()

	for _, fn := range fns {
		fn(payload)
	}
}

func fastFuncDispatcher(fn any) func(s *session, args []engine.Value) (engine.Value, error) {
	switch f := fn.(type) {
	case func():
		return func(_ *session, _ []engine.Value) (engine.Value, error) {
			f()
			return engine.Undefined(), nil
		}
	case func() error:
		return func(_ *session, _ []engine.Value) (engine.Value, error) {
			return engine.Undefined(), f()
		}
	case func() string:
		return func(_ *session, _ []engine.Value) (engine.Value, error) {
			return jsString(f()), nil
		}
	case func() int:
		return func(_ *session, _ []engine.Value) (engine.Value, error) {
			return engine.Int64Value(int64(f())), nil
		}
	case func() float64:
		return func(_ *session, _ []engine.Value) (engine.Value, error) {
			return engine.NumberValue(f()), nil
		}
	case func() bool:
		return func(_ *session, _ []engine.Value) (engine.Value, error) {
			return engine.Bool(f()), nil
		}
	case func(string):
		return func(s *session, args []engine.Value) (engine.Value, error) {
			f(valueToString(s.r, engine.Arg(args, 0)))
			return engine.Undefined(), nil
		}
	case func(string) string:
		return func(s *session, args []engine.Value) (engine.Value, error) {
			return jsString(f(valueToString(s.r, engine.Arg(args, 0)))), nil
		}
	case func(string) error:
		return func(s *session, args []engine.Value) (engine.Value, error) {
			return engine.Undefined(), f(valueToString(s.r, engine.Arg(args, 0)))
		}
	case func(string) (string, error):
		return func(s *session, args []engine.Value) (engine.Value, error) {
			res, err := f(valueToString(s.r, engine.Arg(args, 0)))
			if err != nil {
				return engine.Undefined(), err
			}
			return jsString(res), nil
		}
	case func(int) int:
		return func(_ *session, args []engine.Value) (engine.Value, error) {
			n, _ := valueToInt(engine.Arg(args, 0))
			return engine.Int64Value(int64(f(n))), nil
		}
	case func(int, int) int:
		return func(_ *session, args []engine.Value) (engine.Value, error) {
			a, _ := valueToInt(engine.Arg(args, 0))
			b, _ := valueToInt(engine.Arg(args, 1))
			return engine.Int64Value(int64(f(a, b))), nil
		}
	case func(float64) float64:
		return func(_ *session, args []engine.Value) (engine.Value, error) {
			x, _ := valueToFloat64(engine.Arg(args, 0))
			return engine.NumberValue(f(x)), nil
		}
	case func(float64, float64) float64:
		return func(_ *session, args []engine.Value) (engine.Value, error) {
			x, _ := valueToFloat64(engine.Arg(args, 0))
			y, _ := valueToFloat64(engine.Arg(args, 1))
			return engine.NumberValue(f(x, y)), nil
		}
	case func(bool) bool:
		return func(_ *session, args []engine.Value) (engine.Value, error) {
			return engine.Bool(f(valueToBool(engine.Arg(args, 0)))), nil
		}
	}
	return nil
}

func analyzeCallable(jsName, goName string, fn reflect.Value, forceAsync bool) (*boundCallable, error) {
	t := fn.Type()
	bc := &boundCallable{
		name:     jsName,
		goName:   goName,
		fn:       fn,
		fnType:   t,
		variadic: t.IsVariadic(),
	}
	start := 0
	if t.NumIn() > 0 && t.In(0) == contextType {
		bc.hasCtx = true
		bc.async = true
		start = 1
	}
	if forceAsync {
		bc.async = true
	}
	for i := start; i < t.NumIn(); i++ {
		bc.params = append(bc.params, t.In(i))
	}
	switch t.NumOut() {
	case 0:
	case 1:
		if t.Out(0) == errorType {
			bc.hasErr = true
		} else {
			bc.result = t.Out(0)
		}
	case 2:
		if t.Out(1) != errorType {
			return nil, fmt.Errorf("second return value must be error, got %s", t.Out(1))
		}
		bc.result = t.Out(0)
		bc.hasErr = true
	default:
		return nil, fmt.Errorf("at most 2 return values allowed, got %d", t.NumOut())
	}
	return bc, nil
}

func (s *session) wrapCallable(bc *boundCallable) *engine.Object {
	nameStr := s.r.InternGoString(bc.name)
	if bc.native != nil {
		return s.r.NewNativeFunction(nameStr, len(bc.params), bc.native)
	}
	if bc.fast != nil {
		// fast callables handle their own sync/async shape (dispatch
		// returns a Promise); bc.async only drives .d.ts generation here.
		return s.r.NewNativeDataFunction(nameStr, len(bc.params), s.callFast, bc)
	}
	if bc.async {
		return s.r.NewNativeDataFunction(nameStr, len(bc.params), s.callAsync, bc)
	}
	return s.r.NewNativeDataFunction(nameStr, len(bc.params), s.callSync, bc)
}

func (s *session) callFast(_ *engine.Realm, fd *engine.FunctionData, _ engine.Value, args []engine.Value) (engine.Value, error) {
	bc := fd.Data().(*boundCallable)
	return bc.fast(s, args)
}

func (s *session) callSync(_ *engine.Realm, fd *engine.FunctionData, _ engine.Value, args []engine.Value) (engine.Value, error) {
	bc := fd.Data().(*boundCallable)
	in, err := s.convertArgs(bc, args, false)
	if err != nil {
		return engine.Undefined(), err
	}
	out := bc.fn.Call(in)
	return s.convertResult(bc, out)
}

func (s *session) callAsync(_ *engine.Realm, fd *engine.FunctionData, _ engine.Value, args []engine.Value) (engine.Value, error) {
	bc := fd.Data().(*boundCallable)
	in, err := s.convertArgs(bc, args, true)
	if err != nil {
		return engine.Undefined(), err
	}
	pObj := s.r.NewHostPromise()
	s.pendingAsync.Go(func() {
		var out []reflect.Value
		var callErr error
		func() {
			defer func() {
				if rec := recover(); rec != nil {
					callErr = fmt.Errorf("tsx: panic in Go %s: %v", bc.goName, rec)
				}
			}()
			out = bc.fn.Call(in)
		}()
		s.post(func() {
			if callErr != nil {
				if tv, ok := s.r.ThrownValue(callErr); ok {
					_ = s.settlePromise(pObj, tv, true)
				} else {
					_ = s.settlePromise(pObj, jsString(callErr.Error()), true)
				}
				return
			}
			val, err := s.convertResult(bc, out)
			if err != nil {
				if tv, ok := s.r.ThrownValue(err); ok {
					_ = s.settlePromise(pObj, tv, true)
				} else {
					_ = s.settlePromise(pObj, jsString(err.Error()), true)
				}
				return
			}
			_ = s.settlePromise(pObj, val, false)
		})
	})
	return engine.ObjectValue(pObj), nil
}

func (s *session) convertArgs(bc *boundCallable, args []engine.Value, withCtx bool) ([]reflect.Value, error) {
	extra := 0
	if withCtx && bc.hasCtx {
		extra = 1
	}
	if !bc.variadic {
		in := make([]reflect.Value, extra+len(bc.params))
		if extra == 1 {
			in[0] = reflect.ValueOf(s.ctx)
		}
		for i, pt := range bc.params {
			var v engine.Value = engine.Undefined()
			if i < len(args) {
				v = args[i]
			}
			rv, err := jsToGo(s.r, v, pt)
			if err != nil {
				return nil, fmt.Errorf("%s arg %d: %w", bc.name, i, err)
			}
			in[extra+i] = rv
		}
		return in, nil
	}
	fixed := len(bc.params) - 1
	elemType := bc.params[fixed].Elem()
	varCount := 0
	if len(args) > fixed {
		varCount = len(args) - fixed
	}
	in := make([]reflect.Value, extra+fixed+varCount)
	if extra == 1 {
		in[0] = reflect.ValueOf(s.ctx)
	}
	for i := range fixed {
		var v engine.Value = engine.Undefined()
		if i < len(args) {
			v = args[i]
		}
		rv, err := jsToGo(s.r, v, bc.params[i])
		if err != nil {
			return nil, fmt.Errorf("%s arg %d: %w", bc.name, i, err)
		}
		in[extra+i] = rv
	}
	for i := 0; i < varCount; i++ {
		rv, err := jsToGo(s.r, args[fixed+i], elemType)
		if err != nil {
			return nil, fmt.Errorf("%s arg %d: %w", bc.name, fixed+i, err)
		}
		in[extra+fixed+i] = rv
	}
	return in, nil
}

func (s *session) convertResult(bc *boundCallable, out []reflect.Value) (engine.Value, error) {
	if bc.hasErr {
		errVal := out[len(out)-1]
		if !errVal.IsNil() {
			return engine.Undefined(), errVal.Interface().(error)
		}
	}
	if bc.result == nil {
		return engine.Undefined(), nil
	}
	return goToJS(s.r, out[0].Interface())
}

// installGoModule populates globalThis.__mygo_go with all bound services,
// standalone functions, useSignal, onEvent, and emit.
func (s *session) installGoModule() {
	r := s.r
	goObj := r.NewObject()

	s.app.mu.RLock()
	services := make([]*boundService, 0, len(s.app.serviceOrder))
	for _, name := range s.app.serviceOrder {
		services = append(services, s.app.services[name])
	}
	funcs := make([]*boundCallable, 0, len(s.app.funcOrder))
	for _, name := range s.app.funcOrder {
		funcs = append(funcs, s.app.funcs[name])
	}
	components := make([]*boundComponent, 0, len(s.app.componentOrder))
	for _, name := range s.app.componentOrder {
		components = append(components, s.app.components[name])
	}
	s.app.mu.RUnlock()

	for _, svc := range services {
		svcObj := r.NewObjectCap(len(svc.methods))
		for _, m := range svc.methods {
			fnObj := s.wrapCallable(m)
			svcObj.DefineOwnDataFast(r, r.KeyFromGoString(m.name), engine.ObjectValue(fnObj), attrDefault)
		}
		goObj.DefineOwnDataFast(r, r.KeyFromGoString(svc.name), engine.ObjectValue(svcObj), attrDefault)
	}

	for _, fn := range funcs {
		fnObj := s.wrapCallable(fn)
		goObj.DefineOwnDataFast(r, r.KeyFromGoString(fn.name), engine.ObjectValue(fnObj), attrDefault)
	}

	for _, comp := range components {
		sentinel := r.NewObject()
		sentinel.SetInternal(comp)
		goObj.DefineOwnDataFast(r, r.KeyFromGoString(comp.name), engine.ObjectValue(sentinel), attrDefault)
	}

	// useSignal(name) -> [getter, setter] backed by Go *ui.Signal[T]
	goObj.DefineOwnDataFast(r, r.KeyFromGoString("useSignal"), engine.ObjectValue(
		r.NewNativeFunction(r.InternGoString("useSignal"), 1, s.jsUseGoSignal),
	), attrDefault)

	// onEvent(name, handler) -> unsubscribe
	goObj.DefineOwnDataFast(r, r.KeyFromGoString("onEvent"), engine.ObjectValue(
		r.NewNativeFunction(r.InternGoString("onEvent"), 2, s.jsOnEvent),
	), attrDefault)

	// emit(name, payload)
	goObj.DefineOwnDataFast(r, r.KeyFromGoString("emit"), engine.ObjectValue(
		r.NewNativeFunction(r.InternGoString("emit"), 2, s.jsEmit),
	), attrDefault)

	r.Global.DefineOwnDataFast(r, r.KeyFromGoString("__mygo_go"), engine.ObjectValue(goObj), attrHidden)
}

func (s *session) jsUseGoSignal(r *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
	name := valueToString(r, engine.Arg(args, 0))
	s.app.mu.RLock()
	bs := s.app.signals[name]
	s.app.mu.RUnlock()
	if bs == nil {
		return engine.Undefined(), fmt.Errorf("tsx: Go signal %q is not bound (call tsx.BindSignal)", name)
	}
	getter := r.NewNativeDataFunction(r.InternGoString(name), 0, func(r *engine.Realm, fd *engine.FunctionData, _ engine.Value, _ []engine.Value) (engine.Value, error) {
		return fd.Data().(*boundSignal).get(r)
	}, bs)
	setter := r.NewNativeDataFunction(r.InternGoString("set_"+name), 1, func(r *engine.Realm, fd *engine.FunctionData, _ engine.Value, args []engine.Value) (engine.Value, error) {
		b := fd.Data().(*boundSignal)
		arg := engine.Arg(args, 0)
		if engine.IsCallable(arg) {
			defer s.enterExec()()
			return engine.Undefined(), b.update(r, arg.AsObject())
		}
		return engine.Undefined(), b.set(r, arg)
	}, bs)
	tuple := r.NewArray(engine.ObjectValue(getter), engine.ObjectValue(setter))
	return engine.ObjectValue(tuple), nil
}

func (s *session) jsOnEvent(r *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
	event := valueToString(r, engine.Arg(args, 0))
	cb := engine.Arg(args, 1)
	if !engine.IsCallable(cb) {
		return engine.Undefined(), errors.New("tsx: onEvent requires a callback function")
	}
	relSub, err := s.acquireSubscription()
	if err != nil {
		return engine.Undefined(), err
	}
	relHandler, err := s.acquireHandler()
	if err != nil {
		relSub()
		return engine.Undefined(), err
	}
	fn := cb.AsObject()
	id := s.addEventListener(event, fn)
	unsub := func() {
		s.removeEventListener(event, id)
		relSub()
		relHandler()
	}
	if s.uiCtx != nil {
		ui.OnCleanup(unsub)
	}
	return engine.ObjectValue(r.NewNativeFunction(r.InternGoString("unsubscribe"), 0, func(_ *engine.Realm, _ engine.Value, _ []engine.Value) (engine.Value, error) {
		unsub()
		return engine.Undefined(), nil
	})), nil
}

func (s *session) jsEmit(r *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
	event := valueToString(r, engine.Arg(args, 0))
	var payload any
	if len(args) > 1 && !args[1].IsUndefined() {
		v, err := s.r.ToGoStrict(args[1])
		if err != nil {
			return engine.Undefined(), err
		}
		payload = v
	}
	s.app.notifyGoListeners(event, payload)
	return engine.Undefined(), nil
}

// goExportNames lists every export name exposed by the virtual "mygo/go" module.
func (a *App) goExportNames() []string {
	a.mu.RLock()
	defer a.mu.RUnlock()

	names := make([]string, 0, 3+len(a.serviceOrder)+len(a.funcOrder)+len(a.componentOrder))
	names = append(names, "useSignal", "onEvent", "emit")
	seen := map[string]bool{"useSignal": true, "onEvent": true, "emit": true}
	for _, n := range a.serviceOrder {
		if !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	for _, n := range a.funcOrder {
		if !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	for _, n := range a.componentOrder {
		if !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	return names
}

// camelCase turns an exported Go identifier into idiomatic JS camelCase,
// matching internal/tsgen (e.g. "AddTodo" -> "addTodo", "HTTPGet" -> "httpGet",
// "ID" -> "id").
func camelCase(s string) string {
	if s == "" {
		return s
	}
	runes := []rune(s)
	if !unicode.IsUpper(runes[0]) {
		return s
	}
	i := 0
	for i < len(runes) && unicode.IsUpper(runes[i]) {
		i++
	}
	if i == len(runes) {
		return strings.ToLower(s)
	}
	if i > 1 {
		i--
	}
	for j := 0; j < i; j++ {
		runes[j] = unicode.ToLower(runes[j])
	}
	return string(runes)
}
