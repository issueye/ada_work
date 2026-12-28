package tailwind

import (
	"math"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func inView(t *testing.T, fn func()) {
	t.Helper()
	tt := ui.NewTester(fn, 10, 10)
	tt.Close()
}

func TestDefaultAnimations(t *testing.T) {
	theme := DefaultTheme()
	names := []string{"spin", "ping", "pulse", "bounce", "float", "wiggle", "heartbeat"}
	for _, name := range names {
		anim, ok := theme.Animations[name]
		if !ok {
			t.Fatalf("default theme is missing animation %q", name)
		}
		if err := anim.validate(); err != nil {
			t.Errorf("default animation %q is invalid: %v", name, err)
		}
		if anim.Repeat != ui.RepeatForever {
			t.Errorf("%s Repeat = %d, want RepeatForever", name, anim.Repeat)
		}
		for _, track := range anim.Tracks {
			if track.Property == PropertyOpacity {
				continue
			}
			neutral := float32(0)
			if track.Property == PropertyScale {
				neutral = 1
			}
			got := track.Keyframes[len(track.Keyframes)-1].Value
			if track.Property == PropertyRotate {
				if math.Mod(float64(got), 360) != 0 {
					t.Errorf("%s rotate track ends at %v, want a full turn for Reduce Motion", name, got)
				}
				continue
			}
			if got != neutral {
				t.Errorf("%s %s track ends at %v, want neutral %v for Reduce Motion", name, track.Property, got, neutral)
			}
		}
	}

	inView(t, func() {
		for _, name := range names {
			attr, err := ParseAnimation("animate-" + name)
			if err != nil {
				t.Errorf("ParseAnimation(animate-%s): %v", name, err)
				continue
			}
			if attr == (s.Attr{}) {
				t.Errorf("ParseAnimation(animate-%s) returned an empty attr", name)
			}
		}
		if attr, err := ParseAnimation("animate-none"); err != nil || attr != (s.Attr{}) {
			t.Errorf("ParseAnimation(animate-none) = (%v, %v), want empty attr and nil error", attr, err)
		}
	})
	if _, err := ParseAnimation("animate-nope"); err == nil || !strings.Contains(err.Error(), "unknown animation") {
		t.Errorf("unknown animation error = %v, want unknown animation", err)
	}
}

func TestAnimationParsingRules(t *testing.T) {
	for _, classes := range []string{"", "   ", "animate-none"} {
		if _, err := ParseAnimation(classes); err != nil {
			t.Errorf("ParseAnimation(%q): %v", classes, err)
		}
	}

	cases := []struct {
		classes string
		want    string
	}{
		{"animate-spin animate-pulse", "only one animate-*"},
		{"animate-spin animate-none", "only one animate-*"},
		{"animate-none animate-spin", "only one animate-*"},
		{"p-4", "animate-* classes only"},
		{"animate-spin p-4", "animate-* classes only"},
		{"hover:animate-spin", "cannot use variants"},
		{"animate-", "invalid animation class"},
		{"animate-spin-1000", "unknown animation"},
		{"animate-nope", "unknown animation"},
	}
	for _, tc := range cases {
		if _, err := ParseAnimation(tc.classes); err == nil {
			t.Errorf("ParseAnimation(%q) succeeded, want error containing %q", tc.classes, tc.want)
		} else if !strings.Contains(err.Error(), tc.want) {
			t.Errorf("ParseAnimation(%q) error = %v, want containing %q", tc.classes, err, tc.want)
		}
	}

	for _, classes := range []string{"animate-spin", "animate-none", "p-4 animate-spin"} {
		if _, err := Parse(classes); err == nil || !strings.Contains(err.Error(), "use ParseAnimation") {
			t.Errorf("Parse(%q) error = %v, want hint to use Animate", classes, err)
		}
	}

	// IgnoreUnknown must not silently skip an animation class in a style list.
	lenient := New(Config{IgnoreUnknown: true})
	if _, err := lenient.Parse("animate-spin"); err == nil || !strings.Contains(err.Error(), "use ParseAnimation") {
		t.Errorf("lenient Parse(animate-spin) error = %v, want hint to use Animate", err)
	}

	// Fork is Parse-only: invalid animation classes are errors.
	if _, err := ParseAnimation("p-4"); err == nil || !strings.Contains(err.Error(), "animate-* classes only") {
		t.Errorf("ParseAnimation(p-4) error = %v, want animate-* hint", err)
	}

	e := New(Config{})
	if err := e.Register("animate-{name}", staticUtility(s.Padding(1))); err == nil || !strings.Contains(err.Error(), "reserved animate-") {
		t.Errorf("Register animate pattern error = %v, want reserved animate-", err)
	}
	if err := e.RegisterClasses("animate-spin", "p-4"); err == nil || !strings.Contains(err.Error(), "reserved animate-") {
		t.Errorf("RegisterClasses animate name error = %v, want reserved animate-", err)
	}
	if err := e.RegisterClasses("btn", "p-2 animate-spin"); err == nil || !strings.Contains(err.Error(), "use ParseAnimation") {
		t.Errorf("RegisterClasses animate body error = %v, want hint to use Animate", err)
	}
}

func TestThemeAnimationsCustomization(t *testing.T) {
	wave := Animation{
		Duration: 900 * time.Millisecond,
		Repeat:   ui.RepeatForever,
		Tracks: []Track{{
			Property: PropertyRotate,
			Keyframes: []Keyframe{
				{At: 0, Value: 0},
				{At: 0.25, Value: 12, Ease: ui.EaseOut},
				{At: 0.5, Value: -10, Ease: ui.EaseInOut},
				{At: 1, Value: 0, Ease: ui.EaseInOut},
			},
		}},
	}
	theme := DefaultTheme().WithAnimations(map[string]Animation{"wave": wave})
	e := New(Config{Theme: theme})
	inView(t, func() {
		if _, err := e.ParseAnimation("animate-wave"); err != nil {
			t.Errorf("custom animate-wave: %v", err)
		}
		if _, err := New(Config{}).ParseAnimation("animate-wave"); err == nil {
			t.Error("custom animation leaked into the default theme")
		}

		// Caller-owned slices are copied by WithAnimations and New.
		opacity := Animation{
			Duration: time.Second,
			Tracks: []Track{{
				Property:  PropertyOpacity,
				Keyframes: []Keyframe{{At: 0, Value: 1}, {At: 1, Value: 0.5}},
			}},
		}
		copiedTheme := DefaultTheme().WithAnimations(map[string]Animation{"safe": opacity})
		opacity.Tracks[0].Keyframes[1].Value = 5 // invalid if aliased
		if _, err := New(Config{Theme: copiedTheme}).ParseAnimation("animate-safe"); err != nil {
			t.Errorf("theme aliases caller animation slices: %v", err)
		}

		// Overriding a built-in name affects only the new engine.
		defaultSpin := DefaultTheme().Animations["spin"]
		slowSpin := defaultSpin
		slowSpin.Duration = 2 * time.Second
		slowEngine := New(Config{Theme: DefaultTheme().WithAnimations(map[string]Animation{"spin": slowSpin})})
		if _, err := slowEngine.ParseAnimation("animate-spin"); err != nil {
			t.Errorf("overridden animate-spin: %v", err)
		}

		// A partial theme still gets default animations.
		partial := New(Config{Theme: Theme{Colors: map[string]s.Color{"cool": s.Hex("#00AAFF")}}})
		if _, err := partial.ParseAnimation("animate-float"); err != nil {
			t.Errorf("partial theme lost default animations: %v", err)
		}
		animationsOnly := New(Config{Theme: Theme{Animations: map[string]Animation{"wave": wave}}})
		if _, err := animationsOnly.ParseAnimation("animate-wave"); err != nil {
			t.Errorf("animations-only theme lost its custom animation: %v", err)
		}
		if got := s.Resolve(animationsOnly.Class("bg-pink-500")).Background(); got != s.Hex("#EC4899") {
			t.Errorf("animations-only theme lost default colors: %v", got)
		}
	})
	if got := DefaultTheme().Animations["spin"].Duration; got != time.Second {
		t.Errorf("default spin duration = %v after override, want 1s", got)
	}
}

func TestInvalidAnimations(t *testing.T) {
	validOpacity := func() Animation {
		return Animation{
			Duration: time.Second,
			Tracks: []Track{{
				Property:  PropertyOpacity,
				Keyframes: []Keyframe{{At: 0, Value: 1}, {At: 1, Value: 0.5}},
			}},
		}
	}
	cases := []struct {
		name string
		anim Animation
		want string
	}{
		{"zero duration", Animation{Tracks: validOpacity().Tracks}, "duration"},
		{"negative duration", Animation{Duration: -time.Second, Tracks: validOpacity().Tracks}, "duration"},
		{"bad repeat", Animation{Duration: time.Second, Repeat: -2, Tracks: validOpacity().Tracks}, "repeat"},
		{"negative delay", Animation{Duration: time.Second, Delay: -time.Millisecond, Tracks: validOpacity().Tracks}, "delay"},
		{"negative repeat delay", Animation{Duration: time.Second, RepeatDelay: -time.Millisecond, Tracks: validOpacity().Tracks}, "repeat delay"},
		{"no tracks", Animation{Duration: time.Second}, "at least one track"},
		{"bad property", Animation{Duration: time.Second, Tracks: []Track{{Property: Property(99), Keyframes: validOpacity().Tracks[0].Keyframes}}}, "invalid property"},
		{"duplicate property", Animation{Duration: time.Second, Tracks: []Track{validOpacity().Tracks[0], validOpacity().Tracks[0]}}, "more than once"},
		{"one keyframe", Animation{Duration: time.Second, Tracks: []Track{{
			Property: PropertyOpacity, Keyframes: []Keyframe{{At: 0, Value: 1}},
		}}}, "at least two keyframes"},
		{"first keyframe not zero", Animation{Duration: time.Second, Tracks: []Track{{
			Property: PropertyY, Keyframes: []Keyframe{{At: 0.1, Value: 0}, {At: 1, Value: 1}},
		}}}, "first keyframe"},
		{"keyframes not increasing", Animation{Duration: time.Second, Tracks: []Track{{
			Property: PropertyY, Keyframes: []Keyframe{{At: 0, Value: 0}, {At: 0.5, Value: 1}, {At: 0.5, Value: 2}, {At: 1, Value: 0}},
		}}}, "must increase"},
		{"keyframe past one", Animation{Duration: time.Second, Tracks: []Track{{
			Property: PropertyY, Keyframes: []Keyframe{{At: 0, Value: 0}, {At: 1.1, Value: 1}},
		}}}, "At must be between 0 and 1"},
		{"nan keyframe time", Animation{Duration: time.Second, Tracks: []Track{{
			Property: PropertyY, Keyframes: []Keyframe{{At: 0, Value: 0}, {At: float32(math.NaN()), Value: 1}},
		}}}, "At must be between 0 and 1"},
		{"non-finite value", Animation{Duration: time.Second, Tracks: []Track{{
			Property: PropertyY, Keyframes: []Keyframe{{At: 0, Value: 0}, {At: 1, Value: float32(math.Inf(1))}},
		}}}, "finite"},
		{"opacity above one", Animation{Duration: time.Second, Tracks: []Track{{
			Property: PropertyOpacity, Keyframes: []Keyframe{{At: 0, Value: 1}, {At: 1, Value: 1.5}},
		}}}, "between 0 and 1"},
		{"opacity below zero", Animation{Duration: time.Second, Tracks: []Track{{
			Property: PropertyOpacity, Keyframes: []Keyframe{{At: 0, Value: -0.5}, {At: 1, Value: 0.5}},
		}}}, "between 0 and 1"},
		{"keyframe time collision", Animation{Duration: time.Nanosecond, Tracks: []Track{{
			Property: PropertyY, Keyframes: []Keyframe{{At: 0, Value: 0}, {At: 0.4, Value: 1}, {At: 0.6, Value: 2}, {At: 1, Value: 3}},
		}}}, "not after"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			theme := DefaultTheme().WithAnimations(map[string]Animation{"bad": tc.anim})
			e := New(Config{Theme: theme})
			_, err := e.ParseAnimation("animate-bad")
			if err == nil {
				t.Fatalf("ParseAnimation succeeded for invalid animation %s", tc.name)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want containing %q", err, tc.want)
			}
		})
	}

	theme := DefaultTheme().WithAnimations(map[string]Animation{
		"once": {
			Duration:    150 * time.Millisecond,
			Repeat:      2,
			Alternate:   true,
			Delay:       time.Millisecond,
			RepeatDelay: time.Millisecond,
			Tracks: []Track{{
				Property:  PropertyY,
				Keyframes: []Keyframe{{At: 0, Value: 0}, {At: 0.5, Value: -4}, {At: 1, Value: 0}},
			}},
		},
	})
	inView(t, func() {
		if _, err := New(Config{Theme: theme}).ParseAnimation("animate-once"); err != nil {
			t.Errorf("valid finite animation: %v", err)
		}
	})
}

func TestAnimationSpinRendering(t *testing.T) {
	view := func() {
		ui.Box().
			Style(s.Width(20), s.Height(20), s.Background(s.Hex("#EC4899")), s.X(20), s.Y(20)).
			Style(Animate("animate-spin")).
			Label("spin")
	}
	tt := ui.NewTester(view, 100, 100)
	defer tt.Close()

	r, ok := tt.Find("spin")
	if !ok {
		t.Fatal("spin box not found")
	}
	// The tester's first frame is a few milliseconds in; the box is only
	// slightly turned from its 20x20, centered at (30, 30).
	if r.W < 20 || r.W > 23 || r.X < 18 || r.X > 20 {
		t.Fatalf("initial spin box = %+v, want a nearly unrotated 20x20 box near (20,20)", r)
	}
	if !tt.Animating() {
		t.Fatal("animate-spin is not running")
	}
	tt.Advance(125 * time.Millisecond)
	r, _ = tt.Find("spin")
	if r.W < 26 || r.H < 26 {
		t.Fatalf("rotated spin box = %+v, want a clearly larger axis-aligned box", r)
	}
	if math.Abs(float64(r.X+r.W/2-30)) > 0.01 || math.Abs(float64(r.Y+r.H/2-30)) > 0.01 {
		t.Fatalf("rotated spin center = (%v,%v), want (30,30)", r.X+r.W/2, r.Y+r.H/2)
	}
}

func TestAnimationPulseRendering(t *testing.T) {
	view := func() {
		ui.Box().
			Style(s.Width(100), s.Height(100), s.Background(s.Hex("#FFFFFF"))).
			Children(func() {
				ui.Box().
					Style(s.Width(40), s.Height(40), s.Background(s.Hex("#EC4899")), s.X(30), s.Y(30)).
					Style(Animate("animate-pulse")).
					Label("pulse")
			})
	}
	tt := ui.NewTester(view, 100, 100)
	defer tt.Close()

	pink := [3]uint8{0xEC, 0x48, 0x99}
	got := pixelAt(tt, 50, 50)
	if [3]uint8{got.R, got.G, got.B} != pink {
		t.Fatalf("initial pulse pixel = %v, want pink-500 %v", got, pink)
	}
	tt.Advance(time.Second)
	got = pixelAt(tt, 50, 50)
	// Halfway through the 2s pulse, opacity is about 0.5 over white.
	if got.G < 140 || got.G > 185 {
		t.Fatalf("mid-pulse pixel = %v, want about 50%% pink over white", got)
	}
	if got.R < 238 || got.B < 190 || got.B > 220 {
		t.Fatalf("mid-pulse pixel = %v, want pink blended toward white", got)
	}
}

func TestAnimationReduceMotionAndOpacity(t *testing.T) {
	theme := DefaultTheme().WithAnimations(map[string]Animation{
		"shift-fade": {
			Duration: time.Second,
			Repeat:   ui.RepeatForever,
			Tracks: []Track{
				{
					Property: PropertyY,
					Keyframes: []Keyframe{
						{At: 0, Value: 0},
						{At: 0.5, Value: -20},
						{At: 1, Value: 0},
					},
				},
				{
					Property: PropertyOpacity,
					Keyframes: []Keyframe{
						{At: 0, Value: 1},
						{At: 0.5, Value: 0.5},
						{At: 1, Value: 1},
					},
				},
			},
		},
	})
	eng := New(Config{Theme: theme})
	view := func() {
		ui.Box().
			Style(s.Width(100), s.Height(100), s.Background(s.Hex("#FFFFFF"))).
			Children(func() {
				ui.Box().
					Style(s.Width(40), s.Height(40), s.Background(s.Hex("#EC4899")), s.X(30), s.Y(30)).
					Style(eng.Animate("animate-shift-fade")).
					Label("shift")
			})
	}

	t.Run("motion", func(t *testing.T) {
		tt := ui.NewTester(view, 100, 100)
		defer tt.Close()
		tt.Advance(500 * time.Millisecond)
		r, ok := tt.Find("shift")
		if !ok {
			t.Fatal("shift box not found")
		}
		if r.Y > 20 {
			t.Fatalf("mid-animation Y = %v, want the box lifted from 30", r.Y)
		}
		got := pixelAt(tt, 50, 30) // base box center while shifted upward
		if got.G <= 100 {
			t.Fatalf("mid-animation pixel = %v, want faded pink", got)
		}
	})

	t.Run("reduce motion", func(t *testing.T) {
		tt := ui.NewTester(view, 100, 100)
		defer tt.Close()
		tt.SetReduceMotion(true)
		tt.Frame()
		tt.Advance(500 * time.Millisecond)
		r, ok := tt.Find("shift")
		if !ok {
			t.Fatal("shift box not found")
		}
		if math.Abs(float64(r.Y-30)) > 0.01 {
			t.Fatalf("Reduce Motion Y = %v, want neutral 30", r.Y)
		}
		// The Y track snaps to its last value, while the opacity track keeps
		// animating under Reduce Motion.
		got := pixelAt(tt, 50, 50)
		if got.G <= 100 {
			t.Fatalf("Reduce Motion pulse pixel = %v, want faded pink", got)
		}
		if !tt.Animating() {
			t.Fatal("opacity-only animation should keep running under Reduce Motion")
		}
	})
}

func TestAnimationOneShotAndNone(t *testing.T) {
	theme := DefaultTheme().WithAnimations(map[string]Animation{
		"drop": {
			Duration: 100 * time.Millisecond,
			Tracks: []Track{{
				Property: PropertyY,
				Keyframes: []Keyframe{
					{At: 0, Value: 0},
					{At: 1, Value: -20},
				},
			}},
		},
	})
	eng := New(Config{Theme: theme})
	view := func() {
		ui.Box().
			Style(s.Width(40), s.Height(40), s.Background(s.Hex("#EC4899")), s.X(20), s.Y(20)).
			Style(eng.Animate("animate-drop")).
			Label("drop")
	}
	tt := ui.NewTester(view, 100, 100)
	defer tt.Close()
	tt.Advance(250 * time.Millisecond)
	r, _ := tt.Find("drop")
	if math.Abs(float64(r.Y)) > 0.01 {
		t.Fatalf("finished one-shot Y = %v, want 0", r.Y)
	}
	if tt.Animating() || tt.FrameRequested() {
		t.Fatalf("one-shot animation did not settle: animating=%v requested=%v", tt.Animating(), tt.FrameRequested())
	}

	none := ui.NewTester(func() {
		ui.Box().
			Style(s.Width(40), s.Height(40), s.Background(s.Hex("#EC4899")), s.X(20), s.Y(20)).
			Style(Animate("animate-none")).
			Label("none")
	}, 100, 100)
	defer none.Close()
	if none.Animating() {
		t.Fatal("animate-none should not animate")
	}
}
