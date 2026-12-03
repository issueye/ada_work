package main

import (
	"log"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/mobile"
)

// app is the state of every screen. The view builds the interface from it
// on the main thread, whenever the window needs a frame.
type app struct {
	win     *mygo.Window
	tabs    []mobile.BarButton
	tab     int
	titles  []string
	entries []entry
	nextID  int

	// The sheets: adding an entry, looking at one, and confirming what
	// empties the ledger.
	addOpen      bool
	detailOpen   bool
	detailID     int
	confirmClear bool
	confirmReset bool

	// What the add sheet holds while it is open.
	amount string
	note   string
	cat    int

	// Appearance: 0 follows the system, 1 is light, 2 is dark.
	appearance int
	// haptics off keeps the demo silent in tests.
	haptics bool
	// The network section of 我的.
	net netState
}

func newApp() *app {
	return &app{
		titles:  []string{"小样", "统计", "我的"},
		haptics: true,
		tabs: []mobile.BarButton{
			{Label: "明细", Icon: ledgerIcon},
			{Label: "统计", Icon: statsIcon},
			{Label: "我的", Icon: meIcon},
		},
	}
}

// theme applies the chosen appearance. Following the system is the default
// already, so it leaves the frame's theme alone.
func (a *app) theme(c *ui.Context) {
	switch a.appearance {
	case 1:
		c.SetTheme(ui.LightTheme())
	case 2:
		c.SetTheme(ui.DarkTheme())
	}
}

// tap plays the feel of an action, unless the demo is in tests.
func (a *app) tap(fn func()) {
	if a.haptics {
		fn()
	}
}

func (a *app) view(c *ui.Context) {
	a.theme(c)
	ui.Column(c).Fill().Background(c.Theme().Background).Children(func() {
		mobile.TopBar(c, mobile.TopBarOptions{Title: a.titles[a.tab], Large: true})
		// Keyed by its tab, so that each screen keeps its own scroll.
		ui.Box(c.Key(a.tab)).Grow(1).Basis(0).FillWidth().Children(func() {
			switch a.tab {
			case 0:
				a.ledgerScreen(c)
			case 1:
				a.statsScreen(c)
			case 2:
				a.meScreen(c)
			}
		})
		mobile.BottomBar(c, &a.tab, a.tabs...)
	})
	// The sheets come over everything, so they are built last.
	a.addSheet(c)
	a.detailSheet(c)
	a.confirmSheet(c, &a.confirmClear, "清空记录", "这会删掉这台设备上的全部记录，不能撤回。", "清空", a.clearAll)
	a.confirmSheet(c, &a.confirmReset, "恢复示例", "示例记录会替换掉现在的全部记录。", "恢复", a.resetSample)
}

func (a *app) clearAll() {
	a.entries = nil
	a.nextID = 0
	a.save()
}

func (a *app) resetSample() {
	a.sample(time.Now())
}

func main() {
	a := newApp()
	// Back as it was after each reload of mygo dev, and when the system
	// ended the app in the background.
	mygo.KeepState(a)
	// The system says when the connection changes: the section of 我的
	// follows it.
	mygo.Network.OnChanged(a.setNetwork)
	mygo.App.WhenReady(func() {
		a.setNetwork(mygo.Network.Status())
		if len(a.entries) == 0 {
			a.load()
		}
		if len(a.entries) == 0 {
			a.resetSample()
		}
		a.win = mygo.NewWindow(mygo.WindowOptions{
			Title:  "小样",
			Width:  400,
			Height: 820,
			// The window shows the interface MyGo draws, not a web page.
			Content: ui.View(a.view),
		})
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
