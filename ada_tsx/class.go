package tsx

// Tailwind-style class strings (批1 融合 mygo-tailwind):
//
//	<Row class="gap-2 p-3 rounded-md bg-panel hover:bg-fill-hover">
//	<Row class={() => active() ? "bg-fill-selected" : "bg-panel"}>
//	<Row style={[cx("p-3 rounded-md"), cond && extra]}>
//
// class 先、style 后,后者覆盖。语义色(bg-panel/text-muted/
// border-divider/…)经宿主主题令牌动态映射:令牌信号变化时
// Dynamic 重解析,皮肤/深色切换不 stale。解析在 Go 侧、Parse-only,
// 非法类名 reportError 后按空样式处理,绝不 panic 宿主。

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/MoeForge/moejs/engine"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/issueye/ada_tsx/internal/tailwind"
)

// semanticTokens maps kebab-case class color names to host theme
// token keys (design.FlatTokensOf) with a palette fallback used
// before the host pushes tokens (and for standalone apps).
var semanticTokens = map[string]struct {
	token    string
	fallback style.Color
}{
	"bg":             {"bg", style.Palette.Background},
	"panel":          {"panel", style.Palette.Surface},
	"elevated":       {"elevated", style.Palette.Surface},
	"fill":           {"fill", style.Palette.SurfaceHover},
	"fill-hover":     {"fillHover", style.Palette.SurfaceHover},
	"fill-selected":  {"fillSelected", style.Palette.Selection},
	"divider":        {"divider", style.Palette.Border},
	"border":         {"border", style.Palette.Border},
	"control-border": {"controlBorder", style.Palette.BorderStrong},
	"fg":             {"fg", style.Palette.Text},
	"muted":          {"muted", style.Palette.TextMuted},
	"tertiary":       {"tertiary", style.Palette.TextMuted},
	"accent":         {"accent", style.Palette.Accent},
	"accent-ink":     {"accentInk", style.Palette.Accent},
	"accent-bg":      {"accentBg", style.Palette.Selection},
	"solid":          {"solid", style.Palette.Inverse},
	"solid-hover":    {"solidHover", style.Palette.Inverse},
	"solid-active":   {"solidActive", style.Palette.Inverse},
	"solid-text":     {"solidText", style.Palette.InverseText},
	"disabled-bg":    {"disabledBg", style.Palette.SurfaceHover},
	"disabled-text":  {"disabledText", style.Palette.TextMuted},
	"error":          {"error", style.Palette.Danger},
	"error-text":     {"errorText", style.Palette.Danger},
	"success":        {"success", style.Palette.Success},
	"success-text":   {"successText", style.Palette.Success},
	"warning":        {"warning", style.Palette.Warning},
	"warning-text":   {"warningText", style.Palette.Warning},
}

// classEngineFor returns the App's shared class engine, building it
// (with host recipes) on first use.
func (a *App) classEngineFor() *tailwind.Engine {
	a.classOnce.Do(func() {
		eng := tailwind.New(tailwind.Config{ColorResolver: a.resolveSemanticColor})
		// Host recipes: semantic shorthands authors reach for first.
		// RegisterClasses validates immediately; semantic names are
		// known to the resolver even before tokens arrive.
		for name, classes := range map[string]string{
			"card":      "rounded-md border border-divider bg-panel",
			"row-hover": "rounded-md hover:bg-fill-hover",
			"btn":       "rounded-md px-3 py-1.5 bg-solid text-solid-text",
			"btn-ghost": "rounded-md px-3 py-1.5 text-fg hover:bg-fill-hover",
			"input":     "rounded-md border border-control-border bg-elevated px-2.5 py-1.5 text-fg",
		} {
			if err := eng.RegisterClasses(name, classes); err != nil {
				a.reportError(fmt.Errorf("tsx: register class recipe %q: %w", name, err))
			}
		}
		a.classEngine = eng
	})
	return a.classEngine
}

// resolveSemanticColor is the engine's dynamic color resolver. It
// reads the theme token signal (tracked inside style.Dynamic), so a
// skin/theme change re-resolves semantic classes.
func (a *App) resolveSemanticColor(name string) (style.Color, bool) {
	sem, ok := semanticTokens[name]
	if !ok {
		return style.Color{}, false
	}
	if sig := a.themeSignal(); sig != nil {
		if raw := sig.Get(); raw != "" {
			var tokens map[string]any
			if json.Unmarshal([]byte(raw), &tokens) == nil {
				if v, ok := tokens[sem.token].(string); ok && v != "" {
					if c := parseColorString(v); c != (style.Color{}) {
						return c, true
					}
				}
			}
		}
	}
	return sem.fallback, true
}

func (a *App) themeSignal() *ui.Signal[string] {
	if a.opts.ThemeSignal != nil {
		return a.opts.ThemeSignal
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.themeSig
}

// parseClassString resolves one class string; errors are reported
// and yield an empty attr (never panic the host on plugin input).
func (s *session) parseClassString(classes string) style.Attr {
	if strings.TrimSpace(classes) == "" {
		return style.Attr{}
	}
	attr, err := s.app.classEngineFor().Parse(classes)
	if err != nil {
		s.app.reportError(fmt.Errorf("tsx: class %q: %w", classes, err))
		return style.Attr{}
	}
	return attr
}

// ValidateClassString statically checks a class string against the
// host class engine (semantic tokens + recipes known, no theme
// needed). Used by `ada check` so a mistyped class fails at pack
// time instead of silently rendering unstyled.
func ValidateClassString(classes string) error {
	probe := &App{}
	_, err := probe.classEngineFor().Parse(classes)
	return err
}

// applyClassProp applies `class`/`className` (static string or
// reactive getter). Wrapped in style.Dynamic so semantic colors
// re-resolve when the theme signal changes; static class strings
// hit the engine's bounded parse cache.
func (s *session) applyClassProp(props *engine.Object, propsVal engine.Value, apply func(...style.Attr)) {
	for _, key := range []engine.PropertyKey{s.keys.class, s.keys.className} {
		desc, ok := props.GetOwnProperty(key)
		if !ok {
			continue
		}
		if desc.IsAccessorDescriptor() {
			getter := desc.GetterObject()
			if getter == nil {
				continue
			}
			apply(style.Dynamic(func() style.Attr {
				v, err := s.callFn(getter, propsVal, nil)
				if err != nil {
					s.app.reportError(formatRuntimeError(s.r, err))
					return style.Attr{}
				}
				return s.classValueAttr(v)
			}))
			continue
		}
		v := desc.Value
		if v.IsNullish() || v.IsFalse() {
			continue
		}
		if engine.IsCallable(v) {
			fn := v.AsObject()
			apply(style.Dynamic(func() style.Attr {
				res, err := s.callFn(fn, engine.Undefined(), nil)
				if err != nil {
					s.app.reportError(formatRuntimeError(s.r, err))
					return style.Attr{}
				}
				return s.classValueAttr(res)
			}))
			continue
		}
		classes := valueToString(s.r, v)
		apply(style.Dynamic(func() style.Attr {
			return s.parseClassString(classes)
		}))
	}
}

// classValueAttr accepts a string, or an array/object class list
// (clsx shape) from a reactive getter.
func (s *session) classValueAttr(v engine.Value) style.Attr {
	return s.parseClassString(s.classListString(v))
}

// classListString flattens clsx-shaped values: strings, arrays,
// {class: bool} objects; false/null/undefined drop out.
func (s *session) classListString(v engine.Value) string {
	var parts []string
	var walk func(engine.Value)
	walk = func(v engine.Value) {
		switch {
		case v.IsNullish() || v.IsBool():
		case v.IsString():
			if str := valueToString(s.r, v); strings.TrimSpace(str) != "" {
				parts = append(parts, str)
			}
		case engine.IsArray(v):
			for _, item := range jsArrayValues(s.r, v.AsObject()) {
				walk(item)
			}
		case v.IsObject():
			o := v.AsObject()
			for _, k := range o.OwnEnumerableStringKeys() {
				desc, ok := o.GetOwnProperty(k)
				if ok && !desc.IsAccessorDescriptor() && valueToBool(desc.Value) {
					parts = append(parts, k.String().GoString())
				}
			}
		}
	}
	walk(v)
	return strings.Join(parts, " ")
}

// jsCx implements cx(...classes) from "mygo/ui": conditional class
// composition returning a compiled-style handle usable anywhere a
// style object is (style={[cx("p-3"), cond && extra]}).
func (s *session) jsCx(r *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
	var parts []string
	for _, arg := range args {
		if str := s.classListString(arg); str != "" {
			parts = append(parts, str)
		}
	}
	attr := style.Dynamic(func() style.Attr {
		return s.parseClassString(strings.Join(parts, " "))
	})
	o := r.NewObject()
	o.SetInternal(&compiledStyle{attr: attr})
	return engine.ObjectValue(o), nil
}
