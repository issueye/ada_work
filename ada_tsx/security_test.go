//go:build !mygo_tsx_prebuilt

package tsx

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MoeForge/moejs/engine"
	"github.com/egoist/mygo/ui"
)

// --- 1) Memory cap + interrupt / exec timeout ---

func TestSecurityDefaults(t *testing.T) {
	if got := (Options{}).effectiveMemoryLimit(); got != DefaultMemoryLimit {
		t.Errorf("default memory limit = %d, want %d", got, DefaultMemoryLimit)
	}
	if got := (Options{MemoryLimit: -1}).effectiveMemoryLimit(); got != 0 {
		t.Errorf("negative memory limit = %d, want 0 (unbounded)", got)
	}
	if got := (Security{}).execTimeout(); got != DefaultExecTimeout {
		t.Errorf("default exec timeout = %s, want %s", got, DefaultExecTimeout)
	}
}

func TestSecurityExecTimeoutInterruptsDeadLoop(t *testing.T) {
	app := New(Options{
		Entry:    "main.ts",
		Modules:  map[string]string{"main.ts": `export function spin() { while (true) {} } export function ok() { return 42 }`},
		Security: Security{ExecTimeout: 100 * time.Millisecond},
		OnError:  func(err error) { t.Error(err) },
	})
	defer app.Close()
	start := time.Now()
	_, err := Call[int](app, "spin")
	if !errors.Is(err, ErrExecTimeout) {
		t.Fatalf("spin error = %v, want ErrExecTimeout", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("spin took %s, timeout did not interrupt promptly", elapsed)
	}
	// The interrupt is cleared after the turn: the realm still works.
	if got, err := Call[int](app, "ok"); err != nil || got != 42 {
		t.Fatalf("ok() after timeout = %d, %v; want 42", got, err)
	}
}

func TestSecurityExecTimeoutAtModuleLoad(t *testing.T) {
	app := New(Options{
		Source:   `while (true) {}`,
		Security: Security{ExecTimeout: 100 * time.Millisecond},
		OnError:  func(error) {},
	})
	defer app.Close()
	if err := app.Start(); !errors.Is(err, ErrExecTimeout) {
		t.Fatalf("Start error = %v, want ErrExecTimeout", err)
	}
}

func TestSecurityExecTimeoutInTimerCallback(t *testing.T) {
	errs := make(chan error, 1)
	app := New(Options{
		Entry: "main.ts",
		Modules: map[string]string{"main.ts": `
			setTimeout(() => { while (true) {} }, 0)
			export function ok() { return 1 }`},
		Security: Security{ExecTimeout: 100 * time.Millisecond},
		OnError:  func(err error) { errs <- err },
	})
	defer app.Close()
	if err := app.Start(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-errs:
		if !errors.Is(err, ErrExecTimeout) {
			t.Fatalf("timer error = %v, want ErrExecTimeout", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timer dead loop was not interrupted")
	}
	if got, err := Call[int](app, "ok"); err != nil || got != 1 {
		t.Fatalf("ok() after timer timeout = %d, %v", got, err)
	}
}

func TestSecurityCloseStopsDeadLoop(t *testing.T) {
	app := New(Options{
		Entry:   "main.ts",
		Modules: map[string]string{"main.ts": `export function spin() { while (true) {} }`},
		// No exec timeout: Close alone must stop the loop.
		Security: Security{ExecTimeout: -1},
		OnError:  func(error) {},
	})
	done := make(chan error, 1)
	go func() {
		_, err := Call[int](app, "spin")
		done <- err
	}()
	time.Sleep(150 * time.Millisecond) // let spin get going
	app.Close()
	select {
	case err := <-done:
		if !errors.Is(err, ErrSessionClosed) {
			t.Fatalf("spin error after Close = %v, want ErrSessionClosed", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Close did not stop the dead loop")
	}
}

func TestSecurityMemoryLimit(t *testing.T) {
	app := New(Options{
		Entry: "main.ts",
		Modules: map[string]string{"main.ts": `
			const keep: unknown[] = []
			export function hog() {
				for (let i = 0; i < 100000; i++) keep.push(new Array(4096).fill(i))
				return keep.length
			}`},
		MemoryLimit: 4 << 20,
		OnError:     func(error) {},
	})
	defer app.Close()
	if _, err := Call[int](app, "hog"); !errors.Is(err, engine.ErrMemoryLimit) {
		t.Fatalf("hog error = %v, want engine.ErrMemoryLimit", err)
	}
}

// --- 2) eval / Function closed by default ---

func TestSecurityDynamicCodeDeniedByDefault(t *testing.T) {
	src := `
		function attempt(fn: () => unknown): string {
			try { return "allowed:" + String(fn()) } catch (e) { return "denied:" + String(e) }
		}
		export function probe(): string[] {
			return [
				attempt(() => eval("1 + 1")),
				attempt(() => (0, eval)("1 + 1")),
				attempt(() => new Function("return 7")()),
				attempt(() => ({} as any).constructor.constructor("return 7")()),
			]
		}`
	app := New(Options{Entry: "main.ts", Modules: map[string]string{"main.ts": src}, OnError: func(err error) { t.Error(err) }})
	defer app.Close()
	got, err := Call[[]string](app, "probe")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range got {
		if !strings.HasPrefix(r, "denied:") {
			t.Errorf("dynamic code result %q, want denied", r)
		}
	}

	allowed := New(Options{
		Entry: "main.ts", Modules: map[string]string{"main.ts": src},
		Security: Security{AllowDynamicCode: true},
		OnError:  func(err error) { t.Error(err) },
	})
	defer allowed.Close()
	got, err = Call[[]string](allowed, "probe")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range got {
		if !strings.HasPrefix(r, "allowed:") {
			t.Errorf("AllowDynamicCode result %q, want allowed", r)
		}
	}
}

// --- 3) Host capabilities deny-by-default ---

func TestSecurityCapabilitiesDeniedByDefault(t *testing.T) {
	src := `
		import { clipboard, openURL, onShortcut, setTheme, toast, announce, useTheme } from "mygo/app"
		function attempt(fn: () => unknown): string {
			try { return "allowed:" + String(fn()) } catch (e) { return "denied:" + String(e) }
		}
		export function probe(): string[] {
			return [
				attempt(() => clipboard.read()),
				attempt(() => clipboard.write("x")),
				attempt(() => openURL("https://example.com")),
				attempt(() => onShortcut("Up", () => {})),
				attempt(() => setTheme("dark")),
				attempt(() => toast("hi")),
				attempt(() => announce("hi")),
				attempt(() => useTheme()),
			]
		}`
	app := New(Options{Entry: "main.ts", Modules: map[string]string{"main.ts": src}, OnError: func(err error) { t.Error(err) }})
	defer app.Close()
	got, err := Call[[]string](app, "probe")
	if err != nil {
		t.Fatal(err)
	}
	names := []string{"clipboard.read", "clipboard.write", "openURL", "onShortcut", "setTheme", "toast", "announce"}
	for i, name := range names {
		if !strings.HasPrefix(got[i], "denied:") || !strings.Contains(got[i], "capability not granted") || !strings.Contains(got[i], name) {
			t.Errorf("%s = %q, want capability-not-granted denial", name, got[i])
		}
	}
	// useTheme is read-only and always allowed.
	if got[7] != "allowed:light" && got[7] != "allowed:dark" {
		t.Errorf("useTheme = %q, want allowed light/dark", got[7])
	}
}

func TestSecurityCapabilitiesGranted(t *testing.T) {
	src := `
		import { clipboard, openURL, setTheme, toast, announce } from "mygo/app"
		export function probe(): string {
			clipboard.write("x")
			clipboard.read()
			openURL("https://example.com")
			setTheme("dark")
			toast("hi")
			announce("hi")
			return "ok"
		}`
	app := New(Options{
		Entry: "main.ts", Modules: map[string]string{"main.ts": src},
		Security: Security{Capabilities: Capabilities{Clipboard: true, OpenURL: true, Theme: true, Toast: true, Announce: true}},
		OnError:  func(err error) { t.Error(err) },
	})
	defer app.Close()
	if got, err := Call[string](app, "probe"); err != nil || got != "ok" {
		t.Fatalf("granted probe = %q, %v", got, err)
	}
}

func TestSecurityLinkURLGatedByOpenURLCapability(t *testing.T) {
	src := `
		import { Column, Link } from "mygo/ui"
		export default function App() {
			return <Column><Link url="https://example.com">Example</Link></Column>
		}`
	denied := New(Options{Source: src, OnError: func(err error) { t.Error(err) }})
	defer denied.Close()
	tt := ui.NewTester(denied.ViewFunc(), 300, 200)
	tt.Frame()
	if err := tt.Click("Example"); err != nil {
		t.Fatal(err)
	}
	if got := tt.OpenedURLs(); len(got) != 0 {
		t.Errorf("denied Link opened %v, want nothing", got)
	}

	granted := New(Options{
		Source:   src,
		Security: Security{Capabilities: Capabilities{OpenURL: true}},
		OnError:  func(err error) { t.Error(err) },
	})
	defer granted.Close()
	tt = ui.NewTester(granted.ViewFunc(), 300, 200)
	tt.Frame()
	if err := tt.Click("Example"); err != nil {
		t.Fatal(err)
	}
	if got := tt.OpenedURLs(); len(got) != 1 || got[0] != "https://example.com" {
		t.Errorf("granted Link opened %v, want [https://example.com]", got)
	}
}

// --- 4) Bind method-level allowlist ---

type secService struct{}

func (secService) Greet(name string) string { return "hi " + name }
func (secService) Secret() string           { return "s3cret" }
func (secService) DeleteAll() string        { return "gone" }

func TestSecurityBindOnlyAllowlist(t *testing.T) {
	src := `
		import { Sec } from "mygo/go"
		export function probe(): string[] {
			return [typeof (Sec as any).greet, typeof (Sec as any).secret, typeof (Sec as any).deleteAll,
				Object.keys(Sec).sort().join(","), (Sec as any).greet("Ada")]
		}`
	for _, allow := range [][]string{{"Greet"}, {"greet"}} {
		app := New(Options{Entry: "main.ts", Modules: map[string]string{"main.ts": src}, OnError: func(err error) { t.Error(err) }})
		app.BindAsOnly("Sec", secService{}, allow...)
		got, err := Call[[]string](app, "probe")
		app.Close()
		if err != nil {
			t.Fatalf("allow %v: %v", allow, err)
		}
		want := []string{"function", "undefined", "undefined", "greet", "hi Ada"}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("allow %v: probe[%d] = %q, want %q (all %v)", allow, i, got[i], want[i], got)
			}
		}
	}
}

func TestSecurityBindOnlyRejectsBadAllowlist(t *testing.T) {
	app := New(Options{Source: `export default function App() { return null }`})
	defer app.Close()
	for _, tc := range []struct {
		name string
		fn   func()
	}{
		{"empty", func() { app.BindOnly(secService{}) }},
		{"unknown method", func() { app.BindOnly(secService{}, "Nope") }},
		{"wrong case", func() { app.BindOnly(secService{}, "GREET") }},
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("BindOnly %s did not panic", tc.name)
				}
			}()
			tc.fn()
		}()
	}
}

// --- 5) Module path containment ---

func TestSecurityModulePathEscapeFromModules(t *testing.T) {
	for _, spec := range []string{"../secret.ts", `..\\secret.ts`, "/secret.ts", "sub/../../secret.ts"} {
		app := New(Options{
			Entry: "main.ts",
			Modules: map[string]string{
				"main.ts":   `import { x } from "` + spec + `"; export const y = x`,
				"secret.ts": `export const x = 1`,
			},
			OnError: func(error) {},
		})
		err := app.Start()
		app.Close()
		if !errors.Is(err, ErrModulePathEscape) {
			t.Errorf("import %q: Start error = %v, want ErrModulePathEscape", spec, err)
		}
	}
}

func TestSecurityModulePathEscapeFromDir(t *testing.T) {
	root := t.TempDir()
	plugin := filepath.Join(root, "plugin")
	if err := os.MkdirAll(filepath.Join(plugin, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(p, src string) {
		t.Helper()
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(root, "secret.ts"), `export const x = "secret"`)
	write(filepath.Join(plugin, "util.ts"), `export const u = 7`)
	write(filepath.Join(plugin, "sub", "a.ts"), `import { u } from "../util.ts"; export const a = u + 1`)

	// Legitimate ../ that stays inside the root works.
	write(filepath.Join(plugin, "main.ts"), `import { a } from "./sub/a.ts"; export function get() { return a }`)
	app := New(Options{Dir: plugin, Entry: "main.ts", OnError: func(err error) { t.Error(err) }})
	if got, err := Call[int](app, "get"); err != nil || got != 8 {
		t.Errorf("in-root ../ import = %d, %v; want 8", got, err)
	}
	app.Close()

	// Escaping ../ is refused even though the file exists.
	write(filepath.Join(plugin, "main.ts"), `import { x } from "../secret.ts"; export const y = x`)
	app = New(Options{Dir: plugin, Entry: "main.ts", OnError: func(error) {}})
	if err := app.Start(); !errors.Is(err, ErrModulePathEscape) {
		t.Errorf("escaping import Start error = %v, want ErrModulePathEscape", err)
	}
	app.Close()

	// BuildBundle applies the same containment at packaging time.
	if _, err := BuildBundle(BuildOptions{Dir: plugin, Entry: "main.ts"}); !errors.Is(err, ErrModulePathEscape) {
		t.Errorf("BuildBundle error = %v, want ErrModulePathEscape", err)
	}

	// A symlink inside the root pointing out is refused.
	if err := os.Symlink(filepath.Join(root, "secret.ts"), filepath.Join(plugin, "link.ts")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	write(filepath.Join(plugin, "main.ts"), `import { x } from "./link.ts"; export const y = x`)
	app = New(Options{Dir: plugin, Entry: "main.ts", OnError: func(error) {}})
	if err := app.Start(); !errors.Is(err, ErrModulePathEscape) {
		t.Errorf("symlink import Start error = %v, want ErrModulePathEscape", err)
	}
	app.Close()
}

func TestSecurityDynamicImportEscape(t *testing.T) {
	app := New(Options{
		Entry: "main.ts",
		Modules: map[string]string{
			"main.ts":   `export async function load() { const m = await import("../secret.ts"); return m.x }`,
			"secret.ts": `export const x = 1`,
		},
		OnError: func(error) {},
	})
	defer app.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := CallAsync[int](ctx, app, "load"); err == nil || !strings.Contains(err.Error(), "escapes the module root") {
		t.Fatalf("dynamic import escape error = %v, want module-root escape", err)
	}
}

// --- 6) Dispatch caller identity bound on the Go side ---

func TestSecurityDispatchCallerIdentity(t *testing.T) {
	type call struct {
		caller string
		method string
		args   []any
	}
	var calls []call
	handler := func(_ context.Context, caller CallerIdentity, method string, args []any) (any, error) {
		calls = append(calls, call{caller.PluginID(), method, args})
		return map[string]any{"ok": true, "method": method}, nil
	}
	authorize := func(caller CallerIdentity, method string) bool {
		return caller.PluginID() == "plugin-a" && method == "bots.list"
	}
	src := `
		import { host } from "mygo/go"
		export async function probe(): Promise<string[]> {
			const out: string[] = []
			// Forged identity in the arguments must not become the caller.
			const r = await (host as any).dispatch("bots.list", { pluginId: "evil", caller: "evil" })
			out.push("list:" + String(r.ok) + ":" + String(r.method))
			try {
				await (host as any).dispatch("bots.delete")
				out.push("delete:allowed")
			} catch (e) {
				out.push("delete:denied:" + String(e))
			}
			return out
		}`
	app := New(Options{Entry: "main.ts", Modules: map[string]string{"main.ts": src}, OnError: func(err error) { t.Error(err) }})
	defer app.Close()
	app.BindDispatch("host", NewCallerIdentity("plugin-a"), handler, DispatchOptions{Authorize: authorize})

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	got, err := CallAsync[[]string](ctx, app, "probe")
	if err != nil {
		t.Fatal(err)
	}
	if got[0] != "list:true:bots.list" {
		t.Errorf("dispatch list = %q", got[0])
	}
	if !strings.HasPrefix(got[1], "delete:denied:") || !strings.Contains(got[1], "capability not granted") {
		t.Errorf("dispatch delete = %q, want capability denial", got[1])
	}
	if len(calls) != 1 {
		t.Fatalf("handler calls = %v, want exactly the authorized one", calls)
	}
	if calls[0].caller != "plugin-a" {
		t.Errorf("handler caller = %q, want Go-bound plugin-a (JS forged %v)", calls[0].caller, calls[0].args)
	}
	if calls[0].method != "bots.list" {
		t.Errorf("handler method = %q", calls[0].method)
	}
}

func TestSecurityBindDispatchRejectsUnboundCaller(t *testing.T) {
	app := New(Options{Source: `export default function App() { return null }`})
	defer app.Close()
	handler := func(context.Context, CallerIdentity, string, []any) (any, error) { return nil, nil }
	for _, tc := range []struct {
		name string
		fn   func()
	}{
		{"zero caller", func() { app.BindDispatch("host", CallerIdentity{}, handler) }},
		{"empty plugin id", func() { app.BindDispatch("host", NewCallerIdentity(""), handler) }},
		{"nil handler", func() { app.BindDispatch("host", NewCallerIdentity("p"), nil) }},
		{"empty name", func() { app.BindDispatch("", NewCallerIdentity("p"), handler) }},
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("BindDispatch %s did not panic", tc.name)
				}
			}()
			tc.fn()
		}()
	}
}

// --- Resource limits (批2: nodes/handlers/subscriptions/timers) ---

func TestSecurityLimitsTimersAndSubscriptions(t *testing.T) {
	app := New(Options{
		Entry: "main.ts",
		Modules: map[string]string{"main.ts": `
			import { onEvent } from "mygo/go";
			export function timers() {
				let ok = 0;
				for (let i = 0; i < 5; i++) {
					try { setInterval(() => {}, 100000); ok++ } catch (e) { return ok + ":" + String(e) }
				}
				return ok + ":unbounded";
			}
			export function subs() {
				let ok = 0;
				for (let i = 0; i < 5; i++) {
					try { onEvent("x", () => {}); ok++ } catch (e) { return ok + ":" + String(e) }
				}
				return ok + ":unbounded";
			}`},
		Security: Security{Limits: Limits{MaxTimers: 2, MaxSubscriptions: 3}},
		OnError:  func(err error) { t.Error(err) },
	})
	defer app.Close()
	got, err := Call[string](app, "timers")
	if err != nil || !strings.HasPrefix(got, "2:") || !strings.Contains(got, "limit exceeded") {
		t.Fatalf("timers = %q, %v; want 2 then limit error", got, err)
	}
	got, err = Call[string](app, "subs")
	if err != nil || !strings.HasPrefix(got, "3:") || !strings.Contains(got, "limit exceeded") {
		t.Fatalf("subs = %q, %v; want 3 then limit error", got, err)
	}
}

func TestSecurityLimitsNodes(t *testing.T) {
	var errs []error
	app := New(Options{
		Entry: "main.tsx",
		Modules: map[string]string{"main.tsx": `
			import { Column, Text } from "mygo/ui";
			export default function App() {
				const rows = [];
				for (let i = 0; i < 50; i++) rows.push(<Text>row</Text>);
				return <Column>{rows}</Column>;
			}`},
		Security: Security{Limits: Limits{MaxNodes: 10}},
		OnError:  func(err error) { errs = append(errs, err) },
	})
	defer app.Close()
	page := ui.NewTester(app.ViewFunc(), 300, 200)
	page.Frame()
	texts := page.Texts()
	page.Close()
	found := false
	for _, err := range errs {
		if strings.Contains(err.Error(), ErrLimitExceeded.Error()) {
			found = true
		}
	}
	if !found {
		t.Fatalf("node limit should surface ErrLimitExceeded, errs=%v texts=%v", errs, texts)
	}
}
