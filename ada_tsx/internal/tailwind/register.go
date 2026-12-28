package tailwind

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"

	s "github.com/egoist/mygo/style"
)

// UtilityHandler resolves a custom utility pattern. args holds the text each
// named {placeholder} matched (empty for a pattern without placeholders).
// Handlers run while class names are parsed and their result is cached, so
// they should be pure and must not register rules or touch UI state.
type UtilityHandler func(ctx UtilityContext, args map[string]string) (s.Attr, error)

// UtilityContext is handed to a UtilityHandler together with the Engine theme.
// Its helper methods parse values against that theme and resolve nested classes
// through the same Engine.
type UtilityContext struct {
	Token string
	Theme Theme

	engine *Engine
	depth  int
}

func (c UtilityContext) themeEngine() *Engine {
	if c.engine != nil {
		return c.engine
	}
	return &Engine{theme: c.Theme, recipes: map[string][]string{}, cache: map[string]parseResult{}}
}

// Class parses a nested class list with the same Engine (theme, recipes,
// patterns and transitions) and returns it as a style.Attr bundle. Errors are
// returned instead of panicking. Use this rather than Engine.Parse
// inside a handler: Parse takes the engine lock.
//
// Transition tokens inside a nested Class compile separately and do not merge
// with transition options written outside it. A nested bundle containing state
// layers (hover:, enter:, exit:, ...) must not be wrapped by an outer state
// variant, since native MyGo state layers cannot nest.
func (c UtilityContext) Class(classes ...string) (s.Attr, error) {
	if c.engine == nil {
		return s.Attr{}, fmt.Errorf("tailwind: UtilityContext has no engine")
	}
	if c.depth >= maxUtilityDepth {
		return s.Attr{}, fmt.Errorf("class nesting is too deep (max %d)", maxUtilityDepth)
	}
	r := c.engine.parseAtDepth(strings.Join(classes, " "), c.depth+1)
	if r.err != nil {
		return s.Attr{}, r.err
	}
	return r.bundle, nil
}

const maxUtilityDepth = 16

// Spacing resolves value against the theme spacing scale or as an arbitrary
// DIP value like [14px], returning DIPs.
func (c UtilityContext) Spacing(value string) (float32, error) {
	v, auto, ok, err := c.themeEngine().spacingLookup(value, false)
	if err != nil {
		return 0, err
	}
	if !ok || auto {
		return 0, fmt.Errorf("unknown spacing value %q", value)
	}
	return v, nil
}

// Length resolves value as a length: full, auto, screen, fractions like 1/2,
// bracketed DIPs or percentages, or the theme spacing scale.
func (c UtilityContext) Length(value string) (s.Length, error) {
	l, ok, err := c.themeEngine().lengthValue(value)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, fmt.Errorf("unknown length value %q", value)
	}
	return l, nil
}

// Color resolves value as a theme color, arbitrary hex color, or color with
// an opacity modifier such as pink-500/50. ok is false when no base color
// matches.
func (c UtilityContext) Color(value string) (s.Color, bool, error) {
	return c.themeEngine().resolveColor(value)
}

// Number parses value as a float, including bracketed arbitrary values such
// as [1.5].
func (c UtilityContext) Number(value string) (float32, error) {
	v, ok, err := parseScalarNum(value)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, fmt.Errorf("invalid number %q", value)
	}
	return v, nil
}

// Arbitrary returns the contents of a bracketed value ([...]), if any.
func (c UtilityContext) Arbitrary(value string) (string, bool) {
	return bracketValue(value)
}

// Register registers a custom utility pattern with optional named
// placeholders. A pattern without placeholders is an exact custom token, e.g.
// "card-base"; with placeholders, "tint-{pad}-{color}" matches
// "tint-4-pink-500". Placeholders other than the last match as few characters
// as possible; the last placeholder takes the rest of the token, so
// hyphenated values belong there. Custom patterns take precedence over
// built-in utilities; among matching patterns the one with more literal
// characters wins, then the earlier one. Registering the same pattern twice,
// or a placeholder-free pattern colliding with a class recipe, returns an
// error.
func (e *Engine) Register(pattern string, fn UtilityHandler) error {
	if fn == nil {
		return fmt.Errorf("tailwind: nil handler for pattern %q", pattern)
	}
	if strings.HasPrefix(pattern, "animate-") {
		return fmt.Errorf("tailwind: pattern %q uses the reserved animate- prefix; define animations in Theme.Animations", pattern)
	}
	rule, err := compilePattern(pattern)
	if err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, existing := range e.patterns {
		if existing.pattern == pattern {
			return fmt.Errorf("tailwind: utility %q is already registered", pattern)
		}
	}
	if rule.literalOnly {
		if _, exists := e.recipes[pattern]; exists {
			return fmt.Errorf("tailwind: utility %q is already registered", pattern)
		}
	}
	rule.handler = fn
	e.patterns = append(e.patterns, rule)
	e.clearCache()
	return nil
}

// RegisterClasses registers a named recipe that expands to classes. The
// classes are validated immediately using the rules registered so far;
// recipes may reference earlier recipes and patterns. Recipes cannot be used
// with state variants (hover:recipe); put state variants inside the recipe
// string instead. The name must not collide with another recipe or a
// placeholder-free utility.
func (e *Engine) RegisterClasses(name, classes string) error {
	if !validTokenName(name) {
		return fmt.Errorf("tailwind: invalid class recipe name %q", name)
	}
	if strings.HasPrefix(name, "animate-") {
		return fmt.Errorf("tailwind: class recipe name %q uses the reserved animate- prefix; define animations in Theme.Animations", name)
	}
	tokens := strings.Fields(classes)
	if len(tokens) == 0 {
		return fmt.Errorf("tailwind: class recipe %q has no classes", name)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.nameTaken(name) {
		return fmt.Errorf("tailwind: utility %q is already registered", name)
	}
	p := newClassParser(e)
	for _, tok := range tokens {
		if err := p.emitToken(tok); err != nil {
			return fmt.Errorf("tailwind: class recipe %q: %w", name, err)
		}
	}
	if res := p.finish(); res.err != nil {
		return fmt.Errorf("tailwind: class recipe %q: %w", name, res.err)
	}
	e.recipes[name] = tokens
	e.clearCache()
	return nil
}

type patternRule struct {
	pattern     string
	names       []string
	re          *regexp.Regexp
	literalLen  int
	literalOnly bool
	handler     UtilityHandler
}

type patternPart struct {
	literal       string
	name          string
	isPlaceholder bool
}

func compilePattern(pattern string) (patternRule, error) {
	if pattern == "" {
		return patternRule{}, fmt.Errorf("tailwind: empty utility pattern")
	}
	if hasSpace(pattern) {
		return patternRule{}, fmt.Errorf("tailwind: pattern %q contains whitespace", pattern)
	}
	if strings.Contains(pattern, ":") {
		return patternRule{}, fmt.Errorf("tailwind: pattern %q contains ':'", pattern)
	}

	var parts []patternPart
	var lit strings.Builder
	flushLiteral := func() {
		if lit.Len() > 0 {
			parts = append(parts, patternPart{literal: lit.String()})
			lit.Reset()
		}
	}
	seen := map[string]bool{}
	placeholders := 0
	for i := 0; i < len(pattern); {
		switch pattern[i] {
		case '{':
			end := strings.IndexByte(pattern[i+1:], '}')
			if end < 0 {
				return patternRule{}, fmt.Errorf("tailwind: pattern %q has an unclosed '{'", pattern)
			}
			name := pattern[i+1 : i+1+end]
			if !validPlaceholderName(name) {
				return patternRule{}, fmt.Errorf("tailwind: pattern %q has invalid placeholder {%s}", pattern, name)
			}
			if seen[name] {
				return patternRule{}, fmt.Errorf("tailwind: pattern %q repeats placeholder {%s}", pattern, name)
			}
			flushLiteral()
			if len(parts) > 0 && parts[len(parts)-1].isPlaceholder {
				return patternRule{}, fmt.Errorf("tailwind: pattern %q has adjacent placeholders without a literal separator", pattern)
			}
			seen[name] = true
			placeholders++
			parts = append(parts, patternPart{name: name, isPlaceholder: true})
			i += end + 2
		case '}':
			return patternRule{}, fmt.Errorf("tailwind: pattern %q has an unmatched '}'", pattern)
		default:
			lit.WriteByte(pattern[i])
			i++
		}
	}
	flushLiteral()

	var expr strings.Builder
	expr.WriteString("^")
	names := make([]string, 0, placeholders)
	literalLen := 0
	ph := 0
	for _, part := range parts {
		if !part.isPlaceholder {
			literalLen += len(part.literal)
			expr.WriteString(regexp.QuoteMeta(part.literal))
			continue
		}
		ph++
		names = append(names, part.name)
		if ph == placeholders {
			expr.WriteString("(.+)")
		} else {
			expr.WriteString("(.+?)")
		}
	}
	expr.WriteString("$")
	re, err := regexp.Compile(expr.String())
	if err != nil {
		return patternRule{}, fmt.Errorf("tailwind: invalid pattern %q: %w", pattern, err)
	}
	return patternRule{
		pattern:     pattern,
		names:       names,
		re:          re,
		literalLen:  literalLen,
		literalOnly: placeholders == 0,
	}, nil
}

func validPlaceholderName(name string) bool {
	if name == "" {
		return false
	}
	for i, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '_' {
			continue
		}
		if i > 0 && r >= '0' && r <= '9' {
			continue
		}
		return false
	}
	return true
}

func (e *Engine) nameTaken(name string) bool {
	if _, ok := e.recipes[name]; ok {
		return true
	}
	for _, rule := range e.patterns {
		if rule.literalOnly && rule.pattern == name {
			return true
		}
	}
	return false
}

func (e *Engine) matchPattern(u string) (patternRule, map[string]string, bool) {
	var best *patternRule
	var bestMatch []string
	for i := range e.patterns {
		rule := &e.patterns[i]
		match := rule.re.FindStringSubmatch(u)
		if match == nil {
			continue
		}
		if best == nil || rule.literalLen > best.literalLen {
			best, bestMatch = rule, match
		}
	}
	if best == nil {
		return patternRule{}, nil, false
	}
	args := make(map[string]string, len(best.names))
	for i, name := range best.names {
		args[name] = bestMatch[i+1]
	}
	return *best, args, true
}

func validTokenName(name string) bool {
	if name == "" {
		return false
	}
	return !strings.ContainsAny(name, ":[]{}") && !hasSpace(name)
}

func hasSpace(s string) bool {
	for _, r := range s {
		if unicode.IsSpace(r) {
			return true
		}
	}
	return false
}
