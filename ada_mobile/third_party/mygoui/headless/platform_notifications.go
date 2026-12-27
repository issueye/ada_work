package headless

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
)

// ForegroundPolicy decides how SystemNotifier handles notifications when the
// app or target window is already active in the foreground.
type ForegroundPolicy uint8

const (
	// ForegroundDeliver sends the notification normally.
	ForegroundDeliver ForegroundPolicy = iota
	// ForegroundPassive requests passive delivery where supported by the OS.
	ForegroundPassive
	// ForegroundSuppress drops the notification without showing a banner.
	ForegroundSuppress
	// ForegroundFallbackOnly skips the OS notification and invokes Fallback.
	ForegroundFallbackOnly
)

// NotifyOutcome describes how SystemNotifier handled a Notify request.
type NotifyOutcome uint8

const (
	NotifySent NotifyOutcome = iota
	NotifySentPassive
	NotifyFallback
	NotifySuppressed
	NotifyThrottled
	NotifyFailed
)

// SystemNotificationBackend abstracts OS notification delivery so
// SystemNotifier can be tested without requesting permission or showing real
// desktop notifications.
type SystemNotificationBackend interface {
	Supported() bool
	Show(opts mygo.NotificationOptions) (closeFn func(), err error)
	ClearAll()
}

// MyGoNotificationBackend adapts mygo's native notification API.
type MyGoNotificationBackend struct{}

func (MyGoNotificationBackend) Supported() bool {
	if !mygo.App.IsReady() {
		return false
	}
	return mygo.NotificationsSupported()
}

func (b MyGoNotificationBackend) Show(opts mygo.NotificationOptions) (func(), error) {
	return b.ShowContext(context.Background(), opts)
}

// ShowContext allows dismissal to interrupt the native authorization wait.
func (MyGoNotificationBackend) ShowContext(ctx context.Context, opts mygo.NotificationOptions) (func(), error) {
	n := mygo.NewNotification(opts)
	if err := n.ShowContext(ctx); err != nil {
		return nil, err
	}
	return n.Close, nil
}

func (MyGoNotificationBackend) ClearAll() {
	if !mygo.App.IsReady() {
		return
	}
	mygo.ClearNotifications()
}

// SystemNotifierOptions configures SystemNotifier.
type SystemNotifierOptions struct {
	Backend          SystemNotificationBackend
	IsForeground     func() bool
	ForegroundPolicy ForegroundPolicy
	Cooldown         time.Duration
	Now              func() time.Time
	Fallback         func(opts mygo.NotificationOptions, reason error)
	StickyDenied     bool
}

type notificationDelivery struct {
	id, key string
	cancel  context.CancelFunc
}

// SystemNotifier wraps OS notification delivery with foreground-aware level
// downgrade/suppression, unsupported/denied fallback routing, per-key cooldown
// throttling, and cold-start-safe click dispatch.
type SystemNotifier struct {
	opts SystemNotifierOptions

	mu           sync.Mutex
	denied       bool
	cooldowns    map[string]time.Time
	pending      map[*notificationDelivery]struct{}
	closers      map[string]func()
	clickByID    map[string]func()
	clickPrefix  map[string]func(string)
	clickDefault func(id string)
}

// NewSystemNotifier returns a SystemNotifier configured with opts.
func NewSystemNotifier(opts SystemNotifierOptions) *SystemNotifier {
	if opts.Backend == nil {
		opts.Backend = MyGoNotificationBackend{}
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &SystemNotifier{
		opts:        opts,
		cooldowns:   make(map[string]time.Time),
		pending:     make(map[*notificationDelivery]struct{}),
		clickPrefix: make(map[string]func(string)),
		closers:     make(map[string]func()),
		clickByID:   make(map[string]func()),
	}
}

func cooldownKey(opts mygo.NotificationOptions) string {
	if opts.Group != "" {
		return "group:" + opts.Group
	}
	if opts.ID != "" {
		return "id:" + opts.ID
	}
	return ""
}

// Notify waits for delivery, including the first macOS permission prompt.
// Concurrent sends for the same ID or cooldown key are throttled.
func (n *SystemNotifier) Notify(opts mygo.NotificationOptions) (NotifyOutcome, error) {
	d := &notificationDelivery{id: opts.ID}
	if n.opts.Cooldown > 0 {
		d.key = cooldownKey(opts)
	}
	now := n.opts.Now()
	n.mu.Lock()
	for key, until := range n.cooldowns {
		if !now.Before(until) {
			delete(n.cooldowns, key)
		}
	}
	if _, cooling := n.cooldowns[d.key]; cooling {
		n.mu.Unlock()
		return NotifyThrottled, nil
	}
	for pending := range n.pending {
		if (d.id != "" && d.id == pending.id) || (d.key != "" && d.key == pending.key) {
			n.mu.Unlock()
			return NotifyThrottled, nil
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d.cancel = cancel
	n.pending[d] = struct{}{}
	denied := n.denied
	n.mu.Unlock()

	outcome, closeFn, err := n.deliver(ctx, &opts, denied)
	stickyDenial := !denied && n.opts.StickyDenied && errors.Is(err, mygo.ErrNotificationsDenied)
	now = n.opts.Now()
	n.mu.Lock()
	delete(n.pending, d)
	if d.cancel == nil {
		n.mu.Unlock()
		if closeFn != nil {
			closeFn()
		}
		return NotifySuppressed, nil
	}
	if stickyDenial {
		n.denied = true
	}
	sent := outcome == NotifySent || outcome == NotifySentPassive
	if d.key != "" && (sent || outcome == NotifyFallback) {
		n.cooldowns[d.key] = now.Add(n.opts.Cooldown)
	}
	if d.id != "" && sent {
		// MyGo replaces the previous notification with the same ID.
		delete(n.closers, d.id)
		if closeFn != nil {
			n.closers[d.id] = closeFn
		}
	}
	n.mu.Unlock()
	if outcome == NotifyFallback {
		n.opts.Fallback(opts, err)
	}
	return outcome, err
}

func (n *SystemNotifier) deliver(ctx context.Context, opts *mygo.NotificationOptions, denied bool) (NotifyOutcome, func(), error) {
	fallback := func(reason error) (NotifyOutcome, func(), error) {
		if n.opts.Fallback != nil {
			return NotifyFallback, nil, reason
		}
		if reason != nil {
			return NotifyFailed, nil, reason
		}
		return NotifySuppressed, nil, nil
	}
	outcome := NotifySent
	if n.opts.IsForeground != nil && n.opts.IsForeground() {
		switch n.opts.ForegroundPolicy {
		case ForegroundSuppress:
			return NotifySuppressed, nil, nil
		case ForegroundFallbackOnly:
			return fallback(nil)
		case ForegroundPassive:
			if opts.Level == mygo.NotificationActive {
				opts.Level = mygo.NotificationPassive
				outcome = NotifySentPassive
			}
		}
	}
	if denied {
		return fallback(mygo.ErrNotificationsDenied)
	}
	if !n.opts.Backend.Supported() {
		return fallback(nil)
	}

	var closeFn func()
	var err error
	if backend, ok := n.opts.Backend.(interface {
		ShowContext(context.Context, mygo.NotificationOptions) (func(), error)
	}); ok {
		closeFn, err = backend.ShowContext(ctx, *opts)
	} else {
		closeFn, err = n.opts.Backend.Show(*opts)
	}
	if errors.Is(err, mygo.ErrNotificationsDenied) {
		return fallback(err)
	}
	if err != nil {
		return NotifyFailed, nil, err
	}
	return outcome, closeFn, nil
}

// ResetPermissionDenied clears sticky ErrNotificationsDenied state so a future
// Notify attempts native delivery again (for example after the user updates OS
// settings).
func (n *SystemNotifier) ResetPermissionDenied() {
	n.mu.Lock()
	n.denied = false
	n.mu.Unlock()
}

// Close dismisses a tracked notification by ID if it is still active.
func (n *SystemNotifier) Close(id string) {
	if id == "" {
		return
	}
	var cancel context.CancelFunc
	n.mu.Lock()
	for d := range n.pending {
		if d.id == id {
			cancel = d.cancel
			d.cancel = nil
			break
		}
	}
	fn := n.closers[id]
	delete(n.closers, id)
	n.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if fn != nil {
		fn()
	}
}

// ClearAll dismisses all tracked notifications and clears the backend.
func (n *SystemNotifier) ClearAll() {
	var cancels []context.CancelFunc
	n.mu.Lock()
	for d := range n.pending {
		if d.cancel != nil {
			cancels = append(cancels, d.cancel)
			d.cancel = nil
		}
	}
	clear(n.closers)
	n.mu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
	n.opts.Backend.ClearAll()
}

// OnClick registers a click handler for an exact notification ID.
func (n *SystemNotifier) OnClick(id string, fn func()) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if fn == nil {
		delete(n.clickByID, id)
		return
	}
	n.clickByID[id] = fn
}

// OnClickPrefix registers a click handler matching notification IDs starting
// with prefix (useful for cold-start routing after restart). Longest matching
// prefix wins.
func (n *SystemNotifier) OnClickPrefix(prefix string, fn func(id string)) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if fn == nil {
		delete(n.clickPrefix, prefix)
	} else {
		n.clickPrefix[prefix] = fn
	}
}

// OnDefaultClick registers a fallback click handler when no exact ID or prefix
// handler matches.
func (n *SystemNotifier) OnDefaultClick(fn func(id string)) {
	n.mu.Lock()
	n.clickDefault = fn
	n.mu.Unlock()
}

// HandleClick dispatches a notification click ID (wire to
// mygo.App.OnNotificationClick). Exact ID beats longest matching prefix, which
// beats the default handler. It returns whether a handler was invoked.
func (n *SystemNotifier) HandleClick(id string) bool {
	n.mu.Lock()
	exact := n.clickByID[id]
	handler := n.clickDefault
	longest := -1
	for prefix, fn := range n.clickPrefix {
		if len(prefix) > longest && strings.HasPrefix(id, prefix) {
			longest, handler = len(prefix), fn
		}
	}
	n.mu.Unlock()

	if exact != nil {
		exact()
		return true
	}
	if handler == nil {
		return false
	}
	handler(id)
	return true
}
