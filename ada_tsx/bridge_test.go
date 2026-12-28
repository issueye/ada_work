//go:build !mygo_tsx_prebuilt

package tsx

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/MoeForge/moejs/engine"
	"github.com/egoist/mygo/ui"
	"github.com/issueye/ada_tsx/internal/wait"
)

type testItem struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

type mathService struct{}

func (mathService) Add(a, b int) int { return a + b }

func (mathService) Divide(a, b float64) (float64, error) {
	if b == 0 {
		return 0, errors.New("divide by zero")
	}
	return a / b, nil
}

func (mathService) EchoBytes(data []byte) []byte {
	out := make([]byte, len(data))
	for i, b := range data {
		out[i] = b ^ 0xFF
	}
	return out
}

func (mathService) MakeItems(names ...string) []testItem {
	out := make([]testItem, len(names))
	for i, n := range names {
		out[i] = testItem{ID: i + 1, Name: n}
	}
	return out
}

func (mathService) SlowDouble(ctx context.Context, n int) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	return n * 2, nil
}

func (mathService) FailAsync(ctx context.Context) (string, error) {
	return "", errors.New("async boom")
}

func TestGoTSBridgeSyncAndAsync(t *testing.T) {
	app := New(Options{
		Source: `
import { mathService, fastMul, rawAdd, useSignal, onEvent, emit } from "mygo/go"

export function runSync() {
  const sum = mathService.add(10, 32)
  const mul = fastMul(6, 7)
  const raw = rawAdd(100, 23)
  const items = mathService.makeItems("alpha", "beta")
  const enc = mathService.echoBytes(new Uint8Array([0x00, 0x0F, 0xFF]))
  let divErr = ""
  try {
    mathService.divide(1, 0)
  } catch (e: any) {
    divErr = e.message
  }
  return {
    sum,
    mul,
    raw,
    items,
    enc: Array.from(enc),
    divErr,
  }
}

export async function runAsync(n: number): Promise<number> {
  const a = await mathService.slowDouble(n)
  const b = await mathService.slowDouble(a)
  return b
}

export async function runAsyncErr(): Promise<string> {
  return await mathService.failAsync()
}

export function bumpShared(): number {
  const [n, setN] = useSignal<number>("shared")
  setN(v => v + 5)
  return n()
}

let lastEvent = ""
onEvent<string>("ping", (msg) => {
  lastEvent = "got:" + msg
  emit("pong", lastEvent)
})

export function getLastEvent(): string {
  return lastEvent
}
`,
	})
	defer app.Close()

	app.Bind(mathService{})
	BindFunc2(app, "fastMul", func(a, b int) int { return a * b })
	app.Func("rawAdd", NativeFunc(func(_ *engine.Realm, _ engine.Value, args []engine.Value) (engine.Value, error) {
		a, _ := valueToInt(engine.Arg(args, 0))
		b, _ := valueToInt(engine.Arg(args, 1))
		return engine.Int64Value(int64(a + b)), nil
	}))

	shared := ui.NewSignal(10)
	BindSignal(app, "shared", shared)

	if err := app.Start(); err != nil {
		t.Fatalf("app.Start: %v", err)
	}

	// 1. Sync calls (service methods, variadic, structs, Uint8Array, error throw, generic BindFunc2, raw NativeFunc)
	type syncRes struct {
		Sum    int        `json:"sum"`
		Mul    int        `json:"mul"`
		Raw    int        `json:"raw"`
		Items  []testItem `json:"items"`
		Enc    []int      `json:"enc"`
		DivErr string     `json:"divErr"`
	}
	res, err := Call[syncRes](app, "runSync")
	if err != nil {
		t.Fatalf("Call(runSync): %v", err)
	}
	if res.Sum != 42 || res.Mul != 42 || res.Raw != 123 {
		t.Fatalf("unexpected arithmetic results: %+v", res)
	}
	if len(res.Items) != 2 || res.Items[0].Name != "alpha" || res.Items[1].ID != 2 {
		t.Fatalf("unexpected items: %+v", res.Items)
	}
	if !bytes.Equal([]byte{byte(res.Enc[0]), byte(res.Enc[1]), byte(res.Enc[2])}, []byte{0xFF, 0xF0, 0x00}) {
		t.Fatalf("unexpected Uint8Array roundtrip: %v", res.Enc)
	}
	if !strings.Contains(res.DivErr, "divide by zero") {
		t.Fatalf("expected divide by zero error, got %q", res.DivErr)
	}

	// 2. Async Go method (context.Context -> Promise) called from async TS function
	ctx := wait.Context(t)
	doubled, err := CallAsync[int](ctx, app, "runAsync", 7)
	if err != nil {
		t.Fatalf("CallAsync(runAsync): %v", err)
	}
	if doubled != 28 {
		t.Fatalf("runAsync(7) = %d, want 28", doubled)
	}

	// 3. Async error rejection
	if _, err := CallAsync[string](ctx, app, "runAsyncErr"); err == nil || !strings.Contains(err.Error(), "async boom") {
		t.Fatalf("expected async boom error, got %v", err)
	}

	// 4. Shared Go <-> TS reactive signal
	got, err := Call[int](app, "bumpShared")
	if err != nil {
		t.Fatalf("Call(bumpShared): %v", err)
	}
	if got != 15 || shared.Get() != 15 {
		t.Fatalf("shared signal mismatch: ts=%d go=%d want 15", got, shared.Get())
	}

	// 5. Bidirectional events (Go Emit -> TS onEvent -> TS emit -> Go On)
	pongCh := make(chan any, 1)
	unsub := app.On("pong", func(payload any) { pongCh <- payload })
	defer unsub()

	app.Emit("ping", "hello") // the headless session's loop delivers it
	if p := wait.For(t, "pong event from TS", pongCh); p != "got:hello" {
		t.Fatalf("pong payload = %v, want got:hello", p)
	}

	// 6. Eval arbitrary TypeScript snippet
	ev, err := Eval[int](app, "eval.ts", `const x: number = 21; x * 2`)
	if err != nil {
		t.Fatalf("Eval: %v", err)
	}
	if ev != 42 {
		t.Fatalf("Eval = %d, want 42", ev)
	}
}

func TestMultiModuleImports(t *testing.T) {
	app := New(Options{
		Entry: "App.tsx",
		Modules: map[string]string{
			"App.tsx": `
import { formatGreeting } from "./utils/greet"
export function hello(who: string): string {
  return formatGreeting(who)
}
`,
			"utils/greet.ts": `
import { prefix } from "../constants"
export function formatGreeting(name: string): string {
  return prefix + name + "!"
}
`,
			"constants.ts": `export const prefix: string = "Hello, "`,
		},
	})
	defer app.Close()

	msg, err := Call[string](app, "hello", "MyGo")
	if err != nil {
		t.Fatalf("Call(hello): %v", err)
	}
	if msg != "Hello, MyGo!" {
		t.Fatalf("hello = %q, want %q", msg, "Hello, MyGo!")
	}
}
