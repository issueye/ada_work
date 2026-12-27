package headless

import (
	"errors"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo"
)

// LeaveChoice is the user's answer to an unsaved-changes confirmation prompt.
type LeaveChoice uint8

const (
	// LeaveCancel keeps the window or view open (zero value fails safe).
	LeaveCancel LeaveChoice = iota
	// LeaveSave saves pending changes and proceeds only if Save returns nil.
	LeaveSave
	// LeaveDiscard proceeds without saving pending changes.
	LeaveDiscard
)

// LeavePrompt describes the confirmation message presented before closing or
// leaving a dirty window, tab, or view.
type LeavePrompt struct {
	Title        string
	Message      string
	Detail       string
	SaveLabel    string
	DiscardLabel string
	CancelLabel  string
}

// SaveDialogButtons orders Save, Don't Save, and Cancel buttons using platform
// conventions matching mygo/document_flow.go (saveButtons).
func SaveDialogButtons(goos, saveLabel, discardLabel, cancelLabel string) (buttons []string, saveIdx, discardIdx, cancelIdx int) {
	if saveLabel == "" {
		saveLabel = "Save"
	}
	if discardLabel == "" {
		discardLabel = "Don't Save"
	}
	if cancelLabel == "" {
		cancelLabel = "Cancel"
	}
	if goos == "darwin" {
		return []string{saveLabel, cancelLabel, discardLabel}, 0, 2, 1
	}
	return []string{saveLabel, discardLabel, cancelLabel}, 0, 1, 2
}

// MapSaveDialogButton maps a dialog button index back to a LeaveChoice.
// Negative or unknown indices map safely to LeaveCancel.
func MapSaveDialogButton(button, saveIdx, discardIdx, cancelIdx int) LeaveChoice {
	switch button {
	case saveIdx:
		return LeaveSave
	case discardIdx:
		return LeaveDiscard
	case cancelIdx:
		return LeaveCancel
	default:
		return LeaveCancel
	}
}

// CloseGuardOptions configures CloseGuard.
type CloseGuardOptions struct {
	// IsDirty reports whether unsaved changes exist. Nil is treated as clean.
	IsDirty func() bool
	// SetDirty clears the dirty state after a successful Save, skipped if
	// MarkEdited ran while the save was in flight.
	SetDirty func(bool)
	// Save persists unsaved changes. A non-nil error aborts leaving.
	Save func() error
	// EmergencyFlush runs synchronously during OS session shutdown
	// (QuitEvent.SessionEnding) where dialogs cannot be shown and quitting
	// cannot be canceled.
	EmergencyFlush func()
	// Confirm presents the unsaved-changes prompt without blocking the main
	// thread. Call done with the user's choice from any goroutine.
	Confirm func(prompt LeavePrompt, done func(LeaveChoice))
	// Dispatch optionally marshals completion work back onto the UI/main thread.
	Dispatch func(func())
	// SetDocumentEdited mirrors dirty state onto native chrome (e.g.
	// Window.SetDocumentEdited).
	SetDocumentEdited func(bool)
	// OnSaveError receives errors returned by Save when leaving is aborted.
	OnSaveError func(error)
	// Prompt defines the default confirmation copy.
	Prompt LeavePrompt
}

type closePhase uint8

const (
	closeIdle closePhase = iota
	closePending
	closeRetry
	quitClosing
	sessionEnding
)

// CloseGuard coordinates window close, application quit and navigation.
// Run handlers and edits on the UI thread. Confirm may reply from any
// goroutine. Dispatch defaults to MyGo's main thread in a running app.
type CloseGuard struct {
	opts     CloseGuardOptions
	mu       sync.Mutex
	revision uint64
	phase    closePhase
}

// NewCloseGuard returns a CloseGuard configured with opts.
func NewCloseGuard(opts CloseGuardOptions) *CloseGuard {
	return &CloseGuard{opts: opts}
}

func (g *CloseGuard) isDirty() bool {
	return g != nil && g.opts.IsDirty != nil && g.opts.IsDirty()
}

func (g *CloseGuard) dispatch(fn func()) {
	if g.opts.Dispatch != nil {
		g.opts.Dispatch(fn)
		return
	}
	if mygo.App.IsReady() {
		mygo.RunOnMain(fn)
		return
	}
	fn()
}

// IsPending reports whether a confirmation prompt is currently awaiting a reply.
func (g *CloseGuard) IsPending() bool {
	if g == nil {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.phase == closePending
}

// SyncEdited updates SetDocumentEdited to match the current dirty state.
func (g *CloseGuard) SyncEdited() {
	if g == nil || g.opts.SetDocumentEdited == nil {
		return
	}
	g.opts.SetDocumentEdited(g.isDirty())
}

// MarkEdited records a new edit revision so an in-flight Save cannot clear the
// dirty state if the user edited again before Save completed.
func (g *CloseGuard) MarkEdited() {
	if g == nil {
		return
	}
	g.mu.Lock()
	g.revision++
	if g.phase == closeRetry || g.phase == quitClosing {
		g.phase = closeIdle
	}
	g.mu.Unlock()
	g.SyncEdited()
}

// RequestLeave runs proceed immediately when clean, ignores duplicate calls
// while a prompt is in flight, or confirms with the user before proceeding.
func (g *CloseGuard) RequestLeave(proceed func()) {
	if g == nil {
		if proceed != nil {
			proceed()
		}
		return
	}
	g.requestLeave(closeIdle, proceed, nil)
}

func (g *CloseGuard) requestLeave(retry closePhase, proceed, prevent func()) {
	dirty := g.isDirty()
	g.mu.Lock()
	if g.phase == closeIdle && !dirty {
		g.mu.Unlock()
		if prevent == nil && proceed != nil {
			proceed()
		}
		return
	}
	if prevent != nil {
		prevent()
	}
	if g.phase != closeIdle || g.opts.Confirm == nil {
		g.mu.Unlock()
		return
	}
	g.phase = closePending
	rev := g.revision
	g.mu.Unlock()

	var answered atomic.Bool
	g.opts.Confirm(g.opts.Prompt, func(choice LeaveChoice) {
		if answered.CompareAndSwap(false, true) {
			g.dispatch(func() { g.finishLeave(choice, rev, retry, proceed) })
		}
	})
}

func (g *CloseGuard) current(rev uint64) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.phase == closePending && g.revision == rev
}

func (g *CloseGuard) finishLeave(choice LeaveChoice, rev uint64, retry closePhase, proceed func()) {
	var err error
	if choice == LeaveSave && g.current(rev) {
		if g.opts.Save == nil {
			err = errors.New("headless: save requested without a save handler")
		} else {
			err = g.opts.Save()
		}
		if err == nil && g.current(rev) {
			if g.opts.SetDirty != nil {
				g.opts.SetDirty(false)
			}
			g.SyncEdited()
		}
	}

	g.mu.Lock()
	if g.phase != closePending {
		g.mu.Unlock()
		return
	}
	approved := err == nil && (choice == LeaveSave || choice == LeaveDiscard) && g.revision == rev && proceed != nil
	g.phase = closeIdle
	if approved {
		g.phase = retry
	}
	g.mu.Unlock()

	if err != nil && g.opts.OnSaveError != nil {
		g.opts.OnSaveError(err)
	}
	if approved {
		proceed()
		// Window.Close runs synchronously. A veto must not authorize a later close.
		if retry == closeRetry {
			g.mu.Lock()
			if g.phase == closeRetry {
				g.phase = closeIdle
			}
			g.mu.Unlock()
		}
	}
}

// HandleWindowClose handles Window.OnClose. Pass Window.Close as closeFn.
func (g *CloseGuard) HandleWindowClose(e *mygo.CloseEvent, closeFn func()) {
	if g == nil || e == nil {
		return
	}
	g.mu.Lock()
	if g.phase == closeRetry && !e.Quitting {
		g.phase = closeIdle
		g.mu.Unlock()
		return
	}
	managed := e.Quitting && (g.phase == quitClosing || g.phase == sessionEnding)
	g.mu.Unlock()
	if e.Quitting && !managed {
		if g.isDirty() || g.IsPending() {
			e.PreventDefault()
		}
		return
	}
	if !managed && !e.DefaultPrevented() {
		g.requestLeave(closeRetry, closeFn, e.PreventDefault)
	}
}

// HandleBeforeQuit resolves this guard during the current OnBeforeQuit
// event. Use a synchronous prompt such as mygo.Dialog.Message. MyGo can
// restart a quit for document recovery and does not identify the source of
// a veto. Never carry a discard decision across quit events. Register
// HandleQuitCanceled with the same application. For asynchronous UI use
// RequestLeave or HandleWindowClose outside an application quit.
func (g *CloseGuard) HandleBeforeQuit(e *mygo.QuitEvent, confirm func(LeavePrompt) LeaveChoice) {
	if g == nil || e == nil {
		return
	}
	if e.SessionEnding {
		g.mu.Lock()
		g.phase = sessionEnding
		g.revision++
		g.mu.Unlock()
		if g.opts.EmergencyFlush != nil {
			g.opts.EmergencyFlush()
		}
		return
	}
	if e.DefaultPrevented() {
		return
	}
	dirty := g.isDirty()
	g.mu.Lock()
	if g.phase != closeIdle {
		g.mu.Unlock()
		e.PreventDefault()
		return
	}
	if !dirty {
		g.mu.Unlock()
		return
	}
	if confirm == nil {
		g.mu.Unlock()
		e.PreventDefault()
		return
	}
	rev := g.revision
	g.phase = closePending
	g.mu.Unlock()
	approved := false
	g.finishLeave(confirm(g.opts.Prompt), rev, quitClosing, func() { approved = true })
	if !approved {
		e.PreventDefault()
	}
}

// HandleQuitCanceled revokes the current event’s approval after any veto.
func (g *CloseGuard) HandleQuitCanceled() {
	g.mu.Lock()
	if g.phase == quitClosing {
		g.phase = closeIdle
	}
	g.mu.Unlock()
}
