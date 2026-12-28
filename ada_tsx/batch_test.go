package tsx

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
)

// batch runs what its writes woke once, as it returns, with every write
// seen, and nested batches join the outermost: outside a handler, each
// write would run it.
func TestBatch(t *testing.T) {
	a, b := ui.NewSignal(1), ui.NewSignal(10)
	var seen []int
	tt := ui.NewTester(func() {
		ui.Watch(func() int { return a.Get() + b.Get() }, func(v, _ int) { seen = append(seen, v) })
	}, 100, 100)
	defer tt.Close()
	a.Set(2) // not batched: runs the watch
	b.Set(20)
	batch(func() {
		a.Set(3)
		b.Set(30)
		batch(func() { a.Set(4) })
		if len(seen) != 3 {
			t.Errorf("the watch ran inside the batch: %v", seen)
		}
	})
	tt.Frame()
	if want := []int{11, 12, 22, 34}; !slices.Equal(seen, want) {
		t.Errorf("seen %v, want %v", seen, want)
	}
}
