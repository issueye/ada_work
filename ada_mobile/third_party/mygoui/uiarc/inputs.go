package uiarc

import (
	"github.com/Cyenoch/mygoicons/lucide"
	"github.com/Cyenoch/mygoui/headless"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type InputOptions struct {
	Label, Placeholder, ClearLabel string
	Style                          []s.Attr
}

type PasswordOptions struct {
	InputOptions
	Reveal      Override
	RevealLabel string
}

var (
	inputMotion = ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: defaults.Duration.Fast, Ease: defaults.Ease.Standard}, Colors: true})

	inputBaseFace = s.Of(
		s.Padding(0, 12), s.MinHeight(ControlHeights.Medium), s.MinWidth(80), s.Radius(Radii.Control),
		s.NoShrink(true), s.Overflow(s.Clip), s.Cursor(s.CursorText),
		s.BorderWidth(1), s.FontSize(TypeScale.SM), s.FontWeight(TypeScale.BodyWeight),
		inputMotion,
	)

	textAreaFace = s.Of(inputBaseFace, s.Padding(12), s.MinHeight(110))

	shellBoxFace = s.Of(
		s.Direction(s.Horizontal), s.Align(s.Center),
		s.MinHeight(ControlHeights.Medium), s.MinWidth(80), s.Radius(Radii.Control),
		s.NoShrink(true), s.Overflow(s.Clip), s.Cursor(s.CursorText),
		s.BorderWidth(1), inputMotion,
	)

	shellEditorFace = s.Of(
		s.Grow(1), s.MinWidth(0), s.Padding(0), s.Height(s.Fill), s.MinHeight(28),
		s.Overflow(s.Clip), s.Cursor(s.CursorText),
		s.FontSize(TypeScale.SM), s.FontWeight(TypeScale.BodyWeight),
	)

	shellIconButtonFace = s.Of(
		buttonStyle, s.Padding(0), s.Background(s.Transparent), s.Cursor(s.CursorDefault),
	)
)

func inputBorderedStyle(t Tokens, restBorder s.Color, focusWithin, invalid bool) s.Attr {
	base := s.Of(
		s.Background(t.Surface),
		s.TextColor(t.Foreground),
		s.PlaceholderColor(t.TextMuted),
		s.BorderColor(restBorder),
		s.Hover(s.BorderColor(t.Foreground)),
		s.Focused(s.BorderColor(t.Foreground)),
		s.Invalid(s.BorderColor(t.Danger)),
		s.Disabled(s.Opacity(.5), s.Background(t.SurfaceMuted), s.Cursor(s.CursorDefault)),
	)
	if focusWithin {
		base = s.Of(base, s.FocusWithin(s.BorderColor(t.Foreground)))
	}
	if invalid {
		base = s.Of(base, s.BorderColor(t.Danger), s.Hover(s.BorderColor(t.Danger)), s.Focused(s.BorderColor(t.Danger)), s.FocusWithin(s.BorderColor(t.Danger)))
	}
	return base
}

func shellIconColors(t Tokens) s.Attr {
	return s.Of(
		s.Background(s.Transparent), s.TextColor(t.TextMuted),
		s.Hover(s.Background(t.SurfaceMuted), s.TextColor(t.Foreground)),
		s.Pressed(s.Background(t.SurfaceMuted), s.TextColor(t.Foreground)),
	)
}

func configureShellEditor(editor *ui.TextInputElement, options InputOptions, tokens func() Tokens) *ui.TextInputElement {
	editor.BaseStyle(shellEditorFace).Style(s.Dynamic(func() s.Attr {
		t := tokens()
		return s.Of(s.TextColor(t.Foreground), s.PlaceholderColor(t.TextMuted))
	}))
	if options.Label != "" {
		editor.Label(options.Label)
	}
	if options.Placeholder != "" {
		editor.Placeholder(options.Placeholder)
	}
	return editor
}

func searchLeadingIcon(text *ui.Signal[string], tokens func() Tokens) {
	ui.Icon(lucide.Search()).BaseStyle(s.Size(15), s.NoShrink(true)).
		Style(s.Dynamic(func() s.Attr {
			t := tokens()
			if text.Get() != "" {
				return s.TextColor(t.Foreground)
			}
			return s.Of(s.TextColor(t.TextMuted), s.GroupFocusWithin(s.TextColor(t.Foreground)))
		}))
}

func inputShell(options InputOptions, pad s.Attr, gap float32, build func(shell ui.Element, tokens func() Tokens) *ui.TextInputElement) *ui.TextInputElement {
	tokens := CurrentTokens()
	fieldInvalid := peekFieldInvalid()
	var editor *ui.TextInputElement
	shell := ui.Row().Group().BaseStyle(shellBoxFace, pad, s.Gap(gap)).
		Style(s.Dynamic(func() s.Attr {
			invalid := fieldInvalid != nil && fieldInvalid()
			return inputBorderedStyle(tokens(), tokens().BorderStrong, true, invalid)
		})).
		Style(options.Style...)
	shell.Children(func() {
		editor = build(shell, tokens)
	})
	shell.OnClick(func() {
		if editor != nil {
			editor.Focus()
		}
	})
	return editor
}

func TextInput(value *ui.Signal[string], options InputOptions) *ui.TextInputElement {
	tokens := CurrentTokens()
	editor := headless.Input(value)
	namedControl(editor.BaseStyle(inputBaseFace).Style(s.Dynamic(func() s.Attr {
		return inputBorderedStyle(tokens(), tokens().BorderStrong, false, false)
	})), options.Label, options.Style)
	if options.Placeholder != "" {
		editor.Placeholder(options.Placeholder)
	}
	return editor
}

func TextArea(value *ui.Signal[string], options InputOptions) *ui.TextAreaElement {
	tokens := CurrentTokens()
	editor := ui.TextAreaBase(value).Lines(3, 8)
	namedControl(editor.BaseStyle(textAreaFace).Style(s.Dynamic(func() s.Attr {
		return inputBorderedStyle(tokens(), tokens().BorderStrong, false, false)
	})), options.Label, options.Style)
	return editor.Placeholder(options.Placeholder)
}

func SearchInput(query *ui.Signal[string], options InputOptions) *ui.TextInputElement {
	return inputShell(options, s.Padding(0, 12), 8, func(_ ui.Element, tokens func() Tokens) *ui.TextInputElement {
		searchLeadingIcon(query, tokens)
		search := headless.SearchField(query)
		editor := configureShellEditor(search.Input(), options, tokens)
		clearLabel := options.ClearLabel
		if clearLabel == "" {
			clearLabel = "Clear"
		}
		ui.Show(search.HasQuery, func() {
			search.Clear(clearLabel).
				BaseStyle(shellIconButtonFace, s.Size(24), s.HitSlop(4), s.Radius(Radii.Pill)).
				Style(s.Dynamic(func() s.Attr { return shellIconColors(tokens()) })).
				Children(func() { ui.Icon(lucide.X()).BaseStyle(s.Size(14)) })
		})
		return editor
	})
}

func PasswordInput(value *ui.Signal[string], options PasswordOptions) *ui.TextInputElement {
	visible := ui.NewSignal(false)
	parts := headless.PasswordField(value, visible)
	revealLabel := options.RevealLabel
	if revealLabel == "" {
		revealLabel = "Show password"
	}
	toggleIcon(&options.Reveal, visible, lucide.EyeOff, lucide.Eye)
	return inputShell(options.InputOptions, s.Padding(0, 6, 0, 12), 6, func(_ ui.Element, tokens func() Tokens) *ui.TextInputElement {
		editor := configureShellEditor(
			parts.InputWithAutofill(ui.AutofillPassword).Autocorrect(false),
			options.InputOptions, tokens,
		)
		toggle := parts.Toggle(revealLabel).KeepFocus().
			BaseStyle(shellIconButtonFace, s.Size(30), s.Radius(Radii.Inner(Radii.Control, 6)), s.Pressed(s.Scale(.94))).
			Style(s.Dynamic(func() s.Attr {
				t := tokens()
				return s.Of(shellIconColors(t), s.Checked(s.TextColor(t.Foreground)))
			}))
		labelContent(toggle, revealLabel, options.Reveal, nil)
		return editor
	})
}
