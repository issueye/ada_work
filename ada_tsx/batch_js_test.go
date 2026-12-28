//go:build !mygo_tsx_prebuilt

package tsx

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
)

// batch() in TSX groups a module's writes outside any handler.
func TestJSBatch(t *testing.T) {
	count := ui.NewSignal(0)
	var runs []int
	tt := ui.NewTester(func() {
		ui.Watch(count.Get, func(v, _ int) { runs = append(runs, v) })
	}, 100, 100)
	defer tt.Close()
	app := New(Options{Source: `
import { batch } from "mygo/ui"
import { useSignal } from "mygo/go"
export function bump() {
  const [, setCount] = useSignal<number>("count")
  batch(() => { setCount(1); setCount(2); setCount(3) })
}
`})
	defer app.Close()
	BindSignal(app, "count", count)
	if _, err := Call[any](app, "bump"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if want := []int{0, 3}; !slices.Equal(runs, want) {
		t.Errorf("the watch saw %v, want %v", runs, want)
	}
}
