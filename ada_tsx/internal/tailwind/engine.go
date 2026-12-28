package tailwind

// Fork of github.com/Lotus0614/mygo-tailwind (MIT, see LICENSE),
// vendored into ada_tsx as the class-string style channel for plugin
// TSX. Differences from upstream, all host-safety driven:
//   - Parse-only: no panicking Class/Style/Animate helpers, so a
//     plugin-supplied class string can never panic the host.
//   - Bounded parse cache + input limits (string length / token
//     count), so unique class strings cannot grow memory unbounded.
//   - Dynamic semantic colors: Config.ColorResolver is consulted
//     before the static palette; results using it are not cached,
//     so skin/theme changes re-resolve on the next Dynamic pass.
//   - Radius scale capped at the host limit (<=6, full excepted).

import (
	"fmt"
	"strings"
	"sync"

	s "github.com/egoist/mygo/style"
)

// Input limits for one class string (host policy, not author-facing
// configuration): generous for real UIs, fatal for cache-flooding.
const (
	MaxClassStringLen = 2048
	MaxClassTokens    = 128
	maxCacheEntries   = 512
)

// Config controls an Engine.
type Config struct {
	// Theme holds the tokens utilities resolve against. The zero Theme uses
	// DefaultTheme.
	Theme Theme
	// IgnoreUnknown silently skips class names that are not recognized.
	// Classes with a recognized prefix but an invalid value (for example an
	// unknown color) still report an error.
	IgnoreUnknown bool
	// ColorResolver resolves dynamic semantic color tokens (host theme
	// tokens such as "panel" or "fill-hover") before the static palette.
	// ok=false falls through to the palette. Results that used the
	// resolver are never cached.
	ColorResolver func(name string) (s.Color, bool)
}

// Engine resolves Tailwind-style class strings into native MyGo style attrs.
// An Engine is safe for concurrent use; parsed class strings are cached
// (bounded, FIFO eviction).
type Engine struct {
	theme         Theme
	ignoreUnknown bool
	resolver      func(name string) (s.Color, bool)

	mu       sync.RWMutex
	patterns []patternRule
	recipes  map[string][]string
	cache    map[string]parseResult
	cacheOrd []string
	// dynUsed is set during a parse that resolved a dynamic color;
	// guarded by mu (parses hold the read lock, see result).
	dynUsed bool
}

type parseResult struct {
	attrs  []s.Attr
	bundle s.Attr
	err    error
}

// New creates an Engine. A zero Config uses the default theme.
func New(cfg Config) *Engine {
	th := cfg.Theme
	if th.isZero() {
		th = DefaultTheme()
	} else {
		th = th.complete()
	}
	return &Engine{
		theme:         th,
		ignoreUnknown: cfg.IgnoreUnknown,
		resolver:      cfg.ColorResolver,
		recipes:       map[string][]string{},
		cache:         map[string]parseResult{},
	}
}

var defaultEngine = New(Config{})

// Parse resolves classes with the default engine and reports invalid
// classes as an error instead of panicking.
func Parse(classes ...string) (s.Attr, error) {
	return defaultEngine.Parse(classes...)
}

// ParseAnimation resolves one animate-* class (or animate-none) and
// returns a style attr carrying live animation values for the element.
// It creates live animation values, so call it while building the view.
func ParseAnimation(classes string) (s.Attr, error) {
	return defaultEngine.ParseAnimation(classes)
}

// Parse resolves classes and reports an error for unknown or invalid
// classes. It never panics on plugin-supplied input.
func (e *Engine) Parse(classes ...string) (s.Attr, error) {
	key := strings.Join(classes, " ")
	if len(key) > MaxClassStringLen {
		return s.Attr{}, fmt.Errorf("class string too long (%d > %d)", len(key), MaxClassStringLen)
	}
	if n := len(strings.Fields(key)); n > MaxClassTokens {
		return s.Attr{}, fmt.Errorf("too many classes (%d > %d)", n, MaxClassTokens)
	}
	r := e.result(key)
	if r.err != nil {
		return s.Attr{}, r.err
	}
	return r.bundle, nil
}

// ParseAnimation is the animation counterpart of Parse; see the
// package-level ParseAnimation.
func (e *Engine) ParseAnimation(classes string) (s.Attr, error) {
	if len(classes) > MaxClassStringLen {
		return s.Attr{}, fmt.Errorf("class string too long (%d > %d)", len(classes), MaxClassStringLen)
	}
	return e.animationAttr(classes)
}

func (e *Engine) result(key string) parseResult {
	e.mu.Lock()
	defer e.mu.Unlock()
	if r, ok := e.cache[key]; ok {
		return r
	}
	e.dynUsed = false
	r := e.parse(key)
	if e.dynUsed {
		// Dynamic semantic colors: the host theme may change under
		// us; caching would freeze the old skin.
		return r
	}
	if len(e.cacheOrd) >= maxCacheEntries {
		evict := e.cacheOrd[:len(e.cacheOrd)/4+1]
		for _, k := range evict {
			delete(e.cache, k)
		}
		e.cacheOrd = append([]string(nil), e.cacheOrd[len(evict):]...)
	}
	e.cache[key] = r
	e.cacheOrd = append(e.cacheOrd, key)
	return r
}

// clearCache requires e.mu held (Register/RegisterClasses call it).
func (e *Engine) clearCache() {
	e.cache = map[string]parseResult{}
	e.cacheOrd = nil
}
