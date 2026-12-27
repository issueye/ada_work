package uiarc

import (
	"sync"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type Reveal uint8

const (
	Crossfade Reveal = iota
	Eclipse
	Split
	Rise
)

// Appearance belongs to one window. ReduceMotion adds to, never cancels,
// the desktop preference.
type Appearance struct {
	Dark, ReduceMotion *ui.Signal[bool]
	Accent             *ui.Signal[Accent]
	Reveal             *ui.Signal[Reveal]
	Spacing            *ui.Signal[float32]
}

func NewAppearance(isDark bool, accent Accent) *Appearance {
	return &Appearance{Dark: ui.NewSignal(isDark), Accent: ui.NewSignal(accent),
		ReduceMotion: ui.NewSignal(false), Reveal: ui.NewSignal(Crossfade), Spacing: ui.NewSignal[float32](4)}
}

type tokenScope struct {
	tokens func() Tokens
	theme  func() *ui.Theme
}

var tokenScopes struct {
	mu    sync.RWMutex
	stack []tokenScope
	byRef map[*ui.Theme]tokenScope
}

func pushTokenScope(reader tokenScope) func() {
	tokenScopes.mu.Lock()
	tokenScopes.stack = append(tokenScopes.stack, reader)
	tokenScopes.mu.Unlock()
	return func() {
		tokenScopes.mu.Lock()
		if n := len(tokenScopes.stack); n > 0 {
			tokenScopes.stack[n-1] = tokenScope{}
			tokenScopes.stack = tokenScopes.stack[:n-1]
		}
		tokenScopes.mu.Unlock()
	}
}

func currentScope() tokenScope {
	tokenScopes.mu.RLock()
	defer tokenScopes.mu.RUnlock()
	if n := len(tokenScopes.stack); n > 0 {
		return tokenScopes.stack[n-1]
	}
	window := ui.Current()
	if scope, ok := tokenScopes.byRef[ui.Untrack(window.Theme)]; ok {
		return scope
	}
	return tokenScope{tokens: func() Tokens { return TokensOf(window.Theme()) }, theme: window.Theme}
}

func currentTheme() func() *ui.Theme { return currentScope().theme }

func registerScopeRef(ref *ui.Theme, reader tokenScope) {
	tokenScopes.mu.Lock()
	if tokenScopes.byRef == nil {
		tokenScopes.byRef = map[*ui.Theme]tokenScope{}
	}
	tokenScopes.byRef[ref] = reader
	tokenScopes.mu.Unlock()
}

func unregisterScopeRef(ref *ui.Theme) {
	if ref == nil {
		return
	}
	tokenScopes.mu.Lock()
	delete(tokenScopes.byRef, ref)
	tokenScopes.mu.Unlock()
}

// CurrentTokens returns a reactive Tokens reader bound to the nearest KitProvider
// or ThemeScope (including nested ThemeScopes), falling back to TokensOf(ui.Current().Theme()).
// Call inside a view or component builder, and invoke the returned reader inside bindings.
func CurrentTokens() func() Tokens {
	return currentScope().tokens
}

// KitProvider owns the window theme and motion settings for its lifetime.
// Call once at the root. For a subtree use ThemeScope instead.
func KitProvider(appearance *Appearance, content func()) ui.Element {
	window := ui.Current()
	ui.Watch(appearance.ReduceMotion.Get, func(reduce, _ bool) {
		mode := ui.MotionSystem
		if reduce {
			mode = ui.MotionReduced
		}
		window.SetMotion(mode)
	})
	vibrant := window.Vibrancy()
	isFlyout := false
	if hostWin := mygo.CurrentWindow(); hostWin != nil {
		isFlyout = hostWin.IsFlyout()
	}
	root := ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).
		Style(s.Dynamic(func() s.Attr {
			if vibrant.Get() || isFlyout {
				return s.Background(s.Transparent)
			}
			return s.Background(s.Palette.Background)
		}))
	progress := ui.NewAnimated(1, ui.Animation{Duration: defaults.Duration.Considered, Ease: defaults.Ease.Standard})
	var reveal Reveal
	var previous s.Color
	ui.Watch(appearance.Dark.Get, func(isDark, _ bool) {
		if previous.IsSet() && !window.Preferences().ReduceMotion && !window.Instant() {
			reveal = appearance.Reveal.Peek()
			progress.Jump(0)
			progress.Set(1)
		}
		previous = Palette(!isDark, appearance.Accent.Peek()).Background
	})
	type themeKey struct {
		dark         bool
		accent       Accent
		highContrast bool
		textScale    float32
		spacing      float32
	}
	ui.Watch(func() themeKey {
		preferences := window.Preferences()
		spacing := float32(4)
		if appearance.Spacing != nil {
			spacing = appearance.Spacing.Get()
		}
		return themeKey{appearance.Dark.Get(), appearance.Accent.Get(), preferences.HighContrast, preferences.TextScale, spacing}
	}, func(key, _ themeKey) {
		theme := Palette(key.dark, key.accent).Theme()
		theme.Spacing = key.spacing
		window.SetTheme(theme.WithPreferences(ui.Preferences{HighContrast: key.highContrast, TextScale: key.textScale}))
		if hostWin := mygo.CurrentWindow(); hostWin != nil {
			applyWindowTheme(hostWin, appearance, ui.Untrack(vibrant.Get))
		}
	})
	ui.Watch(vibrant.Get, func(on, _ bool) {
		if hostWin := mygo.CurrentWindow(); hostWin != nil {
			applyWindowTheme(hostWin, appearance, on)
		}
	})
	ui.Effect(func() {
		progress.Get()
		root.Repaint()
	})
	windowTokens := ui.NewMemo(func() Tokens {
		return Palette(appearance.Dark.Get(), appearance.Accent.Get())
	})
	return root.DrawOver(func(painter *ui.Painter, bounds ui.Rect) {
		if value := progress.Peek(); value < 1 && !painter.ReduceMotion() {
			drawReveal(painter, bounds, previous, reveal, value)
		}
	}).Children(func() {
		defer pushTokenScope(tokenScope{tokens: windowTokens.Get, theme: window.Theme})()
		content()
	})
}

func drawReveal(painter *ui.Painter, bounds ui.Rect, previous s.Color, reveal Reveal, value float32) {
	veil := previous.Alpha(.65 * (1 - value))
	switch reveal {
	case Crossfade:
		painter.Fill(bounds, veil, 0)
	case Eclipse:
		painter.FillRadialGradient(bounds, ui.RadialGradient{Stops: []ui.GradientStop{
			{At: value, Color: s.Transparent}, {At: min(1, value+.08), Color: veil},
		}}, 0)
	case Split:
		width := bounds.W
		bounds.W *= (1 - value) / 2
		painter.Fill(bounds, veil, 0)
		bounds.X += width - bounds.W
		painter.Fill(bounds, veil, 0)
	case Rise:
		bounds.H *= 1 - value
		painter.Fill(bounds, veil, 0)
	}
}

// ThemeScope keeps native controls, overlays, and scoped Tokens in the local theme.
func ThemeScope[Theme ui.ThemeValue](theme Theme, content func()) ui.Element {
	parent := currentScope()
	var readTheme func() *ui.Theme
	switch value := any(theme).(type) {
	case *ui.Theme:
		if value == nil {
			return ui.Themed(value).Children(func() {
				defer pushTokenScope(parent)()
				content()
			})
		}
		clone := *value
		ref := &clone
		resolved := TokensOf(ref)
		reader := tokenScope{tokens: func() Tokens { return resolved }, theme: func() *ui.Theme { return ref }}
		registerScopeRef(ref, reader)
		ui.OnCleanup(func() { unregisterScopeRef(ref) })
		return ui.Themed(ref).Children(func() {
			defer pushTokenScope(reader)()
			content()
		})
	case func() *ui.Theme:
		readTheme = value
	case *ui.Signal[*ui.Theme]:
		readTheme = value.Get
	case *ui.Memo[*ui.Theme]:
		readTheme = value.Get
	case *ui.Async[*ui.Theme]:
		readTheme = value.Get
	}

	memo := ui.NewMemo(func() Tokens {
		if local := readTheme(); local != nil {
			return TokensOf(local)
		}
		return parent.tokens()
	})
	reader := tokenScope{tokens: memo.Get, theme: func() *ui.Theme {
		if local := readTheme(); local != nil {
			return local
		}
		return parent.theme()
	}}
	var lastLocal, activeRef *ui.Theme
	themedArg := func() *ui.Theme {
		local := readTheme()
		if local == nil {
			if activeRef != nil {
				unregisterScopeRef(activeRef)
				activeRef = nil
				lastLocal = nil
			}
			return nil
		}
		if local == lastLocal && activeRef != nil {
			return activeRef
		}
		clone := *local
		nextRef := &clone
		tokenScopes.mu.Lock()
		if tokenScopes.byRef == nil {
			tokenScopes.byRef = map[*ui.Theme]tokenScope{}
		}
		if activeRef != nil {
			delete(tokenScopes.byRef, activeRef)
		}
		tokenScopes.byRef[nextRef] = reader
		tokenScopes.mu.Unlock()
		activeRef = nextRef
		lastLocal = local
		return activeRef
	}
	ui.OnCleanup(func() {
		unregisterScopeRef(activeRef)
		activeRef = nil
		lastLocal = nil
	})
	return ui.Themed(themedArg).Children(func() {
		defer pushTokenScope(reader)()
		content()
	})
}

func ThemeSwitch(appearance *Appearance, override Override) ui.Element {
	if override.Content.Render == nil {
		override.Style = append([]s.Attr{s.Size(38), s.MinHeight(38), s.Padding(0), s.Radius(12), s.AlignSelf(s.Center)}, override.Style...)
	} else {
		override.Style = append([]s.Attr{s.AlignSelf(s.Center)}, override.Style...)
	}
	toggleIcon(&override, appearance.Dark, lucide.Moon, lucide.Sun)
	return Button("Dark mode", ButtonOptions{Variant: Secondary, Size: Small, Override: override}).
		Role(ui.RoleToggleButton).Checked(appearance.Dark).OnClick(func() { appearance.Dark.Set(!appearance.Dark.Peek()) })
}
