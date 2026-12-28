package tailwind

import (
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func resolve(t *testing.T, classes string) s.Resolved {
	t.Helper()
	attr, err := Parse(classes)
	if err != nil {
		t.Fatalf("Parse(%q): %v", classes, err)
	}
	return s.Resolve(attr)
}

func TestStaticUtilities(t *testing.T) {
	r := resolve(t, "p-4 bg-white text-ink rounded-2xl text-sm font-bold border border-solid border-pink-200")

	if got := r.Padding(); got.Top != 16 || got.Right != 16 || got.Bottom != 16 || got.Left != 16 {
		t.Errorf("padding = %+v, want 16 on every side", got)
	}
	if got := r.Background(); got != s.Hex("#FFFFFF") {
		t.Errorf("background = %v, want white", got)
	}
	if got := r.TextColor(); got != s.Hex("#4B3A6B") {
		t.Errorf("text color = %v, want ink", got)
	}
	if got := r.Radius(); got != 6 {
		t.Errorf("radius = %v, want 6", got)
	}
	if got := r.FontSize(); got != 14 {
		t.Errorf("font size = %v, want 14", got)
	}
	if got := r.FontWeight(); got != s.Bold {
		t.Errorf("font weight = %v, want bold", got)
	}
	if got := r.BorderWidth(); got != 1 {
		t.Errorf("border width = %v, want 1", got)
	}
	if got := r.BorderStyle(); got != s.Solid {
		t.Errorf("border style = %v, want solid", got)
	}
	if got := r.BorderColor(); got != s.Hex("#FBCFE8") {
		t.Errorf("border color = %v, want pink-200", got)
	}
}

func TestSpacingOrderAndNegative(t *testing.T) {
	r := resolve(t, "p-4 px-2 pt-0")
	got := r.Padding()
	if got.Top != 0 || got.Right != 8 || got.Bottom != 16 || got.Left != 8 {
		t.Errorf("padding = %+v, want top 0 right 8 bottom 16 left 8", got)
	}

	r = resolve(t, "-mt-3 mx-auto gap-2")
	m := r.Margin()
	if got := m.Top; got != -12 {
		t.Errorf("margin top = %v, want -12", got)
	}
	if !s.IsAutoMargin(m.Left) || !s.IsAutoMargin(m.Right) {
		t.Errorf("horizontal margin = %v/%v, want auto", m.Left, m.Right)
	}
	if got := r.Gap(); got != 8 {
		t.Errorf("gap = %v, want 8", got)
	}
}

func TestSizesAndArbitraryValues(t *testing.T) {
	r := resolve(t, "w-[260px] h-10")
	if r.Width() != s.Px(260) {
		t.Errorf("width = %v, want 260px", r.Width())
	}
	if r.Height() != s.Px(40) {
		t.Errorf("height = %v, want 40px", r.Height())
	}

	r = resolve(t, "w-full")
	if r.Width() != s.Fill {
		t.Errorf("w-full = %v, want fill", r.Width())
	}

	r = resolve(t, "w-3/4")
	pct, ok := r.Width().Percent()
	if !ok || pct != 75 {
		t.Errorf("w-3/4 = %v (%v%%), want 75%%", r.Width(), pct)
	}

	r = resolve(t, "rounded-[18px] text-[13px] bg-[#FF00AA] opacity-[0.35]")
	if r.Radius() != 18 {
		t.Errorf("radius = %v, want 18", r.Radius())
	}
	if r.FontSize() != 13 {
		t.Errorf("font size = %v, want 13", r.FontSize())
	}
	if got := r.Background(); got != s.Hex("#FF00AA") {
		t.Errorf("background = %v, want #FF00AA", got)
	}
	if got, ok := r.Opacity(); !ok || got < 0.34 || got > 0.36 {
		t.Errorf("opacity = %v (%v), want 0.35", got, ok)
	}

	r = resolve(t, "top-[10%]")
	if pct, ok := r.Top().Percent(); !ok || pct != 10 {
		t.Errorf("top-[10%%] = %v (%v%%), want 10%%", r.Top(), pct)
	}

	r = resolve(t, "-top-2")
	if got, ok := r.Top().Resolve(100); !ok || got != -8 {
		t.Errorf("top = %v (%v), want -8", got, ok)
	}
}

func TestColorsModifiersAndDark(t *testing.T) {
	r := resolve(t, "bg-pink-500/50 text-white/[0.35]")
	bg := r.Background()
	if bg.R != 236 || bg.G != 72 || bg.B != 153 {
		t.Errorf("pink-500 rgb = %d,%d,%d, want 236,72,153", bg.R, bg.G, bg.B)
	}
	if bg.A < 126 || bg.A > 130 {
		t.Errorf("pink-500 alpha = %d, want about 128", bg.A)
	}
	if got := r.TextColor().A; got < 87 || got > 92 {
		t.Errorf("white alpha = %d, want about 89", got)
	}

	r = resolve(t, "bg-white dark:bg-slate-900")
	light, dark, ok := r.Background().Pair()
	if !ok {
		t.Fatalf("dark: background is not a light/dark pair: %v", r.Background())
	}
	if light != s.Hex("#FFFFFF") || dark != s.Hex("#0F172A") {
		t.Errorf("dark pair = %v/%v, want white/slate-900", light, dark)
	}

	if _, err := Parse("dark:bg-slate-900"); err == nil || !strings.Contains(err.Error(), "matching light color") {
		t.Errorf("dark without base error = %v, want missing light color error", err)
	}
	if _, err := Parse("dark:underline"); err == nil || !strings.Contains(err.Error(), "dark: supports color") {
		t.Errorf("dark non-color error = %v, want dark color-only error", err)
	}
}

func TestVariantsAndTransitionParse(t *testing.T) {
	classes := "hover:bg-pink-100 hover:scale-105 active:scale-95 focus:border-brand " +
		"disabled:opacity-50 group-hover:underline enter:opacity-0 exit:opacity-0 dark:hover:bg-slate-900"
	attr, err := Parse(classes)
	if err != nil {
		t.Fatalf("Parse variants: %v", err)
	}
	// Resolve itself only reports unconditional values; this just verifies the
	// state layers are encoded as native attrs that Resolve can walk.
	_ = s.Resolve(attr)

	engine := New(Config{})
	res := engine.parse("transition duration-200 ease-out delay-50 hover:bg-pink-100")
	if res.err != nil {
		t.Fatalf("parse transition: %v", res.err)
	}
	if len(res.attrs) < 2 {
		t.Errorf("transition class produced %d attrs, want base color + animate + hover", len(res.attrs))
	}

	res = engine.parse("transition spring-bouncy duration-400 hover:scale-105")
	if res.err != nil {
		t.Fatalf("parse spring: %v", res.err)
	}

	for _, tc := range []struct{ classes, want string }{
		{"duration-200", "need a transition"},
		{"exit-duration-200", "need a transition"},
		{"hover:duration-200", "cannot use variants"},
		{"hover:exit-duration-200", "cannot use variants"},
		{"transition exit-ease-bouncy", "unknown exit easing"},
		{"transition exit-duration-abc", "invalid duration"},
		{"md:p-4", "unsupported variant"},
		{"hover:focus:bg-sky-100", "multiple state variants"},
		{"bg-nope", "unknown color"},
		{"hover:nope", "unknown class"},
		{"p-4 hover:", "empty utility"},
		{"bg-pink-500/999", "invalid opacity"},
	} {
		_, err := Parse(tc.classes)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("Parse(%q) error = %v, want substring %q", tc.classes, err, tc.want)
		}
	}

	if _, err := Parse(""); err != nil {
		t.Errorf("Parse(\"\") error = %v", err)
	}
	if got := len(Attrs("p-4 gap-2")); got != 2 {
		t.Errorf("Attrs length = %d, want 2", got)
	}
}

func TestLenientModeAndParseError(t *testing.T) {
	e := New(Config{IgnoreUnknown: true})
	r := s.Resolve(e.Class("p-4 made-up-class gap-2"))
	if r.Padding().Top != 16 || r.Gap() != 8 {
		t.Errorf("lenient parse lost known classes: %+v gap %v", r.Padding(), r.Gap())
	}
	if _, err := e.Parse("bg-nope"); err == nil {
		t.Errorf("lenient parse should still reject unknown colors")
	}

	// Fork is Parse-only: invalid classes are errors, never panics.
	if _, err := Parse("p-4 not-a-class"); err == nil || !strings.Contains(err.Error(), "unknown class") {
		t.Errorf("Parse error = %v, want unknown class", err)
	}
}

func TestThemeCustomization(t *testing.T) {
	theme := DefaultTheme().
		WithColors(map[string]s.Color{"brand": s.Hex("#123456")}).
		WithSpacing(map[string]float32{"4": 20}).
		WithRadius(map[string]float32{"xl": 14}).
		WithFontSizes(map[string]float32{"sm": 15})

	e := New(Config{Theme: theme})
	r := s.Resolve(e.Class("bg-brand rounded-xl p-4 text-sm"))

	if got := r.Background(); got != s.Hex("#123456") {
		t.Errorf("custom bg = %v, want #123456", got)
	}
	if got := r.Padding().Top; got != 20 {
		t.Errorf("custom padding = %v, want 20", got)
	}
	if got := r.Radius(); got != 14 {
		t.Errorf("custom radius = %v, want 14", got)
	}
	if got := r.FontSize(); got != 15 {
		t.Errorf("custom font size = %v, want 15", got)
	}

	// The default engine and the original theme are not mutated.
	def := resolve(t, "bg-brand p-4 rounded-xl")
	if got := def.Background(); got != s.Hex("#FF7FAE") {
		t.Errorf("default bg changed to %v", got)
	}
	if got := def.Padding().Top; got != 16 {
		t.Errorf("default padding changed to %v", got)
	}

	// A partially filled theme falls back to default maps for nil fields.
	partial := New(Config{Theme: Theme{Colors: map[string]s.Color{"cool": s.Hex("#00AAFF")}}})
	r = s.Resolve(partial.Class("bg-cool p-4 rounded-full"))
	if r.Background() != s.Hex("#00AAFF") || r.Padding().Top != 16 || r.Radius() != 9999 {
		t.Errorf("partial theme = bg %v padding %v radius %v", r.Background(), r.Padding(), r.Radius())
	}
}

func TestDocumentedUtilitiesParse(t *testing.T) {
	classes := []string{
		// layout
		"flex", "flex-col", "flex-row", "flex-row-reverse", "flex-col-reverse",
		"flex-wrap", "flex-nowrap", "flex-wrap-reverse", "flex-1", "flex-auto", "flex-initial", "flex-none",
		"grow", "grow-0", "shrink", "shrink-0", "basis-10",
		"items-start", "items-center", "items-end", "items-stretch", "items-baseline",
		"justify-start", "justify-center", "justify-end", "justify-between", "justify-around", "justify-evenly",
		"self-start", "self-center", "self-end", "self-stretch", "self-baseline",
		"gap-3", "gap-x-2", "gap-y-2",
		"p-4", "px-2", "py-2", "pt-1", "pr-1", "pb-1", "pl-1",
		"m-2", "mx-auto", "my-auto", "mt-auto", "mb-2", "ml-2", "mr-2", "-mt-2",
		// sizes and inset
		"w-full", "h-full", "size-10", "min-w-0", "min-h-0", "max-w-[400px]", "max-h-full",
		"w-1/2", "h-screen", "basis-[1%]", "w-[260px]", "p-[14px]",
		"relative", "absolute", "sticky", "static",
		"inset-0", "inset-x-2", "inset-y-2", "top-1", "right-1", "bottom-1", "left-1",
		"-top-2", "top-[10%]", "inset-auto", "z-10", "-z-10", "z-[100]",
		"overflow-visible", "overflow-hidden", "overflow-clip", "overflow-scroll", "overflow-auto",
		"overflow-x-hidden", "overflow-y-hidden",
		"visible", "invisible", "hidden",
		// colors, border, text
		"bg-white", "bg-pink-500/50", "bg-[#FF00AA]", "bg-transparent", "bg-brand", "bg-cream",
		"text-ink", "text-[13px]", "text-[#4B3A6B]", "text-left", "text-center", "text-right",
		"border", "border-0", "border-2", "border-4", "border-8", "border-[3px]",
		"border-solid", "border-dashed", "border-pink-200", "border-transparent", "border-[#FF7FAE]",
		"placeholder-muted", "caret-pink-500",
		"text-xs", "text-sm", "text-base", "text-lg", "text-xl", "text-2xl", "text-3xl",
		"text-4xl", "text-5xl", "text-6xl", "text-7xl",
		"font-thin", "font-light", "font-normal", "font-medium", "font-semibold",
		"font-bold", "font-extrabold", "font-black", "font-[600]",
		"italic", "not-italic", "underline", "no-underline", "line-through", "truncate",
		"whitespace-nowrap", "no-wrap", "whitespace-normal",
		"leading-none", "leading-tight", "leading-snug", "leading-normal", "leading-relaxed",
		"leading-loose", "leading-[1.4]",
		"tracking-tight", "tracking-normal", "tracking-wide", "tracking-[0.5px]",
		"rounded", "rounded-none", "rounded-sm", "rounded-md", "rounded-lg", "rounded-xl",
		"rounded-2xl", "rounded-3xl", "rounded-full", "rounded-[18px]",
		"shadow", "shadow-none", "shadow-sm", "shadow-md", "shadow-lg", "shadow-xl", "shadow-2xl",
		// transforms and effects
		"translate-x-2", "-translate-y-1", "translate-x-[10px]",
		"rotate-2", "-rotate-6", "rotate-[15deg]",
		"scale-105", "scale-x-95", "scale-y-110", "scale-[1.02]",
		"origin-center", "origin-top-right",
		"blur", "blur-sm", "blur-none", "blur-[10px]",
		"cursor-pointer", "cursor-grab", "cursor-not-allowed",
		"opacity-0", "opacity-50", "opacity-100", "opacity-[0.35]",
		// variants
		"hover:bg-pink-100", "active:scale-95", "pressed:opacity-80", "focus:border-pink-300",
		"focus-visible:underline", "focus-within:bg-white", "disabled:opacity-50",
		"checked:bg-pink-500", "invalid:border-red-500", "group-hover:underline",
		"group-active:scale-95", "group-pressed:opacity-80", "enter:opacity-0", "exit:opacity-0",
	}
	for _, c := range classes {
		if _, err := Parse(c); err != nil {
			t.Errorf("Parse(%q): %v", c, err)
		}
	}

	transitions := []string{
		"transition",
		"transition duration-75",
		"transition duration-200 ease-linear",
		"transition-colors duration-300 ease-in",
		"transition-opacity ease-out",
		"transition-shadow duration-500 ease-in-out",
		"transition-transform spring-smooth",
		"transition-transform ease-snappy",
		"transition-transform ease-bouncy duration-400",
		"transition-all duration-[250ms] delay-100",
		"transition-layout duration-[0.2s] delay-[50ms]",
		"transition-width duration-300 ease-out",
		"transition-height duration-200",
		"transition-size duration-200",
		"transition-position duration-200",
		"transition-colors transition-width duration-300",
		"transition duration-200 exit-duration-150 exit-delay-40 exit-ease-in-out",
		"transition duration-200 exit-duration-[180ms] exit-delay-[30ms] exit-ease-linear",
		"transition duration-200 exit-duration-0",
	}
	for _, c := range transitions {
		if _, err := Parse(c); err != nil {
			t.Errorf("Parse(%q): %v", c, err)
		}
	}

	if _, err := Parse("hover:bg-white dark:hover:bg-slate-900"); err != nil {
		t.Errorf("Parse dark+state pair: %v", err)
	}
}

func TestTransitionTrackerOptions(t *testing.T) {
	e := New(Config{})
	p := &classParser{e: e, groups: map[string]*group{}}
	for _, raw := range strings.Fields(
		"transition-colors transition-width transition-position duration-200 ease-out " +
			"exit-duration-120 exit-delay-40 exit-ease-in hover:bg-pink-100",
	) {
		if err := p.emitToken(raw); err != nil {
			t.Fatalf("emitToken(%q): %v", raw, err)
		}
	}
	tr := p.ts.transition()
	if !tr.Colors || !tr.Width || !tr.Position {
		t.Errorf("flags colors/width/position = %v/%v/%v, want true/true/true", tr.Colors, tr.Width, tr.Position)
	}
	if tr.Pose || tr.Size || tr.Shadow || tr.Opacity || tr.Height || tr.Radius {
		t.Errorf("unexpected flags: pose=%v size=%v shadow=%v opacity=%v height=%v radius=%v",
			tr.Pose, tr.Size, tr.Shadow, tr.Opacity, tr.Height, tr.Radius)
	}
	if tr.Animation.Duration != 200*time.Millisecond {
		t.Errorf("duration = %v, want 200ms", tr.Animation.Duration)
	}
	if tr.ExitDuration != 120*time.Millisecond || tr.ExitDelay != 40*time.Millisecond {
		t.Errorf("exit duration/delay = %v/%v, want 120ms/40ms", tr.ExitDuration, tr.ExitDelay)
	}
	if tr.ExitEase == nil || tr.ExitEase(0.5) != ui.EaseIn(0.5) {
		t.Errorf("ExitEase = nil or not EaseIn")
	}

	// exit-duration-0 leaves at once through a negative native ExitDuration.
	var zero transitionTracker
	zero.apply(&transitionToken{kind: "transition"})
	zero.apply(&transitionToken{exitDuration: 0, hasExitDuration: true})
	if got := zero.transition().ExitDuration; got >= 0 {
		t.Errorf("exit-duration-0 ExitDuration = %v, want negative", got)
	}

	// transition-all includes size and position.
	var all transitionTracker
	all.apply(&transitionToken{kind: "transition-all"})
	trAll := all.transition()
	if !trAll.Position || !trAll.Size || !trAll.Colors || !trAll.Pose || !trAll.Shadow || !trAll.Opacity || !trAll.Radius {
		t.Errorf("transition-all flags incomplete: %+v", trAll)
	}
}

func TestFlexAndBasis(t *testing.T) {
	r := resolve(t, "flex-1")
	if r.Grow() != 1 || r.Shrink() != 1 {
		t.Errorf("flex-1 grow/shrink = %v/%v, want 1/1", r.Grow(), r.Shrink())
	}
	// Grow without an explicit basis starts from none in MyGo, matching
	// Tailwind's flex: 1 1 0%.
	if got := r.Basis(); got != 0 {
		t.Errorf("flex-1 basis = %v, want unset/zero", got)
	}

	r = resolve(t, "flex-none")
	if r.Grow() != 0 || r.Shrink() != 0 {
		t.Errorf("flex-none grow/shrink = %v/%v, want 0/0", r.Grow(), r.Shrink())
	}

	r = resolve(t, "basis-0")
	if got, ok := r.Basis().Resolve(300); !ok || got != 0 {
		t.Errorf("basis-0 resolved = %v/%v, want 0/true", got, ok)
	}
	r = resolve(t, "basis-10")
	if got, ok := r.Basis().Resolve(300); !ok || got != 40 {
		t.Errorf("basis-10 resolved = %v/%v, want 40/true", got, ok)
	}
	r = resolve(t, "basis-1/2")
	if pct, ok := r.Basis().Percent(); !ok || pct != 50 {
		t.Errorf("basis-1/2 percent = %v/%v, want 50/true", pct, ok)
	}
}

func TestClassHelpers(t *testing.T) {
	got := Join("p-4", "", "  gap-2\n rounded-xl  ", "\tbg-white ")
	if want := "p-4 gap-2 rounded-xl bg-white"; got != want {
		t.Errorf("Join = %q, want %q", got, want)
	}
	if got := Join(); got != "" {
		t.Errorf("Join() = %q, want empty", got)
	}
	if got := If(true, "bg-pink-100"); got != "bg-pink-100" {
		t.Errorf("If(true) = %q", got)
	}
	if got := If(false, "bg-pink-100"); got != "" {
		t.Errorf("If(false) = %q, want empty", got)
	}
	if got := IfElse(true, "a", "b"); got != "a" {
		t.Errorf("IfElse(true) = %q, want a", got)
	}
	if got := IfElse(false, "a", "b"); got != "b" {
		t.Errorf("IfElse(false) = %q, want b", got)
	}
	if got := Join("base", If(false, "nope"), IfElse(true, "yes", "no")); got != "base yes" {
		t.Errorf("Join + If/IfElse = %q, want %q", got, "base yes")
	}
}
