package headless

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
)

// TextMatch uses half-open rune offsets, as MyGo's native text editors do.
type TextMatch struct{ Start, End int }

// FindReplaceParts binds literal, case-sensitive search to a document. The
// caller supplies the edit operation so the editor keeps its own undo history.
type FindReplaceParts struct {
	FindBarParts
	matches *ui.Memo[[]TextMatch]
	text    func() string
}

// FindReplace follows document changes and resets the active match on a new query.
func FindReplace(open *ui.Signal[bool], query *ui.Signal[string], text func() string, opts ...FindBarOptions) FindReplaceParts {
	current := ui.NewSignal(0)
	ui.Watch(query.Get, func(_, _ string) { current.Set(0) })
	matches := ui.NewMemoFunc(func() []TextMatch {
		term := query.Get()
		if term == "" {
			return nil
		}
		n := utf8.RuneCountInString(term)
		var out []TextMatch
		source := text()
		offset := 0
		for {
			before, after, ok := strings.Cut(source, term)
			if !ok {
				return out
			}
			start := offset + utf8.RuneCountInString(before)
			offset = start + n
			out = append(out, TextMatch{start, offset})
			source = after
		}
	}, slices.Equal[[]TextMatch])
	bar := FindBar(open, query, func() int { return len(matches.Get()) }, current, opts...)
	return FindReplaceParts{FindBarParts: bar, matches: matches, text: text}
}

// Match returns the current range, or false if the search is empty.
func (p FindReplaceParts) Match() (TextMatch, bool) {
	hits := p.matches.Get()
	if len(hits) == 0 {
		return TextMatch{}, false
	}
	return hits[p.Current()], true
}

// Replace returns the number of matches replaced. Replace-all emits one edit.
func (p FindReplaceParts) Replace(replacement string, all bool, edit func(start, end int, text string)) int {
	hits := p.matches.Peek()
	if len(hits) == 0 {
		return 0
	}
	if all {
		text := ui.Untrack(p.text)
		edit(0, utf8.RuneCountInString(text), strings.ReplaceAll(text, p.query.Peek(), replacement))
		return len(hits)
	}
	hit := hits[clampIndex(p.current.Peek(), len(hits))]
	edit(hit.Start, hit.End, replacement)
	return 1
}
