package headless

import (
	"slices"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

// DropZone binds typed in-app drags to an existing target. The returned
// binding is true while an accepted value is over it. MyGo scrolls the
// nearest scrollable ancestor and retargets the drop as rows move.
func DropZone[T any](target ui.Element, accept func(T) bool, receive func(T, ui.Point)) func() bool {
	over := ui.NewSignal(false)
	if accept != nil {
		target.OnDropOperation(func(value T, _ transfer.Offer) transfer.Operation {
			if !accept(value) {
				return transfer.None
			}
			return transfer.Copy
		})
	}
	target.OnDragOver(func(_ T, in bool) { over.Set(in) }).OnDrop(receive)
	return over.Get
}

// FileDropZone accepts system paths and file or URI transfers. Preview
// receives the offered paths when available and clears on leave or drop.
func FileDropZone(target ui.Element, preview *ui.Signal[[]string], receive func([]string, error)) func() bool {
	over := ui.NewSignal(false)
	setOver := func(in bool, files []string) {
		over.Set(in)
		if !in {
			files = nil
		}
		preview.Set(slices.Clone(files))
	}
	target.OnFileDragOver(func(in bool) { setOver(in, nil) }).
		OnFileDrop(func(paths []string) { receive(paths, nil) }).
		OnDataDragOver(func(offer transfer.Offer, in bool) { setOver(in, offer.Files) }).
		OnDataDrop(transfer.DropOptions{Formats: []transfer.Format{transfer.FileList, transfer.URIList}}, func(drop transfer.Drop) {
			paths, err := drop.Data.Files()
			if err != nil || len(paths) > 0 {
				receive(paths, err)
			}
		})
	return over.Get
}
