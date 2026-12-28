package tsx

import (
	"fmt"
	"reflect"

	"github.com/MoeForge/moejs/engine"
	"github.com/egoist/mygo/ui"
)

type boundComponent struct {
	name      string
	mount     func(Props)
	propsType reflect.Type // optional Go struct type for generated .d.ts props
}

// Props provides typed access to props, reactive getters, signals, callbacks,
// styles, and children passed from TSX into a Go component registered via
// App.Component or TypedComponent.
type Props struct {
	s           *session
	props       *engine.Object
	propsVal    engine.Value
	childrenVal engine.Value
}

// Has reports whether prop key was provided on the JSX element.
func (p Props) Has(key string) bool {
	if p.props == nil {
		return false
	}
	return p.props.HasOwnProperty(p.s.r.KeyFromGoString(key))
}

// String reads a string prop (evaluating a JSX getter untracked if needed).
func (p Props) String(key string) string {
	return p.s.getStaticString(p.props, p.s.r.KeyFromGoString(key))
}

// StringFunc returns a reactive getter for a string prop (or a constant getter
// if the prop was static).
func (p Props) StringFunc(key string) func() string {
	k := p.s.r.KeyFromGoString(key)
	if fn, ok := p.s.getDynamicString(p.props, p.propsVal, k); ok {
		return fn
	}
	val := p.s.getStaticString(p.props, k)
	return func() string { return val }
}

// StringSignal binds a string prop (two-way JS/Go signal, reactive getter, or
// static value) to a native *ui.Signal[string].
func (p Props) StringSignal(key, def string) *ui.Signal[string] {
	return p.s.bindStringSignalProp(p.props, p.propsVal, p.s.r.KeyFromGoString(key), def)
}

// Bool reads a boolean prop, returning def if absent.
func (p Props) Bool(key string, def bool) bool {
	if v, ok := p.s.getStaticBool(p.props, p.s.r.KeyFromGoString(key)); ok {
		return v
	}
	return def
}

// BoolFunc returns a reactive getter for a boolean prop.
func (p Props) BoolFunc(key string, def bool) func() bool {
	k := p.s.r.KeyFromGoString(key)
	if fn, ok := p.s.getDynamicBool(p.props, p.propsVal, k); ok {
		return fn
	}
	val := p.Bool(key, def)
	return func() bool { return val }
}

// BoolSignal binds a boolean prop to a native *ui.Signal[bool].
func (p Props) BoolSignal(key string, def bool) *ui.Signal[bool] {
	return p.s.bindBoolSignalProp(p.props, p.propsVal, p.s.r.KeyFromGoString(key), def)
}

// Float reads a float64 prop, returning def if absent.
func (p Props) Float(key string, def float64) float64 {
	if v, ok := p.s.getStaticFloat(p.props, p.s.r.KeyFromGoString(key)); ok {
		return v
	}
	return def
}

// FloatFunc returns a reactive getter for a float64 prop.
func (p Props) FloatFunc(key string, def float64) func() float64 {
	k := p.s.r.KeyFromGoString(key)
	if fn, ok := p.s.getDynamicFloat(p.props, p.propsVal, k); ok {
		return fn
	}
	val := p.Float(key, def)
	return func() float64 { return val }
}

// FloatSignal binds a float64 prop to a native *ui.Signal[float64].
func (p Props) FloatSignal(key string, def float64) *ui.Signal[float64] {
	return p.s.bindFloatSignalProp(p.props, p.propsVal, p.s.r.KeyFromGoString(key), def)
}

// Int reads an int prop, returning def if absent.
func (p Props) Int(key string, def int) int {
	if v, ok := p.s.getStaticInt(p.props, p.s.r.KeyFromGoString(key)); ok {
		return v
	}
	return def
}

// IntSignal binds an int prop to a native *ui.Signal[int].
func (p Props) IntSignal(key string, def int) *ui.Signal[int] {
	return p.s.bindIntSignalProp(p.props, p.propsVal, p.s.r.KeyFromGoString(key), def)
}

// Any reads a prop and converts it to a Go value (map, slice, string, float64, bool, etc.).
func (p Props) Any(key string) (any, bool) {
	v, ok := p.s.readPropUntracked(p.props, p.s.r.KeyFromGoString(key))
	if !ok || v.IsUndefined() {
		return nil, false
	}
	gv, err := p.s.r.ToGoStrict(v)
	if err != nil {
		return nil, false
	}
	return gv, true
}

// Callback returns a Go function that invokes the JS callback prop named key,
// or nil if key is absent or not callable. Must be called from the UI thread
// (e.g. inside a MyGo event handler).
func (p Props) Callback(key string) func(args ...any) {
	fn := p.s.getCallbackProp(p.props, p.s.r.KeyFromGoString(key))
	if fn == nil {
		return nil
	}
	s := p.s
	return func(args ...any) {
		jsArgs := make([]engine.Value, len(args))
		for i, a := range args {
			v, err := goToJS(s.r, a)
			if err != nil {
				s.app.reportError(err)
				return
			}
			jsArgs[i] = v
		}
		if _, err := s.callFn(fn, engine.Undefined(), jsArgs); err != nil {
			s.app.reportError(formatRuntimeError(s.r, err))
		}
	}
}

// ApplyStyle applies the JSX `style` prop (including dynamic styles and
// precompiled `createStyle` handles) to el.
func (p Props) ApplyStyle(el ui.Element) {
	if p.props == nil {
		return
	}
	p.s.applyClassProp(p.props, p.propsVal, func(attrs ...styleAttr) { el.Style(attrs...) })
	p.s.applyStyleProp(p.props, p.propsVal, func(attrs ...styleAttr) { el.Style(attrs...) })
}

// ApplyCommon applies all standard JSX props (`style`, `disabled`, `label`,
// `tooltip`, `onClick`, `onDraw`, `ref`, etc.) to el.
func (p Props) ApplyCommon(el ui.Element) {
	p.s.applyCommonProps(el, p.props, p.propsVal)
}

// MountChildren mounts the JSX children passed inside the component into the
// current MyGo container.
func (p Props) MountChildren() {
	if err := p.s.mountChildrenCallback(p.childrenVal); err != nil {
		p.s.app.reportError(formatRuntimeError(p.s.r, err))
	}
}

// Component registers a Go-backed UI component under "mygo/go" so TSX can render
// any Go `ui` widget package (`ui/editor`, `ui/richtext`, `ui/chart`,
// `ui/markdown`, `plugins/terminal`, `ui/shader`, or custom `ui.Painter` views)
// directly as a JSX tag:
//
//	app.Component("CodeEditor", func(p tsx.Props) {
//	    ed := editor.New(p.StringSignal("value", ""), editor.Options{Language: p.String("language")})
//	    p.ApplyCommon(ed)
//	})
//
// In TSX:
//
//	import { CodeEditor } from "mygo/go"
//	<CodeEditor value={code} language="go" style={{ grow: 1, width: "fill" }} />
func (a *App) Component(name string, mount func(p Props)) *App {
	a.registerComponent(name, mount, nil)
	return a
}

// TypedComponent registers a Go-backed UI component like App.Component and also
// records Go struct type P so `mygo-tsx generate` emits strongly-typed JSX props
// for it in `app/mygo.d.ts`.
func TypedComponent[P any](a *App, name string, mount func(p Props)) *App {
	a.registerComponent(name, mount, reflect.TypeFor[P]())
	return a
}

func (a *App) registerComponent(name string, mount func(p Props), propsType reflect.Type) {
	if name == "" {
		panic("tsx: component name cannot be empty")
	}
	if mount == nil {
		panic(fmt.Sprintf("tsx: component %q mount func cannot be nil", name))
	}
	defer a.bound() // after the unlock
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.components == nil {
		a.components = make(map[string]*boundComponent)
	}
	if _, exists := a.components[name]; !exists {
		a.componentOrder = append(a.componentOrder, name)
	}
	a.components[name] = &boundComponent{
		name:      name,
		mount:     mount,
		propsType: propsType,
	}
	a.goModDirty = true
}

func (s *session) mountGoComponent(comp *boundComponent, propsVal, childrenVal engine.Value) (engine.Value, error) {
	var props *engine.Object
	if propsVal.IsObject() {
		props = propsVal.AsObject()
	}
	comp.mount(Props{
		s:           s,
		props:       props,
		propsVal:    propsVal,
		childrenVal: childrenVal,
	})
	return engine.Undefined(), nil
}
