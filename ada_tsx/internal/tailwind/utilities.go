package tailwind

import (
	"fmt"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
)

func (e *Engine) parseUtility(u string, depth int) (utilityResult, bool, error) {
	// Custom patterns take precedence over built-in utilities.
	if rule, args, ok := e.matchPattern(u); ok {
		ctx := UtilityContext{Token: u, Theme: e.theme, engine: e, depth: depth}
		attr, err := rule.handler(ctx, args)
		if err != nil {
			return utilityResult{}, true, err
		}
		if attr == (s.Attr{}) {
			return utilityResult{}, true, nil
		}
		return utilityResult{attrs: []s.Attr{attr}}, true, nil
	}

	if r, ok, err := parseTransitionUtility(u); ok || err != nil {
		return r, ok, err
	}

	neg := strings.HasPrefix(u, "-")
	if neg {
		u = strings.TrimPrefix(u, "-")
	}

	if r, ok, err := e.parseSpacingUtility(u, neg); ok || err != nil {
		return r, ok, err
	}
	if r, ok, err := e.parseSizeUtility(u, neg); ok || err != nil {
		return r, ok, err
	}
	if r, ok, err := e.parseInsetUtility(u, neg); ok || err != nil {
		return r, ok, err
	}
	if r, ok, err := e.parseTransformUtility(u, neg); ok || err != nil {
		return r, ok, err
	}
	if r, ok, err := e.parseColorUtility(u); ok || err != nil {
		return r, ok, err
	}
	if r, ok, err := e.parseTypographyUtility(u, neg); ok || err != nil {
		return r, ok, err
	}
	if r, ok, err := e.parseLayoutUtility(u, neg); ok || err != nil {
		return r, ok, err
	}
	if r, ok, err := e.parseSurfaceUtility(u, neg); ok || err != nil {
		return r, ok, err
	}
	return utilityResult{}, false, nil
}

func attrResult(attrs ...s.Attr) utilityResult {
	return utilityResult{attrs: attrs}
}

func colorResult(prop string, c s.Color, attr s.Attr) utilityResult {
	return utilityResult{attrs: []s.Attr{attr}, colorProp: prop, color: c}
}

func bracketValue(raw string) (string, bool) {
	if len(raw) >= 2 && raw[0] == '[' && raw[len(raw)-1] == ']' {
		return raw[1 : len(raw)-1], true
	}
	return "", false
}

func parseDimension(raw string) (float32, error) {
	orig := raw
	v := strings.TrimSpace(raw)
	v = strings.TrimSuffix(v, "px")
	v = strings.TrimSpace(v)
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid length %q", orig)
	}
	return float32(f), nil
}

func parseFractionPercent(raw string) (float32, bool) {
	num, den, ok := strings.Cut(raw, "/")
	if !ok {
		return 0, false
	}
	n, err1 := strconv.Atoi(num)
	d, err2 := strconv.Atoi(den)
	if err1 != nil || err2 != nil || n < 0 || d <= 0 {
		return 0, false
	}
	return float32(n) / float32(d) * 100, true
}

// ---------- spacing ----------

type spacingFamily struct {
	prefix    string
	allowAuto bool
	allowNeg  bool
	attr      func(v float32) s.Attr
	autoAttr  func() s.Attr
}

var spacingFamilies = []spacingFamily{
	{"gap-x-", false, false, func(v float32) s.Attr { return s.GapX(v) }, nil},
	{"gap-y-", false, false, func(v float32) s.Attr { return s.GapY(v) }, nil},
	{"gap-", false, false, func(v float32) s.Attr { return s.Gap(v) }, nil},
	{"pt-", false, false, func(v float32) s.Attr { return s.PaddingTop(v) }, nil},
	{"pr-", false, false, func(v float32) s.Attr { return s.PaddingRight(v) }, nil},
	{"pb-", false, false, func(v float32) s.Attr { return s.PaddingBottom(v) }, nil},
	{"pl-", false, false, func(v float32) s.Attr { return s.PaddingLeft(v) }, nil},
	{"px-", false, false, func(v float32) s.Attr { return s.PaddingX(v) }, nil},
	{"py-", false, false, func(v float32) s.Attr { return s.PaddingY(v) }, nil},
	{"p-", false, false, func(v float32) s.Attr { return s.Padding(v) }, nil},
	{"mt-", true, true, func(v float32) s.Attr { return s.MarginTop(v) }, func() s.Attr { return s.MarginTop(s.AutoMargin) }},
	{"mr-", true, true, func(v float32) s.Attr { return s.MarginRight(v) }, func() s.Attr { return s.MarginRight(s.AutoMargin) }},
	{"mb-", true, true, func(v float32) s.Attr { return s.MarginBottom(v) }, func() s.Attr { return s.MarginBottom(s.AutoMargin) }},
	{"ml-", true, true, func(v float32) s.Attr { return s.MarginLeft(v) }, func() s.Attr { return s.MarginLeft(s.AutoMargin) }},
	{"mx-", true, true, func(v float32) s.Attr { return s.MarginX(v) }, func() s.Attr { return s.MarginX(s.AutoMargin) }},
	{"my-", true, true, func(v float32) s.Attr { return s.MarginY(v) }, func() s.Attr { return s.MarginY(s.AutoMargin) }},
	{"m-", true, true, func(v float32) s.Attr { return s.Margin(v) }, func() s.Attr { return s.Margin(s.AutoMargin) }},
}

func (e *Engine) parseSpacingUtility(u string, neg bool) (utilityResult, bool, error) {
	for _, fam := range spacingFamilies {
		if !strings.HasPrefix(u, fam.prefix) {
			continue
		}
		raw := strings.TrimPrefix(u, fam.prefix)
		v, auto, ok, err := e.spacingLookup(raw, fam.allowAuto)
		if err != nil {
			return utilityResult{}, true, err
		}
		if !ok {
			return utilityResult{}, true, fmt.Errorf("unknown spacing value %q", raw)
		}
		if auto {
			if neg {
				return utilityResult{}, true, fmt.Errorf("auto margins cannot be negative")
			}
			return attrResult(fam.autoAttr()), true, nil
		}
		if neg {
			if !fam.allowNeg {
				return utilityResult{}, true, fmt.Errorf("%s cannot be negative", fam.prefix)
			}
			v = -v
		}
		return attrResult(fam.attr(v)), true, nil
	}
	return utilityResult{}, false, nil
}

func (e *Engine) spacingLookup(raw string, allowAuto bool) (v float32, auto bool, ok bool, err error) {
	if raw == "auto" {
		if !allowAuto {
			return 0, false, true, fmt.Errorf("auto is not supported here")
		}
		return 0, true, true, nil
	}
	if inner, isArb := bracketValue(raw); isArb {
		v, err := parseDimension(inner)
		if err != nil {
			return 0, false, true, err
		}
		return v, false, true, nil
	}
	if v, exists := e.theme.Spacing[raw]; exists {
		return v, false, true, nil
	}
	return 0, false, false, nil
}

// ---------- sizes ----------

type lengthFamily struct {
	prefix string
	attrs  func(s.Length) []s.Attr
}

var lengthFamilies = []lengthFamily{
	{"min-w-", func(l s.Length) []s.Attr { return []s.Attr{s.MinWidth(l)} }},
	{"min-h-", func(l s.Length) []s.Attr { return []s.Attr{s.MinHeight(l)} }},
	{"max-w-", func(l s.Length) []s.Attr { return []s.Attr{s.MaxWidth(l)} }},
	{"max-h-", func(l s.Length) []s.Attr { return []s.Attr{s.MaxHeight(l)} }},
	{"size-", func(l s.Length) []s.Attr { return []s.Attr{s.Width(l), s.Height(l)} }},
	{"basis-", func(l s.Length) []s.Attr { return []s.Attr{s.Basis(l)} }},
	{"w-", func(l s.Length) []s.Attr { return []s.Attr{s.Width(l)} }},
	{"h-", func(l s.Length) []s.Attr { return []s.Attr{s.Height(l)} }},
}

func (e *Engine) parseSizeUtility(u string, neg bool) (utilityResult, bool, error) {
	if neg {
		return utilityResult{}, false, nil
	}
	for _, fam := range lengthFamilies {
		if !strings.HasPrefix(u, fam.prefix) {
			continue
		}
		raw := strings.TrimPrefix(u, fam.prefix)
		l, ok, err := e.lengthValue(raw)
		if err != nil {
			return utilityResult{}, true, err
		}
		if !ok {
			return utilityResult{}, true, fmt.Errorf("unknown size value %q", raw)
		}
		return attrResult(fam.attrs(l)...), true, nil
	}
	return utilityResult{}, false, nil
}

func (e *Engine) lengthValue(raw string) (s.Length, bool, error) {
	switch raw {
	case "full":
		return s.Fill, true, nil
	case "auto":
		return s.Auto, true, nil
	case "screen":
		return s.Percent(100), true, nil
	case "min", "min-content":
		return s.MinContent, true, nil
	case "max", "max-content":
		return s.MaxContent, true, nil
	case "fit", "fit-content":
		return s.Fit, true, nil
	case "px":
		return s.Px(1), true, nil
	}
	if pct, ok := parseFractionPercent(raw); ok {
		return s.Percent(pct), true, nil
	}
	if inner, ok := bracketValue(raw); ok {
		inner = strings.TrimSpace(inner)
		if strings.HasSuffix(inner, "%") {
			v, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(inner, "%")), 64)
			if err != nil {
				return 0, true, fmt.Errorf("invalid percentage %q", raw)
			}
			return s.Percent(float32(v)), true, nil
		}
		v, err := parseDimension(inner)
		if err != nil {
			return 0, true, err
		}
		return s.Px(v), true, nil
	}
	if v, ok := e.theme.Spacing[raw]; ok {
		return s.Px(v), true, nil
	}
	return 0, false, nil
}

// ---------- inset ----------

type insetValue struct {
	num    float32
	isNum  bool
	length s.Length
}

func (e *Engine) parseInsetUtility(u string, neg bool) (utilityResult, bool, error) {
	var edges []string
	var raw string
	switch {
	case strings.HasPrefix(u, "inset-x-"):
		edges, raw = []string{"left", "right"}, strings.TrimPrefix(u, "inset-x-")
	case strings.HasPrefix(u, "inset-y-"):
		edges, raw = []string{"top", "bottom"}, strings.TrimPrefix(u, "inset-y-")
	case strings.HasPrefix(u, "inset-"):
		edges, raw = []string{"top", "right", "bottom", "left"}, strings.TrimPrefix(u, "inset-")
	case strings.HasPrefix(u, "top-"):
		edges, raw = []string{"top"}, strings.TrimPrefix(u, "top-")
	case strings.HasPrefix(u, "right-"):
		edges, raw = []string{"right"}, strings.TrimPrefix(u, "right-")
	case strings.HasPrefix(u, "bottom-"):
		edges, raw = []string{"bottom"}, strings.TrimPrefix(u, "bottom-")
	case strings.HasPrefix(u, "left-"):
		edges, raw = []string{"left"}, strings.TrimPrefix(u, "left-")
	default:
		return utilityResult{}, false, nil
	}

	v, ok, err := e.insetValue(raw)
	if err != nil {
		return utilityResult{}, true, err
	}
	if !ok {
		return utilityResult{}, true, fmt.Errorf("unknown inset value %q", raw)
	}
	if neg {
		if !v.isNum {
			return utilityResult{}, true, fmt.Errorf("only spacing insets can be negative")
		}
		v.num = -v.num
	}
	attrs := make([]s.Attr, 0, len(edges))
	for _, edge := range edges {
		attrs = append(attrs, insetAttr(edge, v))
	}
	return attrResult(attrs...), true, nil
}

func (e *Engine) insetValue(raw string) (insetValue, bool, error) {
	switch raw {
	case "auto":
		return insetValue{length: s.Auto}, true, nil
	case "full":
		return insetValue{length: s.Percent(100)}, true, nil
	}
	if pct, ok := parseFractionPercent(raw); ok {
		return insetValue{length: s.Percent(pct)}, true, nil
	}
	if inner, ok := bracketValue(raw); ok {
		inner = strings.TrimSpace(inner)
		if strings.HasSuffix(inner, "%") {
			v, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(inner, "%")), 64)
			if err != nil {
				return insetValue{}, true, fmt.Errorf("invalid percentage %q", raw)
			}
			return insetValue{length: s.Percent(float32(v))}, true, nil
		}
		v, err := parseDimension(inner)
		if err != nil {
			return insetValue{}, true, err
		}
		return insetValue{num: v, isNum: true}, true, nil
	}
	if v, ok := e.theme.Spacing[raw]; ok {
		return insetValue{num: v, isNum: true}, true, nil
	}
	return insetValue{}, false, nil
}

func insetAttr(edge string, v insetValue) s.Attr {
	if v.isNum {
		switch edge {
		case "top":
			return s.Top(v.num)
		case "right":
			return s.Right(v.num)
		case "bottom":
			return s.Bottom(v.num)
		default:
			return s.Left(v.num)
		}
	}
	switch edge {
	case "top":
		return s.Top(v.length)
	case "right":
		return s.Right(v.length)
	case "bottom":
		return s.Bottom(v.length)
	default:
		return s.Left(v.length)
	}
}

// ---------- transform ----------

func (e *Engine) parseTransformUtility(u string, neg bool) (utilityResult, bool, error) {
	switch {
	case strings.HasPrefix(u, "translate-x-"), strings.HasPrefix(u, "translate-y-"):
		axisX := strings.HasPrefix(u, "translate-x-")
		raw := strings.TrimPrefix(u, "translate-x-")
		if !axisX {
			raw = strings.TrimPrefix(u, "translate-y-")
		}
		v, _, ok, err := e.spacingLookup(raw, false)
		if err != nil {
			return utilityResult{}, false, err
		}
		if !ok {
			return utilityResult{}, true, fmt.Errorf("unknown translate value %q", raw)
		}
		if neg {
			v = -v
		}
		if axisX {
			return attrResult(s.X(v)), true, nil
		}
		return attrResult(s.Y(v)), true, nil
	case strings.HasPrefix(u, "rotate-"):
		raw := strings.TrimPrefix(u, "rotate-")
		v, ok, err := parseAngle(raw)
		if err != nil {
			return utilityResult{}, true, err
		}
		if !ok {
			return utilityResult{}, true, fmt.Errorf("unknown rotate value %q", raw)
		}
		if neg {
			v = -v
		}
		return attrResult(s.Rotate(v)), true, nil
	case strings.HasPrefix(u, "scale-x-"), strings.HasPrefix(u, "scale-y-"), strings.HasPrefix(u, "scale-"):
		prefix := "scale-"
		if strings.HasPrefix(u, "scale-x-") {
			prefix = "scale-x-"
		} else if strings.HasPrefix(u, "scale-y-") {
			prefix = "scale-y-"
		}
		raw := strings.TrimPrefix(u, prefix)
		v, ok, err := parseScale(raw)
		if err != nil {
			return utilityResult{}, true, err
		}
		if !ok {
			return utilityResult{}, true, fmt.Errorf("unknown scale value %q", raw)
		}
		if neg {
			v = -v
		}
		switch prefix {
		case "scale-x-":
			return attrResult(s.ScaleX(v)), true, nil
		case "scale-y-":
			return attrResult(s.ScaleY(v)), true, nil
		default:
			return attrResult(s.Scale(v)), true, nil
		}
	case u == "blur" || strings.HasPrefix(u, "blur-"):
		if neg {
			return utilityResult{}, true, fmt.Errorf("blur cannot be negative")
		}
		raw := ""
		if strings.HasPrefix(u, "blur-") {
			raw = strings.TrimPrefix(u, "blur-")
		}
		if v, ok := blurScale[raw]; ok {
			return attrResult(s.Blur(v)), true, nil
		}
		if inner, ok := bracketValue(raw); ok {
			v, err := parseDimension(inner)
			if err != nil {
				return utilityResult{}, true, err
			}
			return attrResult(s.Blur(v)), true, nil
		}
		return utilityResult{}, true, fmt.Errorf("unknown blur value %q", raw)
	case strings.HasPrefix(u, "origin-"):
		if neg {
			return utilityResult{}, true, fmt.Errorf("origin cannot be negative")
		}
		raw := strings.TrimPrefix(u, "origin-")
		point, ok := origins[raw]
		if !ok {
			return utilityResult{}, true, fmt.Errorf("unknown transform origin %q", raw)
		}
		return attrResult(s.Origin(point[0], point[1])), true, nil
	}
	return utilityResult{}, false, nil
}

var blurScale = map[string]float32{
	"": 8, "none": 0, "sm": 4, "md": 12, "lg": 16, "xl": 24, "2xl": 40, "3xl": 64,
}

var origins = map[string][2]float32{
	"center":       {0.5, 0.5},
	"top":          {0.5, 0},
	"top-right":    {1, 0},
	"right":        {1, 0.5},
	"bottom-right": {1, 1},
	"bottom":       {0.5, 1},
	"bottom-left":  {0, 1},
	"left":         {0, 0.5},
	"top-left":     {0, 0},
}

func parseAngle(raw string) (float32, bool, error) {
	if inner, ok := bracketValue(raw); ok {
		inner = strings.TrimSpace(inner)
		inner = strings.TrimSuffix(inner, "deg")
		v, err := strconv.ParseFloat(strings.TrimSpace(inner), 64)
		if err != nil {
			return 0, true, fmt.Errorf("invalid angle %q", raw)
		}
		return float32(v), true, nil
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return 0, false, nil
	}
	return float32(v), true, nil
}

func parseScale(raw string) (float32, bool, error) {
	if inner, ok := bracketValue(raw); ok {
		v, err := strconv.ParseFloat(strings.TrimSpace(inner), 64)
		if err != nil {
			return 0, true, fmt.Errorf("invalid scale %q", raw)
		}
		return float32(v), true, nil
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return 0, false, nil
	}
	return float32(v) / 100, true, nil
}

// ---------- colors ----------

func (e *Engine) parseColorUtility(u string) (utilityResult, bool, error) {
	if u == "border" {
		return attrResult(s.BorderWidth(1)), true, nil
	}
	switch {
	case strings.HasPrefix(u, "bg-"):
		raw := strings.TrimPrefix(u, "bg-")
		c, ok, err := e.resolveColor(raw)
		if err != nil {
			return utilityResult{}, true, err
		}
		if !ok {
			return utilityResult{}, true, fmt.Errorf("unknown color %q", raw)
		}
		return colorResult("bg", c, s.Background(c)), true, nil

	case strings.HasPrefix(u, "border-"):
		raw := strings.TrimPrefix(u, "border-")
		switch raw {
		case "solid":
			return attrResult(s.BorderStyle(s.Solid)), true, nil
		case "dashed":
			return attrResult(s.BorderStyle(s.Dashed)), true, nil
		}
		if w, ok, err := parseBorderWidth(raw); err != nil {
			return utilityResult{}, true, err
		} else if ok {
			return attrResult(s.BorderWidth(w)), true, nil
		}
		c, ok, err := e.resolveColor(raw)
		if err != nil {
			return utilityResult{}, true, err
		}
		if !ok {
			return utilityResult{}, true, fmt.Errorf("unknown border utility %q", raw)
		}
		return colorResult("border", c, s.BorderColor(c)), true, nil

	case strings.HasPrefix(u, "placeholder-"):
		raw := strings.TrimPrefix(u, "placeholder-")
		c, ok, err := e.resolveColor(raw)
		if err != nil {
			return utilityResult{}, true, err
		}
		if !ok {
			return utilityResult{}, true, fmt.Errorf("unknown color %q", raw)
		}
		return colorResult("placeholder", c, s.PlaceholderColor(c)), true, nil

	case strings.HasPrefix(u, "caret-"):
		raw := strings.TrimPrefix(u, "caret-")
		c, ok, err := e.resolveColor(raw)
		if err != nil {
			return utilityResult{}, true, err
		}
		if !ok {
			return utilityResult{}, true, fmt.Errorf("unknown color %q", raw)
		}
		return colorResult("caret", c, s.CaretColor(c)), true, nil
	}
	return utilityResult{}, false, nil
}

func parseBorderWidth(raw string) (float32, bool, error) {
	if inner, ok := bracketValue(raw); ok {
		inner = strings.TrimSpace(inner)
		if strings.HasPrefix(inner, "#") {
			return 0, false, nil
		}
		v, err := parseDimension(inner)
		if err != nil {
			return 0, true, err
		}
		return v, true, nil
	}
	if _, err := strconv.ParseFloat(raw, 64); err == nil {
		v, _ := parseDimension(raw)
		return v, true, nil
	}
	return 0, false, nil
}

// resolveColor resolves a theme color token, hex arbitrary value, or
// color + "/opacity" modifier. ok is false when base names no color.
func (e *Engine) resolveColor(raw string) (s.Color, bool, error) {
	base, mod := raw, ""
	if idx := lastSlashOutsideBrackets(raw); idx >= 0 {
		base, mod = raw[:idx], raw[idx+1:]
	}
	var c s.Color
	var ok bool
	if inner, isArb := bracketValue(base); isArb {
		hex := strings.TrimSpace(inner)
		if strings.HasPrefix(hex, "rgb") || strings.HasPrefix(hex, "hsl") {
			return s.Color{}, true, fmt.Errorf("only hex arbitrary colors are supported, got %q", "["+inner+"]")
		}
		if !strings.HasPrefix(hex, "#") {
			hex = "#" + hex
		}
		parsed, err := s.ParseHex(hex)
		if err != nil {
			return s.Color{}, true, fmt.Errorf("invalid color %q", "["+inner+"]")
		}
		c, ok = parsed, true
	} else if e.resolver != nil {
		if v, found := e.resolver(base); found {
			c, ok = v, true
			e.dynUsed = true
		} else if v, exists := e.theme.Colors[base]; exists {
			c, ok = v, true
		}
	} else if v, exists := e.theme.Colors[base]; exists {
		c, ok = v, true
	}
	if !ok {
		return s.Color{}, false, nil
	}
	if mod != "" {
		a, err := parseAlpha(mod)
		if err != nil {
			return s.Color{}, true, err
		}
		c = c.Alpha(a)
	}
	return c, true, nil
}

func lastSlashOutsideBrackets(s string) int {
	depth, idx := 0, -1
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '[', '(':
			depth++
		case ']', ')':
			if depth > 0 {
				depth--
			}
		case '/':
			if depth == 0 {
				idx = i
			}
		}
	}
	return idx
}

func parseAlpha(mod string) (float32, error) {
	if inner, ok := bracketValue(mod); ok {
		inner = strings.TrimSpace(inner)
		if strings.HasSuffix(inner, "%") {
			v, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(inner, "%")), 64)
			if err != nil || v < 0 || v > 100 {
				return 0, fmt.Errorf("invalid opacity modifier %q", mod)
			}
			return float32(v / 100), nil
		}
		v, err := strconv.ParseFloat(inner, 64)
		if err != nil || v < 0 || v > 1 {
			return 0, fmt.Errorf("invalid opacity modifier %q", mod)
		}
		return float32(v), nil
	}
	v, err := strconv.ParseFloat(mod, 64)
	if err != nil || v < 0 || v > 100 {
		return 0, fmt.Errorf("invalid opacity modifier %q", mod)
	}
	return float32(v / 100), nil
}

// ---------- typography ----------

var fontWeights = map[string]int{
	"thin": 100, "extralight": 200, "light": 300, "normal": 400,
	"medium": 500, "semibold": 600, "bold": 700, "extrabold": 800, "black": 900,
}

var lineHeights = map[string]float32{
	"none": 1, "tight": 1.25, "snug": 1.375, "normal": 1.5, "relaxed": 1.625, "loose": 2,
}

var letterSpacings = map[string]float32{
	"tighter": -0.8, "tight": -0.4, "normal": 0, "wide": 0.4, "wider": 0.8, "widest": 1.6,
}

func (e *Engine) parseTypographyUtility(u string, neg bool) (utilityResult, bool, error) {
	if neg {
		return utilityResult{}, false, nil
	}

	if strings.HasPrefix(u, "text-") {
		raw := strings.TrimPrefix(u, "text-")
		if v, ok := e.theme.FontSize[raw]; ok {
			return attrResult(s.FontSize(v)), true, nil
		}
		if inner, ok := bracketValue(raw); ok {
			inner = strings.TrimSpace(inner)
			if !strings.HasPrefix(inner, "#") {
				if v, err := parseDimension(inner); err == nil {
					return attrResult(s.FontSize(v)), true, nil
				}
			}
		}
		switch raw {
		case "left", "start":
			return attrResult(s.TextAlign(s.Start)), true, nil
		case "center":
			return attrResult(s.TextAlign(s.Center)), true, nil
		case "right", "end":
			return attrResult(s.TextAlign(s.End)), true, nil
		}
		c, ok, err := e.resolveColor(raw)
		if err != nil {
			return utilityResult{}, true, err
		}
		if !ok {
			return utilityResult{}, true, fmt.Errorf("unknown text utility or color %q", raw)
		}
		return colorResult("text", c, s.TextColor(c)), true, nil
	}

	switch u {
	case "italic":
		return attrResult(s.Italic(true)), true, nil
	case "not-italic":
		return attrResult(s.Italic(false)), true, nil
	case "underline":
		return attrResult(s.Underline(true)), true, nil
	case "no-underline":
		return attrResult(s.Underline(false)), true, nil
	case "line-through":
		return attrResult(s.Strikethrough(true)), true, nil
	case "no-line-through":
		return attrResult(s.Strikethrough(false)), true, nil
	case "truncate":
		return attrResult(s.SingleLine(true)), true, nil
	case "whitespace-nowrap", "no-wrap":
		return attrResult(s.NoWrap(true)), true, nil
	case "whitespace-normal":
		return attrResult(s.NoWrap(false)), true, nil
	}

	if strings.HasPrefix(u, "font-") {
		raw := strings.TrimPrefix(u, "font-")
		if w, ok := fontWeights[raw]; ok {
			return attrResult(s.FontWeight(w)), true, nil
		}
		if inner, ok := bracketValue(raw); ok {
			w, err := strconv.Atoi(strings.TrimSpace(inner))
			if err != nil || w < 100 || w > 900 {
				return utilityResult{}, true, fmt.Errorf("invalid font weight %q", raw)
			}
			return attrResult(s.FontWeight(w)), true, nil
		}
		return utilityResult{}, true, fmt.Errorf("unknown font utility %q", raw)
	}

	if strings.HasPrefix(u, "leading-") {
		raw := strings.TrimPrefix(u, "leading-")
		if v, ok := lineHeights[raw]; ok {
			return attrResult(s.LineHeight(v)), true, nil
		}
		if inner, ok := bracketValue(raw); ok {
			v, err := strconv.ParseFloat(strings.TrimSpace(inner), 64)
			if err != nil {
				return utilityResult{}, true, fmt.Errorf("invalid line height %q", raw)
			}
			return attrResult(s.LineHeight(float32(v))), true, nil
		}
		return utilityResult{}, true, fmt.Errorf("unknown line-height %q", raw)
	}

	if strings.HasPrefix(u, "tracking-") {
		raw := strings.TrimPrefix(u, "tracking-")
		if v, ok := letterSpacings[raw]; ok {
			return attrResult(s.LetterSpacing(v)), true, nil
		}
		if inner, ok := bracketValue(raw); ok {
			v, err := parseDimension(inner)
			if err != nil {
				return utilityResult{}, true, err
			}
			return attrResult(s.LetterSpacing(v)), true, nil
		}
		return utilityResult{}, true, fmt.Errorf("unknown letter-spacing %q", raw)
	}

	return utilityResult{}, false, nil
}

// ---------- layout ----------

var alignItems = map[string]s.Alignment{
	"start": s.Start, "end": s.End, "center": s.Center, "stretch": s.Stretch, "baseline": s.Baseline,
}

var justifyItems = map[string]s.Alignment{
	"start": s.Start, "end": s.End, "center": s.Center,
	"between": s.SpaceBetween, "around": s.SpaceAround, "evenly": s.SpaceEvenly,
}

var cursorNames = map[string]s.CursorShape{
	"default": s.CursorDefault, "pointer": s.CursorPointer, "grab": s.CursorGrab,
	"grabbing": s.CursorGrabbing, "move": s.CursorMove, "text": s.CursorText,
	"not-allowed": s.CursorNotAllowed, "crosshair": s.CursorCrosshair,
}

func (e *Engine) parseLayoutUtility(u string, neg bool) (utilityResult, bool, error) {
	if strings.HasPrefix(u, "z-") {
		raw := strings.TrimPrefix(u, "z-")
		var n int
		var err error
		if inner, ok := bracketValue(raw); ok {
			n, err = strconv.Atoi(strings.TrimSpace(inner))
		} else {
			n, err = strconv.Atoi(raw)
		}
		if err != nil {
			return utilityResult{}, true, fmt.Errorf("invalid z-index %q", raw)
		}
		if neg {
			n = -n
		}
		return attrResult(s.ZIndex(n)), true, nil
	}
	if neg {
		return utilityResult{}, false, nil
	}

	switch {
	case strings.HasPrefix(u, "items-"):
		raw := strings.TrimPrefix(u, "items-")
		if v, ok := alignItems[raw]; ok {
			return attrResult(s.Align(v)), true, nil
		}
		return utilityResult{}, true, fmt.Errorf("unknown align-items value %q", raw)
	case strings.HasPrefix(u, "justify-"):
		raw := strings.TrimPrefix(u, "justify-")
		if v, ok := justifyItems[raw]; ok {
			return attrResult(s.Justify(v)), true, nil
		}
		return utilityResult{}, true, fmt.Errorf("unknown justify-content value %q", raw)
	case strings.HasPrefix(u, "self-"):
		raw := strings.TrimPrefix(u, "self-")
		if v, ok := alignItems[raw]; ok {
			return attrResult(s.AlignSelf(v)), true, nil
		}
		return utilityResult{}, true, fmt.Errorf("unknown align-self value %q", raw)
	case strings.HasPrefix(u, "overflow-"):
		switch strings.TrimPrefix(u, "overflow-") {
		case "visible":
			return attrResult(s.Overflow(s.Visible)), true, nil
		case "hidden", "clip":
			return attrResult(s.Overflow(s.Clip)), true, nil
		case "scroll", "auto":
			return attrResult(s.Overflow(s.Scroll)), true, nil
		case "x-hidden", "x-clip":
			return attrResult(s.Overflow(s.ClipX)), true, nil
		case "y-hidden", "y-clip":
			return attrResult(s.Overflow(s.ClipY)), true, nil
		}
		return utilityResult{}, true, fmt.Errorf("unknown overflow value %q", strings.TrimPrefix(u, "overflow-"))
	case strings.HasPrefix(u, "cursor-"):
		raw := strings.TrimPrefix(u, "cursor-")
		if v, ok := cursorNames[raw]; ok {
			return attrResult(s.Cursor(v)), true, nil
		}
		return utilityResult{}, true, fmt.Errorf("unknown cursor %q", raw)
	case strings.HasPrefix(u, "opacity-"):
		raw := strings.TrimPrefix(u, "opacity-")
		var v float64
		var err error
		if inner, ok := bracketValue(raw); ok {
			inner = strings.TrimSpace(inner)
			if strings.HasSuffix(inner, "%") {
				v, err = strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(inner, "%")), 64)
				if err == nil {
					v /= 100
				}
			} else {
				v, err = strconv.ParseFloat(inner, 64)
			}
		} else {
			v, err = strconv.ParseFloat(raw, 64)
			if err == nil {
				v /= 100
			}
		}
		if err != nil || v < 0 || v > 1 {
			return utilityResult{}, true, fmt.Errorf("invalid opacity %q", raw)
		}
		return attrResult(s.Opacity(float32(v))), true, nil
	}

	switch u {
	case "flex":
		return utilityResult{}, true, nil
	case "flex-row":
		return attrResult(s.Direction(s.Horizontal)), true, nil
	case "flex-col":
		return attrResult(s.Direction(s.Vertical)), true, nil
	case "flex-row-reverse":
		return attrResult(s.Direction(s.Horizontal), s.Reverse(true)), true, nil
	case "flex-col-reverse":
		return attrResult(s.Direction(s.Vertical), s.Reverse(true)), true, nil
	case "flex-wrap":
		return attrResult(s.Wrap(true)), true, nil
	case "flex-nowrap":
		return attrResult(s.Wrap(false)), true, nil
	case "flex-wrap-reverse":
		return attrResult(s.Wrap(true), s.WrapReverse(true)), true, nil
	case "flex-1":
		return attrResult(s.Grow(1), s.Shrink(1)), true, nil
	case "flex-auto":
		return attrResult(s.Grow(1), s.Shrink(1), s.Basis(s.Auto)), true, nil
	case "flex-initial":
		return attrResult(s.Grow(0), s.Shrink(1), s.Basis(s.Auto)), true, nil
	case "flex-none":
		return attrResult(s.Grow(0), s.Shrink(0), s.Basis(s.Auto)), true, nil
	case "grow":
		return attrResult(s.Grow(1)), true, nil
	case "grow-0":
		return attrResult(s.Grow(0)), true, nil
	case "shrink":
		return attrResult(s.Shrink(1)), true, nil
	case "shrink-0":
		return attrResult(s.Shrink(0)), true, nil
	case "relative":
		return attrResult(s.Position(s.Relative)), true, nil
	case "static":
		return attrResult(s.Position(s.Relative)), true, nil
	case "absolute":
		return attrResult(s.Position(s.Absolute)), true, nil
	case "sticky":
		return attrResult(s.Position(s.Sticky)), true, nil
	case "visible":
		return attrResult(s.Invisible(false)), true, nil
	case "invisible", "hidden":
		return attrResult(s.Invisible(true)), true, nil
	}

	if strings.HasPrefix(u, "grow-") {
		raw := strings.TrimPrefix(u, "grow-")
		v, ok, err := parseScalarNum(raw)
		if err != nil {
			return utilityResult{}, true, err
		}
		if ok {
			return attrResult(s.Grow(v)), true, nil
		}
	}
	if strings.HasPrefix(u, "shrink-") {
		raw := strings.TrimPrefix(u, "shrink-")
		v, ok, err := parseScalarNum(raw)
		if err != nil {
			return utilityResult{}, true, err
		}
		if ok {
			return attrResult(s.Shrink(v)), true, nil
		}
	}

	return utilityResult{}, false, nil
}

func parseScalarNum(raw string) (float32, bool, error) {
	if inner, ok := bracketValue(raw); ok {
		v, err := strconv.ParseFloat(strings.TrimSpace(inner), 64)
		if err != nil {
			return 0, true, fmt.Errorf("invalid number %q", raw)
		}
		return float32(v), true, nil
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return 0, false, nil
	}
	return float32(v), true, nil
}

// ---------- surface: radius and shadow ----------

func (e *Engine) parseSurfaceUtility(u string, neg bool) (utilityResult, bool, error) {
	if neg {
		return utilityResult{}, false, nil
	}
	if u == "rounded" || strings.HasPrefix(u, "rounded-") {
		raw := ""
		if strings.HasPrefix(u, "rounded-") {
			raw = strings.TrimPrefix(u, "rounded-")
		}
		if v, ok := e.theme.Radius[raw]; ok {
			return attrResult(s.Radius(v)), true, nil
		}
		if inner, ok := bracketValue(raw); ok {
			v, err := parseDimension(inner)
			if err != nil {
				return utilityResult{}, true, err
			}
			return attrResult(s.Radius(v)), true, nil
		}
		return utilityResult{}, true, fmt.Errorf("unknown radius %q", raw)
	}
	if u == "shadow" || strings.HasPrefix(u, "shadow-") {
		raw := ""
		if strings.HasPrefix(u, "shadow-") {
			raw = strings.TrimPrefix(u, "shadow-")
		}
		if v, ok := e.theme.Shadows[raw]; ok {
			return attrResult(s.Shadow(v)), true, nil
		}
		return utilityResult{}, true, fmt.Errorf("unknown shadow %q", raw)
	}
	return utilityResult{}, false, nil
}
