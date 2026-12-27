package headless

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

// NormalizeMenuItems returns a new slice with nil and hidden items removed,
// submenus normalized recursively, empty non-role submenus omitted, and
// leading, trailing, or consecutive separators collapsed. Input items are not
// mutated.
func NormalizeMenuItems(items []*mygo.MenuItem) []*mygo.MenuItem {
	var out []*mygo.MenuItem
	for _, it := range items {
		if it == nil || it.Hidden {
			continue
		}
		if it.Type == mygo.MenuItemSeparator {
			if len(out) == 0 || out[len(out)-1].Type == mygo.MenuItemSeparator {
				continue
			}
			out = append(out, it)
			continue
		}
		if len(it.Submenu) > 0 || it.Type == mygo.MenuItemSubmenu {
			sub := NormalizeMenuItems(it.Submenu)
			if len(sub) == 0 && it.Role == "" && it.Click == nil {
				continue
			}
			cloned := *it
			cloned.Submenu = sub
			out = append(out, &cloned)
			continue
		}
		out = append(out, it)
	}
	for len(out) > 0 && out[len(out)-1].Type == mygo.MenuItemSeparator {
		out = out[:len(out)-1]
	}
	return out
}

// MenuAction declaratively binds dynamic state predicates to a native
// mygo.MenuItem matched by ID.
type MenuAction struct {
	ID      string
	Enabled func() bool
	Visible func() bool
	Checked func() bool
	Label   func() string
}

// SyncMenuActions returns the number of setter calls. Boolean properties are
// written only on change. MyGo has no synchronized label getter, so each
// supplied label is applied even if another writer may have set it already.
func SyncMenuActions(menu *mygo.Menu, actions []MenuAction) int {
	if menu == nil || len(actions) == 0 {
		return 0
	}
	changed := 0
	for _, a := range actions {
		if a.ID == "" {
			continue
		}
		it := menu.ItemByID(a.ID)
		if it == nil {
			continue
		}
		if a.Enabled != nil {
			v := a.Enabled()
			if it.IsEnabled() != v {
				it.SetEnabled(v)
				changed++
			}
		}
		if a.Visible != nil {
			v := a.Visible()
			if it.IsVisible() != v {
				it.SetVisible(v)
				changed++
			}
		}
		if a.Checked != nil {
			v := a.Checked()
			if it.IsChecked() != v {
				it.SetChecked(v)
				changed++
			}
		}
		if a.Label != nil {
			it.SetLabel(a.Label())
			changed++
		}
	}
	return changed
}

// TransferClipboard abstracts clipboard transfer operations so FileClipboard
// works with mygo.Clipboard, ui.Clipboard (including ui.Tester), or fakes.
type TransferClipboard interface {
	Formats() []transfer.Format
	ReadData(formats []transfer.Format) (transfer.Data, error)
	WriteData(data transfer.Data, concealed bool, released func()) error
}

// MyGoClipboard adapts mygo.Clipboard to TransferClipboard.
type MyGoClipboard struct{}

func (MyGoClipboard) Formats() []transfer.Format { return mygo.Clipboard.Formats() }

func (MyGoClipboard) ReadData(formats []transfer.Format) (transfer.Data, error) {
	return mygo.Clipboard.Read(formats...)
}

func (MyGoClipboard) WriteData(data transfer.Data, concealed bool, released func()) error {
	return mygo.Clipboard.Write(data, mygo.ClipboardOptions{
		Concealed: concealed,
		OnRelease: released,
	})
}

type uiClipboardAdapter struct{ cb ui.Clipboard }

// UIClipboardAdapter adapts a window's ui.Clipboard (including ui.Tester) to
// TransferClipboard.
func UIClipboardAdapter(cb ui.Clipboard) TransferClipboard { return uiClipboardAdapter{cb: cb} }

func (a uiClipboardAdapter) Formats() []transfer.Format { return a.cb.Formats() }

func (a uiClipboardAdapter) ReadData(formats []transfer.Format) (transfer.Data, error) {
	d := a.cb.Data(formats...)
	if len(d.Formats()) == 0 {
		return transfer.Data{}, transfer.ErrFormat
	}
	return d, nil
}

func (a uiClipboardAdapter) WriteData(data transfer.Data, concealed bool, released func()) error {
	// ui.Clipboard.SetData exposes neither native write option nor an error.
	if concealed || released != nil {
		return fmt.Errorf("headless: ui.Clipboard.SetData cannot configure concealment or release callbacks")
	}
	a.cb.SetData(data)
	if _, files := data.Preferred(transfer.FileList); files {
		want, err := data.Files()
		if err != nil {
			return err
		}
		got, err := a.cb.Data(transfer.FileList, transfer.URIList).Files()
		if err != nil {
			return err
		}
		if !slices.Equal(want, got) {
			return mygo.ErrClipboardChanged
		}
	}
	return nil
}

// NormalizeFilePaths validates that every path is absolute and free of NUL
// bytes, cleans it with filepath.Clean, and removes duplicates preserving order.
func NormalizeFilePaths(paths []string) ([]string, error) {
	if len(paths) == 0 {
		return nil, fmt.Errorf("headless: no file paths provided")
	}
	seen := make(map[string]struct{}, len(paths))
	out := make([]string, 0, len(paths))
	for _, raw := range paths {
		if raw == "" || !filepath.IsAbs(raw) || strings.ContainsRune(raw, 0) {
			return nil, fmt.Errorf("headless: file path must be absolute: %q", raw)
		}
		clean := filepath.Clean(raw)
		if _, dup := seen[clean]; dup {
			continue
		}
		seen[clean] = struct{}{}
		out = append(out, clean)
	}
	return out, nil
}

// PasteFilesResult is the outcome of FileClipboard.TakePaste.
type PasteFilesResult struct {
	Paths      []string
	Cut        bool
	Generation uint64
}

// FileClipboard adds normalized absolute file-path handling and safe
// cut-vs-copy intent tracking on top of a TransferClipboard. It never moves,
// copies, reads, or deletes files on disk.
type FileClipboard struct {
	cb TransferClipboard

	mu         sync.Mutex
	writing    bool
	generation uint64
	cutPaths   []string
}

// NewFileClipboard returns a FileClipboard backed by cb. If cb is nil,
// MyGoClipboard is used.
func NewFileClipboard(cb TransferClipboard) *FileClipboard {
	if cb == nil {
		cb = MyGoClipboard{}
	}
	return &FileClipboard{cb: cb}
}

// CopyFiles normalizes paths, writes them as file transfer data, and clears any
// pending cut intent.
func (fc *FileClipboard) CopyFiles(paths ...string) error {
	return fc.writeFiles(paths, false)
}

// CutFiles records a one-shot, application-local cut intent.
func (fc *FileClipboard) CutFiles(paths ...string) error {
	return fc.writeFiles(paths, true)
}

func (fc *FileClipboard) writeFiles(paths []string, cut bool) error {
	clean, err := NormalizeFilePaths(paths)
	if err != nil {
		return err
	}
	data, err := transfer.FileData(clean...)
	if err != nil {
		return err
	}

	// A native write may be waiting on the UI thread. Never block that
	// thread behind another writer or hold the state lock across a callback.
	fc.mu.Lock()
	if fc.writing {
		fc.mu.Unlock()
		return errors.New("headless: clipboard write in progress")
	}
	fc.writing = true
	generation := fc.generation
	fc.mu.Unlock()

	err = fc.cb.WriteData(data, false, nil)
	fc.mu.Lock()
	defer fc.mu.Unlock()
	fc.writing = false
	if err != nil {
		return err
	}
	if generation != fc.generation {
		return mygo.ErrClipboardChanged
	}
	fc.generation++
	fc.cutPaths = nil
	if cut {
		fc.cutPaths = clean
	}
	return nil
}

// ReadFiles reads local file paths from the clipboard, cleans and deduplicates
// them, and returns (nil, nil) when no file/URI representations are present.
func (fc *FileClipboard) ReadFiles() ([]string, error) {
	data, err := fc.cb.ReadData([]transfer.Format{transfer.FileList, transfer.URIList})
	if errors.Is(err, transfer.ErrFormat) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	raw, err := data.Files()
	if errors.Is(err, transfer.ErrFormat) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 {
		return nil, nil
	}
	return NormalizeFilePaths(raw)
}

// TakePaste reads clipboard files and marks Cut true only when a pending cut
// exists and still matches the clipboard contents exactly. Consuming or
// detecting a mismatch clears the pending cut state.
func (fc *FileClipboard) TakePaste() (PasteFilesResult, error) {
	fc.mu.Lock()
	if fc.writing {
		fc.mu.Unlock()
		return PasteFilesResult{}, mygo.ErrClipboardChanged
	}
	generation := fc.generation
	fc.mu.Unlock()
	paths, err := fc.ReadFiles()
	if err != nil {
		return PasteFilesResult{}, err
	}
	fc.mu.Lock()
	defer fc.mu.Unlock()
	if fc.writing || fc.generation != generation {
		return PasteFilesResult{}, mygo.ErrClipboardChanged
	}
	cut := len(fc.cutPaths) > 0 && slices.Equal(fc.cutPaths, paths)
	fc.cutPaths = nil
	return PasteFilesResult{Paths: paths, Generation: generation, Cut: cut}, nil
}

// PendingCut returns a copy of the currently marked cut paths.
func (fc *FileClipboard) PendingCut() []string {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	return slices.Clone(fc.cutPaths)
}

// IsCut reports whether path is currently marked for a pending cut operation.
func (fc *FileClipboard) IsCut(path string) bool {
	if path == "" || !filepath.IsAbs(path) {
		return false
	}
	clean := filepath.Clean(path)
	fc.mu.Lock()
	defer fc.mu.Unlock()
	return slices.Contains(fc.cutPaths, clean)
}

// ClearCut drops any pending cut intent without modifying the clipboard.
func (fc *FileClipboard) ClearCut() {
	fc.mu.Lock()
	fc.cutPaths = nil
	fc.mu.Unlock()
}

// NotifyClipboardChanged invalidates cut intent on a known external change.
// Clipboard.OnChanged also reports this app's own writes. Do not connect it
// directly. TakePaste checks the current paths even without a change event.
func (fc *FileClipboard) NotifyClipboardChanged() {
	fc.mu.Lock()
	fc.generation++
	fc.cutPaths = nil
	fc.mu.Unlock()
}
