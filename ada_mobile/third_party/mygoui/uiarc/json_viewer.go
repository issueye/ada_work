package uiarc

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/Cyenoch/mygoui/headless"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type jsonNodeKind uint8

const (
	jsonObject jsonNodeKind = iota
	jsonArray
	jsonString
	jsonNumber
	jsonBool
	jsonNull
)

const maxJSONDepth = 64

type jsonNode struct {
	Path         string
	Key          string
	Index        int // >= 0 for array elements, -1 otherwise
	Level        int
	Kind         jsonNodeKind
	Value        any
	DisplayValue string
	ChildCount   int
	Children     []*jsonNode
}

type jsonRow struct {
	Node *jsonNode
	Open bool
}

type jsonSearchResult struct {
	needle    string
	ancestors map[string]bool
	matches   []*jsonNode
}

type jsonVisibleState struct {
	rows           []jsonRow
	openByPath     map[string]bool
	rowIndexByPath map[string]int
}

// JSONViewerOptions configures JSONViewer.
type JSONViewerOptions struct {
	RootName           string
	DefaultExpandDepth int
	Collapsed          bool
	HideToolbar        bool
	HideSearch         bool
	HidePathBar        bool
	MaxHeight          float32
	Label              string
	Query              *ui.Signal[string]
	OnCopy             func(kind, path, text string)
	Style              []s.Attr
}

func decodeJSONDocument(raw []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var value any
	if err := dec.Decode(&value); err != nil {
		return nil, err
	}
	if len(bytes.Trim(raw[dec.InputOffset():], " \t\r\n")) != 0 {
		return nil, fmt.Errorf("unexpected data after JSON value at byte %d", dec.InputOffset())
	}
	return value, nil
}

func normalizeJSONInput(data any) (any, error) {
	switch v := data.(type) {
	case string:
		return decodeJSONDocument([]byte(v))
	case []byte:
		return decodeJSONDocument(v)
	case json.RawMessage:
		return decodeJSONDocument(v)
	default:
		return snapshotJSON(data, make(map[jsonContainer]bool))
	}
}

type jsonContainer struct {
	pointer uintptr
	length  int
}

// Copy native containers before building the view. The active path detects
// cycles while allowing two siblings to refer to the same object.
func snapshotJSON(value any, active map[jsonContainer]bool) (any, error) {
	switch v := value.(type) {
	case nil, string, bool, int, int64:
		return v, nil
	case map[string]any, []any:
		rv := reflect.ValueOf(v)
		if rv.IsNil() {
			return nil, nil
		}
		// Leave the hidden part of deep documents to the standard codec.
		if len(active) >= maxJSONDepth {
			break
		}
		id := jsonContainer{rv.Pointer(), rv.Len()}
		if active[id] {
			return circularJSON{}, nil
		}
		active[id] = true
		defer delete(active, id)
		if object, ok := v.(map[string]any); ok {
			out := make(map[string]any, len(object))
			for k, item := range object {
				child, err := snapshotJSON(item, active)
				if err != nil {
					return nil, err
				}
				out[k] = child
			}
			return out, nil
		}
		items := v.([]any)
		out := make([]any, len(items))
		for i, item := range items {
			child, err := snapshotJSON(item, active)
			if err != nil {
				return nil, err
			}
			out[i] = child
		}
		return out, nil
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	return decodeJSONDocument(raw)
}

type circularJSON struct{}

func (circularJSON) MarshalJSON() ([]byte, error) { return []byte("null"), nil }

func isJSONIdent(key string) bool {
	if key == "" {
		return false
	}
	for i := 0; i < len(key); i++ {
		c := key[i]
		isLetter := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_' || c == '$'
		isDigit := c >= '0' && c <= '9'
		if i == 0 && !isLetter {
			return false
		}
		if !isLetter && !isDigit {
			return false
		}
	}
	return true
}

func childJSONPath(parent, key string, index int) string {
	if index >= 0 {
		return parent + "[" + strconv.Itoa(index) + "]"
	}
	if isJSONIdent(key) {
		return parent + "." + key
	}
	b, _ := json.Marshal(key)
	return parent + "[" + string(b) + "]"
}

func buildJSONTree(val any, path, key string, index, level int) *jsonNode {
	node := &jsonNode{
		Path:  path,
		Key:   key,
		Index: index,
		Level: level,
		Value: val,
	}
	switch v := val.(type) {
	case nil:
		node.Kind = jsonNull
		node.DisplayValue = "null"
	case bool:
		node.Kind = jsonBool
		node.DisplayValue = strconv.FormatBool(v)
	case string:
		node.Kind = jsonString
		node.DisplayValue = `"` + v + `"`
	case json.Number:
		node.Kind = jsonNumber
		node.DisplayValue = v.String()
	case int:
		node.Kind = jsonNumber
		node.DisplayValue = strconv.Itoa(v)
	case int64:
		node.Kind = jsonNumber
		node.DisplayValue = strconv.FormatInt(v, 10)
	case []any:
		if level >= maxJSONDepth {
			node.Kind = jsonNull
			node.Value = nil
			node.DisplayValue = "[Max depth]"
			return node
		}
		node.Kind = jsonArray
		node.ChildCount = len(v)
		node.DisplayValue = formatJSONSummary(jsonArray, len(v))
		node.Children = make([]*jsonNode, len(v))
		for i, item := range v {
			node.Children[i] = buildJSONTree(item, childJSONPath(path, "", i), "", i, level+1)
		}
	case map[string]any:
		if level >= maxJSONDepth {
			node.Kind = jsonNull
			node.Value = nil
			node.DisplayValue = "[Max depth]"
			return node
		}
		node.Kind = jsonObject
		node.ChildCount = len(v)
		node.DisplayValue = formatJSONSummary(jsonObject, len(v))
		keys := slices.Sorted(maps.Keys(v))
		node.Children = make([]*jsonNode, len(keys))
		for i, k := range keys {
			node.Children[i] = buildJSONTree(v[k], childJSONPath(path, k, -1), k, -1, level+1)
		}
	case circularJSON:
		node.Kind = jsonNull
		node.DisplayValue = "[Circular]"
	}
	return node
}

func formatJSONSummary(kind jsonNodeKind, count int) string {
	if kind == jsonArray {
		if count == 1 {
			return "[1 item]"
		}
		return "[" + strconv.Itoa(count) + " items]"
	}
	if count == 1 {
		return "{1 key}"
	}
	return "{" + strconv.Itoa(count) + " keys}"
}

func collectBranchesToDepth(node *jsonNode, depth int, out map[string]bool) {
	if node == nil || (node.Kind != jsonObject && node.Kind != jsonArray) {
		return
	}
	if node.Level < depth {
		out[node.Path] = true
		for _, ch := range node.Children {
			collectBranchesToDepth(ch, depth, out)
		}
	}
}

func collectAllBranches(node *jsonNode, out map[string]bool) {
	if node == nil || (node.Kind != jsonObject && node.Kind != jsonArray) {
		return
	}
	out[node.Path] = true
	for _, ch := range node.Children {
		collectAllBranches(ch, out)
	}
}

func searchJSONTree(node *jsonNode, needle string, ancestors map[string]bool, matches *[]*jsonNode) bool {
	if node == nil {
		return false
	}
	hit := false
	if node.Key != "" && strings.Contains(strings.ToLower(node.Key), needle) {
		hit = true
	}
	if node.Kind != jsonObject && node.Kind != jsonArray && strings.Contains(strings.ToLower(node.DisplayValue), needle) {
		hit = true
	}
	if hit {
		*matches = append(*matches, node)
	}
	childHit := false
	for _, ch := range node.Children {
		if searchJSONTree(ch, needle, ancestors, matches) {
			childHit = true
		}
	}
	if childHit {
		ancestors[node.Path] = true
	}
	return hit || childHit
}

func isJSONAncestor(ancestor, path string) bool {
	if ancestor == path {
		return true
	}
	return strings.HasPrefix(path, ancestor+".") || strings.HasPrefix(path, ancestor+"[")
}

func jsonCopyPayload(node *jsonNode) string {
	if node == nil {
		return ""
	}
	if node.Kind == jsonString {
		if str, ok := node.Value.(string); ok {
			return str
		}
	}
	if node.Kind == jsonObject || node.Kind == jsonArray {
		raw, err := json.MarshalIndent(node.Value, "", "  ")
		if err == nil {
			return string(raw)
		}
	}
	return node.DisplayValue
}

func jsonValueColor(kind jsonNodeKind, t Tokens) s.Color {
	switch kind {
	case jsonString:
		return t.Foreground.MixOklab(t.Tones.Green, .86)
	case jsonNumber:
		return t.Foreground.MixOklab(t.Tones.Sky, .88)
	case jsonBool:
		mix := float32(.76)
		if t.Dark {
			mix = .90
		}
		return t.Foreground.MixOklab(t.Tones.Amber, mix)
	default:
		return t.TextMuted
	}
}

func jsonNodeTypeName(kind jsonNodeKind) string {
	switch kind {
	case jsonObject:
		return "object"
	case jsonArray:
		return "array"
	case jsonString:
		return "string"
	case jsonNumber:
		return "number"
	case jsonBool:
		return "boolean"
	default:
		return "null"
	}
}

// JSONViewer renders a collapsible, searchable virtualized JSON tree with semantic
// light/dark colors, match highlighting and navigation, expand/collapse controls, and value/path copying.
func JSONViewer(data any, options JSONViewerOptions) ui.Element {
	window := ui.Current()
	tokens := CurrentTokens()

	parsed, parseErr := normalizeJSONInput(data)
	if parseErr != nil {
		return Alert("Invalid JSON", NoticeOptions{
			Tone:        ErrorTone,
			Description: parseErr.Error(),
		})
	}

	rootName := options.RootName
	if rootName == "" {
		rootName = "root"
	}
	expandDepth := options.DefaultExpandDepth
	if options.Collapsed {
		expandDepth = 0
	} else if expandDepth == 0 {
		expandDepth = 1
	}
	maxH := options.MaxHeight
	if maxH <= 0 {
		maxH = 340
	}

	treeRoot := buildJSONTree(parsed, rootName, rootName, -1, 0)

	initialExpanded := map[string]bool{}
	collectBranchesToDepth(treeRoot, expandDepth, initialExpanded)
	expanded := ui.NewSignalFunc(initialExpanded, maps.Equal)
	closedWhileSearching := ui.NewSignalFunc(map[string]bool{}, maps.Equal)

	query := options.Query
	if query == nil {
		query = ui.NewSignal("")
	}
	selected := ui.NewSignal(treeRoot)
	activeMatchIdx := ui.NewSignal(0)

	ui.Watch(query.Get, func(_, _ string) {
		closedWhileSearching.Set(map[string]bool{})
		activeMatchIdx.Set(0)
	})

	searchTerms := ui.NewMemoFunc(func() []string {
		q := strings.TrimSpace(query.Get())
		if q == "" {
			return nil
		}
		return []string{q}
	}, slices.Equal)
	hl := newMatchHighlight(searchTerms.Get, tokens)

	searchMemo := ui.NewMemoFunc(func() jsonSearchResult {
		needle := strings.ToLower(strings.TrimSpace(query.Get()))
		if needle == "" {
			return jsonSearchResult{}
		}
		ancestors := map[string]bool{}
		var matches []*jsonNode
		searchJSONTree(treeRoot, needle, ancestors, &matches)
		return jsonSearchResult{
			needle:    needle,
			ancestors: ancestors,
			matches:   matches,
		}
	}, nil)

	visibleState := ui.NewMemoFunc(func() jsonVisibleState {
		exp := expanded.Get()
		sr := searchMemo.Get()
		closed := closedWhileSearching.Get()

		var rows []jsonRow
		openByPath := map[string]bool{}
		rowIndexByPath := map[string]int{}
		var walk func(n *jsonNode)
		walk = func(n *jsonNode) {
			isBranch := n.Kind == jsonObject || n.Kind == jsonArray
			isOpen := isBranch && (exp[n.Path] || (sr.ancestors != nil && sr.ancestors[n.Path] && !closed[n.Path]))
			rowIndexByPath[n.Path] = len(rows)
			rows = append(rows, jsonRow{
				Node: n,
				Open: isOpen,
			})
			if isOpen {
				openByPath[n.Path] = true
				for _, ch := range n.Children {
					walk(ch)
				}
			}
		}
		walk(treeRoot)
		return jsonVisibleState{
			rows:           rows,
			openByPath:     openByPath,
			rowIndexByPath: rowIndexByPath,
		}
	}, nil)

	visibleRows := ui.NewMemoFunc(func() []jsonRow {
		return visibleState.Get().rows
	}, nil)

	var list *ui.ListElement[jsonRow, string]

	jumpToMatch := func(delta int) {
		sr := searchMemo.Peek()
		n := len(sr.matches)
		if n == 0 {
			return
		}
		next := ((activeMatchIdx.Peek()+delta)%n + n) % n
		activeMatchIdx.Set(next)
		node := sr.matches[next]
		selected.Set(node)
		target := node.Path

		if closed := closedWhileSearching.Peek(); len(closed) > 0 {
			nextClosed := maps.Clone(closed)
			changed := false
			for p := range nextClosed {
				if isJSONAncestor(p, target) && p != target {
					delete(nextClosed, p)
					changed = true
				}
			}
			if changed {
				closedWhileSearching.Set(nextClosed)
			}
		}
		if rowIdx, ok := visibleState.Peek().rowIndexByPath[target]; ok && list != nil && list.Valid() {
			list.ScrollTo(rowIdx, s.Center)
		}
	}

	togglePath := func(n *jsonNode) {
		selected.Set(n)
		if n.Kind != jsonObject && n.Kind != jsonArray {
			return
		}
		currentlyOpen := visibleState.Peek().openByPath[n.Path]
		nextExp := maps.Clone(expanded.Peek())
		if currentlyOpen {
			delete(nextExp, n.Path)
		} else {
			nextExp[n.Path] = true
		}
		expanded.Set(nextExp)

		if sr := searchMemo.Peek(); sr.needle != "" && sr.ancestors[n.Path] {
			nextClosed := maps.Clone(closedWhileSearching.Peek())
			if currentlyOpen {
				nextClosed[n.Path] = true
			} else {
				delete(nextClosed, n.Path)
			}
			closedWhileSearching.Set(nextClosed)
		}
	}

	const toolHeight float32 = 32
	const toolRadius float32 = 10

	root := viewerPanel(options.Label, options.Style, tokens)
	return root.Children(func() {
		if !options.HideToolbar {
			ui.Row().BaseStyle(
				s.Direction(s.Horizontal), s.Align(s.Center), s.Width(s.Fill), s.MinHeight(46),
				s.Padding(7, 10), s.Gap(4), s.BorderWidth(0, 0, 1, 0),
			).Style(s.Dynamic(func() s.Attr {
				return s.BorderColor(tokens().BorderSubtle)
			})).Children(func() {
				if !options.HideSearch {
					ed := SearchInput(query, InputOptions{
						Label:       "Search JSON",
						Placeholder: "Search keys or values...",
						Style:       []s.Attr{s.Grow(1), s.MinHeight(toolHeight), s.Height(toolHeight), s.Radius(toolRadius)},
					})
					ed.OnSubmit(func() { jumpToMatch(1) })
					ed.OnTextKey(func(k ui.TextKey) bool {
						if k.Key == ui.KeyEnter && k.Mods == ui.Shift {
							jumpToMatch(-1)
							return true
						}
						return false
					})
				} else {
					ui.Spacer()
				}
				ui.Show(func() bool { return searchMemo.Get().needle != "" }, func() {
					ui.Text(func() string {
						n := len(searchMemo.Get().matches)
						if n == 0 {
							return "0/0"
						}
						idx := activeMatchIdx.Get()
						if idx >= n {
							idx = 0
						}
						return fmt.Sprintf("%d/%d", idx+1, n)
					}).BaseStyle(s.FontSize(TypeScale.XS), s.FontFeatures("tnum"), s.NoWrap(true), s.Padding(0, 4)).
						Style(s.TextColor(func() s.Color { return tokens().TextMuted }))

					hasMatches := func() bool { return len(searchMemo.Get().matches) == 0 }
					headless.Button("Previous match").
						BaseStyle(shellIconButtonFace, s.Size(toolHeight), s.Radius(toolRadius)).
						Style(s.Dynamic(func() s.Attr { return shellIconColors(tokens()) })).
						Disabled(hasMatches).
						OnClick(func() { jumpToMatch(-1) }).
						Children(func() { ui.Icon(lucide.ChevronUp()).BaseStyle(s.Size(15)).AccessHidden(true) })
					headless.Button("Next match").
						BaseStyle(shellIconButtonFace, s.Size(toolHeight), s.Radius(toolRadius)).
						Style(s.Dynamic(func() s.Attr { return shellIconColors(tokens()) })).
						Disabled(hasMatches).
						OnClick(func() { jumpToMatch(1) }).
						Children(func() { ui.Icon(lucide.ChevronDown()).BaseStyle(s.Size(15)).AccessHidden(true) })
				})

				headless.Button("Expand all").
					BaseStyle(shellIconButtonFace, s.Size(toolHeight), s.Radius(toolRadius)).
					Style(s.Dynamic(func() s.Attr { return shellIconColors(tokens()) })).
					OnClick(func() {
						all := map[string]bool{}
						collectAllBranches(treeRoot, all)
						expanded.Set(all)
						closedWhileSearching.Set(map[string]bool{})
					}).
					Children(func() { ui.Icon(lucide.ChevronsUpDown()).BaseStyle(s.Size(15)).AccessHidden(true) })

				headless.Button("Collapse all").
					BaseStyle(shellIconButtonFace, s.Size(toolHeight), s.Radius(toolRadius)).
					Style(s.Dynamic(func() s.Attr { return shellIconColors(tokens()) })).
					OnClick(func() {
						expanded.Set(map[string]bool{})
						if sr := searchMemo.Peek(); len(sr.ancestors) > 0 {
							closed := make(map[string]bool, len(sr.ancestors))
							for p := range sr.ancestors {
								closed[p] = true
							}
							closedWhileSearching.Set(closed)
						}
					}).
					Children(func() { ui.Icon(lucide.ChevronsDownUp()).BaseStyle(s.Size(15)).AccessHidden(true) })

				iconCopyButton("Copy JSON", toolHeight, toolRadius, func() string { return jsonCopyPayload(treeRoot) }, func(text string) {
					if options.OnCopy != nil {
						options.OnCopy("value", rootName, text)
					}
				})
			})
		}

		list = VirtualList(visibleRows, func(r jsonRow) string { return r.Node.Path }, func(initial jsonRow, row ui.ListRow) {
			n := initial.Node
			isBranch := n.Kind == jsonObject || n.Kind == jsonArray
			isOpen := func() bool { return visibleState.Get().openByPath[n.Path] }

			row.Element().Group().
				OnClick(func() { togglePath(n) }).
				Children(func() {
					if n.Level > 0 {
						ui.Box().BaseStyle(s.Width(float32(n.Level)*16), s.NoShrink(true))
					}
					if isBranch {
						rotatingIcon(lucide.ChevronRight, 13, isOpen, 90, tokens)
					} else {
						ui.Box().BaseStyle(s.Width(13), s.NoShrink(true))
					}

					if n.Index >= 0 {
						ui.Text("["+strconv.Itoa(n.Index)+"]").BaseStyle(
							s.Font(monoFontFamily), s.FontSize(codeBlockFontSize), s.FontFeatures("tnum"), s.NoShrink(true),
						).Style(s.TextColor(func() s.Color { return tokens().TextMuted }))
					} else if n.Key != "" {
						ui.Text(n.Key).BaseStyle(
							s.Font(monoFontFamily), s.FontSize(codeBlockFontSize), s.FontWeight(TypeScale.LabelWeight),
							s.SingleLine(true), s.MaxWidth(220),
						).HighlightText(hl).Style(s.TextColor(func() s.Color { return tokens().Foreground }))
					}

					ui.Text(":").BaseStyle(s.Font(monoFontFamily), s.FontSize(codeBlockFontSize), s.MarginLeft(-4), s.NoShrink(true)).
						Style(s.TextColor(func() s.Color { return tokens().TextMuted }))

					if isBranch {
						ui.Text(n.DisplayValue).BaseStyle(
							s.FontSize(TypeScale.XS), s.FontFeatures("tnum"), s.NoWrap(true),
						).Style(s.TextColor(func() s.Color { return tokens().TextMuted }))
					} else {
						ui.Text(n.DisplayValue).BaseStyle(
							s.Font(monoFontFamily), s.FontSize(codeBlockFontSize), s.SingleLine(true), s.MinWidth(0),
						).HighlightText(hl).Style(s.TextColor(func() s.Color { return jsonValueColor(n.Kind, tokens()) }))
					}

					ui.Spacer()

					headless.Button("Copy value of "+n.Path).KeepFocus().
						BaseStyle(shellIconButtonFace, s.Size(24), s.Radius(7)).
						Style(s.Dynamic(func() s.Attr {
							t := tokens()
							return s.Of(
								shellIconColors(t),
								s.Opacity(0),
								s.GroupHover(s.Opacity(1)),
								s.Focused(s.Opacity(1)),
							)
						})).
						OnClick(func() {
							payload := jsonCopyPayload(n)
							window.WriteClipboardThen(payload, func(err error) {
								if err == nil && options.OnCopy != nil {
									options.OnCopy("value", n.Path, payload)
								}
							})
						}).
						Children(func() { ui.Icon(lucide.Copy()).BaseStyle(s.Size(12)).AccessHidden(true) })
				})
		}, ListOptions{
			Label:      "JSON tree",
			RowHeight:  30,
			Borderless: true,
			Style:      []s.Attr{s.Width(s.Fill), s.Height(maxH), s.Radius(0), s.Padding(6)},
		})
		list.OnActivate(func(r jsonRow) { togglePath(r.Node) })

		if !options.HidePathBar {
			ui.Row().BaseStyle(
				s.Direction(s.Horizontal), s.Align(s.Center), s.Width(s.Fill),
				s.Padding(6, 8, 6, 14), s.Gap(8), s.BorderWidth(1, 0, 0, 0),
			).Style(s.Dynamic(func() s.Attr {
				return s.BorderColor(tokens().BorderSubtle)
			})).Children(func() {
				ui.Text(func() string { return selected.Get().Path }).BaseStyle(
					s.Font(monoFontFamily), s.FontSize(TypeScale.XS), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
				).Style(s.TextColor(func() s.Color { return tokens().TextSecondary }))
				BadgeWith(func() string { return jsonNodeTypeName(selected.Get().Kind) }, BadgeOptions{Size: Small})
				iconCopyButton("Copy path", 26, 8, func() string { return selected.Peek().Path }, func(path string) {
					if options.OnCopy != nil {
						options.OnCopy("path", path, path)
					}
				})
			})
		}
	})
}
