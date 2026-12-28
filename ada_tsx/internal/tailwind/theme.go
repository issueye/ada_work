package tailwind

import (
	"maps"

	s "github.com/egoist/mygo/style"
)

// Theme holds the values a utility class resolves against. Each map may be
// replaced with With* methods; a nil map falls back to the default theme.
type Theme struct {
	// Colors are flat color tokens: "pink-500", "slate-100", "brand", "ink".
	Colors map[string]s.Color
	// Spacing maps a spacing suffix to DIPs: "4" is 16.
	Spacing map[string]float32
	// Radius maps a rounded suffix to DIPs: "xl" is 12.
	Radius map[string]float32
	// FontSize maps a text size suffix to DIPs: "sm" is 14.
	FontSize map[string]float32
	// Shadows maps a shadow suffix to a box shadow; "" is the bare "shadow" class.
	Shadows map[string]s.BoxShadow
	// Animations maps an animate-* suffix to its named keyframe animation:
	// "spin" is animate-spin. "none" is reserved for animate-none.
	Animations map[string]Animation
}

// DefaultTheme returns a fresh copy of the built-in theme.
func DefaultTheme() Theme {
	return Theme{
		Colors:     defaultColors(),
		Spacing:    defaultSpacing(),
		Radius:     defaultRadius(),
		FontSize:   defaultFontSizes(),
		Shadows:    defaultShadows(),
		Animations: defaultAnimations(),
	}
}

// Clone returns a deep copy of the theme.
func (t Theme) Clone() Theme {
	out := Theme{
		Colors:     maps.Clone(t.Colors),
		Spacing:    maps.Clone(t.Spacing),
		Radius:     maps.Clone(t.Radius),
		FontSize:   maps.Clone(t.FontSize),
		Shadows:    maps.Clone(t.Shadows),
		Animations: cloneAnimations(t.Animations),
	}
	return out
}

func cloneAnimations(in map[string]Animation) map[string]Animation {
	if in == nil {
		return nil
	}
	out := make(map[string]Animation, len(in))
	for name, anim := range in {
		out[name] = cloneAnimation(anim)
	}
	return out
}

func cloneAnimation(in Animation) Animation {
	out := in
	if in.Tracks == nil {
		return out
	}
	out.Tracks = make([]Track, len(in.Tracks))
	for i, track := range in.Tracks {
		out.Tracks[i] = track
		if track.Keyframes != nil {
			out.Tracks[i].Keyframes = append([]Keyframe(nil), track.Keyframes...)
		}
	}
	return out
}

// WithColors returns a clone of the theme with the given color tokens added or
// replaced.
func (t Theme) WithColors(overrides map[string]s.Color) Theme {
	out := t.Clone()
	if out.Colors == nil {
		out.Colors = map[string]s.Color{}
	}
	maps.Copy(out.Colors, overrides)
	return out
}

// WithSpacing returns a clone of the theme with spacing tokens added or replaced.
func (t Theme) WithSpacing(overrides map[string]float32) Theme {
	out := t.Clone()
	if out.Spacing == nil {
		out.Spacing = map[string]float32{}
	}
	maps.Copy(out.Spacing, overrides)
	return out
}

// WithRadius returns a clone of the theme with radius tokens added or replaced.
func (t Theme) WithRadius(overrides map[string]float32) Theme {
	out := t.Clone()
	if out.Radius == nil {
		out.Radius = map[string]float32{}
	}
	maps.Copy(out.Radius, overrides)
	return out
}

// WithFontSizes returns a clone of the theme with font size tokens added or replaced.
func (t Theme) WithFontSizes(overrides map[string]float32) Theme {
	out := t.Clone()
	if out.FontSize == nil {
		out.FontSize = map[string]float32{}
	}
	maps.Copy(out.FontSize, overrides)
	return out
}

// WithShadows returns a clone of the theme with shadow tokens added or replaced.
func (t Theme) WithShadows(overrides map[string]s.BoxShadow) Theme {
	out := t.Clone()
	if out.Shadows == nil {
		out.Shadows = map[string]s.BoxShadow{}
	}
	maps.Copy(out.Shadows, overrides)
	return out
}

// WithAnimations returns a clone of the theme with the given named animations
// added or replaced. The name "none" is reserved for animate-none. Animation
// definitions are validated when Animate or ParseAnimation uses them.
func (t Theme) WithAnimations(overrides map[string]Animation) Theme {
	out := t.Clone()
	if out.Animations == nil {
		out.Animations = map[string]Animation{}
	}
	for name, anim := range overrides {
		out.Animations[name] = cloneAnimation(anim)
	}
	return out
}

func (t Theme) isZero() bool {
	return t.Colors == nil && t.Spacing == nil && t.Radius == nil && t.FontSize == nil && t.Shadows == nil && t.Animations == nil
}

func (t Theme) complete() Theme {
	out := t
	def := DefaultTheme()
	if out.Colors == nil {
		out.Colors = def.Colors
	}
	if out.Spacing == nil {
		out.Spacing = def.Spacing
	}
	if out.Radius == nil {
		out.Radius = def.Radius
	}
	if out.FontSize == nil {
		out.FontSize = def.FontSize
	}
	if out.Shadows == nil {
		out.Shadows = def.Shadows
	}
	if out.Animations == nil {
		out.Animations = def.Animations
	} else {
		out.Animations = cloneAnimations(out.Animations)
	}
	return out
}

func defaultSpacing() map[string]float32 {
	return map[string]float32{
		"0": 0, "px": 1, "0.5": 2, "1": 4, "1.5": 6, "2": 8, "2.5": 10,
		"3": 12, "3.5": 14, "4": 16, "5": 20, "6": 24, "7": 28, "8": 32,
		"9": 36, "10": 40, "11": 44, "12": 48, "14": 56, "16": 64,
		"20": 80, "24": 96, "28": 112, "32": 128, "36": 144, "40": 160,
		"44": 176, "48": 192, "52": 208, "56": 224, "60": 240, "64": 256,
		"72": 288, "80": 320, "96": 384,
	}
}

func defaultRadius() map[string]float32 {
	return map[string]float32{
		// Host radius cap is 6 (full excepted for pills/avatars):
		// larger Tailwind steps clamp to the host档位 instead of
		// silently exceeding the design system.
		"none": 0, "sm": 2, "": 4, "md": 6, "lg": 6, "xl": 6,
		"2xl": 6, "3xl": 6, "full": 9999,
	}
}

func defaultFontSizes() map[string]float32 {
	return map[string]float32{
		"xs": 12, "sm": 14, "base": 16, "lg": 18, "xl": 20,
		"2xl": 24, "3xl": 30, "4xl": 36, "5xl": 48, "6xl": 60, "7xl": 72,
	}
}

func defaultShadows() map[string]s.BoxShadow {
	black := func(a float32) s.Color { return s.RGBA(0, 0, 0, a) }
	return map[string]s.BoxShadow{
		"none": {},
		"":     {Y: 1, Blur: 3, Color: black(0.10)},
		"sm":   {Y: 1, Blur: 2, Color: black(0.05)},
		"md":   {Y: 4, Blur: 6, Spread: -1, Color: black(0.10)},
		"lg":   {Y: 10, Blur: 15, Spread: -3, Color: black(0.10)},
		"xl":   {Y: 20, Blur: 25, Spread: -5, Color: black(0.10)},
		"2xl":  {Y: 25, Blur: 50, Spread: -12, Color: black(0.25)},
	}
}

func defaultColors() map[string]s.Color {
	m := map[string]s.Color{
		"transparent": s.Transparent,
		"white":       s.Hex("#FFFFFF"),
		"black":       s.Hex("#000000"),
		// MyGo semantic and pastel colors.
		"ink":        s.Hex("#4B3A6B"),
		"muted":      s.Hex("#9C8AAE"),
		"paper":      s.Hex("#FFFFFF"),
		"cream":      s.Hex("#FFF7FC"),
		"brand":      s.Hex("#FF7FAE"),
		"brand-soft": s.Hex("#FFF0F7"),
	}
	scales := []struct {
		name   string
		shades [10]string
	}{
		{"slate", [10]string{"#F8FAFC", "#F1F5F9", "#E2E8F0", "#CBD5E1", "#94A3B8", "#64748B", "#475569", "#334155", "#1E293B", "#0F172A"}},
		{"gray", [10]string{"#F9FAFB", "#F3F4F6", "#E5E7EB", "#D1D5DB", "#9CA3AF", "#6B7280", "#4B5563", "#374151", "#1F2937", "#111827"}},
		{"pink", [10]string{"#FDF2F8", "#FCE7F3", "#FBCFE8", "#F9A8D4", "#F472B6", "#EC4899", "#DB2777", "#BE185D", "#9D174D", "#831843"}},
		{"rose", [10]string{"#FFF1F2", "#FFE4E6", "#FECDD3", "#FDA4AF", "#FB7185", "#F43F5E", "#E11D48", "#BE123C", "#9F1239", "#881337"}},
		{"purple", [10]string{"#FAF5FF", "#F3E8FF", "#E9D5FF", "#D8B4FE", "#C084FC", "#A855F7", "#9333EA", "#7E22CE", "#6B21A8", "#581C87"}},
		{"violet", [10]string{"#F5F3FF", "#EDE9FE", "#DDD6FE", "#C4B5FD", "#A78BFA", "#8B5CF6", "#7C3AED", "#6D28D9", "#5B21B6", "#4C1D95"}},
		{"blue", [10]string{"#EFF6FF", "#DBEAFE", "#BFDBFE", "#93C5FD", "#60A5FA", "#3B82F6", "#2563EB", "#1D4ED8", "#1E40AF", "#1E3A8A"}},
		{"sky", [10]string{"#F0F9FF", "#E0F2FE", "#BAE6FD", "#7DD3FC", "#38BDF8", "#0EA5E9", "#0284C7", "#0369A1", "#075985", "#0C4A6E"}},
		{"cyan", [10]string{"#ECFEFF", "#CFFAFE", "#A5F3FC", "#67E8F9", "#22D3EE", "#06B6D4", "#0891B2", "#0E7490", "#155E75", "#164E63"}},
		{"emerald", [10]string{"#ECFDF5", "#D1FAE5", "#A7F3D0", "#6EE7B7", "#34D399", "#10B981", "#059669", "#047857", "#065F46", "#064E3B"}},
		{"green", [10]string{"#F0FDF4", "#DCFCE7", "#BBF7D0", "#86EFAC", "#4ADE80", "#22C55E", "#16A34A", "#15803D", "#166534", "#14532D"}},
		{"amber", [10]string{"#FFFBEB", "#FEF3C7", "#FDE68A", "#FCD34D", "#FBBF24", "#F59E0B", "#D97706", "#B45309", "#92400E", "#78350F"}},
		{"orange", [10]string{"#FFF7ED", "#FFEDD5", "#FED7AA", "#FDBA74", "#FB923C", "#F97316", "#EA580C", "#C2410C", "#9A3412", "#7C2D12"}},
		{"red", [10]string{"#FEF2F2", "#FEE2E2", "#FECACA", "#FCA5A5", "#F87171", "#EF4444", "#DC2626", "#B91C1C", "#991B1B", "#7F1D1D"}},
		{"mint", [10]string{"#ECFDF7", "#D3F8EC", "#A8F0D8", "#76E3C1", "#47D3A9", "#2FBF97", "#219A7A", "#1C7B62", "#1A614F", "#175043"}},
		{"lilac", [10]string{"#F7F4FF", "#EDE7FF", "#DDD2FF", "#C7B4FF", "#AD96FF", "#977CFF", "#7F60E6", "#684BC0", "#553F99", "#46357A"}},
	}
	keys := [10]string{"50", "100", "200", "300", "400", "500", "600", "700", "800", "900"}
	for _, sc := range scales {
		for i, key := range keys {
			m[sc.name+"-"+key] = s.Hex(sc.shades[i])
		}
	}
	return m
}
