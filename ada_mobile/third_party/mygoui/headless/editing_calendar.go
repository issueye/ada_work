package headless

import (
	"strconv"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
)

const (
	MaxCalendarMonths       = 3
	noCalendarDay     int64 = -1 << 62
)

func calDayNumber(t time.Time) int64 {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Unix() / 86400
}

func calDayOf(n int64) time.Time {
	return time.Unix(n*86400, 0).UTC()
}

func calWithDay(orig, day time.Time) time.Time {
	loc := orig.Location()
	if orig.IsZero() {
		loc = time.Local
	}
	y, m, d := day.Date()
	local := time.Date(y, m, d, orig.Hour(), orig.Minute(), orig.Second(), orig.Nanosecond(), loc)
	// A jump at midnight can put a nonexistent local time on the previous
	// day. Use the transition instant if it starts the requested day.
	if calDayNumber(local) < calDayNumber(day) {
		_, end := local.ZoneBounds()
		if calDayNumber(end) == calDayNumber(day) {
			return end
		}
	}
	return local
}

func calMonthOf(t time.Time) int64 {
	y, m, _ := t.Date()
	return int64(y)*12 + int64(m-1)
}

func calFirstOf(m int64) time.Time {
	y, mo := m/12, m%12
	if mo < 0 {
		y, mo = y-1, mo+12
	}
	return time.Date(int(y), time.Month(mo+1), 1, 0, 0, 0, 0, time.UTC)
}

func calMonthsAway(cur time.Time, delta int) time.Time {
	last := time.Date(cur.Year(), cur.Month()+time.Month(delta)+1, 0, 0, 0, 0, 0, time.UTC)
	return time.Date(last.Year(), last.Month(), min(cur.Day(), last.Day()), 0, 0, 0, 0, time.UTC)
}

func calLocale(window *ui.Context) (i18n.Region, string) {
	region := window.Region().Get()
	loc := region.Locale
	if loc == "" {
		loc = "en"
	}
	return region, loc
}

func calRangeDays(r ui.DateRange) (lo, hi int64, ok bool) {
	switch {
	case r.IsZero():
		return 0, 0, false
	case r.Start.IsZero():
		n := calDayNumber(r.End)
		return n, n, true
	case r.End.IsZero():
		n := calDayNumber(r.Start)
		return n, n, true
	default:
		lo, hi = calDayNumber(r.Start), calDayNumber(r.End)
		return min(lo, hi), max(lo, hi), true
	}
}

func calRangeEnd(old time.Time, n int64) time.Time {
	d := calDayOf(n)
	return calWithDay(old, d)
}

func bindCalendarKeys(grid ui.Element, cursor *ui.Signal[time.Time], move, choose func(time.Time), escape func() bool) {
	grid.OnKey(func(k ui.KeyEvent) bool {
		if k.Mods == ui.Shift && (k.Key == ui.KeyPageUp || k.Key == ui.KeyPageDown) {
			if k.Key == ui.KeyPageUp {
				move(calMonthsAway(cursor.Peek(), -12))
			} else {
				move(calMonthsAway(cursor.Peek(), 12))
			}
			return true
		}
		if k.Mods != 0 {
			return false
		}
		cur := calDayOf(calDayNumber(cursor.Peek()))
		switch logicalKey(grid, k.Key) {
		case ui.KeyLeft:
			move(cur.AddDate(0, 0, -1))
		case ui.KeyRight:
			move(cur.AddDate(0, 0, 1))
		case ui.KeyUp:
			move(cur.AddDate(0, 0, -7))
		case ui.KeyDown:
			move(cur.AddDate(0, 0, 7))
		case ui.KeyPageUp:
			move(calMonthsAway(cur, -1))
		case ui.KeyPageDown:
			move(calMonthsAway(cur, 1))
		case ui.KeyHome:
			move(time.Date(cur.Year(), cur.Month(), 1, cur.Hour(), cur.Minute(), cur.Second(), cur.Nanosecond(), cur.Location()))
		case ui.KeyEnd:
			move(time.Date(cur.Year(), cur.Month()+1, 0, cur.Hour(), cur.Minute(), cur.Second(), cur.Nanosecond(), cur.Location()))
		case ui.KeyEnter, ui.KeySpace:
			choose(cur)
		case ui.KeyEscape:
			return escape != nil && escape()
		default:
			return false
		}
		return true
	})
}

// CalendarDay describes a visible grid slot, including a provisional range.
type CalendarDay struct {
	Date                                             time.Time
	InMonth, IsToday, IsEndpoint, AtCursor, Disabled bool
	InRange, RangeLeft, RangeRight, HideOutside      bool
}

// CalendarGrid shares navigation and localized day buttons between both calendars.
type CalendarGrid struct {
	Root                  ui.Element
	Title                 func() string
	Previous, Today, Next func()
	first                 func() int64
	state                 func(col int, day, month int64) CalendarDay
	click                 func(int64)
	hover                 func(int64)
}

type CalendarMonth struct {
	Title   func() string
	Weekday func(int) string
	Cell    func(offset int) CalendarCell
}

type CalendarCell struct {
	State  func() CalendarDay
	Button func() ui.Element
	Number func() string
}

// Month builds a reactive page. Cell offsets run from 0 to 41 in row order.
func (grid CalendarGrid) Month(index int) CalendarMonth {
	window := ui.Current()
	monthVal := func() int64 { return grid.first() + int64(index) }
	monthStart := ui.NewMemo(func() int64 {
		region, _ := calLocale(window)
		first := calFirstOf(monthVal())
		return calDayNumber(first) - int64((int(first.Weekday())-int(region.FirstWeekday)+7)%7)
	})

	return CalendarMonth{
		Title: func() string {
			_, loc := calLocale(window)
			return i18n.FormatDate(loc, calFirstOf(monthVal()), i18n.DateOptions{Skeleton: "yMMMM"})
		},
		Weekday: func(idx int) string {
			region, loc := calLocale(window)
			return i18n.Weekdays(loc, i18n.Short, true)[(int(region.FirstWeekday)+idx)%7]
		},
		Cell: func(offset int) CalendarCell {
			day := func() int64 { return monthStart.Get() + int64(offset) }
			state := ui.NewMemo(func() CalendarDay { return grid.state(offset%7, day(), monthVal()) }).Get
			return CalendarCell{
				State:  state,
				Number: func() string { return strconv.Itoa(state().Date.Day()) },
				Button: func() ui.Element {
					btn := Button(func() string {
						_, loc := calLocale(window)
						return i18n.FormatDate(loc, state().Date, i18n.DateOptions{Skeleton: "yMMMMd"})
					}).Hidden(func() bool { d := state(); return d.HideOutside && !d.InMonth }).
						Disabled(func() bool { return state().Disabled }).
						Checked(func() bool { return state().IsEndpoint }).
						OnClick(func() { grid.click(day()) })
					if grid.hover != nil {
						btn.OnHover(func(in bool) {
							if in {
								grid.hover(day())
							}
						})
					}
					return btn
				},
			}
		},
	}
}

type CalendarParts struct {
	CalendarGrid
	browse   *ui.Signal[bool]
	OnChoose func(time.Time)
}

// Browse defers changes until a day is explicitly chosen.
func (c *CalendarParts) Browse() { c.browse.Set(true) }

// CalendarOptions controls which civil days can be selected. DisabledDay
// receives the local calendar date at midnight UTC. Disabled days remain
// browsable by keyboard. For ranges the rule applies to both endpoints.
type CalendarOptions struct {
	DisabledDay func(time.Time) bool
}

func calendarOptions(options []CalendarOptions) CalendarOptions {
	if len(options) > 1 {
		panic("headless: expected at most one CalendarOptions")
	}
	if len(options) == 1 {
		return options[0]
	}
	return CalendarOptions{}
}

func (o CalendarOptions) disabled(day time.Time) bool {
	return o.DisabledDay != nil && !day.IsZero() && o.DisabledDay(calDayOf(calDayNumber(day)))
}

// Calendar moves the selected civil day while retaining the clock and location.
func Calendar(date *ui.Signal[time.Time], label string, options ...CalendarOptions) *CalendarParts {
	return calendar(date, label, false, calendarOptions(options))
}

func calendar(date *ui.Signal[time.Time], label string, browseOnly bool, options CalendarOptions) *CalendarParts {
	window := ui.Current()
	initial := date.Peek()
	if initial.IsZero() {
		initial = window.Now()
	}
	cursor := ui.NewSignal(initial)

	shownMonth := ui.NewMemo(func() int64 { return calMonthOf(cursor.Get()) })
	browse := ui.NewSignal(browseOnly).OwnedWrite()
	cal := &CalendarParts{browse: browse}
	ui.Watch(date.Get, func(next, _ time.Time) {
		if next.IsZero() {
			return
		}
		cursor.Set(next)
	})

	selectDay := func(day time.Time) (time.Time, bool) {
		target := calDayNumber(day)
		previous := date.Peek()
		if previous.IsZero() {
			previous = initial
		}
		day = calWithDay(previous, day)
		if calDayNumber(day) != target {
			return time.Time{}, false
		}
		date.Set(day)
		cursor.Set(day)
		return day, true
	}
	move := func(next time.Time) {
		if browse.Peek() || options.disabled(next) {
			cursor.Set(next)
			return
		}
		selectDay(next)
	}
	choose := func(day time.Time) {
		if options.disabled(day) {
			return
		}
		next, ok := selectDay(day)
		if ok && cal.OnChoose != nil {
			cal.OnChoose(next)
		}
	}

	today := calDayNumber(window.Now())
	chosenDay := ui.NewMemo(func() int64 {
		d := date.Get()
		if d.IsZero() {
			return noCalendarDay
		}
		return calDayNumber(d)
	})
	cursorDay := ui.NewMemo(func() int64 { return calDayNumber(cursor.Get()) })

	title := func() string {
		_, loc := calLocale(window)
		return i18n.FormatDate(loc, calFirstOf(shownMonth.Get()), i18n.DateOptions{Skeleton: "yMMMM"})
	}
	grid := ui.Column().Focusable().Role(ui.RoleTable)
	if label != "" {
		grid.Label(label)
	} else {
		grid.Label(title)
	}
	bindCalendarKeys(grid, cursor, move, choose, nil)

	cal.CalendarGrid = CalendarGrid{Root: grid, Title: title, first: shownMonth.Get,
		Previous: func() { move(calMonthsAway(cursor.Peek(), -1)) },
		Next:     func() { move(calMonthsAway(cursor.Peek(), 1)) },
		Today: func() {
			now := window.Now()
			if browse.Peek() {
				move(now)
			} else {
				choose(now)
			}
		},
		state: func(col int, day, curMonth int64) CalendarDay {
			return CalendarDay{
				Date:       calDayOf(day),
				InMonth:    calMonthOf(calDayOf(day)) == curMonth,
				IsToday:    day == today,
				IsEndpoint: day == chosenDay.Get(),
				Disabled:   options.disabled(calDayOf(day)),
				AtCursor:   (browse.Get() || options.DisabledDay != nil) && day == cursorDay.Get(),
			}
		},

		click: func(day int64) { choose(calDayOf(day)) },
	}
	return cal
}

type RangeCalendarParts struct {
	CalendarGrid
	months   *ui.Signal[int]
	OnChoose func(ui.DateRange)
}

func (c *RangeCalendarParts) MonthCount() int { return c.months.Get() }
func (c *RangeCalendarParts) Months(n int)    { c.months.Set(min(max(n, 1), MaxCalendarMonths)) }

// RangeCalendar previews the span from the first pick until a second pick or Escape.
func RangeCalendar(period *ui.Signal[ui.DateRange], label string, options ...CalendarOptions) *RangeCalendarParts {
	return rangeCalendar(period, label, nil, calendarOptions(options))
}

func rangeCalendar(period *ui.Signal[ui.DateRange], label string, onDismiss func(), options CalendarOptions) *RangeCalendarParts {
	window := ui.Current()
	monthsSig := ui.NewSignal(1).OwnedWrite()
	rc := &RangeCalendarParts{months: monthsSig}
	at := period.Peek().Start
	if at.IsZero() {
		at = period.Peek().End
	}
	if at.IsZero() {
		at = window.Now()
	}
	cursor := ui.NewSignal(at)
	firstMonth := ui.NewSignal(calMonthOf(at))
	anchor := ui.NewSignal(noCalendarDay)
	var pending *ui.DateRange

	ui.Watch(period.Get, func(next, _ ui.DateRange) {
		if pending != nil && next == *pending {
			pending = nil
			return
		}
		pending = nil
		anchor.Set(noCalendarDay)
		if lo, _, ok := calRangeDays(next); ok {
			d := calDayOf(lo)
			cursor.Set(d)
			firstMonth.Set(calMonthOf(d))
		}
	})

	cursorDay := ui.NewMemo(func() int64 { return calDayNumber(cursor.Get()) })
	span := ui.NewMemo(func() [2]int64 {
		if a := anchor.Get(); a != noCalendarDay {
			n := cursorDay.Get()
			return [2]int64{min(a, n), max(a, n)}
		}
		if lo, hi, ok := calRangeDays(period.Get()); ok {
			return [2]int64{lo, hi}
		}
		return [2]int64{noCalendarDay, noCalendarDay}
	})

	moveCursor := func(next time.Time) {
		cursor.Set(next)
		m := calMonthOf(next)
		n := int64(monthsSig.Peek())
		f := firstMonth.Peek()
		if m < f {
			firstMonth.Set(m - n + 1)
		} else if m >= f+n {
			firstMonth.Set(m)
		}
	}

	pageBy := func(delta int) {
		n := monthsSig.Peek()
		firstMonth.Set(firstMonth.Peek() + int64(delta*n))
		cursor.Set(calMonthsAway(cursor.Peek(), delta*n))
	}

	pick := func(n int64) {
		if options.disabled(calDayOf(n)) {
			return
		}
		a := anchor.Peek()
		if a == noCalendarDay || options.disabled(calDayOf(a)) {
			anchor.Set(n)
			return
		}
		old := period.Peek()
		next := ui.DateRange{Start: calRangeEnd(old.Start, min(a, n)), End: calRangeEnd(old.End, max(a, n))}
		if calDayNumber(next.Start) != min(a, n) || calDayNumber(next.End) != max(a, n) {
			return
		}
		if next != old {
			pending = &next
		}
		anchor.Set(noCalendarDay)
		period.Set(next)
		if rc.OnChoose != nil {
			rc.OnChoose(next)
		}
	}

	escape := func() bool {
		if anchor.Peek() == noCalendarDay {
			if onDismiss != nil {
				onDismiss()
				return true
			}
			return false
		}
		anchor.Set(noCalendarDay)
		return true
	}

	title := func() string {
		_, loc := calLocale(window)
		n := monthsSig.Get()
		f := firstMonth.Get()
		if n == 1 {
			return i18n.FormatDate(loc, calFirstOf(f), i18n.DateOptions{Skeleton: "yMMMM"})
		}
		return i18n.FormatDateRange(loc, calFirstOf(f), calFirstOf(f+int64(n-1)), i18n.DateOptions{Skeleton: "yMMMM"})
	}

	today := calDayNumber(window.Now())
	grid := ui.Column().Focusable().Role(ui.RoleGroup)
	if label != "" {
		grid.Label(label)
	} else {
		grid.Label(title)
	}
	bindCalendarKeys(grid, cursor, moveCursor, func(d time.Time) { pick(calDayNumber(d)) }, escape)

	rc.CalendarGrid = CalendarGrid{Root: grid, Title: title, first: firstMonth.Get,
		Previous: func() { pageBy(-1) }, Next: func() { pageBy(1) }, Today: func() { moveCursor(window.Now()) },
		state: func(col int, day, curMonth int64) CalendarDay {
			s := span.Get()
			inRange := s[0] != noCalendarDay && day >= s[0] && day <= s[1]
			d := calDayOf(day)
			inMonth := calMonthOf(d) == curMonth
			rangeLeft := inRange && (day == s[0] || col == 0 || d.Day() == 1)
			rangeRight := inRange && (day == s[1] || col == 6 || calDayOf(day+1).Day() == 1)
			return CalendarDay{
				Date:        d,
				InMonth:     inMonth,
				IsToday:     day == today,
				IsEndpoint:  s[0] != noCalendarDay && (day == s[0] || day == s[1]),
				InRange:     inRange && s[0] != s[1],
				RangeLeft:   rangeLeft,
				RangeRight:  rangeRight,
				AtCursor:    day == cursorDay.Get(),
				HideOutside: true,
				Disabled:    options.disabled(d),
			}
		},

		click: func(day int64) {
			cursor.Set(calDayOf(day))
			pick(day)
		},

		hover: func(day int64) {
			if anchor.Peek() != noCalendarDay {
				cursor.Set(calDayOf(day))
			}
		},
	}
	return rc
}
