package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// entry is one line of the ledger: what was spent, on what, and when.
type entry struct {
	ID    int       `json:"id"`
	Note  string    `json:"note"`
	Cents int64     `json:"cents"`
	Cat   int       `json:"cat"`
	At    time.Time `json:"at"`
}

// category groups the entries, with a color the screens share.
type category struct {
	Name  string
	Color ui.Color
}

var categories = []category{
	{"餐饮", ui.Hex("#f97316")},
	{"交通", ui.Hex("#3b82f6")},
	{"购物", ui.Hex("#a855f7")},
	{"娱乐", ui.Hex("#ec4899")},
	{"居家", ui.Hex("#14b8a6")},
	{"其他", ui.Hex("#64748b")},
}

// budgetCents is what the month may spend, for the progress on the summary.
const budgetCents int64 = 300000 // ¥3,000.00

func (a *app) categoryAt(i int) category {
	if i < 0 || i >= len(categories) {
		return categories[len(categories)-1]
	}
	return categories[i]
}

// add records an entry and keeps it on disk.
func (a *app) add(e entry) {
	a.nextID++
	e.ID = a.nextID
	if e.At.IsZero() {
		e.At = time.Now()
	}
	a.entries = append(a.entries, e)
	a.save()
}

func (a *app) remove(id int) {
	out := a.entries[:0]
	for _, e := range a.entries {
		if e.ID != id {
			out = append(out, e)
		}
	}
	a.entries = out
	a.save()
}

func (a *app) findEntry(id int) (entry, bool) {
	for _, e := range a.entries {
		if e.ID == id {
			return e, true
		}
	}
	return entry{}, false
}

// monthEntries are the entries of the month that is now.
func (a *app) monthEntries() []entry {
	now := time.Now()
	var out []entry
	for _, e := range a.entries {
		if e.At.Year() == now.Year() && e.At.Month() == now.Month() {
			out = append(out, e)
		}
	}
	return out
}

func (a *app) monthSpent() int64 {
	var sum int64
	for _, e := range a.monthEntries() {
		sum += e.Cents
	}
	return sum
}

// weekEntryCount is how many entries the last seven days hold.
func (a *app) weekEntryCount() int {
	now := time.Now()
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).AddDate(0, 0, -6)
	n := 0
	for _, e := range a.entries {
		if !e.At.Before(start) {
			n++
		}
	}
	return n
}

// dayTotal is how much a day of the last week spent.
type dayTotal struct {
	Label string // 一, 二, …, 日
	Day   time.Time
	Cents int64
}

// lastWeek totals the seven days ending today, oldest first.
func (a *app) lastWeek() []dayTotal {
	now := time.Now()
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).AddDate(0, 0, -6)
	out := make([]dayTotal, 7)
	monday := []string{"日", "一", "二", "三", "四", "五", "六"}
	for i := range out {
		d := start.AddDate(0, 0, i)
		out[i] = dayTotal{Label: monday[int(d.Weekday())], Day: d}
	}
	for _, e := range a.entries {
		at := time.Date(e.At.Year(), e.At.Month(), e.At.Day(), 0, 0, 0, 0, e.At.Location())
		days := int(at.Sub(start).Hours() / 24)
		if at.Before(start) || days < 0 || days >= 7 {
			continue
		}
		out[days].Cents += e.Cents
	}
	return out
}

// categoryTotal is what one category took of the month.
type categoryTotal struct {
	Cat   category
	Cents int64
}

func (a *app) categoryTotals() []categoryTotal {
	totals := make([]categoryTotal, len(categories))
	for i, c := range categories {
		totals[i] = categoryTotal{Cat: c}
	}
	for _, e := range a.monthEntries() {
		i := max(0, min(e.Cat, len(totals)-1))
		totals[i].Cents += e.Cents
	}
	sort.SliceStable(totals, func(i, j int) bool { return totals[i].Cents > totals[j].Cents })
	return totals
}

// dayGroup is a day's entries, as the ledger lists them.
type dayGroup struct {
	Label   string
	Entries []entry
	Cents   int64
}

func (a *app) dayGroups() []dayGroup {
	sorted := append([]entry(nil), a.entries...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].At.After(sorted[j].At) })
	var groups []dayGroup
	for _, e := range sorted {
		label := dayLabel(e.At)
		if len(groups) > 0 && groups[len(groups)-1].Label == label {
			g := &groups[len(groups)-1]
			g.Entries = append(g.Entries, e)
			g.Cents += e.Cents
			continue
		}
		groups = append(groups, dayGroup{Label: label, Entries: []entry{e}, Cents: e.Cents})
	}
	return groups
}

func dayLabel(at time.Time) string {
	now := time.Now()
	y, m, d := at.Date()
	ny, nm, nd := now.Date()
	switch {
	case y == ny && m == nm && d == nd:
		return "今天"
	case time.Date(y, m, d, 0, 0, 0, 0, at.Location()).AddDate(0, 0, 1).Equal(
		time.Date(ny, nm, nd, 0, 0, 0, 0, now.Location())):
		return "昨天"
	}
	if y == ny {
		return at.Format("1月2日")
	}
	return at.Format("2006年1月2日")
}

// money writes cents as the app shows money: ¥1,234.50.
func money(cents int64) string {
	neg := cents < 0
	if neg {
		cents = -cents
	}
	yuan := cents / 100
	rest := cents % 100
	digits := fmt.Sprintf("%d", yuan)
	var b strings.Builder
	for i, d := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(d)
	}
	s := "¥" + b.String() + fmt.Sprintf(".%02d", rest)
	if neg {
		s = "-" + s
	}
	return s
}

// parseMoney reads what the amount field holds, in cents.
func parseMoney(s string) (int64, bool) {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, "¥", "")
	s = strings.ReplaceAll(s, ",", "")
	s = strings.ReplaceAll(s, "，", "")
	s = strings.ReplaceAll(s, "。", ".")
	if s == "" {
		return 0, false
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || f <= 0 || math.IsInf(f, 0) {
		return 0, false
	}
	return int64(math.Round(f * 100)), true
}

// storage: the entries live in the app's user data directory as JSON,
// so that the demo keeps its data between runs.

func entryFile() string {
	dir, err := mygo.App.Path(mygo.PathUserData)
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "entries.json")
}

func (a *app) load() {
	path := entryFile()
	if path == "" {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var saved []entry
	if err := json.Unmarshal(data, &saved); err != nil {
		return
	}
	a.entries = saved
	for _, e := range saved {
		if e.ID >= a.nextID {
			a.nextID = e.ID
		}
	}
}

func (a *app) save() {
	// Tests run the view without an app, so there is nowhere to write.
	if !mygo.App.IsReady() {
		return
	}
	path := entryFile()
	if path == "" {
		return
	}
	data, err := json.MarshalIndent(a.entries, "", "  ")
	if err != nil {
		return
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return
	}
	_ = os.Rename(tmp, path)
}

// sample fills the demo with a week of plausible spending.
func (a *app) sample(now time.Time) {
	at := func(daysAgo, hour, min int) time.Time {
		d := now.AddDate(0, 0, -daysAgo)
		return time.Date(d.Year(), d.Month(), d.Day(), hour, min, 0, 0, d.Location())
	}
	a.entries = nil
	a.nextID = 0
	for _, e := range []entry{
		{Note: "早餐 · 豆浆油条", Cents: 1250, Cat: 0, At: at(0, 8, 12)},
		{Note: "地铁通勤", Cents: 600, Cat: 1, At: at(0, 9, 5)},
		{Note: "手冲咖啡", Cents: 3200, Cat: 0, At: at(0, 15, 40)},
		{Note: "菜市场", Cents: 4650, Cat: 4, At: at(1, 10, 20)},
		{Note: "电影票", Cents: 8800, Cat: 3, At: at(1, 19, 30)},
		{Note: "打车回家", Cents: 3600, Cat: 1, At: at(2, 22, 10)},
		{Note: "书店 · 两本小说", Cents: 11000, Cat: 2, At: at(3, 16, 5)},
		{Note: "午饭 · 牛肉面", Cents: 2800, Cat: 0, At: at(4, 12, 30)},
		{Note: "洗衣液和纸巾", Cents: 3250, Cat: 4, At: at(5, 20, 15)},
		{Note: "博物馆门票", Cents: 5000, Cat: 3, At: at(6, 14, 0)},
	} {
		a.add(e)
	}
}
