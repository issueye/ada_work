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
	ui.Effect(func() {
		if _, err := s.callFn(fnObj, engine.Undefined(), nil); err != nil {
			s.app.reportError(formatRuntimeError(s.r, err))
		}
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

	fire := func() {
		s.timerMu.Lock()
		_, active := s.timers[id]
		delete(s.timers, id)
		s.timerMu.Unlock()
		if !active || s.isClosed() {
			return
		}
		if _, err := s.callFn(fnObj, engine.Undefined(), callArgs); err != nil {
			s.app.reportError(formatRuntimeError(s.r, err))
		}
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
			if _, err := s.callFn(fnObj, engine.Undefined(), callArgs); err != nil {
				s.app.reportError(formatRuntimeError(s.r, err))
			}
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
	s.timerMu.Lock()
	s.nextRafID++
	id := s.nextRafID
	s.timerMu.Unlock()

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
		if _, err := s.callFn(fnObj, engine.Undefined(), []engine.Value{engine.NumberValue(ts)}); err != nil {
			s.app.reportError(formatRuntimeError(s.r, err))
		}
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
