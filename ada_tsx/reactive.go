package tsx

import (
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/MoeForge/moejs/engine"
	"github.com/egoist/mygo/ui"
)

// jsSignal wraps a native MyGo ui.Signal[engine.Value] so TSX signals live
// directly inside MyGo's Go reactive graph with zero bridge overhead.
type jsSignal struct {
	s   *session
	sig *ui.Signal[engine.Value]
}

// jsMemo wraps a native MyGo ui.Memo[engine.Value].
type jsMemo struct {
	memo *ui.Memo[engine.Value]
}

// jsxThunk wraps a lazy JSX mount function created by __jsx(() => ...).
type jsxThunk struct {
	fn *engine.Object
}

// installCoreGlobals registers the minimal compiler runtime intrinsics
// (__jsx, __mount, __dyn, __child, __textNode, __concat, __mergeProps) plus
// console, timers, and requestAnimationFrame.
func (s *session) installCoreGlobals() {
	r := s.r
	g := r.Global

	def := func(name string, length int, fn engine.NativeFunc) {
		f := r.NewNativeFunction(r.InternGoString(name), length, fn)
		g.DefineOwnDataFast(r, r.KeyFromGoString(name), engine.ObjectValue(f), attrHidden)
	}

	// JSX compiler runtime intrinsics
	def("__jsx", 1, s.jsJSX)
	def("__mount", 3, s.jsMount)
	def("__dyn", 1, s.jsDyn)
	def("__child", 1, s.jsChild)
	def("__textNode", 1, s.jsTextNode)
	def("__concat", 0, s.jsConcat)
	def("__mergeProps", 0, s.jsMergeProps)

	// Timers & RAF (integrated with ui.Context clock and auto-cleaned on unmount)
	def("setTimeout", 2, s.jsSetTimeout)
	def("clearTimeout", 1, s.jsClearTimer)
	def("setInterval", 2, s.jsSetInterval)
	def("clearInterval", 1, s.jsClearTimer)
	def("requestAnimationFrame", 1, s.jsRequestAnimationFrame)
	def("cancelAnimationFrame", 1, s.jsCancelAnimationFrame)

	// console
	con := r.NewObjectCap(5)
	for _, level := range []string{"log", "info", "warn", "error", "debug"} {
		lvl := level
		fn := r.NewNativeFunction(r.InternGoString(lvl), 0, func(r *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
			var parts []string
			for _, a := range args {
				parts = append(parts, valueToString(r, a))
			}
			msg := strings.Join(parts, " ")
			if s.app.opts.OnConsole != nil {
				s.app.opts.OnConsole(lvl, msg)
			} else {
				log.Printf("[tsx %s] %s", lvl, msg)
			}
			return engine.Undefined(), nil
		})
		con.DefineOwnDataFast(r, r.KeyFromGoString(lvl), engine.ObjectValue(fn), attrDefault)
	}
	g.DefineOwnDataFast(r, r.KeyFromGoString("console"), engine.ObjectValue(con), attrHidden)
}

// --- Fine-grained reactive primitives (backed directly by MyGo's internal/reactive) ---

func (s *session) jsCreateSignal(r *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
	initVal := engine.Arg(args, 0)
	sig := ui.NewSignalFunc(initVal, jsValueEqual)
	box := &jsSignal{s: s, sig: sig}

	getter := r.NewNativeDataFunction(r.InternGoString("signal"), 0, jsSignalGet, box)
	setter := r.NewNativeDataFunction(r.InternGoString("setSignal"), 1, jsSignalSet, box)

	tuple := r.NewArray(engine.ObjectValue(getter), engine.ObjectValue(setter))
	return engine.ObjectValue(tuple), nil
}

func jsSignalGet(_ *engine.Realm, fd *engine.FunctionData, _ engine.Value, _ []engine.Value) (engine.Value, error) {
	return fd.Data().(*jsSignal).sig.Get(), nil
}

func jsSignalSet(r *engine.Realm, fd *engine.FunctionData, _ engine.Value, args []engine.Value) (engine.Value, error) {
	box := fd.Data().(*jsSignal)
	arg := engine.Arg(args, 0)
	if engine.IsCallable(arg) {
		cur := ui.Untrack(box.sig.Get)
		exitExec := box.s.enterExec()
		next, err := r.CallObject(arg.AsObject(), engine.Undefined(), []engine.Value{cur})
		exitExec()
		if err != nil {
			return engine.Undefined(), err
		}
		box.sig.Set(next)
		return next, nil
	}
	box.sig.Set(arg)
	return arg, nil
}

func (s *session) jsCreateMemo(r *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
	fnVal := engine.Arg(args, 0)
	if !engine.IsCallable(fnVal) {
		return engine.Undefined(), errors.New("tsx: createMemo requires a function")
	}
	fnObj := fnVal.AsObject()
	memo := ui.NewMemoFunc(func() engine.Value {
		v, err := s.callFn(fnObj, engine.Undefined(), nil)
		if err != nil {
			s.app.reportError(formatRuntimeError(s.r, err))
			return engine.Undefined()
		}
		return v
	}, jsValueEqual)
	box := &jsMemo{memo: memo}
	getter := r.NewNativeDataFunction(r.InternGoString("memo"), 0, jsMemoGet, box)
	return engine.ObjectValue(getter), nil
}

func jsMemoGet(_ *engine.Realm, fd *engine.FunctionData, _ engine.Value, _ []engine.Value) (engine.Value, error) {
	return fd.Data().(*jsMemo).memo.Get(), nil
}

func (s *session) jsCreateEffect(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
	fnVal := engine.Arg(args, 0)
	if !engine.IsCallable(fnVal) {
		return engine.Undefined(), errors.New("tsx: createEffect requires a function")
	}
	fnObj := fnVal.AsObject()
	scope := s.currentScope()
	ui.Effect(func() {
		s.withScope(scope, func() {
			if _, err := s.callFn(fnObj, engine.Undefined(), nil); err != nil {
				s.app.reportError(formatRuntimeError(s.r, err))
			}
		})
	})
	return engine.Undefined(), nil
}

// batcher is a store holding nothing, whose Update batches what runs in it.
var batcher = ui.NewStore(struct{}{})

// batch runs fn with its writes batched, for JavaScript's batch(): what
// they woke runs once, as it returns, as in a handler. MyGo batches
// handlers and what a window's Context posts, which most JavaScript runs
// in, but not a headless session's loop, and has no Batch of its own. A
// store's Update runs its function in one batch, which nested Updates
// join (TestBatch checks it). It runs on the main thread, as the graph does.
func batch(fn func()) {
	batcher.Update(func(*struct{}) { fn() })
}

func (s *session) jsBatch(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
	fnVal := engine.Arg(args, 0)
	if !engine.IsCallable(fnVal) {
		return engine.Undefined(), errors.New("tsx: batch requires a function")
	}
	fnObj := fnVal.AsObject()
	var res engine.Value = engine.Undefined()
	var callErr error
	batch(func() {
		res, callErr = s.callFn(fnObj, engine.Undefined(), nil)
	})
	return res, callErr
}

func (s *session) jsUntrack(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
	fnVal := engine.Arg(args, 0)
	if !engine.IsCallable(fnVal) {
		return engine.Undefined(), errors.New("tsx: untrack requires a function")
	}
	fnObj := fnVal.AsObject()
	var callErr error
	res := ui.Untrack(func() engine.Value {
		v, err := s.callFn(fnObj, engine.Undefined(), nil)
		callErr = err
		return v
	})
	return res, callErr
}

func (s *session) jsOnCleanup(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
	fnVal := engine.Arg(args, 0)
	if !engine.IsCallable(fnVal) {
		return engine.Undefined(), errors.New("tsx: onCleanup requires a function")
	}
	fnObj := fnVal.AsObject()
	ui.OnCleanup(func() {
		if _, err := s.callFn(fnObj, engine.Undefined(), nil); err != nil {
			s.app.reportError(formatRuntimeError(s.r, err))
		}
	})
	return engine.Undefined(), nil
}

// --- Plugin author primitives (batch 3): reactive / watch / onMount ---
//
// reactive(init) is a store in the ada:surface shape migrated plugins
// were written against: plain property reads/writes on a proxy.
// 卡顿修复批5:细粒度 per-key 信号——每个(目标对象,键)一份版本
// 信号,另加每对象一份迭代信号(ownKeys/Object.keys 订阅它,新增/
// 删除键才 bump)。读在追踪作用域(动态 prop getter、Show/For 条件、
// memo、effect、Dynamic)里只订阅读到的键;写只 bump 该键,同值写
// 不 bump。旧口径全树共用一个版本信号:倒计时每秒写 hint、表单
// 每键 setPath 都唤醒整棵树重建。嵌套普通对象懒包装、身份稳定;
// 数组不包装(Proxy 过不了 runtime 的 IsArray 检查,For/options
// 靠它)——改数组请整体重赋值(state.items = [...state.items, x]),
// 重赋值 bump 父键。computed 是 createMemo,onUnmount 是
// onCleanup(installUIModule 注册别名)。

type reactiveStore struct {
	keys  map[*engine.Object]map[string]*ui.Signal[int]
	iter  map[*engine.Object]*ui.Signal[int]
	cache map[*engine.Object]engine.Value
}

func (st *reactiveStore) keySig(obj *engine.Object, key string) *ui.Signal[int] {
	m := st.keys[obj]
	if m == nil {
		m = map[string]*ui.Signal[int]{}
		st.keys[obj] = m
	}
	sig := m[key]
	if sig == nil {
		sig = ui.NewSignal(0)
		m[key] = sig
	}
	return sig
}

func (st *reactiveStore) iterSig(obj *engine.Object) *ui.Signal[int] {
	sig := st.iter[obj]
	if sig == nil {
		sig = ui.NewSignal(0)
		st.iter[obj] = sig
	}
	return sig
}

func bumpSig(sig *ui.Signal[int]) { sig.Set(ui.Untrack(sig.Get) + 1) }

// propKeyName 取代理陷阱的键名:只认字符串键(Symbol 键不进
// 反应图,读它不订阅、写它不通知——与 Vue 口径一致)。
func propKeyName(v engine.Value) (string, bool) {
	if !v.IsString() {
		return "", false
	}
	return v.String(), true
}

func (s *session) jsReactive(r *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
	init := engine.Arg(args, 0)
	if !init.IsObject() || engine.IsArray(init) || engine.IsCallable(init) {
		return init, nil
	}
	st := &reactiveStore{
		keys:  map[*engine.Object]map[string]*ui.Signal[int]{},
		iter:  map[*engine.Object]*ui.Signal[int]{},
		cache: map[*engine.Object]engine.Value{},
	}
	var wrap func(v engine.Value) engine.Value
	wrap = func(v engine.Value) engine.Value {
		if !v.IsObject() || engine.IsArray(v) || engine.IsCallable(v) {
			return v
		}
		obj := v.AsObject()
		if existing, ok := st.cache[obj]; ok {
			return existing
		}
		target := obj
		handler := r.NewObjectCap(6)
		defTrap := func(name string, arity int, fn engine.NativeFunc) {
			f := r.NewNativeFunction(r.InternGoString(name), arity, fn)
			handler.DefineOwnDataFast(r, r.KeyFromGoString(name), engine.ObjectValue(f), attrDefault)
		}
		defTrap("get", 3, func(r *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
			if key, ok := propKeyName(engine.Arg(args, 1)); ok {
				_ = st.keySig(target, key).Get()
			}
			out, err := s.reflectCall("get", args)
			if err != nil {
				return engine.Undefined(), err
			}
			return wrap(out), nil
		})
		defTrap("set", 4, func(r *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
			key, isStr := propKeyName(engine.Arg(args, 1))
			var old engine.Value
			existed := false
			if isStr {
				if cur, err := target.GetProp(r, r.KeyFromGoString(key)); err == nil {
					old = cur
				}
				_, existed = target.GetOwnProperty(r.KeyFromGoString(key))
			}
			out, err := s.reflectCall("set", args)
			if err != nil {
				return engine.Undefined(), err
			}
			if isStr && out.IsBool() && out.AsBool() {
				// 同值写不通知:倒计时同秒重写、输入框回写同值
				// 不再整树/整段重建。
				if !existed || !jsValueEqual(old, engine.Arg(args, 2)) {
					bumpSig(st.keySig(target, key))
				}
				if !existed {
					bumpSig(st.iterSig(target))
				}
			}
			return out, nil
		})
		defTrap("deleteProperty", 2, func(r *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
			key, isStr := propKeyName(engine.Arg(args, 1))
			existed := false
			if isStr {
				_, existed = target.GetOwnProperty(r.KeyFromGoString(key))
			}
			out, err := s.reflectCall("deleteProperty", args)
			if err != nil {
				return engine.Undefined(), err
			}
			if isStr && existed && out.IsBool() && out.AsBool() {
				bumpSig(st.keySig(target, key))
				bumpSig(st.iterSig(target))
			}
			return out, nil
		})
		defTrap("has", 2, func(r *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
			if key, ok := propKeyName(engine.Arg(args, 1)); ok {
				_ = st.keySig(target, key).Get()
			}
			return s.reflectCall("has", args)
		})
		defTrap("ownKeys", 1, func(r *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
			_ = st.iterSig(target).Get()
			return s.reflectCall("ownKeys", args)
		})
		defTrap("getOwnPropertyDescriptor", 2, func(r *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
			// 描述符只随增删键变化:订阅迭代信号,不订阅键值
			// (Object.keys 逐键查描述符,订键值会退化成全树)。
			_ = st.iterSig(target).Get()
			return s.reflectCall("getOwnPropertyDescriptor", args)
		})
		defTrap("defineProperty", 3, func(r *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
			key, isStr := propKeyName(engine.Arg(args, 1))
			// Reflect.set 带 receiver=proxy 时会经此陷阱落值:
			// 与 set 陷阱同口径,同值不通知、存量键不 bump 迭代。
			var old engine.Value
			existed := false
			if isStr {
				if cur, err := target.GetProp(r, r.KeyFromGoString(key)); err == nil {
					old = cur
				}
				_, existed = target.GetOwnProperty(r.KeyFromGoString(key))
			}
			out, err := s.reflectCall("defineProperty", args)
			if err != nil {
				return engine.Undefined(), err
			}
			if isStr && out.IsBool() && out.AsBool() {
				same := false
				if desc := engine.Arg(args, 2); desc.IsObject() {
					if v, err := desc.AsObject().GetProp(r, r.KeyFromGoString("value")); err == nil {
						same = existed && jsValueEqual(old, v)
					}
				}
				if !same {
					bumpSig(st.keySig(target, key))
				}
				if !existed {
					bumpSig(st.iterSig(target))
				}
			}
			return out, nil
		})
		proxyCtor, err := r.Global.GetProp(r, r.KeyFromGoString("Proxy"))
		if err != nil || !proxyCtor.IsObject() {
			return v
		}
		proxy, err := r.Construct(proxyCtor, []engine.Value{v, engine.ObjectValue(handler)}, proxyCtor.AsObject())
		if err != nil {
			return v
		}
		st.cache[obj] = proxy
		// A proxy of an already-wrapped object resolves to itself.
		if proxy.IsObject() {
			st.cache[proxy.AsObject()] = proxy
		}
		return proxy
	}
	return wrap(init), nil
}

// reflectCall invokes Reflect.<name>(...args) in the session realm.
func (s *session) reflectCall(name string, args []engine.Value) (engine.Value, error) {
	r := s.r
	reflectVal, err := r.Global.GetProp(r, r.KeyFromGoString("Reflect"))
	if err != nil || !reflectVal.IsObject() {
		return engine.Undefined(), errors.New("tsx: Reflect unavailable")
	}
	fnVal, err := reflectVal.AsObject().GetProp(r, r.KeyFromGoString(name))
	if err != nil || !engine.IsCallable(fnVal) {
		return engine.Undefined(), errors.New("tsx: Reflect." + name + " unavailable")
	}
	return r.CallObject(fnVal.AsObject(), reflectVal, args)
}

// jsWatch implements watch(getter, cb): cb(next, prev) on change only,
// never for the initial value.
func (s *session) jsWatch(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
	getVal, cbVal := engine.Arg(args, 0), engine.Arg(args, 1)
	if !engine.IsCallable(getVal) || !engine.IsCallable(cbVal) {
		return engine.Undefined(), errors.New("tsx: watch(getter, callback) requires two functions")
	}
	getObj, cbObj := getVal.AsObject(), cbVal.AsObject()
	scope := s.currentScope()
	first := true
	var prev engine.Value
	ui.Effect(func() {
		var v engine.Value
		var err error
		s.withScope(scope, func() { v, err = s.callFn(getObj, engine.Undefined(), nil) })
		if err != nil {
			s.app.reportError(formatRuntimeError(s.r, err))
			return
		}
		if first {
			first = false
			prev = v
			return
		}
		if jsValueEqual(v, prev) {
			return
		}
		old := prev
		prev = v
		// The callback writes state; keep its reads untracked so the
		// watch does not subscribe to whatever the callback touches.
		ui.Untrack(func() struct{} {
			if _, err := s.callFn(cbObj, engine.Undefined(), []engine.Value{v, old}); err != nil {
				s.app.reportError(formatRuntimeError(s.r, err))
			}
			return struct{}{}
		})
	})
	return engine.Undefined(), nil
}

// jsOnMount implements onMount(fn): fn runs once, untracked, as the
// component mounts.
func (s *session) jsOnMount(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
	fnVal := engine.Arg(args, 0)
	if !engine.IsCallable(fnVal) {
		return engine.Undefined(), errors.New("tsx: onMount requires a function")
	}
	fnObj := fnVal.AsObject()
	scope := s.currentScope()
	done := false
	ui.Effect(func() {
		if done {
			return
		}
		done = true
		ui.Untrack(func() struct{} {
			s.withScope(scope, func() {
				if _, err := s.callFn(fnObj, engine.Undefined(), nil); err != nil {
					s.app.reportError(formatRuntimeError(s.r, err))
				}
			})
			return struct{}{}
		})
	})
	return engine.Undefined(), nil
}

func (s *session) jsFlush(_ *engine.Realm, _ engine.Value, _ []engine.Value) (engine.Value, error) {
	ui.Flush()
	return engine.Undefined(), nil
}

// --- JSX runtime intrinsics ---

func (s *session) jsJSX(r *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
	fnVal := engine.Arg(args, 0)
	if !engine.IsCallable(fnVal) {
		return engine.Undefined(), errors.New("tsx: __jsx requires a function")
	}
	o := r.NewObject()
	o.SetInternal(&jsxThunk{fn: fnVal.AsObject()})
	return engine.ObjectValue(o), nil
}

func (s *session) jsConcat(r *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
	if len(args) == 0 {
		return jsString(""), nil
	}
	if len(args) == 1 {
		return jsString(valueToString(r, args[0])), nil
	}
	var b strings.Builder
	for _, a := range args {
		if a.IsNullish() || a.IsBool() {
			continue
		}
		b.WriteString(valueToString(r, a))
	}
	return jsString(b.String()), nil
}

func (s *session) jsTextNode(r *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
	ui.Text(valueToString(r, engine.Arg(args, 0)))
	return engine.Undefined(), nil
}

func (s *session) jsChild(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
	return engine.Undefined(), s.mountValue(engine.Arg(args, 0))
}

func (s *session) jsDyn(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
	fnVal := engine.Arg(args, 0)
	if !engine.IsCallable(fnVal) {
		return engine.Undefined(), s.mountValue(fnVal)
	}
	fnObj := fnVal.AsObject()
	ui.Dynamic(func() {
		v, err := s.callFn(fnObj, engine.Undefined(), nil)
		if err != nil {
			s.app.reportError(formatRuntimeError(s.r, err))
			return
		}
		if err := s.mountValue(v); err != nil {
			s.app.reportError(formatRuntimeError(s.r, err))
		}
	})
	return engine.Undefined(), nil
}

// jsMergeProps merges multiple props objects while preserving accessor getters
// (so reactive props passed via `{...props}` remain reactive without eager
// evaluation!).
func (s *session) jsMergeProps(r *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
	out := r.NewObject()
	for _, arg := range args {
		if !arg.IsObject() {
			continue
		}
		src := arg.AsObject()
		keys := src.OwnEnumerableStringKeys()
		for _, k := range keys {
			desc, ok := src.GetOwnProperty(k)
			if !ok {
				continue
			}
			if _, err := out.DefineOwnProperty(r, k, desc); err != nil {
				return engine.Undefined(), err
			}
		}
	}
	return engine.ObjectValue(out), nil
}

// mountValue mounts any JS value produced by a component or dynamic child
// expression onto the current Go ui parent element.
func (s *session) mountValue(v engine.Value) error {
	if v.IsUndefined() || v.IsNull() || v.IsBool() {
		return nil
	}
	if v.IsObject() {
		o := v.AsObject()
		// Fast path: lazy JSX mountable
		if thunk, ok := o.Internal().(*jsxThunk); ok {
			res, err := s.callFn(thunk.fn, engine.Undefined(), nil)
			if err != nil {
				return err
			}
			// Nested thunk (e.g. component returning another JSX thunk)
			if res.IsObject() {
				if _, isThunk := res.AsObject().Internal().(*jsxThunk); isThunk {
					return s.mountValue(res)
				}
			}
			return nil
		}
		// Array of children
		if engine.IsArray(v) {
			for _, item := range jsArrayValues(s.r, o) {
				if err := s.mountValue(item); err != nil {
					return err
				}
			}
			return nil
		}
		// Direct signal getter or memo passed as child in a container
		if sig, _ := extractJSSignal(v); sig != nil {
			ui.Text(func() string {
				return valueToString(s.r, sig.sig.Get())
			})
			return nil
		}
		if memo := extractJSMemo(v); memo != nil {
			ui.Text(func() string {
				return valueToString(s.r, memo.memo.Get())
			})
			return nil
		}
		// Plain function child (e.g. render thunk)
		if engine.IsCallable(v) {
			res, err := s.callFn(o, engine.Undefined(), nil)
			if err != nil {
				return err
			}
			return s.mountValue(res)
		}
		// Mounted Element handle returned by __mount: already mounted!
		if _, isEl := o.Internal().(ui.Element); isEl {
			return nil
		}
	}
	// Primitive string / number -> ui.Text
	ui.Text(valueToString(s.r, v))
	return nil
}

// --- Timers & requestAnimationFrame (synced to ui.Context, zero leaks) ---

func (s *session) jsSetTimeout(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
	if err := s.checkTimerBound(); err != nil {
		return engine.Undefined(), err
	}
	fnVal := engine.Arg(args, 0)
	if !engine.IsCallable(fnVal) {
		return engine.Undefined(), errors.New("tsx: setTimeout requires a callback function")
	}
	ms, _ := valueToFloat64(engine.Arg(args, 1))
	if ms < 0 {
		ms = 0
	}
	d := time.Duration(ms * float64(time.Millisecond))
	fnObj := fnVal.AsObject()
	var callArgs []engine.Value
	if len(args) > 2 {
		callArgs = append([]engine.Value(nil), args[2:]...)
	}

	s.timerMu.Lock()
	s.nextTmrID++
	id := s.nextTmrID
	s.timerMu.Unlock()
	scope := s.currentScope()
	s.recordTimer(id)

	fire := func() {
		s.timerMu.Lock()
		_, active := s.timers[id]
		delete(s.timers, id)
		s.timerMu.Unlock()
		if !active || s.isClosed() {
			return
		}
		// 回调在创建者实例作用域下跑:链式 setTimeout(倒计时)
		// 新建的 timer 仍归该实例,卸载一并取消(批5)。
		s.withScope(scope, func() {
			if _, err := s.callFn(fnObj, engine.Undefined(), callArgs); err != nil {
				s.app.reportError(formatRuntimeError(s.r, err))
			}
		})
	}

	var cancelFn func()
	if cur := s.uiCtx; cur != nil {
		cancelFn = cur.After(d, fire)
	} else {
		tmr := time.AfterFunc(d, func() { s.post(fire) })
		cancelFn = func() { tmr.Stop() }
	}
	s.timerMu.Lock()
	s.timers[id] = cancelFn
	s.timerMu.Unlock()
	return engine.Int64Value(int64(id)), nil
}

func (s *session) jsSetInterval(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
	if err := s.checkTimerBound(); err != nil {
		return engine.Undefined(), err
	}
	fnVal := engine.Arg(args, 0)
	if !engine.IsCallable(fnVal) {
		return engine.Undefined(), errors.New("tsx: setInterval requires a callback function")
	}
	ms, _ := valueToFloat64(engine.Arg(args, 1))
	if ms < 1 {
		ms = 1
	}
	d := time.Duration(ms * float64(time.Millisecond))
	fnObj := fnVal.AsObject()
	var callArgs []engine.Value
	if len(args) > 2 {
		callArgs = append([]engine.Value(nil), args[2:]...)
	}

	s.timerMu.Lock()
	s.nextTmrID++
	id := s.nextTmrID
	scope := s.currentScope()
	stopped := false
	var cancelCur func()
	var schedule func()
	schedule = func() {
		fire := func() {
			s.timerMu.Lock()
			if stopped || s.isClosed() {
				s.timerMu.Unlock()
				return
			}
			s.timerMu.Unlock()
			s.withScope(scope, func() {
				if _, err := s.callFn(fnObj, engine.Undefined(), callArgs); err != nil {
					s.app.reportError(formatRuntimeError(s.r, err))
				}
			})
			s.timerMu.Lock()
			if !stopped && !s.isClosed() {
				schedule()
			}
			s.timerMu.Unlock()
		}
		if cur := s.uiCtx; cur != nil {
			cancelCur = cur.After(d, fire)
		} else {
			tmr := time.AfterFunc(d, func() { s.post(fire) })
			cancelCur = func() { tmr.Stop() }
		}
	}
	schedule()
	s.recordTimer(id)
	s.timers[id] = func() {
		stopped = true
		if cancelCur != nil {
			cancelCur()
		}
	}
	s.timerMu.Unlock()
	return engine.Int64Value(int64(id)), nil
}

func (s *session) jsClearTimer(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
	id, ok := valueToInt(engine.Arg(args, 0))
	if !ok {
		return engine.Undefined(), nil
	}
	s.timerMu.Lock()
	cancelFn, exists := s.timers[id]
	delete(s.timers, id)
	s.timerMu.Unlock()
	if exists && cancelFn != nil {
		cancelFn()
	}
	return engine.Undefined(), nil
}

func (s *session) jsRequestAnimationFrame(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
	fnVal := engine.Arg(args, 0)
	if !engine.IsCallable(fnVal) {
		return engine.Undefined(), errors.New("tsx: requestAnimationFrame requires a callback function")
	}
	if s.uiCtx == nil {
		return s.jsSetTimeout(s.r, engine.Undefined(), []engine.Value{fnVal, engine.Int64Value(16)})
	}
	fnObj := fnVal.AsObject()
	scope := s.currentScope()
	s.timerMu.Lock()
	s.nextRafID++
	id := s.nextRafID
	s.timerMu.Unlock()
	s.recordRAF(id)

	var loop *ui.FrameLoop
	loop = ui.OnFrame(func(f ui.Frame) bool {
		s.timerMu.Lock()
		_, active := s.rafs[id]
		delete(s.rafs, id)
		s.timerMu.Unlock()
		if !active || s.isClosed() {
			return false
		}
		ts := float64(f.Now.UnixNano()) / 1e6
		s.withScope(scope, func() {
			if _, err := s.callFn(fnObj, engine.Undefined(), []engine.Value{engine.NumberValue(ts)}); err != nil {
				s.app.reportError(formatRuntimeError(s.r, err))
			}
		})
		return false // single frame, like browser requestAnimationFrame
	})
	s.timerMu.Lock()
	s.rafs[id] = loop
	s.timerMu.Unlock()
	return engine.Int64Value(int64(id)), nil
}

func (s *session) jsCancelAnimationFrame(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
	id, ok := valueToInt(engine.Arg(args, 0))
	if !ok {
		return engine.Undefined(), nil
	}
	s.timerMu.Lock()
	loop, exists := s.rafs[id]
	delete(s.rafs, id)
	s.timerMu.Unlock()
	if exists && loop != nil {
		loop.Stop()
	}
	return engine.Undefined(), nil
}

// Helper: extract a *jsSignal or *boundSignal from a JS value (either a signal
// getter/setter data function or the [getter, setter] tuple array).
func extractJSSignal(v engine.Value) (*jsSignal, *boundSignal) {
	if !v.IsObject() {
		return nil, nil
	}
	o := v.AsObject()
	if fd, ok := o.Internal().(*engine.FunctionData); ok {
		switch x := fd.Data().(type) {
		case *jsSignal:
			return x, nil
		case *boundSignal:
			return nil, x
		}
		return nil, nil
	}
	if engine.IsArray(v) && o.IsDenseArray() {
		elems := o.Elements()
		if len(elems) == 2 && elems[0].IsObject() {
			if fd, ok := elems[0].AsObject().Internal().(*engine.FunctionData); ok {
				switch x := fd.Data().(type) {
				case *jsSignal:
					return x, nil
				case *boundSignal:
					return nil, x
				}
			}
		}
	}
	return nil, nil
}

func extractJSMemo(v engine.Value) *jsMemo {
	if !v.IsObject() {
		return nil
	}
	if fd, ok := v.AsObject().Internal().(*engine.FunctionData); ok {
		if m, ok := fd.Data().(*jsMemo); ok {
			return m
		}
	}
	return nil
}

func formatError(err error) string {
	return fmt.Sprintf("%v", err)
}
