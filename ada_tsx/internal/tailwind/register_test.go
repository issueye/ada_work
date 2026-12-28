package tailwind

import (
	"fmt"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
)

func staticUtility(attrs ...s.Attr) UtilityHandler {
	return func(ctx UtilityContext, args map[string]string) (s.Attr, error) {
		return s.Of(attrs...), nil
	}
}

func TestRegisterExactPatternAndCache(t *testing.T) {
	e := New(Config{})

	// Unknown classes are cached as errors; registering a rule must clear that.
	if _, err := e.Parse("card-base"); err == nil {
		t.Fatal("card-base should be unknown before registration")
	}
	err := e.Register("card-base", staticUtility(
		s.Padding(16),
		s.Radius(20),
		s.Background(s.Hex("#FFFFFF")),
	))
	if err != nil {
		t.Fatalf("Register: %v", err)
	}

	r := s.Resolve(e.Class("card-base p-2"))
	if got := r.Padding().Top; got != 8 {
		t.Errorf("padding = %v, want 8 after later p-2", got)
	}
	if got := r.Radius(); got != 20 {
		t.Errorf("radius = %v, want 20", got)
	}
	if got := r.Background(); got != s.Hex("#FFFFFF") {
		t.Errorf("background = %v, want white", got)
	}
	if _, err := e.Parse("hover:card-base"); err != nil {
		t.Errorf("custom utility under hover: %v", err)
	}

	// A handler without placeholders receives an empty args map.
	argsLen := -1
	if err := e.Register("fixed-token", func(ctx UtilityContext, args map[string]string) (s.Attr, error) {
		argsLen = len(args)
		return s.Padding(5), nil
	}); err != nil {
		t.Fatalf("Register fixed-token: %v", err)
	}
	if got := s.Resolve(e.Class("fixed-token")).Padding().Top; got != 5 {
		t.Errorf("fixed-token padding = %v, want 5", got)
	}
	if argsLen != 0 {
		t.Errorf("fixed-token args length = %d, want 0", argsLen)
	}

	// Custom exact tokens can override built-in utilities, and previously
	// parsed strings are invalidated by the registration.
	if got := s.Resolve(e.Class("p-4")).Padding().Top; got != 16 {
		t.Fatalf("built-in p-4 padding = %v, want 16", got)
	}
	if err := e.Register("p-4", staticUtility(s.Padding(99))); err != nil {
		t.Fatalf("override built-in: %v", err)
	}
	if got := s.Resolve(e.Class("p-4")).Padding().Top; got != 99 {
		t.Errorf("overridden p-4 padding = %v, want 99", got)
	}

	if err := e.Register("card-base", staticUtility(s.Padding(1))); err == nil {
		t.Errorf("duplicate utility should fail")
	}
	if err := e.RegisterClasses("card-base", "p-4"); err == nil {
		t.Errorf("class recipe colliding with utility should fail")
	}
	if err := e.Register("card-base", nil); err == nil {
		t.Errorf("nil handler should fail")
	}
}

func TestRegisterPatterns(t *testing.T) {
	e := New(Config{})
	err := e.Register("tint-{pad}-{color}", func(ctx UtilityContext, args map[string]string) (s.Attr, error) {
		pad, err := ctx.Spacing(args["pad"])
		if err != nil {
			return s.Attr{}, err
		}
		color, ok, err := ctx.Color(args["color"])
		if err != nil {
			return s.Attr{}, err
		}
		if !ok {
			return s.Attr{}, fmt.Errorf("unknown color %q", args["color"])
		}
		return s.Of(s.Padding(pad), s.Background(color)), nil
	})
	if err != nil {
		t.Fatalf("Register: %v", err)
	}

	r := s.Resolve(e.Class("tint-4-pink-500"))
	if got := r.Padding().Top; got != 16 {
		t.Errorf("tint-4 padding = %v, want 16", got)
	}
	if got := r.Background(); got != s.Hex("#EC4899") {
		t.Errorf("tint pink-500 = %v, want #EC4899", got)
	}

	// Non-last placeholders are minimal; the last placeholder takes the rest,
	// including hyphens and slashes.
	r = s.Resolve(e.Class("tint-[10px]-pink-500/50"))
	if got := r.Padding().Top; got != 10 {
		t.Errorf("tint-[10px] padding = %v, want 10", got)
	}
	bg := r.Background()
	if bg.R != 236 || bg.G != 72 || bg.B != 153 || bg.A < 126 || bg.A > 130 {
		t.Errorf("tint pink-500/50 = rgba(%d,%d,%d,%d), want pink-500 at 50%%", bg.R, bg.G, bg.B, bg.A)
	}

	r = s.Resolve(e.Class("tint-2-[#FF00AA]"))
	if got := r.Background(); got != s.Hex("#FF00AA") {
		t.Errorf("tint arbitrary color = %v, want #FF00AA", got)
	}

	if _, err := e.Parse("hover:tint-4-white"); err != nil {
		t.Errorf("custom pattern under hover: %v", err)
	}
	if _, err := e.Parse("tint-4-nope"); err == nil || !strings.Contains(err.Error(), "unknown color") {
		t.Errorf("custom pattern handler error = %v, want unknown color", err)
	}
	if _, err := e.Parse("tint-4"); err == nil || !strings.Contains(err.Error(), "unknown class") {
		t.Errorf("non-matching shorter token error = %v, want unknown class", err)
	}

	// A single trailing placeholder captures hyphenated values.
	var captured string
	if err := e.Register("fill-{color}", func(ctx UtilityContext, args map[string]string) (s.Attr, error) {
		captured = args["color"]
		c, ok, err := ctx.Color(captured)
		if err != nil {
			return s.Attr{}, err
		}
		if !ok {
			return s.Attr{}, fmt.Errorf("unknown color %q", captured)
		}
		return s.Background(c), nil
	}); err != nil {
		t.Fatalf("Register fill: %v", err)
	}
	r = s.Resolve(e.Class("fill-pink-500"))
	if captured != "pink-500" {
		t.Errorf("captured = %q, want pink-500", captured)
	}
	if r.Background() != s.Hex("#EC4899") {
		t.Errorf("fill background = %v, want pink-500", r.Background())
	}

	// More literal characters win over a generic pattern.
	if err := e.Register("chip-{value}", staticUtility(s.Radius(4))); err != nil {
		t.Fatal(err)
	}
	if err := e.Register("chip-hot-{value}", staticUtility(s.Radius(14))); err != nil {
		t.Fatal(err)
	}
	if got := s.Resolve(e.Class("chip-hot-md")).Radius(); got != 14 {
		t.Errorf("specific pattern radius = %v, want 14", got)
	}
	if got := s.Resolve(e.Class("chip-cold")).Radius(); got != 4 {
		t.Errorf("generic pattern radius = %v, want 4", got)
	}

	// Number, Length and Arbitrary helpers.
	if err := e.Register("grow-{n}-{len}", func(ctx UtilityContext, args map[string]string) (s.Attr, error) {
		n, err := ctx.Number(args["n"])
		if err != nil {
			return s.Attr{}, err
		}
		l, err := ctx.Length(args["len"])
		if err != nil {
			return s.Attr{}, err
		}
		if _, isArb := ctx.Arbitrary(args["len"]); isArb != strings.HasPrefix(args["len"], "[") {
			return s.Attr{}, fmt.Errorf("Arbitrary mismatch for %q", args["len"])
		}
		return s.Of(s.Grow(n), s.Width(l)), nil
	}); err != nil {
		t.Fatal(err)
	}
	r = s.Resolve(e.Class("grow-[1.5]-full"))
	if got := r.Grow(); got != 1.5 {
		t.Errorf("grow = %v, want 1.5", got)
	}
	if got := r.Width(); got != s.Fill {
		t.Errorf("width = %v, want fill", got)
	}
	r = s.Resolve(e.Class("grow-2-[260px]"))
	if got := r.Width(); got != s.Px(260) {
		t.Errorf("width = %v, want 260px", got)
	}

	// A custom pattern overrides built-in utilities too.
	if err := e.Register("p-{value}", staticUtility(s.Padding(7))); err != nil {
		t.Fatal(err)
	}
	if got := s.Resolve(e.Class("p-4")).Padding().Top; got != 7 {
		t.Errorf("pattern override p-4 = %v, want 7", got)
	}

	// A zero Attr from a handler is treated as a no-op.
	if err := e.Register("zero-{value}", func(ctx UtilityContext, args map[string]string) (s.Attr, error) {
		return s.Attr{}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Parse("zero-anything"); err != nil {
		t.Errorf("zero attr pattern: %v", err)
	}
}

func TestPatternNestedClasses(t *testing.T) {
	e := New(Config{})
	if err := e.RegisterClasses("card-base", "rounded-2xl bg-white border border-pink-100"); err != nil {
		t.Fatalf("RegisterClasses: %v", err)
	}
	if err := e.Register("nest-{pad}", func(ctx UtilityContext, args map[string]string) (s.Attr, error) {
		pad, err := ctx.Spacing(args["pad"])
		if err != nil {
			return s.Attr{}, err
		}
		base, err := ctx.Class("card-base")
		if err != nil {
			return s.Attr{}, err
		}
		return s.Of(base, s.Padding(pad)), nil
	}); err != nil {
		t.Fatalf("Register nested: %v", err)
	}

	r := s.Resolve(e.Class("nest-4"))
	if got := r.Padding().Top; got != 16 {
		t.Errorf("nested padding = %v, want 16", got)
	}
	if got := r.Radius(); got != 6 {
		t.Errorf("nested radius = %v, want 6", got)
	}
	if got := r.Background(); got != s.Hex("#FFFFFF") {
		t.Errorf("nested background = %v, want white", got)
	}
	if got := r.BorderWidth(); got != 1 {
		t.Errorf("nested border width = %v, want 1", got)
	}
	if got := r.BorderColor(); got != s.Hex("#FCE7F3") {
		t.Errorf("nested border color = %v, want pink-100", got)
	}

	// Nested classes can be computed from captured arguments, and multiple
	// strings can be passed to ctx.Class.
	if err := e.Register("paint-{color}", func(ctx UtilityContext, args map[string]string) (s.Attr, error) {
		return ctx.Class("bg-"+args["color"], "rounded-xl")
	}); err != nil {
		t.Fatal(err)
	}
	r = s.Resolve(e.Class("paint-pink-500"))
	if r.Background() != s.Hex("#EC4899") || r.Radius() != 6 {
		t.Errorf("paint nested = bg %v radius %v, want pink-500/6", r.Background(), r.Radius())
	}

	// Errors from nested classes are returned, not panicked.
	if err := e.Register("badnest-{v}", func(ctx UtilityContext, args map[string]string) (s.Attr, error) {
		return ctx.Class("totally-unknown")
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Parse("badnest-1"); err == nil || !strings.Contains(err.Error(), "totally-unknown") {
		t.Errorf("nested error = %v, want totally-unknown", err)
	}

	// Recursive nested classes hit the depth limit instead of looping forever.
	if err := e.Register("loop-{v}", func(ctx UtilityContext, args map[string]string) (s.Attr, error) {
		return ctx.Class("loop-" + args["v"])
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Parse("loop-x"); err == nil || !strings.Contains(err.Error(), "nesting is too deep") {
		t.Errorf("recursive nested error = %v, want nesting depth error", err)
	}
}

func TestPatternValidation(t *testing.T) {
	handler := staticUtility(s.Padding(1))
	bad := []string{
		"",
		"a-{size",       // unclosed placeholder
		"a-}b",          // unmatched close
		"a-{}",          // empty placeholder name
		"a-{1x}",        // placeholder must start with a letter/underscore
		"a-{x y}",       // whitespace in placeholder
		"x-{a}-{a}",     // duplicate placeholder
		"x-{a}{b}",      // adjacent placeholders
		"two words-{a}", // whitespace in pattern
		"w-{a} {b}",     // whitespace in pattern
		"hover:{a}",     // colon in pattern
	}
	for _, p := range bad {
		e := New(Config{})
		if err := e.Register(p, handler); err == nil {
			t.Errorf("Register(%q) should fail", p)
		}
	}

	e := New(Config{})
	if err := e.Register("ok-{value}", nil); err == nil {
		t.Errorf("nil handler should fail")
	}
	if err := e.Register("ok-{value}", handler); err != nil {
		t.Fatalf("Register: %v", err)
	}
	if err := e.Register("ok-{value}", handler); err == nil {
		t.Errorf("duplicate pattern should fail")
	}

	// A placeholder-free pattern is valid and receives empty args.
	if err := e.Register("fixed", handler); err != nil {
		t.Errorf("fixed pattern should register: %v", err)
	}
	if got := s.Resolve(e.Class("fixed")).Padding().Top; got != 1 {
		t.Errorf("fixed pattern padding = %v, want 1", got)
	}
}

func TestRegisterClasses(t *testing.T) {
	e := New(Config{})

	if _, err := e.Parse("card"); err == nil {
		t.Fatal("card should be unknown before registration")
	}
	if err := e.RegisterClasses("card", "p-4 rounded-2xl bg-white hover:shadow-md"); err != nil {
		t.Fatalf("RegisterClasses card: %v", err)
	}
	r := s.Resolve(e.Class("card p-2"))
	if got := r.Padding().Top; got != 8 {
		t.Errorf("card p-2 padding = %v, want 8", got)
	}
	if got := r.Radius(); got != 6 {
		t.Errorf("card radius = %v, want 6", got)
	}
	if got := r.Background(); got != s.Hex("#FFFFFF") {
		t.Errorf("card background = %v, want white", got)
	}

	// Recipes may reference earlier recipes.
	if err := e.RegisterClasses("base", "p-3 rounded-xl"); err != nil {
		t.Fatalf("RegisterClasses base: %v", err)
	}
	if err := e.RegisterClasses("panel", "base bg-cream"); err != nil {
		t.Fatalf("RegisterClasses panel: %v", err)
	}
	r = s.Resolve(e.Class("panel"))
	if r.Padding().Top != 12 || r.Radius() != 6 || r.Background() != s.Hex("#FFF7FC") {
		t.Errorf("panel = padding %+v radius %v bg %v", r.Padding(), r.Radius(), r.Background())
	}

	// Transition options compose with surrounding tokens because recipes expand
	// in place as ordinary tokens.
	if err := e.RegisterClasses("animated", "transition ease-out"); err != nil {
		t.Fatalf("RegisterClasses animated: %v", err)
	}
	p := newClassParser(e)
	for _, tok := range strings.Fields("animated duration-350") {
		if err := p.emitToken(tok); err != nil {
			t.Fatalf("emit %q: %v", tok, err)
		}
	}
	if res := p.finish(); res.err != nil {
		t.Fatalf("finish recipe transition: %v", res.err)
	}
	if got := p.ts.transition().Animation.Duration; got != 350*time.Millisecond {
		t.Errorf("recipe transition duration = %v, want 350ms", got)
	}

	// Recipes cannot carry outer state variants themselves.
	if _, err := e.Parse("hover:card"); err == nil || !strings.Contains(err.Error(), "recipes cannot be used with variants") {
		t.Errorf("hover:card error = %v, want recipe variant error", err)
	}

	// Validation errors and duplicates.
	if err := e.RegisterClasses("bad", "not-a-class"); err == nil {
		t.Errorf("recipe with unknown class should fail")
	}
	if err := e.RegisterClasses("forward", "later-class p-4"); err == nil {
		t.Errorf("forward recipe reference should fail")
	}
	if err := e.RegisterClasses("", "p-4"); err == nil {
		t.Errorf("empty recipe name should fail")
	}
	if err := e.RegisterClasses("bad name", "p-4"); err == nil {
		t.Errorf("invalid recipe name should fail")
	}
	if err := e.RegisterClasses("empty", "   "); err == nil {
		t.Errorf("empty recipe body should fail")
	}
	if err := e.RegisterClasses("card", "p-4"); err == nil {
		t.Errorf("duplicate recipe should fail")
	}
	if err := e.RegisterClasses("base", "p-4"); err == nil {
		t.Errorf("recipe colliding with recipe should fail")
	}
	if err := e.Register("base", staticUtility(s.Padding(1))); err == nil {
		t.Errorf("utility colliding with recipe should fail")
	}
}

func TestUtilityContextHelpers(t *testing.T) {
	ctx := UtilityContext{Token: "x", Theme: DefaultTheme()}

	pad, err := ctx.Spacing("4")
	if err != nil || pad != 16 {
		t.Errorf("Spacing(4) = %v/%v, want 16/nil", pad, err)
	}
	if _, err := ctx.Spacing("auto"); err == nil {
		t.Errorf("Spacing(auto) should fail")
	}

	l, err := ctx.Length("1/2")
	if err != nil {
		t.Errorf("Length(1/2): %v", err)
	}
	if pct, ok := l.Percent(); !ok || pct != 50 {
		t.Errorf("Length(1/2) = %v (%v%%), want 50%%", l, pct)
	}
	if _, err := ctx.Length("no-such-length"); err == nil {
		t.Errorf("Length(no-such-length) should fail")
	}

	c, ok, err := ctx.Color("pink-500/50")
	if err != nil || !ok || c.R != 236 || c.G != 72 || c.B != 153 {
		t.Errorf("Color(pink-500/50) = %v/%v/%v", c, ok, err)
	}
	if _, ok, err := ctx.Color("nope"); err != nil || ok {
		t.Errorf("Color(nope) = ok %v err %v, want unknown", ok, err)
	}

	n, err := ctx.Number("[1.5]")
	if err != nil || n != 1.5 {
		t.Errorf("Number([1.5]) = %v/%v, want 1.5/nil", n, err)
	}
	if _, err := ctx.Number("nope"); err == nil {
		t.Errorf("Number(nope) should fail")
	}

	if inner, ok := ctx.Arbitrary("[14px]"); !ok || inner != "14px" {
		t.Errorf("Arbitrary([14px]) = %q/%v, want 14px/true", inner, ok)
	}
	if _, ok := ctx.Arbitrary("14px"); ok {
		t.Errorf("Arbitrary(14px) should be false")
	}

	// A hand-built context has no engine for nested Class parsing.
	if _, err := ctx.Class("p-4"); err == nil {
		t.Errorf("Class on a context without engine should fail")
	}
}
