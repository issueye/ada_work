package headless

import (
	"maps"
	"slices"
	"sync"

	"github.com/egoist/mygo"
)

// ManagedWindow is the minimal window lifecycle contract required by
// WindowRegistry. *mygo.Window satisfies it directly.
type ManagedWindow interface {
	IsDestroyed() bool
	IsMinimized() bool
	Restore()
	Show()
	Focus()
	Close()
	OnClosed(func()) func()
}

// WindowSessionEntry describes one logical window tracked by WindowRegistry.
// Unlike mygo's window-state.json (which only stores bounds per StateKey),
// WindowSessionState persists which logical windows were open across restarts.
type WindowSessionEntry struct {
	Key      string            `json:"key"`
	Kind     string            `json:"kind,omitempty"`
	StateKey string            `json:"stateKey,omitempty"`
	Title    string            `json:"title,omitempty"`
	Meta     map[string]string `json:"meta,omitempty"`
}

func (e WindowSessionEntry) clone() WindowSessionEntry {
	e.Meta = maps.Clone(e.Meta)
	return e
}

// WindowSessionState is a JSON-serializable snapshot of open logical windows.
type WindowSessionState struct {
	ActiveKey string               `json:"activeKey,omitempty"`
	Windows   []WindowSessionEntry `json:"windows,omitempty"`
}

type registeredWindow struct {
	entry     WindowSessionEntry
	win       ManagedWindow
	offClosed func()
}

// WindowRegistry coordinates keyed multi-window instances: deduplicated
// focus-or-create opening, automatic cleanup on close, and session snapshotting
// and restoration. It is safe for concurrent use.
type WindowRegistry struct {
	mu        sync.Mutex
	byKey     map[string]*registeredWindow
	order     []string
	activeKey string
}

// NewWindowRegistry returns an empty WindowRegistry.
func NewWindowRegistry() *WindowRegistry {
	return &WindowRegistry{}
}

// Register binds win to entry.Key, replacing any prior registration for that
// key and automatically unregistering win when it closes.
func (r *WindowRegistry) Register(entry WindowSessionEntry, win ManagedWindow) {
	r.register(entry, win, true)
}

// Install the listener before publishing the window. MyGo does not replay
// OnClosed for a window destroyed while the listener was being installed.
func (r *WindowRegistry) register(entry WindowSessionEntry, win ManagedWindow, replace bool) (ManagedWindow, bool) {
	if r == nil || entry.Key == "" || win == nil || win.IsDestroyed() {
		return nil, false
	}
	rec := &registeredWindow{entry: entry.clone(), win: win}
	rec.offClosed = win.OnClosed(func() { r.removeIfMatch(entry.Key, rec) })

	r.mu.Lock()
	prev := r.byKey[entry.Key]
	reuse := !replace && prev != nil && !prev.win.IsDestroyed()
	switch {
	case reuse:
		r.activeKey = entry.Key
	case win.IsDestroyed():
		win = nil
	default:
		if prev == nil {
			r.order = append(r.order, entry.Key)
		}
		if r.byKey == nil {
			r.byKey = make(map[string]*registeredWindow)
		}
		r.byKey[entry.Key] = rec
		r.activeKey = entry.Key
	}
	r.mu.Unlock()

	if reuse || win == nil {
		if rec.offClosed != nil {
			rec.offClosed()
		}
	} else if prev != nil && prev.offClosed != nil {
		prev.offClosed()
	}
	if reuse {
		if prev.win != win {
			win.Close()
		}
		focusManagedWindow(prev.win)
		return prev.win, true
	}
	return win, false
}

func (r *WindowRegistry) removeIfMatch(key string, rec *registeredWindow) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.byKey[key] != rec {
		return
	}
	delete(r.byKey, key)
	r.order = slices.DeleteFunc(r.order, func(k string) bool { return k == key })
	if r.activeKey == key {
		if len(r.order) > 0 {
			r.activeKey = r.order[len(r.order)-1]
		} else {
			r.activeKey = ""
		}
	}
}

// Open focuses an existing live window for entry.Key (restoring it if
// minimized), or creates and registers a new one with create.
func (r *WindowRegistry) Open(entry WindowSessionEntry, create func(WindowSessionEntry) (ManagedWindow, error)) (ManagedWindow, bool, error) {
	if r == nil || entry.Key == "" {
		return nil, false, nil
	}
	if existing, ok := r.takeLive(entry.Key); ok {
		focusManagedWindow(existing)
		r.SetActive(entry.Key)
		return existing, true, nil
	}
	if create == nil {
		return nil, false, nil
	}
	win, err := create(entry.clone())
	if err != nil || win == nil {
		return nil, false, err
	}
	win, reused := r.register(entry, win, false)
	return win, reused, nil
}

func (r *WindowRegistry) takeLive(key string) (ManagedWindow, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rec, ok := r.byKey[key]
	if !ok {
		return nil, false
	}
	if rec.win == nil || rec.win.IsDestroyed() {
		delete(r.byKey, key)
		r.order = slices.DeleteFunc(r.order, func(k string) bool { return k == key })
		if r.activeKey == key {
			r.activeKey = ""
		}
		return nil, false
	}
	return rec.win, true
}

func focusManagedWindow(win ManagedWindow) {
	if win.IsMinimized() {
		win.Restore()
	}
	win.Show()
	win.Focus()
}

// Get returns the live window registered under key, if any.
func (r *WindowRegistry) Get(key string) (ManagedWindow, bool) {
	return r.takeLive(key)
}

// Keys returns the live registered window keys in open order.
func (r *WindowRegistry) Keys() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, 0, len(r.order))
	for _, k := range r.order {
		if rec, ok := r.byKey[k]; ok && rec.win != nil && !rec.win.IsDestroyed() {
			out = append(out, k)
		}
	}
	return out
}

// Len returns the number of live registered windows.
func (r *WindowRegistry) Len() int {
	return len(r.Keys())
}

// SetActive updates the recorded active window key when key is live.
func (r *WindowRegistry) SetActive(key string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if rec, ok := r.byKey[key]; ok && rec.win != nil && !rec.win.IsDestroyed() {
		r.activeKey = key
	}
}

// ActiveKey returns the recorded active window key.
func (r *WindowRegistry) ActiveKey() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.activeKey == "" {
		return ""
	}
	if rec, ok := r.byKey[r.activeKey]; !ok || rec.win == nil || rec.win.IsDestroyed() {
		return ""
	}
	return r.activeKey
}

// Snapshot returns a deep copy of all currently open logical windows.
func (r *WindowRegistry) Snapshot() WindowSessionState {
	r.mu.Lock()
	defer r.mu.Unlock()
	entries := make([]WindowSessionEntry, 0, len(r.order))
	active := ""
	for _, k := range r.order {
		rec, ok := r.byKey[k]
		if !ok || rec.win == nil || rec.win.IsDestroyed() {
			continue
		}
		entries = append(entries, rec.entry.clone())
		if k == r.activeKey {
			active = k
		}
	}
	return WindowSessionState{
		ActiveKey: active,
		Windows:   entries,
	}
}

// Restore opens each unique entry in state using create and re-focuses
// state.ActiveKey when present. It returns the count of windows opened and the
// first creation error encountered.
func (r *WindowRegistry) Restore(state WindowSessionState, create func(WindowSessionEntry) (ManagedWindow, error)) (int, error) {
	if create == nil || len(state.Windows) == 0 {
		return 0, nil
	}
	seen := make(map[string]struct{}, len(state.Windows))
	restored := 0
	var firstErr error
	for _, entry := range state.Windows {
		if entry.Key == "" {
			continue
		}
		if _, dup := seen[entry.Key]; dup {
			continue
		}
		seen[entry.Key] = struct{}{}
		win, reused, err := r.Open(entry, create)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if win != nil && !reused {
			restored++
		}
	}
	if state.ActiveKey != "" {
		if win, ok := r.Get(state.ActiveKey); ok {
			focusManagedWindow(win)
			r.SetActive(state.ActiveKey)
		}
	}
	return restored, firstErr
}

// CloseAll closes every currently registered live window.
func (r *WindowRegistry) CloseAll() {
	r.mu.Lock()
	wins := make([]ManagedWindow, 0, len(r.order))
	for _, k := range r.order {
		if rec, ok := r.byKey[k]; ok && rec.win != nil && !rec.win.IsDestroyed() {
			wins = append(wins, rec.win)
		}
	}
	r.mu.Unlock()
	for _, w := range wins {
		w.Close()
	}
}

// CascadeWindowBounds offsets base away from existing window origins so newly
// opened multi-window instances do not stack identically on top of one another.
// When workArea has positive size, the result is clamped and wrapped inside it.
func CascadeWindowBounds(base mygo.Rectangle, existing []mygo.Rectangle, workArea mygo.Rectangle, step mygo.Point) mygo.Rectangle {
	if step.X <= 0 && step.Y <= 0 {
		step = mygo.Point{X: 28, Y: 28}
	}
	if step.X < 0 {
		step.X = 0
	}
	if step.Y < 0 {
		step.Y = 0
	}

	out := clampRectToWorkArea(base, workArea)
	tolX := max(1, step.X/2)
	tolY := max(1, step.Y/2)
	hasWork := workArea.Width > 0 && workArea.Height > 0

	collides := func(r mygo.Rectangle) bool {
		for _, e := range existing {
			dx := r.X - e.X
			if dx < 0 {
				dx = -dx
			}
			dy := r.Y - e.Y
			if dy < 0 {
				dy = -dy
			}
			if dx < tolX && dy < tolY {
				return true
			}
		}
		return false
	}

	const maxAttempts = 64
	for range maxAttempts {
		if !collides(out) {
			return out
		}
		out.X += step.X
		out.Y += step.Y
		if hasWork {
			maxX := workArea.X + workArea.Width - out.Width
			maxY := workArea.Y + workArea.Height - out.Height
			if out.X > maxX {
				out.X = workArea.X
			}
			if out.Y > maxY {
				out.Y = workArea.Y
			}
		}
	}
	return out
}

func clampRectToWorkArea(r, work mygo.Rectangle) mygo.Rectangle {
	if work.Width <= 0 || work.Height <= 0 {
		return r
	}
	if r.Width > work.Width {
		r.Width = work.Width
	}
	if r.Height > work.Height {
		r.Height = work.Height
	}
	if r.X < work.X {
		r.X = work.X
	}
	if r.Y < work.Y {
		r.Y = work.Y
	}
	if maxX := work.X + work.Width - r.Width; r.X > maxX {
		r.X = maxX
	}
	if maxY := work.Y + work.Height - r.Height; r.Y > maxY {
		r.Y = maxY
	}
	return r
}
