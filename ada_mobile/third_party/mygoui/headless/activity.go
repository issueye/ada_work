package headless

import (
	"slices"
	"strconv"
	"time"
	"weak"

	"github.com/egoist/mygo/ui"
)

// NotificationTone classifies the severity or intent of a Notification.
type NotificationTone uint8

const (
	NoticeInfo NotificationTone = iota
	NoticeSuccess
	NoticeWarning
	NoticeError
)

// String returns a lowercase name for the tone.
func (t NotificationTone) String() string {
	switch t {
	case NoticeSuccess:
		return "success"
	case NoticeWarning:
		return "warning"
	case NoticeError:
		return "error"
	default:
		return "info"
	}
}

// NotificationFilter selects which notifications appear in a NotificationCenter.
type NotificationFilter uint8

const (
	NotificationsAll NotificationFilter = iota
	NotificationsUnread
)

// Notification describes a single entry recorded in a NotificationStore.
type Notification struct {
	ID          string
	Group       string
	Title       string
	Description string
	Tone        NotificationTone
	Read        bool
	Timestamp   time.Time
	Action      string
	OnAction    func()
	TaskID      string
}

// NotificationStoreOptions configures a NotificationStore.
type NotificationStoreOptions struct {
	// Limit caps how many notifications are kept in history, evicting the oldest
	// entries first. Zero or negative keeps all entries.
	Limit int
	// Clock supplies timestamps for entries with a zero Timestamp. Defaults to
	// ui.Current().Now when constructed inside a view.
	Clock func() time.Time
	// GroupBy derives the group key for each notification. Defaults to n.Group,
	// falling back to "General" when empty.
	GroupBy func(Notification) string
}

// NotificationEntry is a reactive notification record owned by a NotificationStore.
// Mutable fields live in per-entry signals so toggling Read or updating text keeps
// the row mounted and preserves keyboard focus.
type NotificationEntry struct {
	ID          string
	owner       weak.Pointer[Task]
	group       *ui.Signal[string]
	title       *ui.Signal[string]
	description *ui.Signal[string]
	tone        *ui.Signal[NotificationTone]
	read        *ui.Signal[bool]
	timestamp   *ui.Signal[time.Time]
	action      *ui.Signal[string]
	taskID      *ui.Signal[string]
	onAction    func()
}

// Group reactively returns the entry's group key.
func (e *NotificationEntry) Group() string { return e.group.Get() }

// Title reactively returns the entry's title.
func (e *NotificationEntry) Title() string { return e.title.Get() }

// Description reactively returns the entry's description.
func (e *NotificationEntry) Description() string { return e.description.Get() }

// Tone reactively returns the entry's tone.
func (e *NotificationEntry) Tone() NotificationTone { return e.tone.Get() }

// Read reactively reports whether the entry has been read.
func (e *NotificationEntry) Read() bool { return e.read.Get() }

// Timestamp reactively returns when the entry was recorded.
func (e *NotificationEntry) Timestamp() time.Time { return e.timestamp.Get() }

// Action reactively returns the optional action button label.
func (e *NotificationEntry) Action() string { return e.action.Get() }

// TaskID reactively returns the associated background task ID, if any.
func (e *NotificationEntry) TaskID() string { return e.taskID.Get() }

// Snapshot returns a plain copy of the entry's current fields.
func (e *NotificationEntry) Snapshot() Notification {
	return Notification{
		ID:          e.ID,
		Group:       e.group.Peek(),
		Title:       e.title.Peek(),
		Description: e.description.Peek(),
		Tone:        e.tone.Peek(),
		Read:        e.read.Peek(),
		Timestamp:   e.timestamp.Peek(),
		Action:      e.action.Peek(),
		OnAction:    e.onAction,
		TaskID:      e.taskID.Peek(),
	}
}

// NotificationGroup groups reactive notification entries under a stable Key.
type NotificationGroup struct {
	Key    string
	items  *ui.Signal[[]*NotificationEntry]
	unread *ui.Signal[int]
}

// Items reactively returns the visible entries in this group.
func (g *NotificationGroup) Items() []*NotificationEntry { return g.items.Get() }

// Unread reactively returns the unread count in this group across all history.
func (g *NotificationGroup) Unread() int { return g.unread.Get() }

// NotificationStore manages notification history, grouping, filtering, read state,
// and dismissal on the UI thread using reactive signals.
type NotificationStore struct {
	limit   int
	clock   func() time.Time
	groupBy func(Notification) string
	seq     int

	entries     *ui.Signal[[]*NotificationEntry]
	filtered    *ui.Signal[[]*NotificationEntry]
	groups      *ui.Signal[[]*NotificationGroup]
	groupByKey  map[string]*NotificationGroup
	filter      *ui.Signal[NotificationFilter]
	unreadCount *ui.Signal[int]
	readCount   *ui.Signal[int]
	totalCount  *ui.Signal[int]
}

// NewNotificationStore creates a reactive notification store seeded with initial
// entries (first element is newest). Construct it inside a view so the default
// clock follows the window clock.
func NewNotificationStore(initial []Notification, opts ...NotificationStoreOptions) *NotificationStore {
	if len(opts) > 1 {
		panic("headless: NewNotificationStore takes at most one NotificationStoreOptions")
	}
	var opt NotificationStoreOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	clock := opt.Clock
	if clock == nil {
		win := ui.Current()
		clock = win.Now
	}
	groupBy := opt.GroupBy
	if groupBy == nil {
		groupBy = func(n Notification) string {
			if n.Group != "" {
				return n.Group
			}
			return "General"
		}
	}

	s := &NotificationStore{
		limit:       opt.Limit,
		clock:       clock,
		groupBy:     groupBy,
		entries:     ui.NewSignalFunc[[]*NotificationEntry](nil, nil).OwnedWrite(),
		filtered:    ui.NewSignalFunc[[]*NotificationEntry](nil, nil).OwnedWrite(),
		groups:      ui.NewSignalFunc[[]*NotificationGroup](nil, nil).OwnedWrite(),
		groupByKey:  make(map[string]*NotificationGroup),
		filter:      ui.NewSignal(NotificationsAll).OwnedWrite(),
		unreadCount: ui.NewSignal(0).OwnedWrite(),
		readCount:   ui.NewSignal(0).OwnedWrite(),
		totalCount:  ui.NewSignal(0).OwnedWrite(),
	}
	if len(initial) > 0 {
		list := make([]*NotificationEntry, 0, len(initial))
		// Reserve explicit IDs even when they follow anonymous entries.
		seen := make(map[string]*NotificationEntry, len(initial))
		for _, n := range initial {
			if n.ID != "" {
				seen[n.ID] = nil
			}
		}
		taken := func(id string) bool { _, ok := seen[id]; return ok }
		for _, n := range initial {
			n = s.normalize(n, taken)
			if existing := seen[n.ID]; existing != nil {
				s.updateEntry(existing, n)
				continue
			}
			entry := s.newEntry(n)
			seen[n.ID] = entry
			list = append(list, entry)
		}
		if s.limit > 0 && len(list) > s.limit {
			clear(list[s.limit:])
			list = list[:s.limit]
		}
		s.entries.Set(list)
		s.recompute()
	}
	return s
}

func (s *NotificationStore) normalize(n Notification, taken func(string) bool) Notification {
	if n.ID == "" {
		for {
			s.seq++
			n.ID = "notice-" + strconv.Itoa(s.seq)
			if !taken(n.ID) {
				break
			}
		}
	}
	if n.Timestamp.IsZero() {
		n.Timestamp = s.clock()
	}
	return n
}

func (s *NotificationStore) newEntry(n Notification) *NotificationEntry {
	return &NotificationEntry{
		ID:          n.ID,
		group:       ui.NewSignal(s.groupBy(n)).OwnedWrite(),
		title:       ui.NewSignal(n.Title).OwnedWrite(),
		description: ui.NewSignal(n.Description).OwnedWrite(),
		tone:        ui.NewSignal(n.Tone).OwnedWrite(),
		read:        ui.NewSignal(n.Read).OwnedWrite(),
		timestamp:   ui.NewSignal(n.Timestamp).OwnedWrite(),
		action:      ui.NewSignal(n.Action).OwnedWrite(),
		taskID:      ui.NewSignal(n.TaskID).OwnedWrite(),
		onAction:    n.OnAction,
	}
}

func (s *NotificationStore) updateEntry(e *NotificationEntry, n Notification) {
	e.group.Set(s.groupBy(n))
	e.title.Set(n.Title)
	e.description.Set(n.Description)
	e.tone.Set(n.Tone)
	e.read.Set(n.Read)
	e.timestamp.Set(n.Timestamp)
	e.action.Set(n.Action)
	e.taskID.Set(n.TaskID)
	e.onAction = n.OnAction
}

func (s *NotificationStore) recompute() {
	all := s.entries.Peek()
	filter := s.filter.Peek()
	unread := 0
	read := 0
	filtered := make([]*NotificationEntry, 0, len(all))
	groupOrder := make([]string, 0)
	groupItems := make(map[string][]*NotificationEntry)
	groupUnread := make(map[string]int)

	for _, e := range all {
		isRead := e.read.Peek()
		gKey := e.group.Peek()
		if isRead {
			read++
		} else {
			unread++
			groupUnread[gKey]++
		}
		if filter == NotificationsUnread && isRead {
			continue
		}
		filtered = append(filtered, e)
		if _, exists := groupItems[gKey]; !exists {
			groupOrder = append(groupOrder, gKey)
		}
		groupItems[gKey] = append(groupItems[gKey], e)
	}

	nextGroups := make([]*NotificationGroup, 0, len(groupOrder))
	live := make(map[string]bool, len(groupOrder))
	for _, key := range groupOrder {
		live[key] = true
		g, ok := s.groupByKey[key]
		if !ok {
			g = &NotificationGroup{
				Key:    key,
				items:  ui.NewSignalFunc[[]*NotificationEntry](nil, nil).OwnedWrite(),
				unread: ui.NewSignal(0).OwnedWrite(),
			}
			s.groupByKey[key] = g
		}
		g.items.Set(groupItems[key])
		g.unread.Set(groupUnread[key])
		nextGroups = append(nextGroups, g)
	}
	for key := range s.groupByKey {
		if !live[key] {
			delete(s.groupByKey, key)
		}
	}

	s.totalCount.Set(len(all))
	s.unreadCount.Set(unread)
	s.readCount.Set(read)
	s.filtered.Set(filtered)
	s.groups.Set(nextGroups)
}

// Entries reactively returns all notification entries, newest first.
func (s *NotificationStore) Entries() []*NotificationEntry { return s.entries.Get() }

// Filtered reactively returns entries matching the active filter, newest first.
func (s *NotificationStore) Filtered() []*NotificationEntry { return s.filtered.Get() }

// Groups reactively returns visible groups ordered by their newest visible entry.
func (s *NotificationStore) Groups() []*NotificationGroup { return s.groups.Get() }

// Filter reactively returns the active NotificationFilter.
func (s *NotificationStore) Filter() NotificationFilter { return s.filter.Get() }

// SetFilter updates the active filter and refreshes visible slices.
func (s *NotificationStore) SetFilter(f NotificationFilter) {
	if s.filter.Peek() == f {
		return
	}
	s.filter.Set(f)
	s.recompute()
}

// UnreadCount reactively returns the total number of unread notifications.
func (s *NotificationStore) UnreadCount() int { return s.unreadCount.Get() }

// ReadCount reactively returns the total number of read notifications.
func (s *NotificationStore) ReadCount() int { return s.readCount.Get() }

// TotalCount reactively returns the total number of notifications in history.
func (s *NotificationStore) TotalCount() int { return s.totalCount.Get() }

// Snapshot returns plain copies of all stored notifications, newest first.
func (s *NotificationStore) Snapshot() []Notification {
	all := s.entries.Peek()
	out := make([]Notification, len(all))
	for i, e := range all {
		out[i] = e.Snapshot()
	}
	return out
}

// Add prepends n to history and returns its ID. When an entry with the same ID
// already exists, it is updated in place and moved to the front.
func (s *NotificationStore) Add(n Notification) string {
	return s.add(n, weak.Pointer[Task]{}).ID
}

func (s *NotificationStore) add(n Notification, owner weak.Pointer[Task]) *NotificationEntry {
	cur := s.entries.Peek()
	index := func(id string) int {
		return slices.IndexFunc(cur, func(e *NotificationEntry) bool { return e.ID == id })
	}
	idx := index(n.ID)
	// Task notifications only replace records belonging to the same task.
	if idx >= 0 && owner != (weak.Pointer[Task]{}) && cur[idx].owner != owner {
		n.ID = ""
		idx = -1
	}
	n = s.normalize(n, func(id string) bool { return index(id) >= 0 })
	var next []*NotificationEntry
	if idx >= 0 {
		e := cur[idx]
		s.updateEntry(e, n)
		next = make([]*NotificationEntry, 0, len(cur))
		next = append(next, e)
		next = append(next, cur[:idx]...)
		next = append(next, cur[idx+1:]...)
	} else {
		e := s.newEntry(n)
		next = make([]*NotificationEntry, 0, len(cur)+1)
		next = append(next, e)
		next = append(next, cur...)
	}
	next[0].owner = owner
	if s.limit > 0 && len(next) > s.limit {
		clear(next[s.limit:])
		next = next[:s.limit]
	}
	s.entries.Set(next)
	s.recompute()
	return next[0]
}

// NotifyToast records n in the store and posts a matching native MyGo toast to c.
// Passing a non-zero timeout overrides MyGo's default toast duration.
func (s *NotificationStore) NotifyToast(c *ui.Context, n Notification, timeout ...time.Duration) string {
	id := s.Add(n)
	if c == nil {
		return id
	}
	msg := ui.Toast{
		ID:          id,
		Title:       n.Title,
		Description: n.Description,
		Action:      n.Action,
		OnAction:    n.OnAction,
	}
	if n.Tone == NoticeError {
		msg.Type = "error"
	}
	if len(timeout) > 0 {
		msg.Timeout = timeout[0]
	}
	c.CloseToast(id)
	c.AddToast(msg)
	return id
}

// MarkRead sets the read state for id and reports whether an entry changed.
func (s *NotificationStore) MarkRead(id string, read bool) bool {
	for _, e := range s.entries.Peek() {
		if e.ID == id {
			if e.read.Peek() == read {
				return false
			}
			e.read.Set(read)
			s.recompute()
			return true
		}
	}
	return false
}

// MarkGroupRead marks all unread notifications in group as read.
func (s *NotificationStore) MarkGroupRead(group string) int {
	changed := 0
	for _, e := range s.entries.Peek() {
		if e.group.Peek() == group && !e.read.Peek() {
			e.read.Set(true)
			changed++
		}
	}
	if changed > 0 {
		s.recompute()
	}
	return changed
}

// MarkAllRead marks every unread notification as read and returns how many changed.
func (s *NotificationStore) MarkAllRead() int {
	changed := 0
	for _, e := range s.entries.Peek() {
		if !e.read.Peek() {
			e.read.Set(true)
			changed++
		}
	}
	if changed > 0 {
		s.recompute()
	}
	return changed
}

// Dismiss removes the notification with id from history.
func (s *NotificationStore) Dismiss(id string) bool {
	cur := s.entries.Peek()
	idx := slices.IndexFunc(cur, func(e *NotificationEntry) bool { return e.ID == id })
	if idx < 0 {
		return false
	}
	next := make([]*NotificationEntry, 0, len(cur)-1)
	next = append(next, cur[:idx]...)
	next = append(next, cur[idx+1:]...)
	s.entries.Set(next)
	s.recompute()
	return true
}

// ClearGroup removes all notifications belonging to group.
func (s *NotificationStore) ClearGroup(group string) int {
	cur := s.entries.Peek()
	next := make([]*NotificationEntry, 0, len(cur))
	removed := 0
	for _, e := range cur {
		if e.group.Peek() == group {
			removed++
			continue
		}
		next = append(next, e)
	}
	if removed > 0 {
		s.entries.Set(next)
		s.recompute()
	}
	return removed
}

// ClearRead removes all read notifications and returns how many were removed.
func (s *NotificationStore) ClearRead() int {
	cur := s.entries.Peek()
	next := make([]*NotificationEntry, 0, len(cur))
	removed := 0
	for _, e := range cur {
		if e.read.Peek() {
			removed++
			continue
		}
		next = append(next, e)
	}
	if removed > 0 {
		s.entries.Set(next)
		s.recompute()
	}
	return removed
}

// ClearAll removes every notification from history.
func (s *NotificationStore) ClearAll() {
	if len(s.entries.Peek()) == 0 {
		return
	}
	s.entries.Set(nil)
	s.recompute()
}

// NotificationCenterParts groups composable, unstyled parts of a notification inbox.
type NotificationCenterParts struct {
	Root  ui.Element
	Store *NotificationStore
}

// NotificationCenter creates an unstyled notification region backed by store.
func NotificationCenter(store *NotificationStore, label string) NotificationCenterParts {
	if store == nil {
		panic("headless: NotificationCenter requires a non-nil *NotificationStore")
	}
	if label == "" {
		label = "Notifications"
	}
	return NotificationCenterParts{
		Root:  ui.Column().Role(ui.RoleRegion).Label(label),
		Store: store,
	}
}

type notificationFilterSelection struct{ store *NotificationStore }

func (f notificationFilterSelection) IsSelected(key NotificationFilter) bool {
	return f.store.Filter() == key
}
func (f notificationFilterSelection) Toggle(key NotificationFilter) { f.store.SetFilter(key) }

// FilterGroup binds the toggles directly to the current notification filter.
func (c NotificationCenterParts) FilterGroup(label string) ToggleGroupParts[NotificationFilter] {
	if label == "" {
		label = "Filter notifications"
	}
	return ToggleGroup[NotificationFilter](notificationFilterSelection{c.Store}, label, ui.Horizontal)
}

// MarkAllReadButton returns a button that marks all unread entries as read.
func (c NotificationCenterParts) MarkAllReadButton(label string) ui.Element {
	if label == "" {
		label = "Mark all read"
	}
	return Button(label).
		Disabled(func() bool { return c.Store.UnreadCount() == 0 }).
		OnClick(func() { c.Store.MarkAllRead() })
}

// ClearReadButton returns a button that removes all read entries.
func (c NotificationCenterParts) ClearReadButton(label string) ui.Element {
	if label == "" {
		label = "Clear read"
	}
	return Button(label).
		Disabled(func() bool { return c.Store.ReadCount() == 0 }).
		OnClick(func() { c.Store.ClearRead() })
}

// ClearAllButton returns a button that clears all notification history.
func (c NotificationCenterParts) ClearAllButton(label string) ui.Element {
	if label == "" {
		label = "Clear all"
	}
	return Button(label).
		Disabled(func() bool { return c.Store.TotalCount() == 0 }).
		OnClick(func() { c.Store.ClearAll() })
}

// UnreadStatus returns a polite status element announcing unread counts.
func (c NotificationCenterParts) UnreadStatus(format func(unread int) string) ui.Element {
	if format == nil {
		format = func(unread int) string {
			if unread == 1 {
				return "1 unread"
			}
			return strconv.Itoa(unread) + " unread"
		}
	}
	return ui.Text(func() string {
		return format(c.Store.UnreadCount())
	}).Role(ui.RoleStatus)
}

// Groups renders visible notification groups keyed by group key.
func (c NotificationCenterParts) Groups(render func(NotificationGroupParts)) ui.Element {
	list := ui.Column().Role(ui.RoleList).Label("Notification groups")
	list.Children(func() {
		ui.For(c.Store.Groups, func(g *NotificationGroup) string { return g.Key }, func(g *NotificationGroup) {
			render(NotificationGroupParts{
				Root:  ui.Column().Role(ui.RoleGroup).Label(g.Key),
				Group: g,
				store: c.Store,
			})
		})
	})
	return list
}

// List renders visible notifications flat, newest first, keyed by ID.
func (c NotificationCenterParts) List(render func(NotificationItemParts)) ui.Element {
	list := ui.Column().Role(ui.RoleList).Label("Notification history")
	list.Children(func() {
		ui.For(c.Store.Filtered, func(e *NotificationEntry) string { return e.ID }, func(e *NotificationEntry) {
			render(newNotificationItemParts(e, c.Store))
		})
	})
	return list
}

// Empty renders its children only when no notifications match the current filter.
func (c NotificationCenterParts) Empty(render func()) {
	ui.Show(func() bool { return len(c.Store.Filtered()) == 0 }, render)
}

// NotificationGroupParts groups unstyled parts for one notification group.
type NotificationGroupParts struct {
	Root  ui.Element
	Group *NotificationGroup
	store *NotificationStore
}

// MarkReadButton returns a button that marks all unread entries in this group as read.
func (g NotificationGroupParts) MarkReadButton(label string) ui.Element {
	if label == "" {
		label = "Mark " + g.Group.Key + " read"
	}
	return Button(label).
		Disabled(func() bool { return g.Group.Unread() == 0 }).
		OnClick(func() { g.store.MarkGroupRead(g.Group.Key) })
}

// ClearButton returns a button that removes all entries in this group.
func (g NotificationGroupParts) ClearButton(label string) ui.Element {
	if label == "" {
		label = "Clear " + g.Group.Key
	}
	return Button(label).OnClick(func() { g.store.ClearGroup(g.Group.Key) })
}

// Items renders the group's visible entries keyed by notification ID.
func (g NotificationGroupParts) Items(render func(NotificationItemParts)) ui.Element {
	list := ui.Column().Role(ui.RoleList).Label(g.Group.Key + " notifications")
	list.Children(func() {
		ui.For(g.Group.Items, func(e *NotificationEntry) string { return e.ID }, func(e *NotificationEntry) {
			render(newNotificationItemParts(e, g.store))
		})
	})
	return list
}

// NotificationItemParts groups unstyled parts for a single notification row.
type NotificationItemParts struct {
	Root  ui.Element
	Entry *NotificationEntry
	store *NotificationStore
}

func newNotificationItemParts(e *NotificationEntry, store *NotificationStore) NotificationItemParts {
	return NotificationItemParts{
		Root:  ui.Column().Role(ui.RoleListItem).Label(e.Title),
		Entry: e,
		store: store,
	}
}

// ToggleReadButton returns a button toggling the entry between read and unread.
func (item NotificationItemParts) ToggleReadButton(readLabel, unreadLabel string) ui.Element {
	if readLabel == "" {
		readLabel = "Mark read"
	}
	if unreadLabel == "" {
		unreadLabel = "Mark unread"
	}
	return Button(func() string {
		if item.Entry.Read() {
			return unreadLabel
		}
		return readLabel
	}).OnClick(func() {
		item.store.MarkRead(item.Entry.ID, !item.Entry.read.Peek())
	})
}

// DismissButton returns a button that removes the entry from history.
func (item NotificationItemParts) DismissButton(label string) ui.Element {
	if label == "" {
		label = "Dismiss"
	}
	return Button(label).OnClick(func() { item.store.Dismiss(item.Entry.ID) })
}

// ActionButton returns a button that marks the entry read and invokes its OnAction.
func (item NotificationItemParts) ActionButton(label string) ui.Element {
	onClick := func() {
		item.store.MarkRead(item.Entry.ID, true)
		if item.Entry.onAction != nil {
			item.Entry.onAction()
		}
	}
	if label == "" {
		return Button(item.Entry.Action).OnClick(onClick)
	}
	return Button(label).OnClick(onClick)
}
