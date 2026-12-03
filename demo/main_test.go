package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// The view runs without a window in tests, which click and type as a
// finger would.
func TestAddAndDeleteEntry(t *testing.T) {
	a := newApp()
	a.haptics = false
	a.sample(time.Now())
	before := len(a.entries)
	beforeSpent := a.monthSpent()

	tt := ui.NewTester(a.view, 400, 820)
	if err := tt.Click("记一笔"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)

	if err := tt.Click("金额"); err != nil {
		t.Fatal(err)
	}
	tt.Type("36.5")
	if err := tt.Click("备注"); err != nil {
		t.Fatal(err)
	}
	tt.Type("测试记录")
	if err := tt.Click("保存"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)

	if len(a.entries) != before+1 {
		t.Fatalf("%d entries after saving, want %d", len(a.entries), before+1)
	}
	last := a.entries[len(a.entries)-1]
	if last.Cents != 3650 || last.Note != "测试记录" {
		t.Errorf("saved %+v, want ¥36.50 测试记录", last)
	}
	if got := a.monthSpent(); got != beforeSpent+3650 {
		t.Errorf("month spent %d, want %d", got, beforeSpent+3650)
	}
	if !tt.HasText("¥36.50") {
		t.Errorf("the ledger does not show the new entry: %q", tt.Texts())
	}

	// Tap the entry to see it, then delete it from its sheet.
	if err := tt.Click("测试记录"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if err := tt.Click("删除这条记录"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)

	if len(a.entries) != before {
		t.Fatalf("%d entries after deleting, want %d", len(a.entries), before)
	}
	if tt.HasText("¥36.50") {
		t.Errorf("the ledger still shows the deleted entry: %q", tt.Texts())
	}
}

// The tabs switch, and the ledger keeps what it was told.
func TestTabsAndCategories(t *testing.T) {
	a := newApp()
	a.haptics = false
	a.sample(time.Now())
	tt := ui.NewTester(a.view, 400, 820)

	if err := tt.Click("统计"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("近 7 天") {
		t.Errorf("the stats screen did not show: %q", tt.Texts())
	}
	if err := tt.Click("我的"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("跟随系统") {
		t.Errorf("the settings did not show: %q", tt.Texts())
	}
	if !tt.HasText("测试网络访问") {
		t.Errorf("the network section did not show: %q", tt.Texts())
	}
	if err := tt.Click("深色"); err != nil {
		t.Fatal(err)
	}
	if a.appearance != 2 {
		t.Errorf("appearance %d after choosing 深色, want 2", a.appearance)
	}
}

// Money is written and read back as the app shows it.
func TestMoney(t *testing.T) {
	for _, tc := range []struct {
		cents int64
		text  string
	}{{0, "¥0.00"}, {5, "¥0.05"}, {123456, "¥1,234.56"}, {300000, "¥3,000.00"}} {
		if got := money(tc.cents); got != tc.text {
			t.Errorf("money(%d) = %q, want %q", tc.cents, got, tc.text)
		}
	}
	for _, tc := range []struct {
		in   string
		want int64
		ok   bool
	}{{"36.5", 3650, true}, {"¥1,234.56", 123456, true}, {"", 0, false}, {"abc", 0, false}, {"0", 0, false}} {
		got, ok := parseMoney(tc.in)
		if got != tc.want || ok != tc.ok {
			t.Errorf("parseMoney(%q) = %d, %v; want %d, %v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}
