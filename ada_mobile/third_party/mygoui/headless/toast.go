package headless

import (
	"cmp"
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// MyGo beta.14 mounts the three newest notifications in each window.
const nativeToastLimit = 3

// ToastDeckOptions lays out the newest notifications against a window edge.
// Style the viewport with a width and horizontal placement. Top and Bottom
// insets keep the coordinate system fixed while cards enter and leave.
type ToastDeckOptions struct {
	Top          bool
	VisibleCount int
	Peek, Gap    float32
	HoverGrace   time.Duration
	// Motion overrides the default row transition. Refreshing an unchanged
	// notification keeps the row in place and preserves its exit motion.
	Motion *Motion
}

// ToastDeckItem exposes a card's reactive place and its native toast controls.
type ToastDeckItem struct {
	ToastParts
	depth        *ui.Signal[int]
	focus        ui.Element
	closeButton  ui.Element
	actionButton ui.Element
	hovered      bool
	match        *string
	deck         *toastDeck
}

// Depth is zero for the newest card.
func (item *ToastDeckItem) Depth() int { return item.depth.Get() }

// Tucked reports whether only the edge of this card should show.
func (item *ToastDeckItem) Tucked() bool { return item.Depth() > 0 && !item.deck.expanded.Get() }

// FocusTarget selects the control reached by F6 and focus handoff.
func (item *ToastDeckItem) FocusTarget(el ui.Element) { item.focus = el }

// Dismiss releases the slot and hands off focus before native dismissal.
func (item *ToastDeckItem) Dismiss() {
	item.deck.remove(item)
	item.ToastParts.Dismiss()
}

// SwipeDismiss hands off the slot when a swipe settles offscreen.
func (item *ToastDeckItem) SwipeDismiss(surface ui.Element, direction SwipeDirection, opts SwipeDismissOptions, beforeClose func()) {
	item.ToastParts.SwipeDismiss(surface, direction, opts, func() {
		item.deck.remove(item)
		if beforeClose != nil {
			beforeClose()
		}
	})
}

// CloseButton closes the notification and hands off focus immediately.
func (item *ToastDeckItem) CloseButton() ui.Element {
	item.closeButton = item.ToastParts.CloseButton().OnClick(item.Dismiss)
	return item.closeButton
}

// ActionButton dismisses the card before invoking its action.
func (item *ToastDeckItem) ActionButton() ui.Element {
	item.actionButton = item.ToastParts.ActionButton().OnClick(func() {
		item.Dismiss()
		if item.OnAction != nil {
			item.OnAction()
		}
	})
	return item.actionButton
}

type toastDeck struct {
	window     *ui.Context
	opts       ToastDeckOptions
	view       ui.Element
	items      []*ToastDeckItem
	incoming   bool
	mounted    []*ToastDeckItem
	expanded   *ui.Memo[bool]
	hover      *ui.Signal[bool]
	cancel     func()
	gapHovered bool
	dirty      bool
}

// ToastDeck installs a ToastViewport with a collapsible stack. MyGo owns
// queueing, notifications, timeouts, Escape and the lifetime of each row.
func ToastDeck(opts ToastDeckOptions, viewport func(ui.Element), render func(*ToastDeckItem)) {
	if opts.VisibleCount <= 0 || opts.VisibleCount > nativeToastLimit {
		opts.VisibleCount = nativeToastLimit
	}
	d := &toastDeck{window: ui.Current(), opts: opts, hover: ui.NewSignal(false).OwnedWrite()}
	ui.OnCleanup(d.stopHold)
	ui.Shortcut(0, ui.KeyF6, func() {
		if !d.view.FocusWithin() {
			d.focusNewest()
		}
	})
	ToastViewport(func(v ui.Element) {
		d.view = v
		d.expanded = ui.NewMemo(func() bool { return d.hover.Get() || v.FocusWithin() })
		// Position tracks are relative to the parent. Never let the viewport
		// shrink around the remaining rows or even the exiting row moves.
		v.PassThrough(true).Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Reverse(opts.Top), s.Justify(s.End), s.Gap(0))
		viewport(v)
		ui.AfterFrame(d.syncRows)

		v.Children(func() {
			ui.Box().Style(s.Position(s.Absolute), s.Insets(0)).HitTest(d.inGap).OnHover(func(on bool) {
				d.gapHovered = on
				d.updateHover()
			})
		})
	}, func(parts ToastParts) {
		item := &ToastDeckItem{ToastParts: parts, depth: ui.NewSignal(0).OwnedWrite(), deck: d}
		// For invokes new builders in queue order. A complete replacement
		// therefore has a known order even before the first layout.
		d.mounted = append(d.mounted, item)
		restoreFocus := d.add(item)
		promoted := false
		if len(d.mounted) == nativeToastLimit {
			promoted = item.depth.Peek() != 0
			d.items = d.mounted
			d.reindex()
		}
		motion := ToastMotion()
		if opts.Motion != nil {
			motion = *opts.Motion
		}
		// A tucked match has only the peek height. Never fly that rectangle
		// over the foreground when a batch moves it into the front slot.
		if promoted {
			motion.Enter = restPose
		}
		if motion.Transition.Match == nil {
			if promoted || item.match == nil {
				// Start a new match history on promotion so the next refresh
				// continues from this full-height frame.
				item.match = new(parts.ID)
			}
			motion.Transition.Match = item.match
			motion.Transition.Fly = !d.incoming || item.depth.Peek() == 0
			motion.Transition.Pose = true
		}
		motion.Apply(parts.Root)
		// MyGo keeps a departing For row through its exit and can revive it
		// if the same queue entry returns. Track both edges of that lifetime.
		visible := parts.Root.InView(ui.InViewOptions{})
		ui.Watch(visible.Get, func(on, was bool) {
			if on {
				if !slices.Contains(d.items, item) {
					d.add(item)
				}
				return
			}
			if was {
				size := d.window.Size().Peek()
				if !parts.Root.Bounds().Intersect(ui.Rect{W: size.Width, H: size.Height}).Empty() {
					d.remove(item)
				}
			}
		})

		ui.OnCleanup(func() { d.remove(item) })
		parts.Root.Style(s.Width(s.Fill), s.NoShrink(true), s.Dynamic(func() s.Attr {
			depth := item.Depth()
			base := s.ZIndex(opts.VisibleCount - depth)
			if depth >= opts.VisibleCount {
				// InView must still observe the row leaving the native queue.
				return s.Of(s.Height(opts.Peek), s.Opacity(0))
			}
			if item.Tucked() {
				return s.Of(base, s.Height(opts.Peek))
			}
			if depth == 0 {
				return base
			}
			if opts.Top {
				return s.Of(base, s.MarginTop(opts.Gap))
			}
			return s.Of(base, s.MarginBottom(opts.Gap))
		}))
		// Keep a measurable slot for native order while hiding the entire content.
		hidden := func() bool { return item.Depth() >= opts.VisibleCount }
		parts.Root.IgnoreInput(hidden).AccessHidden(hidden).Label(func() string {
			if hidden() {
				return ""
			}
			return parts.Title
		})
		parts.Root.OnHover(func(on bool) { item.hovered = on; d.updateHover() }).OnKey(func(k ui.KeyEvent) bool {
			if k.Key == ui.KeyEscape && k.Mods == 0 {
				d.remove(item)
			}
			return false
		})
		ui.Column().Style(s.Width(s.Fill), s.When(item.Tucked, s.Height(s.Fill))).Hidden(hidden).Children(func() { render(item) })
		if restoreFocus != nil {
			restoreFocus.Focus()
		}
		if drag := item.Swiping(); drag != nil {
			ui.Watch(drag.Get, func(_, _ bool) { d.updateHover() })
		}
	})
}

func (d *toastDeck) focusNewest() {
	if n := len(d.items); n > 0 {
		d.items[n-1].focus.Focus()
	}
}

func (d *toastDeck) stopHold() {
	if d.cancel != nil {
		d.cancel()
		d.cancel = nil
	}
}

func (d *toastDeck) updateHover() {
	d.stopHold()
	if len(d.items) == 0 {
		d.gapHovered = false
		d.hover.Set(false)
		return
	}
	if d.gapHovered || slices.ContainsFunc(d.items, func(item *ToastDeckItem) bool { return item.hovered || item.Swiping() != nil && item.Swiping().Peek() }) {
		d.hover.Set(true)
		return
	}
	if d.hover.Peek() && d.opts.HoverGrace > 0 {
		d.cancel = d.window.After(d.opts.HoverGrace, func() { d.cancel = nil; d.hover.Set(false) })
		return
	}
	d.hover.Set(false)
}

// Only bridge actual gaps. Empty space above or below the deck belongs to
// the application, including while the last card is fading out.
func (d *toastDeck) inGap(_, y float32, _ ui.Rect) bool {
	rows := d.items[max(0, len(d.items)-d.opts.VisibleCount):]
	if len(rows) < 2 {
		return false
	}
	for i := 1; i < len(rows); i++ {
		upper, lower := rows[i-1].Root.Bounds(), rows[i].Root.Bounds()
		if d.opts.Top {
			upper, lower = lower, upper
		}
		if y >= upper.Y+upper.H && y < lower.Y {
			return true
		}
	}
	return false
}

// add returns the matching control to focus once the replacement is built.
func (d *toastDeck) add(item *ToastDeckItem) *ui.Element {
	d.dirty = true
	for i, old := range d.items {
		if old.ID == item.ID {
			// Match carries the last painted pose into the replacement. The
			// old row must not paint a second copy during its exit.
			var focused *ui.Element
			switch {
			case old.closeButton.FocusWithin():
				focused = &item.closeButton
			case old.actionButton.FocusWithin():
				focused = &item.actionButton
			case old.focus.FocusWithin():
				focused = &item.focus
			}
			old.Root.Hidden(true)
			item.match = old.match
			d.items[i] = item
			d.updateHover()
			item.depth.Set(old.depth.Peek())
			return focused
		}
	}
	// Native For builds new rows before retiring the ones they displace.
	// Measure an incoming row at its natural height. Until layout identifies
	// a prepend vs an append, keep the existing front card at full height.
	d.items = append(d.items, item)
	d.incoming = true
	if len(d.items) <= nativeToastLimit && len(d.mounted) == len(d.items) {
		d.reindex()
	}
	return nil
}

// MyGo mounts a revealed queued row after retained siblings, then places
// it before them. Read layout coordinates, never the animated positions.
func (d *toastDeck) syncRows() {
	if !d.dirty {
		return
	}
	d.dirty = false
	d.incoming = false
	d.mounted = nil
	slices.SortStableFunc(d.items, func(a, b *ToastDeckItem) int {
		order := cmp.Compare(a.Root.LayoutBounds().Y, b.Root.LayoutBounds().Y)
		if d.opts.Top {
			return -order
		}
		return order
	})
	d.reindex()
}

func (d *toastDeck) reindex() {
	for i, item := range d.items {
		item.depth.Set(len(d.items) - 1 - i)
	}
}

func (d *toastDeck) remove(item *ToastDeckItem) {
	i := slices.Index(d.items, item)
	if i < 0 {
		return
	}
	focused := item.Root.FocusWithin()
	d.items = slices.Delete(d.items, i, i+1)
	d.dirty = true
	// When rows arrive and leave together, layout must resolve native order first.
	if !d.incoming {
		d.reindex()
	}
	d.updateHover()
	if focused {
		d.focusNewest()
	}
}
