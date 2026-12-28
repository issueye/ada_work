package tailwind

import (
	"fmt"
	"sort"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type utilityResult struct {
	attrs      []s.Attr
	colorProp  string // "bg", "text", "border", "placeholder", "caret"
	color      s.Color
	transition *transitionToken
}

type transitionToken struct {
	kind            string
	duration        time.Duration
	hasDuration     bool
	delay           time.Duration
	hasDelay        bool
	ease            string
	exitDuration    time.Duration
	hasExitDuration bool
	exitDelay       time.Duration
	hasExitDelay    bool
	exitEase        string
}

type group struct {
	path       []string
	attrs      []s.Attr
	colors     map[string]s.Color
	darkColors map[string]s.Color
}

var canonicalVariants = map[string]string{
	"hover":         "hover",
	"active":        "pressed",
	"pressed":       "pressed",
	"focus":         "focus",
	"focus-visible": "focus-visible",
	"focus-within":  "focus-within",
	"disabled":      "disabled",
	"checked":       "checked",
	"invalid":       "invalid",
	"group-hover":   "group-hover",
	"group-active":  "group-pressed",
	"group-pressed": "group-pressed",
	"enter":         "enter",
	"exit":          "exit",
}

type classParser struct {
	e         *Engine
	groups    map[string]*group
	order     []string
	ts        transitionTracker
	expanding map[string]bool
	depth     int
}

func newClassParser(e *Engine) *classParser {
	return &classParser{
		e:         e,
		groups:    map[string]*group{},
		expanding: map[string]bool{},
	}
}

func (e *Engine) parse(key string) parseResult {
	return e.parseAtDepth(key, 0)
}

func (e *Engine) parseAtDepth(key string, depth int) parseResult {
	p := newClassParser(e)
	p.depth = depth
	for _, raw := range strings.Fields(key) {
		if err := p.emitToken(raw); err != nil {
			return parseResult{err: err}
		}
	}
	return p.finish()
}

func (p *classParser) group(path []string) *group {
	key := strings.Join(path, "\x00")
	if g, ok := p.groups[key]; ok {
		return g
	}
	g := &group{path: path}
	p.groups[key] = g
	p.order = append(p.order, key)
	return g
}

func (p *classParser) emitToken(raw string) error {
	parts := splitVariantToken(raw)
	if len(parts) == 0 {
		return nil
	}
	utility := parts[len(parts)-1]
	if utility == "" {
		return fmt.Errorf("class %q has an empty utility", raw)
	}
	variants := parts[:len(parts)-1]
	if strings.HasPrefix(utility, "animate-") {
		return fmt.Errorf("class %q: animate-* classes are animations, not style utilities; use ParseAnimation(...) instead of Parse", raw)
	}

	// Recipes expand to ordinary class tokens in place so their attributes keep
	// token order and transition options compose with surrounding classes.
	if recipeTokens, ok := p.e.recipes[utility]; ok {
		if len(variants) > 0 {
			return fmt.Errorf("class %q: recipes cannot be used with variants; put state variants inside the recipe", raw)
		}
		if p.expanding[utility] {
			return fmt.Errorf("class %q: recursive recipe %q", raw, utility)
		}
		if len(p.expanding) >= 16 {
			return fmt.Errorf("class %q: recipes nested too deeply", raw)
		}
		p.expanding[utility] = true
		defer delete(p.expanding, utility)
		for _, tok := range recipeTokens {
			if err := p.emitToken(tok); err != nil {
				return fmt.Errorf("recipe %q: %w", utility, err)
			}
		}
		return nil
	}

	var statePath []string
	isDark := false
	for _, v := range variants {
		if v == "dark" {
			if isDark {
				return fmt.Errorf("class %q repeats dark: variant", raw)
			}
			isDark = true
			continue
		}
		canon, ok := canonicalVariants[v]
		if !ok {
			return fmt.Errorf("class %q: unsupported variant %q", raw, v+":")
		}
		statePath = append(statePath, canon)
	}
	if len(statePath) > 1 {
		return fmt.Errorf("class %q: multiple state variants are not supported (MyGo state layers cannot nest)", raw)
	}

	res, known, err := p.e.parseUtility(utility, p.depth)
	if err != nil {
		return fmt.Errorf("class %q: %w", raw, err)
	}
	if !known {
		if p.e.ignoreUnknown {
			return nil
		}
		return fmt.Errorf("unknown class %q", raw)
	}
	if res.transition != nil {
		if len(variants) > 0 {
			return fmt.Errorf("class %q: transition utilities cannot use variants", raw)
		}
		p.ts.apply(res.transition)
		return nil
	}

	g := p.group(statePath)
	if isDark {
		if res.colorProp == "" {
			return fmt.Errorf("class %q: dark: supports color utilities only", raw)
		}
		if g.darkColors == nil {
			g.darkColors = map[string]s.Color{}
		}
		g.darkColors[res.colorProp] = res.color
		return nil
	}
	g.attrs = append(g.attrs, res.attrs...)
	if res.colorProp != "" {
		if g.colors == nil {
			g.colors = map[string]s.Color{}
		}
		g.colors[res.colorProp] = res.color
	}
	return nil
}

func (p *classParser) finish() parseResult {
	if p.ts.seen && !p.ts.used {
		return parseResult{err: fmt.Errorf("transition options (duration/ease/delay) need a transition* class in the same class list")}
	}
	base := p.groups[""]
	if base == nil {
		base = p.group(nil)
	}
	if p.ts.used {
		base.attrs = append(base.attrs, p.ts.attr())
	}

	attrs := make([]s.Attr, 0, 8)
	appendGroup := func(g *group) error {
		groupAttrs := append([]s.Attr(nil), g.attrs...)
		if len(g.darkColors) > 0 {
			props := make([]string, 0, len(g.darkColors))
			for prop := range g.darkColors {
				props = append(props, prop)
			}
			sort.Strings(props)
			for _, prop := range props {
				dark := g.darkColors[prop]
				light, ok := g.colors[prop]
				if !ok && g != base {
					light, ok = base.colors[prop]
				}
				if !ok {
					return fmt.Errorf("dark:%s requires a matching light color utility in the same class list", colorPropClass(prop))
				}
				groupAttrs = append(groupAttrs, colorAttr(prop, s.LightDark(light, dark)))
			}
		}
		if len(groupAttrs) == 0 {
			return nil
		}
		if len(g.path) == 0 {
			attrs = append(attrs, groupAttrs...)
			return nil
		}
		inner := groupAttrs
		for i := len(g.path) - 1; i >= 0; i-- {
			inner = []s.Attr{stateAttr(g.path[i], inner...)}
		}
		attrs = append(attrs, inner...)
		return nil
	}

	if err := appendGroup(base); err != nil {
		return parseResult{err: err}
	}
	for _, key := range p.order {
		if key == "" {
			continue
		}
		if err := appendGroup(p.groups[key]); err != nil {
			return parseResult{err: err}
		}
	}

	if len(attrs) == 0 {
		return parseResult{bundle: s.Of()}
	}
	return parseResult{attrs: attrs, bundle: s.Of(attrs...)}
}

func stateAttr(name string, attrs ...s.Attr) s.Attr {
	switch name {
	case "hover":
		return s.Hover(attrs...)
	case "pressed":
		return s.Pressed(attrs...)
	case "focus":
		return s.Focused(attrs...)
	case "focus-visible":
		return s.FocusVisible(attrs...)
	case "focus-within":
		return s.FocusWithin(attrs...)
	case "disabled":
		return s.Disabled(attrs...)
	case "checked":
		return s.Checked(attrs...)
	case "invalid":
		return s.Invalid(attrs...)
	case "group-hover":
		return s.GroupHover(attrs...)
	case "group-pressed":
		return s.GroupPressed(attrs...)
	case "enter":
		return s.Enter(attrs...)
	case "exit":
		return s.Exit(attrs...)
	default:
		return s.Of(attrs...)
	}
}

func colorAttr(prop string, c s.Color) s.Attr {
	switch prop {
	case "bg":
		return s.Background(c)
	case "text":
		return s.TextColor(c)
	case "border":
		return s.BorderColor(c)
	case "placeholder":
		return s.PlaceholderColor(c)
	case "caret":
		return s.CaretColor(c)
	default:
		return s.Of()
	}
}

func colorPropClass(prop string) string {
	switch prop {
	case "bg":
		return "bg-*"
	case "text":
		return "text-*"
	case "border":
		return "border-*"
	case "placeholder":
		return "placeholder-*"
	case "caret":
		return "caret-*"
	default:
		return prop
	}
}

type transitionTracker struct {
	seen            bool
	used            bool
	colors          bool
	opacity         bool
	radius          bool
	shadow          bool
	pose            bool
	position        bool
	size            bool
	width           bool
	height          bool
	duration        time.Duration
	hasDuration     bool
	delay           time.Duration
	hasDelay        bool
	ease            string
	exitDuration    time.Duration
	hasExitDuration bool
	exitDelay       time.Duration
	hasExitDelay    bool
	exitEase        string
}

func (tt *transitionTracker) apply(t *transitionToken) {
	tt.seen = true
	if t.kind != "" {
		tt.used = true
		// Multiple transition-* tokens accumulate their properties.
		switch t.kind {
		case "transition":
			tt.colors, tt.opacity, tt.radius, tt.shadow, tt.pose = true, true, true, true, true
		case "transition-colors":
			tt.colors = true
		case "transition-opacity":
			tt.opacity = true
		case "transition-shadow":
			tt.shadow = true
		case "transition-transform":
			tt.pose = true
		case "transition-all":
			tt.colors, tt.opacity, tt.radius, tt.shadow, tt.pose, tt.position, tt.size = true, true, true, true, true, true, true
		case "transition-layout":
			tt.position, tt.size = true, true
		case "transition-width":
			tt.width = true
		case "transition-height":
			tt.height = true
		case "transition-size":
			tt.size = true
		case "transition-position":
			tt.position = true
		}
	}
	if t.hasDuration {
		tt.duration = t.duration
		tt.hasDuration = true
	}
	if t.hasDelay {
		tt.delay = t.delay
		tt.hasDelay = true
	}
	if t.ease != "" {
		tt.ease = t.ease
	}
	if t.hasExitDuration {
		tt.exitDuration = t.exitDuration
		tt.hasExitDuration = true
	}
	if t.hasExitDelay {
		tt.exitDelay = t.exitDelay
		tt.hasExitDelay = true
	}
	if t.exitEase != "" {
		tt.exitEase = t.exitEase
	}
}

func (tt *transitionTracker) transition() *ui.Transition {
	var anim ui.Animation
	switch tt.ease {
	case "spring-smooth", "spring-snappy", "spring-bouncy":
		switch tt.ease {
		case "spring-smooth":
			anim = ui.Smooth
		case "spring-snappy":
			anim = ui.Snappy
		default:
			anim = ui.Bouncy
		}
		if tt.hasDuration {
			anim.Spring.Duration = tt.duration
		}
	default:
		dur := 150 * time.Millisecond
		if tt.hasDuration {
			dur = tt.duration
		}
		ease := ui.EaseOut
		switch tt.ease {
		case "linear":
			ease = ui.Linear
		case "in":
			ease = ui.EaseIn
		case "out":
			ease = ui.EaseOut
		case "in-out":
			ease = ui.EaseInOut
		}
		anim = ui.Animation{Duration: dur, Ease: ease}
	}
	if tt.hasDelay {
		anim.Delay = tt.delay
	}

	tr := &ui.Transition{
		Animation: anim,
		Colors:    tt.colors,
		Opacity:   tt.opacity,
		Radius:    tt.radius,
		Shadow:    tt.shadow,
		Pose:      tt.pose,
		Position:  tt.position,
		Size:      tt.size,
		Width:     tt.width,
		Height:    tt.height,
	}
	if tt.hasExitDuration {
		if tt.exitDuration == 0 {
			// A negative ExitDuration makes the element leave at once.
			tr.ExitDuration = -time.Nanosecond
		} else {
			tr.ExitDuration = tt.exitDuration
		}
	}
	if tt.hasExitDelay {
		tr.ExitDelay = tt.exitDelay
	}
	switch tt.exitEase {
	case "linear":
		tr.ExitEase = ui.Linear
	case "in":
		tr.ExitEase = ui.EaseIn
	case "out":
		tr.ExitEase = ui.EaseOut
	case "in-out":
		tr.ExitEase = ui.EaseInOut
	}
	return tr
}

func (tt *transitionTracker) attr() s.Attr {
	return ui.Animate(tt.transition())
}

// splitVariantToken splits "dark:hover:bg-pink-100" into its variant prefixes
// and utility while ignoring colons inside arbitrary [] or () values.
func splitVariantToken(tok string) []string {
	var parts []string
	depth := 0
	start := 0
	for i := 0; i < len(tok); i++ {
		switch tok[i] {
		case '[', '(':
			depth++
		case ']', ')':
			if depth > 0 {
				depth--
			}
		case ':':
			if depth == 0 {
				parts = append(parts, tok[start:i])
				start = i + 1
			}
		}
	}
	parts = append(parts, tok[start:])
	return parts
}
