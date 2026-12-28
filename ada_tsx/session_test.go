//go:build !mygo_tsx_prebuilt

package tsx

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/issueye/ada_tsx/internal/wait"
)

// headlessSessions counts the App's running headless sessions.
func headlessSessions(a *App) int {
	a.mu.RLock()
	defer a.mu.RUnlock()
	n := 0
	for s := range a.sessions {
		if s.headless && !s.isClosed() {
			n++
		}
	}
	return n
}

// A started session keeps its state while views of the same App mount and
// unmount: Call reaches it all along, and no other headless session starts.
func TestStartedSessionOutlivesViews(t *testing.T) {
	app := New(Options{
		Entry: "main.ts",
		Modules: map[string]string{
			"main.ts":   `let n = 0; export function next() { return ++n }`,
			"panel.tsx": `import { Text } from "mygo/ui"; export default function Panel() { return <Text>Panel</Text> }`,
		},
		OnError: func(err error) { t.Error(err) },
	})
	defer app.Close()
	if err := app.Start(); err != nil {
		t.Fatal(err)
	}
	want := 0
	next := func(phase string) {
		t.Helper()
		want++
		got, err := Call[int](app, "next")
		if err != nil || got != want {
			t.Fatalf("%s: next() = %d, %v; want %d", phase, got, err, want)
		}
		if n := headlessSessions(app); n != 1 {
			t.Fatalf("%s: %d headless sessions, want 1", phase, n)
		}
	}
	next("started")
	next("started")
	for range 3 {
		page := ui.NewTester(app.ViewFunc("panel.tsx"), 300, 200)
		page.Frame()
		if !page.HasExactText("Panel") {
			t.Fatal(page.Texts())
		}
		next("mounted")
		page.Close()
		next("unmounted")
	}
	if err := app.Start(); err != nil {
		t.Fatal(err)
	}
	next("started again")

	app.Close()
	app.mu.RLock()
	left := len(app.sessions)
	app.mu.RUnlock()
	if left != 0 {
		t.Fatalf("%d sessions left after Close", left)
	}
}

// Without Start, Call reaches a mounted view's module; Start then loads its
// entry in a headless session, which Call reaches from then on.
func TestCallReachesViewUntilStart(t *testing.T) {
	app := New(Options{
		Entry: "main.ts",
		Modules: map[string]string{
			"main.ts": `export function where() { return "main" }`,
			"App.tsx": `import { Text } from "mygo/ui"
export function where() { return "view" }
export default function App() { return <Text>App</Text> }`,
		},
		OnError: func(err error) { t.Error(err) },
	})
	defer app.Close()
	page := ui.NewTester(app.ViewFunc("App.tsx"), 300, 200)
	defer page.Close()
	page.Frame()
	if got, err := Call[string](app, "where"); err != nil || got != "view" {
		t.Fatalf("before Start: where() = %q, %v; want view", got, err)
	}
	if err := app.Start(); err != nil {
		t.Fatal(err)
	}
	if got, err := Call[string](app, "where"); err != nil || got != "main" {
		t.Fatalf("after Start: where() = %q, %v; want main", got, err)
	}
	page.Close()
	if got, err := Call[string](app, "where"); err != nil || got != "main" {
		t.Fatalf("after the view closed: where() = %q, %v; want main", got, err)
	}
}

// A headless session runs its timers and events without a call from Go in
// flight, and Emit never blocks on it, however many events wait.
func TestHeadlessSessionRunsLoop(t *testing.T) {
	app := New(Options{
		Entry: "main.ts",
		Modules: map[string]string{
			"main.ts": `import { onEvent, emit } from "mygo/go"
setTimeout(() => emit("timer", "fired"), 1)
let events = 0
onEvent("ping", () => { if (++events === 1000) emit("pings", events) })`,
		},
		OnError: func(err error) { t.Error(err) },
	})
	defer app.Close()
	timer := make(chan any, 1)
	pings := make(chan any, 1)
	app.On("timer", func(p any) { timer <- p })
	app.On("pings", func(p any) { pings <- p })
	if err := app.Start(); err != nil {
		t.Fatal(err)
	}
	if p := wait.For(t, "the timer", timer); p != "fired" {
		t.Fatalf("timer payload %v", p)
	}
	emitted := make(chan struct{})
	go func() {
		for range 1000 {
			app.Emit("ping", nil)
		}
		close(emitted)
	}()
	wait.For(t, "Emit to return", emitted)
	if p := wait.For(t, "1000 events", pings); p != float64(1000) && p != int64(1000) && p != 1000 {
		t.Fatalf("pings payload %v (%T)", p, p)
	}
}
