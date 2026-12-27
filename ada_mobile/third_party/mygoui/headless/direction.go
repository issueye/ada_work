package headless

import "github.com/egoist/mygo/ui"

// Event handlers run in the window context. Direction resolves from the
// current parent, so read it in the control's own context.
func rightToLeft(el ui.Element) bool {
	var rtl bool
	el.Children(func() { rtl = ui.Untrack(ui.Current().Direction) == ui.RightToLeft })
	return rtl
}

// Match MyGo's logical arrow navigation in right-to-left layouts.
func logicalKey(el ui.Element, key ui.Key) ui.Key {
	if (key == ui.KeyLeft || key == ui.KeyRight) && rightToLeft(el) {
		return ui.KeyLeft + ui.KeyRight - key
	}
	return key
}
