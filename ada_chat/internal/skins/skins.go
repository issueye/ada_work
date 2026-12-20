// Package skins reads Bowel-style declarative skin packs for A哒.
//
// A pack is data only: JSON describing a palette and a small "look" (face,
// display face, corner roundness). No scripts, images or fonts are executed or
// loaded from a pack. Bowel's built-in packs are vendored under packs/ (MIT;
// see BOWEL-LICENSE.txt) so the same familiar names and palettes can drive
// A哒's own Onevra-compatible theme tokens. Decorative layers from Bowel's
// full painter are not interpreted here; unknown fields are ignored safely.
package skins

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// DefaultID is A哒's native Onevra look. It is not a Bowel pack: it keeps the
// existing warm-white/warm-charcoal surfaces and the user's accent presets.
const DefaultID = "onevra"

// Pack is the validated, engine-neutral subset of a skin.json A哒 applies.
type Pack struct {
	Format  int               `json:"format"`
	ID      string            `json:"id"`
	Version string            `json:"version"`
	Author  string            `json:"author"`
	License string            `json:"license"`
	Names   map[string]string `json:"names"`
	Notes   map[string]string `json:"notes"`
	Tags    []string          `json:"tags"`
	Accent  string            `json:"accent"`
	Look    Look              `json:"look"`
	Light   *Palette          `json:"light"`
	Dark    *Palette          `json:"dark"`
}

// Look is the pack's shared light/dark manner. Display and Caps are kept for
// diagnostics/UI explanation; A哒 currently applies Font and Round globally.
type Look struct {
	Font    string  `json:"font"`
	Display string  `json:"display"`
	Round   float32 `json:"round"`
	Caps    bool    `json:"caps"`
	Console bool    `json:"console"`
}

// Palette carries the Bowel palette roles A哒 maps onto structural, text,
// border and semantic tokens. Route/glow belong to Bowel's map and are ignored.
type Palette struct {
	Paper  string `json:"paper"`
	Paper2 string `json:"paper2"`
	Card   string `json:"card"`
	Sheet  string `json:"sheet"`
	Ink    string `json:"ink"`
	Ink2   string `json:"ink2"`
	Mute   string `json:"mute"`
	Faint  string `json:"faint"`
	Hair   string `json:"hair"`
	Hair2  string `json:"hair2"`
	Hover  string `json:"hover"`
	Signal string `json:"signal"`
	Good   string `json:"good"`
	Warn   string `json:"warn"`
}

// RGBA is an sRGB color with straight alpha, independent of the UI toolkit.
type RGBA struct{ R, G, B, A uint8 }

var idPattern = regexp.MustCompile(`^[a-z0-9-]{2,32}$`)

// ParsedColor parses "#rrggbb", "#rrggbbaa" or Bowel's "#rrggbb@0.4".
func ParsedColor(s string) (RGBA, error) {
	s = strings.TrimSpace(s)
	alpha := float64(1)
	if base, a, ok := strings.Cut(s, "@"); ok {
		v, err := strconv.ParseFloat(a, 64)
		if err != nil || v < 0 || v > 1 || strings.ContainsAny(a, "eE+") {
			return RGBA{}, fmt.Errorf("alpha %q must be between 0 and 1", a)
		}
		s, alpha = base, v
	}
	if len(s) != 7 && len(s) != 9 || !strings.HasPrefix(s, "#") {
		return RGBA{}, fmt.Errorf("%q is not #rrggbb or #rrggbbaa", s)
	}
	hexPart := s[1:]
	for _, r := range hexPart {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F') {
			return RGBA{}, fmt.Errorf("%q is not a hex color", s)
		}
	}
	num := func(i int) uint8 {
		v, _ := strconv.ParseUint(hexPart[i:i+2], 16, 8)
		return uint8(v)
	}
	out := RGBA{num(0), num(2), num(4), 255}
	if len(hexPart) == 8 {
		out.A = num(6)
	}
	out.A = uint8(float64(out.A)*alpha + 0.5)
	return out, nil
}

// Luminance/Contrast implement WCAG 2.x relative luminance for straight sRGB.
func Luminance(c RGBA) float64 {
	lin := func(v uint8) float64 {
		x := float64(v) / 255
		if x <= 0.04045 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(c.R) + 0.7152*lin(c.G) + 0.0722*lin(c.B)
}

func Contrast(a, b RGBA) float64 {
	la, lb := Luminance(a), Luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// Name returns the Chinese display name, falling back to English then ID.
func (p *Pack) Name() string {
	for _, lang := range []string{"zh", "en"} {
		if v := strings.TrimSpace(p.Names[lang]); v != "" {
			return v
		}
	}
	return p.ID
}

// Note is the short Chinese explanation, falling back to English.
func (p *Pack) Note() string {
	for _, lang := range []string{"zh", "en"} {
		if v := strings.TrimSpace(p.Notes[lang]); v != "" {
			return v
		}
	}
	return ""
}

// FixedMode is "dark" or "light" for a one-palette pack, "" when it follows
// the app's appearance choice like Bowel's own skins.
func (p *Pack) FixedMode() string {
	switch {
	case p == nil:
		return ""
	case p.Light == nil && p.Dark != nil:
		return "dark"
	case p.Dark == nil && p.Light != nil:
		return "light"
	default:
		return ""
	}
}

// Validate checks the applied subset. It intentionally mirrors Bowel's pack
// safety posture (bounded JSON, fixed ID syntax, valid colors and contrast)
// without accepting code or filesystem references.
func (p *Pack) Validate() error {
	if p == nil {
		return errors.New("empty skin pack")
	}
	if p.Format != 1 {
		return fmt.Errorf("unsupported skin format %d (want 1)", p.Format)
	}
	if !idPattern.MatchString(p.ID) {
		return fmt.Errorf("invalid skin id %q", p.ID)
	}
	if strings.TrimSpace(p.Names["zh"]) == "" || strings.TrimSpace(p.Names["en"]) == "" {
		return errors.New("names.zh and names.en are required")
	}
	if _, err := ParsedColor(p.Accent); err != nil || len(p.Accent) != 7 {
		return fmt.Errorf("accent: %v", err)
	}
	if p.Look.Round < 0 || p.Look.Round > 2 {
		return fmt.Errorf("look.round %.2f outside 0..2", p.Look.Round)
	}
	if p.Look.Font == "" {
		return errors.New("look.font is required")
	}
	if p.Light == nil && p.Dark == nil {
		return errors.New("a skin needs a light or dark palette")
	}
	for name, pal := range map[string]*Palette{"light": p.Light, "dark": p.Dark} {
		if pal == nil {
			continue
		}
		if err := pal.validate(); err != nil {
			return fmt.Errorf("%s: %v", name, err)
		}
		paper, _ := ParsedColor(pal.Paper)
		ink, _ := ParsedColor(pal.Ink)
		ink2, _ := ParsedColor(pal.Ink2)
		mute, _ := ParsedColor(pal.Mute)
		if Contrast(ink, paper) < 7 {
			return fmt.Errorf("%s: ink on paper below 7:1", name)
		}
		if Contrast(ink2, paper) < 4.5 {
			return fmt.Errorf("%s: ink2 on paper below 4.5:1", name)
		}
		if Contrast(mute, paper) < 3 {
			return fmt.Errorf("%s: mute on paper below 3:1", name)
		}
	}
	return nil
}

func (p *Palette) validate() error {
	fields := []struct{ name, value string }{
		{"paper", p.Paper}, {"paper2", p.Paper2}, {"card", p.Card}, {"sheet", p.Sheet},
		{"ink", p.Ink}, {"ink2", p.Ink2}, {"mute", p.Mute}, {"faint", p.Faint},
		{"hair", p.Hair}, {"hair2", p.Hair2}, {"hover", p.Hover},
		{"signal", p.Signal}, {"good", p.Good}, {"warn", p.Warn},
	}
	for _, f := range fields {
		if strings.TrimSpace(f.value) == "" {
			return fmt.Errorf("%s is required", f.name)
		}
		if _, err := ParsedColor(f.value); err != nil {
			return fmt.Errorf("%s: %v", f.name, err)
		}
	}
	return nil
}

//go:embed packs/*/skin.json
var builtinFS embed.FS

// BowelBuiltinOrder lists the vendored packs in a curated order: traditional
// paper-like skins first, then warm/cool palettes, retro, system and seasonal.
var BowelBuiltinOrder = []string{
	"paper", "warm-clay", "celadon", "shanshui", "dunhuang", "broadsheet",
	"sakura", "riso", "blueprint", "phosphor", "neon", "aurora", "dusk",
	"obsidian", "machine", "mrrobot", "samaritan", "synth", "livery",
	"calculator", "dotmatrix", "gundam", "christmas",
}

var builtins = mustBuiltins()

func mustBuiltins() []Pack {
	packs, errs := loadBuiltinFS()
	if len(errs) > 0 {
		panic(fmt.Sprintf("embedded skin packs invalid: %v", errs))
	}
	return packs
}

func loadBuiltinFS() ([]Pack, []error) {
	var out []Pack
	var problems []error
	for _, id := range BowelBuiltinOrder {
		data, err := fs.ReadFile(builtinFS, "packs/"+id+"/skin.json")
		if err != nil {
			problems = append(problems, fmt.Errorf("%s: %w", id, err))
			continue
		}
		pack, err := parse(data, id)
		if err != nil {
			problems = append(problems, fmt.Errorf("%s: %w", id, err))
			continue
		}
		out = append(out, *pack)
	}
	return out, problems
}

func parse(data []byte, folder string) (*Pack, error) {
	if len(data) == 0 || len(data) > 256*1024 {
		return nil, errors.New("skin.json must be between 1 byte and 256 KiB")
	}
	var p Pack
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, fmt.Errorf("skin.json: %w", err)
	}
	if folder != "" && p.ID != folder {
		return nil, fmt.Errorf("id %q must match folder %q", p.ID, folder)
	}
	if err := p.Validate(); err != nil {
		return nil, err
	}
	return &p, nil
}

// Builtins returns a copy of the vendored, validated Bowel packs. A哒's own
// Onevra default is represented separately by DefaultID and is not in this list.
func Builtins() []Pack { return append([]Pack(nil), builtins...) }

// Lookup finds a vendored pack by ID.
func Lookup(id string) (*Pack, bool) {
	for i := range builtins {
		if builtins[i].ID == id {
			p := builtins[i]
			return &p, true
		}
	}
	return nil, false
}

// LoadDir loads one installed pack folder. Only skin.json is read; the folder
// name must match the pack id. This is for classic Bowel packs dropped into
// <config>/skins/<id>/; unsupported painter layers are safely ignored.
func LoadDir(dir string) (*Pack, error) {
	path := filepath.Join(dir, "skin.json")
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if st.Size() > 256*1024 {
		return nil, errors.New("skin.json exceeds 256 KiB")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return parse(data, filepath.Base(filepath.Clean(dir)))
}

// LoadInstalled reads immediate child folders of root. Missing root yields no
// packs and no errors; invalid packs are returned as findings so the host can
// keep running with built-ins only.
func LoadInstalled(root string) ([]Pack, []error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, []error{err}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	var out []Pack
	var problems []error
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		p, err := LoadDir(filepath.Join(root, e.Name()))
		if err != nil {
			problems = append(problems, fmt.Errorf("%s: %w", e.Name(), err))
			continue
		}
		out = append(out, *p)
	}
	return out, problems
}
