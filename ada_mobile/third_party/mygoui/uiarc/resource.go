package uiarc

import (
	"context"
	"time"

	"github.com/egoist/mygo/ui"
)

func Debounce[Value comparable](source ui.Reader[Value], delay time.Duration) ui.Reader[Value] {
	window := ui.Current()
	settled := ui.NewSignal(source.Peek())
	ui.Watch(source.Get, func(value, _ Value) {
		if value == settled.Peek() {
			return
		}
		ui.OnCleanup(window.After(delay, func() { settled.Set(value) }))
	})
	return settled
}

type ResourceView[Value any] struct {
	Loading func()
	Failed  func(error, func())
	Content func(*ui.Async[Value])
}

func Resource[Key comparable, Value any](source func() Key, fetch func(context.Context, Key) (Value, error), view ResourceView[Value]) *ui.Async[Value] {
	value := ui.NewAsync(source, fetch)
	content := func() {
		ui.Loading(view.Loading, func() { view.Content(value) })
	}
	if view.Failed == nil {
		content()
	} else {
		ui.Errored(view.Failed, content)
	}
	return value
}
