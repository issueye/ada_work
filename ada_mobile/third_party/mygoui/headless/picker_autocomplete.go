package headless

import (
	"github.com/egoist/mygo/ui"
)

// AutocompleteMode controls how [Autocomplete] filters suggestions and updates
// the input text while navigating with arrow keys.
type AutocompleteMode uint8

const (
	// AutocompleteList filters items by input value without changing input text
	// during keyboard highlighting (default, Base UI mode="list").
	AutocompleteList AutocompleteMode = iota
	// AutocompleteBoth filters items by input value and previews the highlighted
	// item inline with the completed suffix selected (Base UI mode="both").
	AutocompleteBoth
	// AutocompleteInline leaves items unfiltered and previews the highlighted
	// item inline with the completed suffix selected (Base UI mode="inline").
	AutocompleteInline
	// AutocompleteNone leaves items unfiltered and does not preview inline
	// (Base UI mode="none").
	AutocompleteNone
)

// AutocompleteOptions configures an [Autocomplete].
type AutocompleteOptions[T comparable] struct {
	Mode                  AutocompleteMode
	AutoHighlight         bool
	LoopFocus             bool
	OpenOnInputClick      bool // defaults to false, matching Base UI
	DisableHoverHighlight bool
	KeepHighlight         bool
	Disabled              bool
	ReadOnly              bool
	Limit                 int
	Filter                FilterFunc[T]
	// ExternalFilter skips built-in fuzzy filtering so async or caller-managed
	// results are rendered as supplied.
	ExternalFilter bool
	Fuzzy          FuzzyOptions
}

// AutocompleteParts holds the composable elements of a headless [Autocomplete].
// See [SuggestParts] for the shared input and list methods.
type AutocompleteParts[T comparable] struct {
	*ps[T]
}

// Autocomplete builds an unstyled free-form text input with suggestions backed
// by external value and open signals. Unlike [Combobox], the input value may
// hold arbitrary text that does not match any suggestion.
func Autocomplete[T comparable](
	value *ui.Signal[string],
	open *ui.Signal[bool],
	opts ...AutocompleteOptions[T],
) *AutocompleteParts[T] {
	var cfg AutocompleteOptions[T]
	if len(opts) > 0 {
		cfg = opts[0]
	}

	var acKind ui.AutoComplete
	var inlinePreview, disableFiltering bool
	switch cfg.Mode {
	case AutocompleteBoth:
		acKind = ui.AutoCompleteBoth
		inlinePreview = true
	case AutocompleteInline:
		acKind = ui.AutoCompleteInline
		inlinePreview = true
		disableFiltering = true
	case AutocompleteNone:
		acKind = ui.AutoCompleteNone
		disableFiltering = true
	default:
		acKind = ui.AutoCompleteList
	}

	ac := &AutocompleteParts[T]{}
	sc := suggestConfig[T]{
		autoHighlight:         cfg.AutoHighlight,
		loopFocus:             cfg.LoopFocus,
		openOnClick:           cfg.OpenOnInputClick,
		disableHoverHighlight: cfg.DisableHoverHighlight,
		keepHighlight:         cfg.KeepHighlight,
		disabled:              cfg.Disabled,
		readOnly:              cfg.ReadOnly,
		limit:                 cfg.Limit,
		filter:                cfg.Filter,
		externalFilter:        cfg.ExternalFilter,
		fuzzyOpts:             cfg.Fuzzy,
		autoComplete:          acKind,
		inlinePreview:         inlinePreview,
		disableFiltering:      disableFiltering,
		onChoose: func(_ T, label string) {
			ac.commitText(label)
			ac.closeInternal()
		},
	}
	ac.ps = newPickerSuggest(value, open, sc)
	return ac
}

// Clear returns an unstyled button that clears the input value and closes the popup.
func (ac *AutocompleteParts[T]) Clear(label string) ui.Element {
	return ac.clearButton(label, func() { ac.commitText("") })
}
