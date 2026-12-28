# Writing Applications in TSX

The module `github.com/egoist/mygo-tsx` (package `tsx`) lets you write MyGo
native UI applications in TypeScript/TSX
powered by [moejs](https://github.com/MoeForge/moejs) — a pure-Go, zero-cgo
JavaScript/TypeScript bytecode VM — directly driving MyGo's retained native UI
engine (`package ui`).

There is **no webview**, **no virtual DOM**, **no JSON serialization** on the UI
or signal path, and **no Node/Bun runtime dependency**. Apps that do not import
`github.com/egoist/mygo-tsx` pay nothing for it: it is a module of its own,
built on MyGo's public API.

## When to Use TSX Instead of Pure Go

Pure Go with `package ui` and TSX with `package tsx` render to the exact same
native GPU UI tree, so choosing between them is about workflow and tradeoffs:

**Reach for TSX when:**
- **You want instant UI iteration.** During `mygo dev`, saving a `.tsx` file
  recompiles it in milliseconds and hot-reloads the view in place without
  recompiling or restarting the Go binary.
- **Your UI has deep, component-heavy layouts.** Declarative JSX with props,
  `<Show>`, and `<For>` is often easier to read and refactor than deeply nested
  Go builder closures (`ui.Column().Style(...).Children(func() { ... })`).
- **Your team (or coding agent) thinks in TypeScript/React/Solid.** Frontend
  developers can author native MyGo interfaces with familiar signals, JSX, and
  TypeScript types (`@egoist/mygo-tsx-types`) while keeping business logic,
  concurrency, and system APIs in Go.
- **You want web-style ergonomics without a webview.** You get JSX and
  TypeScript with native GPU rendering, instant startup, and low memory—no
  WKWebView, WebKitGTK, or WebView2 process.
- **You need scriptable or dynamically loaded UI.** Because the UI runs in an
  embedded pure-Go bytecode VM, apps can load or reload views and extensions
  without recompiling the host binary.

**Stick with pure Go (`package ui`) when:**
- **Minimal binary size is the top priority** and you do not want to link the
  `moejs` bytecode VM.
- **You prefer one language end-to-end** with Go's compiler, refactorings, and
  profiler covering both logic and views.
- **You have tight per-frame/per-pixel drawing loops** where calling directly
  into Go `ui.Painter` avoids JS call overhead (though you can still embed that
  Go widget inside a TSX view with `app.Component`).

Both approaches also mix freely in a single application: `<Canvas>` exposes
`ui.Painter` directly in TSX, and any Go widget package (`ui/editor`,
`ui/richtext`, `ui/chart`, `ui/markdown`, `plugins/terminal`, `ui/shader`) can
be embedded as a TSX tag via `app.Component` without bloating apps that don't
import them.

## Quick Start

Create a new TSX project with `mygo-tsx init`:

```sh
go run github.com/egoist/mygo-tsx/cmd/mygo-tsx@latest init my-app
cd my-app
go tool mygo dev            # develop: the TSX in app/ reloads as you save it
go test                     # test the TSX view without a window
go tool mygo-tsx build      # package the app, the TSX precompiled
```

The project has MyGo's CLI (`go tool mygo`) and `mygo-tsx` as Go tools.
MyGo's CLI runs and packages the app as for any MyGo app; `mygo-tsx` adds what
TSX needs: it precompiles the TSX into bytecode for release builds and writes
the TypeScript declarations of what Go binds. By convention the sources are in
`app/`, with `App.tsx` (or `main.tsx`, `index.tsx`) the entry.

```go
package main

import (
	"log"

	"github.com/egoist/mygo"
	tsx "github.com/egoist/mygo-tsx"
)

func main() {
	app := tsx.New()

	mygo.App.WhenReady(func() {
		mygo.NewWindow(mygo.WindowOptions{
			Title:   "Counter",
			Width:   360,
			Height:  260,
			Content: app.View(),
		})
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
```

```tsx
// app/App.tsx
import { Column, Row, Text, Button, PrimaryButton, createSignal, onShortcut } from "mygo/ui"

export default function App() {
  const [count, setCount] = createSignal(0)
  onShortcut("Up", () => setCount(n => n + 1))
  onShortcut("Down", () => setCount(n => n - 1))

  return (
    <Column style={{ width: "fill", height: "fill", align: "center", justify: "center", gap: 16 }}>
      <Text style={{ fontSize: 56, fontWeight: "bold" }}>{count()}</Text>
      <Row style={{ gap: 8 }}>
        <Button label="Decrement" style={{ width: 44 }} onClick={() => setCount(n => n - 1)}>−</Button>
        <Button disabled={count() === 0} onClick={() => setCount(0)}>Reset</Button>
        <PrimaryButton label="Increment" style={{ width: 44 }} onClick={() => setCount(n => n + 1)}>+</PrimaryButton>
      </Row>
    </Column>
  )
}
```

## Why It Runs at Near-Go Speed

1. **Zero Virtual DOM.** Components run once to mount retained native
   `ui.Element` nodes directly onto Go's layout & GPU rendering tree.
2. **Unified Go Reactive Graph.** `createSignal`, `createMemo`, and
   `createEffect` are backed directly by `ui.Signal`, `ui.Memo`, and
   `ui.Effect`. Updating a signal wakes only the single bound property or text
   node that read it.
3. **Fine-Grained TSX Compiler.** Static props and static styles parse once at
   mount time; dynamic expressions (`{count()}`, `disabled={count() === 0}`,
   `style={{ color: active() ? "accent" : "text" }}`) compile to per-property
   reactive getters.
4. **Native Pseudo-States & GPU Rendering.** `hover`, `pressed`, `focused`,
   `disabled`, layout, scrolling, animations, text shaping, and Metal/D3D11/
   Vulkan/GL rendering execute 100% in Go — zero JavaScript runs on hover,
   resize, scroll, or idle frames.
5. **Precompiled Module Cache.** `.tsx`/`.ts` files are transpiled once with
   exact 1-to-1 line number preservation and compiled to immutable `moejs`
   bytecode cached by content hash.

## Calling Go from TypeScript

### Services (`app.Bind` / `app.BindAs`)

```go
type Greeter struct{}

// Synchronous: runs directly in Go at near-native speed (~sub-microsecond).
func (Greeter) Greet(name string) string {
	return "Hello, " + name
}

// Asynchronous: leading context.Context runs on a goroutine and returns a
// JS Promise, auto-canceled when the window closes.
func (Greeter) FetchProfile(ctx context.Context, id int) (Profile, error) {
	...
}

app.Bind(Greeter{})
```

```tsx
import { Greeter } from "mygo/go"

const msg = Greeter.greet("MyGo")             // synchronous
const profile = await Greeter.fetchProfile(1) // non-blocking Promise
```

### Fast Standalone Functions (`app.Func`, `tsx.BindFunc1`, `tsx.BindFunc2`)

```go
tsx.BindFunc2(app, "add", func(a, b int) int { return a + b })
```

### Shared Reactive Signals (`tsx.BindSignal`)

Go and TSX share the exact same `*ui.Signal[T]`:

```go
count := ui.NewSignal(0)
tsx.BindSignal(app, "count", count)
// Later from Go: count.Set(100) -> updates TSX <Text> in the same frame!
```

```tsx
import { useSignal } from "mygo/go"
const [count, setCount] = useSignal<number>("count")
```

### Bidirectional Events (`app.Emit` / `onEvent` / `emit` / `app.On`)

```go
app.Emit("progress", map[string]any{"pct": 75}) // safe from any goroutine
unsub := app.On("saved", func(payload any) { ... })
```

```tsx
import { onEvent, emit } from "mygo/go"
onEvent("progress", (p) => setPct(p.pct))
emit("saved", { id: 1 })
```

### Custom Drawing (`<Canvas>`, `onDraw`, `createPath`)

Every element supports `onDraw={(p, rect) => ...}` (and `<Canvas>` as a
shorthand) backed directly by MyGo's GPU `ui.Painter` and `ui.Path`:

```tsx
import { Canvas, createPath } from "mygo/ui"

const wave = createPath().moveTo(0, 60).quadTo(80, 10, 160, 60)

export function Sparkline() {
  return (
    <Canvas
      style={{ width: 160, height: 80 }}
      onDraw={(p, r) => {
        p.fill(r.x, r.y, r.width, r.height, "surface", 8)
        p.strokePath(wave, 2, "accent")
        p.fillCircle(r.x + r.width - 12, r.y + 60, 4, "accent")
      }}
    />
  )
}
```

### Embedding Go Widgets & Shaders (`app.Component` / `tsx.TypedComponent`)

Any optional Go widget package (`ui/editor`, `ui/richtext`, `ui/chart`,
`ui/markdown`, `plugins/terminal`, `ui/shader`, or your own `ui.Painter`
component) can be exposed to TSX as a first-class tag without bloating apps that
don't import it:

```go
type EditorProps struct {
	Value    string `json:"value,omitempty"`
	Language string `json:"language,omitempty"`
}

tsx.TypedComponent[EditorProps](app, "CodeEditor", func(p tsx.Props) {
	ed := editor.New(p.StringSignal("value", ""), editor.Options{
		Language: p.String("language"),
	})
	p.ApplyCommon(ed)
})
```

`mygo-tsx generate` emits strongly-typed JSX props for `CodeEditor` under
`"mygo/go"`:

```tsx
import { CodeEditor } from "mygo/go"

<CodeEditor value={source} language="go" style={{ grow: 1, width: "fill" }} />
```

## Running TypeScript & Calling TS from Go

```go
// Call any exported TS function (sync, marshals directly to Go type T):
sum, err := tsx.Call[int](app, "add", 20, 22)

// Await an async TS function returning a Promise:
res, err := tsx.CallAsync[string](ctx, app, "loadGreeting", "World")

// Evaluate an arbitrary TS/TSX expression:
val, err := tsx.Eval[int](app, "expr.ts", `const x: number = 21; x * 2`)
```

### Sessions

Each mounted view (`app.View`, `app.ViewFunc`) runs in a JavaScript runtime
of its own, which closes with the view. `app.Start()` loads the entry module
in a headless runtime that lives until `app.Close()`: its timers, async Go
calls and `onEvent` handlers keep running with no window open. `Call`,
`CallAsync` and `Eval` reach that headless runtime once it runs, also while
views are mounted; without `Start`, they reach the first mounted view, or
start the headless runtime when none is.

Runtimes don't share module state. Keep what must outlive a panel in the
started runtime, and share it with views through Go: a signal bound with
`tsx.BindSignal`, events (`app.Emit` / `onEvent`, `emit` / `app.On`), or a Go
function that calls into the started runtime with `tsx.Call`.

```go
app := tsx.New(tsx.Options{Entry: "main.ts"})
if err := app.Start(); err != nil { // background logic, until app.Close()
	log.Fatal(err)
}
panel := app.View("panel.tsx") // a runtime of its own, per mount
```

## TypeScript Definitions (`.d.ts`)

Install `@egoist/mygo-tsx-types` as a dev dependency for JSX, `"mygo/ui"`,
`"mygo/app"`, and base `"mygo/go"` types:

```sh
bun add -d @egoist/mygo-tsx-types
```

```json
// tsconfig.json
{
  "compilerOptions": {
    "jsx": "preserve",
    "types": ["@egoist/mygo-tsx-types"]
  }
}
```

`mygo-tsx generate` writes `app/mygo.d.ts`, augmenting `"mygo/go"` with your
app's own bound Go services, functions, signals and components:

```sh
go tool mygo-tsx generate
```

It builds the app and runs it with `MYGO_TSX_GENERATE`, where package `tsx`
writes the declarations as the app binds, and with MyGo's `MYGO_GENERATE`,
which makes `mygo.App.Run` return before opening a window, so it works on a
machine without a display. In development (`mygo dev`, `go run`) the app also
writes them as its first view mounts, so they follow the bindings as `mygo dev`
rebuilds it. A test can call `app.WriteTypes(path)`.

Type generation is excluded from production builds (`-tags mygo_noinspector`),
so no type-generation code is linked into release binaries.

## Bytecode Prebuilding (`.moebc`)

Release builds run TSX precompiled into compact, verified binary moejs bytecode
(`.moebc`), with **zero runtime TSX transpilation, TypeScript parsing, or
bytecode compilation**.

### `mygo-tsx build`

```sh
go tool mygo-tsx build [-dir app] [-entry App.tsx] [mygo build flags]
```

1. Precompiles the whole TSX/TypeScript module graph in `app/` (including
   `EarlyExports` variants for cyclic imports) into bytecode, stripping source
   text while keeping `file:line:col` line tables for stack traces.
2. Writes it into the main package for the length of the build, with a Go file
   that embeds it and calls `tsx.SetPrebuilt(...)` (`mygo_tsx_bytecode.go` and
   `mygo_tsx_bytecode.moebc`, removed afterwards).
3. Runs MyGo's `mygo build` with the other arguments (`-platform web`,
   `-platform ios`…) and `GOFLAGS=-tags=mygo_tsx_prebuilt`, which leaves
   `moejs/syntax`, `moejs/compiler` and the TSX transpiler out of the app
   (about 1 MB smaller).

The MyGo CLI is `go tool mygo` when the module has it as a tool, else `mygo` on
the `PATH`; `MYGO_CLI` names another.

### In development

- On a computer (`go tool mygo dev`, `go run`, `go test`), `tsx.New()` reads
  `app/` from disk, and reloads it in place as it changes.
- On a phone or in a browser the app cannot read `app/`: embed the bytecode
  into the main package first, and keep it up to date while you work:

  ```sh
  go tool mygo-tsx bytecode -embed -watch &   # rebuilds as the TSX changes
  go tool mygo dev -platform ios              # or android, or -web
  ```

  `mygo dev` follows embedded files, so it rebuilds and relaunches the app as
  the bytecode changes. On a computer the sources in `app/` still win over the
  embedded bytecode in development; add the two files to `.gitignore`.

### Manual / `go generate` Prebuilding

You can also precompile a `.moebc` bundle directly with the CLI or Go API:

```sh
go tool mygo-tsx bytecode -dir app -entry App.tsx -o app.moebc
go build -tags mygo_tsx_prebuilt,mygo_noinspector -ldflags "-s -w -X github.com/egoist/mygo.production=1" .
```

```go
//go:embed app.moebc
var appBytecode []byte

app := tsx.New(tsx.Options{Bytecode: appBytecode})
```

## Hot Reload in Development

Hot reload is enabled automatically in development:
- With `mygo dev` or `go run`, edits under `app/` (or `Options.Dir`) recompile
  in milliseconds and remount the native UI in place without restarting Go,
  whenever `mygo.IsDev()` is true.
- `MYGO_TSX_BYTECODE` names a `.moebc` file to run and reload as it changes
  instead, which `mygo-tsx bytecode -watch -o <file>` keeps up to date.
- Syntax or runtime errors render in an inline native UI error view and recover
  automatically once fixed.
