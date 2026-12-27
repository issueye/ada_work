package headless

import (
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
)

// PickerPopup binds a value summary and an accessible trigger to a popover.
type PickerPopup struct {
	Trigger ui.Element
	Summary *ui.Memo[string]
	popup   PopoverParts
}

func pickerPopup(label string, summary *ui.Memo[string], role ui.AccessRole) PickerPopup {
	popup := Popover(ui.NewSignal(false), PopoverOptions{Placement: ui.Placement{Offset: 6}})
	trigger := popup.Trigger(label).Role(role).Value(summary).Expanded(popup.Open())
	trigger.OnKey(func(k ui.KeyEvent) bool {
		if k.Mods != 0 || (k.Key != ui.KeyDown && k.Key != ui.KeyEnter && k.Key != ui.KeySpace) {
			return false
		}
		if role == ui.RoleColorWell && k.Key != ui.KeyDown {
			return false
		}
		popup.SetOpen(true)
		return true
	})
	return PickerPopup{Trigger: trigger, Summary: summary, popup: popup}
}

func (p PickerPopup) Open() bool                      { return p.popup.Open().Get() }
func (p PickerPopup) Attach(content func(ui.Element)) { p.popup.Attach(p.Trigger, content) }
func (p PickerPopup) Close() {
	p.popup.SetOpen(false)
	p.Trigger.Focus()
}

type DatePickerParts struct {
	PickerPopup
	date    *ui.Signal[time.Time]
	options CalendarOptions
}

// DatePicker defers changes until a day is chosen in the popup.
func DatePicker(date *ui.Signal[time.Time], label string, options ...CalendarOptions) DatePickerParts {
	window := ui.Current()
	summary := ui.NewMemo(func() string {
		d := date.Get()
		if d.IsZero() {
			return "Pick a date"
		}
		_, loc := calLocale(window)
		return i18n.FormatDate(loc, d, i18n.DateOptions{Skeleton: "yMd"})
	})

	return DatePickerParts{pickerPopup(label, summary, ui.RolePopUpButton), date, calendarOptions(options)}
}

// Calendar mounts the focused grid inside Attach.
func (p DatePickerParts) Calendar() *CalendarParts {
	cal := calendar(p.date, "", true, p.options)
	cal.OnChoose = func(time.Time) { p.Close() }
	cal.Root.Focus()
	return cal
}

func (p DatePickerParts) Clear() {
	p.date.Set(time.Time{})
	p.Close()
}

func (p DatePickerParts) Today() {
	now := ui.Current().Now()
	if p.options.disabled(now) {
		return
	}
	if old := p.date.Peek(); !old.IsZero() {
		target := calDayNumber(now)
		now = calWithDay(old, now)
		if calDayNumber(now) != target {
			return
		}
	}
	p.date.Set(now)
	p.Close()
}

type DateRangePickerParts struct {
	PickerPopup
	period  *ui.Signal[ui.DateRange]
	options CalendarOptions
}

// DateRangePicker commits a range after both endpoints have been picked.
func DateRangePicker(period *ui.Signal[ui.DateRange], label string, options ...CalendarOptions) DateRangePickerParts {
	window := ui.Current()

	summary := ui.NewMemo(func() string {
		lo, hi, ok := calRangeDays(period.Get())
		if !ok {
			return "Choose dates"
		}
		_, loc := calLocale(window)
		return i18n.FormatDateRange(loc, calDayOf(lo), calDayOf(hi), i18n.DateOptions{Skeleton: "yMd"})
	})

	return DateRangePickerParts{pickerPopup(label, summary, ui.RolePopUpButton), period, calendarOptions(options)}
}

func (p DateRangePickerParts) Calendar() *RangeCalendarParts {
	cal := rangeCalendar(p.period, "", p.Close, p.options)
	cal.OnChoose = func(ui.DateRange) { p.Close() }
	cal.Root.Focus()
	return cal
}

// Choose applies a preset and restores focus to the trigger.
func (p DateRangePickerParts) Choose(period ui.DateRange) {
	if p.options.disabled(period.Start) || p.options.disabled(period.End) {
		return
	}
	p.period.Set(period)
	p.Close()
}

func (p DateRangePickerParts) Clear() { p.Choose(ui.DateRange{}) }

// Days counts inclusive civil dates even across daylight saving transitions.
func (p DateRangePickerParts) Days() int {
	lo, hi, ok := calRangeDays(p.period.Get())
	if !ok {
		return 0
	}
	return int(hi - lo + 1)
}

// TimePickerParts uses MyGo's regional clock segments for keyboard and touch editing.
type TimePickerParts struct {
	Input ui.Element
	clock *ui.Signal[time.Time]
}

func TimePicker(clock *ui.Signal[time.Time], label string) TimePickerParts {
	input := ui.TimeInput(clock)
	if label != "" {
		input.Label(label)
	}
	return TimePickerParts{input, clock}
}

// Preset applies a wall time on the selected day in the same location.
func (p TimePickerParts) Preset(label string, hour, minute int) ui.Element {
	if hour < 0 || hour > 23 || minute < 0 || minute > 59 {
		panic("headless.TimePicker: invalid wall time")
	}
	return Button(label).Checked(func() bool {
		t := p.clock.Get()
		return t.Hour() == hour && t.Minute() == minute
	}).OnClick(func() {
		t := p.clock.Peek()
		p.clock.Set(time.Date(t.Year(), t.Month(), t.Day(), hour, minute, t.Second(), t.Nanosecond(), t.Location()))
	})
}
