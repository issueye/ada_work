package tsx

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/MoeForge/moejs/bytecode"
	"github.com/MoeForge/moejs/engine"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/issueye/ada_tsx/internal/tailwind"
	"github.com/issueye/ada_tsx/internal/tsxbc"
)

// Options configures a tsx.App.
type Options struct {
	// Bytecode provides precompiled .moebc binary bytecode (created by
	// `mygo-tsx bytecode` or tsx.BuildBundle). When set, no TSX transpilation or
	// TypeScript compilation runs at startup.
	Bytecode []byte
	// Bundle provides an already-decoded *Bundle (from DecodeBundle).
	Bundle *Bundle
	// FS provides TSX/TS/JS module files (works with embed.FS and os.DirFS).
	FS fs.FS
	// Dir is a directory on disk containing TSX/TS/JS files. When set in
	// development (mygo.IsDev()), file changes hot-reload automatically.
	Dir string
	// Entry is the entry module path (default "App.tsx", or "main.tsx" / "index.tsx").
	Entry string
	// Source provides inline TSX/TS source for single-file apps or tests.
	Source string
	// Modules provides inline/virtual modules keyed by path (e.g. "App.tsx", "utils.ts").
	Modules map[string]string
	// MemoryLimit caps each moejs realm's memory in bytes. 0 means
	// DefaultMemoryLimit; negative removes the cap (trusted code only).
	MemoryLimit int64
	// Security is the plugin sandbox configuration (exec timeout,
	// dynamic code, host capabilities). The zero value is deny-by-default.
	Security Security
	// OnError is called whenever a compilation or runtime error occurs in a view.
	OnError func(err error)
	// OnConsole intercepts console.log/warn/error/info/debug output.
	// If nil, output goes to Go's standard log package.
	OnConsole func(level, message string)
	// IconResolver resolves <Icon name="…"> to an SVG (plugin author
	// surface). The host owns the icon set; unknown names and a nil
	// resolver render empty, never crash the panel.
	IconResolver func(name string) *ui.SVG
	// ThemeSignal carries the host theme token table as JSON (the
	// same payload plugins read via useSignal("theme")). Semantic
	// class colors (bg-panel, text-muted, ...) resolve against it
	// and re-resolve when it changes. BindSignal(app, "theme", sig)
	// also wires this automatically.
	ThemeSignal *ui.Signal[string]
	// ModalGate, when set, arbitrates every Modal/AlertDialog this
	// app mounts through the host's modal coordinator: a plugin
	// asking to open queues behind whatever modal is already open
	// (host or plugin), so modal depth stays at most one. Nil
	// opens immediately, as before. SetModalGate replaces it after
	// load (hosts wire the gate once their window exists).
	ModalGate ModalGateFunc
	// ModalPriority is passed to ModalGate with each request:
	// higher queues ahead of lower (a blocking question or a
	// destructive confirm ahead of ordinary dialogs), never
	// preempting the modal already open.
	ModalPriority int
}

// ModalGateFunc requests permission to show one modal. grant is
// called (possibly synchronously, possibly later when the queue
// reaches this request) when the modal may open. cancel withdraws
// a still-queued request; release gives up the slot after the
// granted modal closes. Both are idempotent from the caller's
// side: the gate must tolerate cancel after grant and release
// after cancel as no-ops.
type ModalGateFunc func(priority int, grant func()) (cancel, release func())

type cachedModule struct {
	hash [32]byte
	mod  *compiledMod
}

// App manages a TSX/TypeScript application, its bound Go services/functions/signals,
// prebuilt or dev-compiled module cache, and active UI or headless sessions.
type App struct {
	opts       Options
	sourcesWin bool // the sources found in ./app, not the embedded bytecode (see New)

	mu             sync.RWMutex
	services       map[string]*boundService
	serviceOrder   []string
	funcs          map[string]*boundCallable
	funcOrder      []string
	signals        map[string]*boundSignal
	signalOrder    []string
	components     map[string]*boundComponent
	componentOrder []string
	eventHandlers  map[string]map[int]func(any)
	nextEventID    int

	cacheMu    sync.Mutex
	bundle     *Bundle // decoded prebuilt bundle (from Options.Bundle, Options.Bytecode, or SetPrebuilt)
	bundleErr  error
	bundleInit bool
	modCache   map[string]cachedModule
	uiMod      *bytecode.Function
	appMod     *bytecode.Function
	goMod      *bytecode.Function
	goModDirty bool

	sessions map[*session]struct{}
	primary  *session // the session Call, CallAsync and Eval reach (see ensureSession)

	// shared 是 ViewFuncProps 多实例共享 session 表(卡顿修复
	// 批5):同一 entry 的全部实例共用一个 realm,引用计数归零
	// 才关。旧口径每实例一个 session+realm(message.renderer
	// 每条助手行一个,300 行约 150 个 realm,挂载 19ms/8.8MB)。
	sharedMu  sync.Mutex
	shared    map[string]*sharedEntry
	startMu   sync.Mutex
	nextSeq   uint64
	closed    chan struct{}
	closeOnce sync.Once

	devTypesOnce sync.Once

	themeSig    *ui.Signal[string] // captured BindSignal("theme", ...)
	classOnce   sync.Once
	classEngine *tailwind.Engine

	// modalGate/modalPriority mirror Options.ModalGate so the host
	// can wire or replace the gate after load (SetModalGate);
	// read at Modal/AlertDialog mount time.
	modalGateMu   sync.Mutex
	modalGate     ModalGateFunc
	modalPriority int
}

// SetModalGate wires the host modal coordinator (see
// Options.ModalGate) after load, replacing any gate from Options.
// Already-open modals keep the slot they hold; new requests use
// the new gate. A nil gate restores immediate opening.
func (a *App) SetModalGate(gate ModalGateFunc, priority int) {
	a.modalGateMu.Lock()
	a.modalGate, a.modalPriority = gate, priority
	a.modalGateMu.Unlock()
}

// modalGateOf returns the current gate and priority.
func (a *App) modalGateOf() (ModalGateFunc, int) {
	a.modalGateMu.Lock()
	defer a.modalGateMu.Unlock()
	return a.modalGate, a.modalPriority
}

const hotReloadInterval = 100 * time.Millisecond

// New creates a new TSX application.
//
// With no options (`tsx.New()`), it loads the bytecode `mygo-tsx build`
// embedded in a production build, and otherwise the sources in ./app,
// reloaded as they change in development (`mygo dev`, `go run`).
func New(opts ...Options) *App {
	var o Options
	if len(opts) > 0 {
		o = opts[0]
	}
	// In development the sources in ./app win over bytecode embedded with
	// `mygo-tsx bytecode -embed` (for phones and browsers, which cannot
	// read them): on a computer they reload in place as they change.
	sourcesWin := false
	if o.Dir == "" && o.FS == nil && o.Source == "" && len(o.Modules) == 0 &&
		len(o.Bytecode) == 0 && o.Bundle == nil &&
		(len(Prebuilt()) == 0 || mygo.IsDev()) && os.Getenv("MYGO_TSX_BYTECODE") == "" {
		dir, entry := discoverTSXConfig()
		o.Dir = dir
		if o.Entry == "" {
			o.Entry = entry
		}
		sourcesWin = dir != ""
	}
	a := &App{
		opts:          o,
		sourcesWin:    sourcesWin,
		modCache:      make(map[string]cachedModule),
		sessions:      make(map[*session]struct{}),
		closed:        make(chan struct{}),
		modalGate:     o.ModalGate,
		modalPriority: o.ModalPriority,
	}
	a.bound()
	return a
}

// discoverTSXConfig finds the app's sources by convention: the directory
// app, in the working directory (the project's, under mygo dev and go run),
// with the entry found in it (App.tsx, main.tsx or index.tsx).
func discoverTSXConfig() (dir, entry string) {
	if fi, err := os.Stat("app"); err == nil && fi.IsDir() {
		return "app", ""
	}
	return "", ""
}

// View returns a *ui.Content ready for mygo.WindowOptions.Content.
// An optional entry module path overrides Options.Entry for multi-window apps.
func (a *App) View(entry ...string) *ui.Content {
	return ui.View(a.viewFunc(true, entry...))
}

// ViewFunc returns a native ui view function suitable for ui.View, ui.NewTester,
// or ui.Render.
func (a *App) ViewFunc(entry ...string) func() {
	return a.viewFunc(false, entry...)
}

func (a *App) viewFunc(inWindow bool, entry ...string) func() {
	return a.viewFuncProps(inWindow, nil, entry...)
}

// ViewFuncProps is ViewFunc with root props: the entry module's
// default export is called with props (converted like a dispatch
// result). Plugin hosts mount per-instance views this way
// (message.renderer: one instance per message, props are that
// message's data). 卡顿修复批5:同一 entry 的全部实例共享一个
// session/realm(模块只装载一次,组件函数逐实例调用),引用计数
// 归零才关 session;实例卸载时取消它创建的 timer/RAF。注意
// 模块级状态在实例间共享——实例私有状态放组件函数内。caller
// 仍按 retained identity key 它,props 变化重挂而非改活实例。
func (a *App) ViewFuncProps(entry string, props any) func() {
	return a.viewFuncProps(false, props, entry)
}

func (a *App) viewFuncProps(inWindow bool, props any, entry ...string) func() {
	return func() {
		var entryOverride string
		if len(entry) > 0 {
			entryOverride = entry[0]
		}
		if bcPath := a.devBytecodePath(); bcPath != "" {
			a.mountHotReloadBytecode(bcPath, entryOverride, inWindow)
			return
		}
		entryPath := a.resolveEntryName(entry...)
		if mygo.IsDev() && a.opts.Dir != "" && !a.hasPrebuilt() {
			a.mountHotReload(entryPath, inWindow)
			return
		}
		a.mountOnceProps(entryPath, inWindow, props)
	}
}

// View is a convenience one-liner creating a *ui.Content from an fs.FS and entry file.
func View(fsys fs.FS, entry string) *ui.Content {
	return New(Options{FS: fsys, Entry: entry}).View()
}

// ViewBytecode is a convenience one-liner creating a *ui.Content from prebuilt
// .moebc binary bytecode.
func ViewBytecode(data []byte) *ui.Content {
	return New(Options{Bytecode: data}).View()
}

// ViewSource is a convenience one-liner creating a *ui.Content from inline TSX source.
func ViewSource(source string) *ui.Content {
	return New(Options{Source: source}).View()
}

// ViewFuncSource returns a ui view function from inline TSX source (ideal for tests).
func ViewFuncSource(source string) func() {
	return New(Options{Source: source}).ViewFunc()
}

// devBytecodePath returns the .moebc file to load and reload as it changes, named by
// MYGO_TSX_BYTECODE (which `mygo-tsx bytecode -watch` keeps up to date), when
// this App was not given explicit inline source/bytecode.
func (a *App) devBytecodePath() string {
	if a.opts.Bundle != nil || len(a.opts.Bytecode) > 0 || a.opts.Source != "" || a.opts.Modules != nil {
		return ""
	}
	if len(Prebuilt()) > 0 || a.sourcesWin {
		return ""
	}
	return os.Getenv("MYGO_TSX_BYTECODE")
}

// hasPrebuilt reports whether this App should load prebuilt .moebc bytecode.
func (a *App) hasPrebuilt() bool {
	if a.opts.Bundle != nil || len(a.opts.Bytecode) > 0 {
		return true
	}
	if a.opts.Source == "" && a.opts.Modules == nil && !a.sourcesWin && (len(Prebuilt()) > 0 || os.Getenv("MYGO_TSX_BYTECODE") != "") {
		return true
	}
	return false
}

func (a *App) prebuiltBundle() (*Bundle, error) {
	if !a.hasPrebuilt() {
		return nil, nil
	}
	a.cacheMu.Lock()
	if a.bundleInit {
		b, err := a.bundle, a.bundleErr
		a.cacheMu.Unlock()
		return b, err
	}
	a.cacheMu.Unlock()

	var (
		b   *Bundle
		err error
	)
	switch {
	case a.opts.Bundle != nil:
		b = a.opts.Bundle
	case len(a.opts.Bytecode) > 0:
		b, err = DecodeBundle(a.opts.Bytecode)
	case len(Prebuilt()) > 0:
		b, err = loadGlobalPrebuilt()
	default:
		if p := os.Getenv("MYGO_TSX_BYTECODE"); p != "" {
			if errData, readErr := os.ReadFile(p + ".err"); readErr == nil && len(errData) > 0 {
				err = errors.New(strings.TrimSpace(string(errData)))
			} else if raw, readErr := os.ReadFile(p); readErr != nil {
				err = readErr
			} else {
				b, err = DecodeBundle(raw)
			}
		}
	}

	a.cacheMu.Lock()
	a.bundle = b
	a.bundleErr = err
	a.bundleInit = true
	a.cacheMu.Unlock()
	return b, err
}

func (a *App) mountHotReloadBytecode(bcPath, entryOverride string, inWindow bool) {
	rev := ui.NewSignal(0)
	ctx := ui.Current()
	stop := make(chan struct{})
	ui.OnCleanup(func() { close(stop) })

	interval := hotReloadInterval
	type fileStamp struct {
		mtime int64
		size  int64
		ok    bool
	}
	statFile := func(p string) fileStamp {
		fi, err := os.Stat(p)
		if err != nil {
			return fileStamp{}
		}
		return fileStamp{mtime: fi.ModTime().UnixNano(), size: fi.Size(), ok: true}
	}
	statSig := func() (fileStamp, fileStamp) {
		return statFile(bcPath), statFile(bcPath + ".err")
	}
	// Snapshot synchronously before spawning the watcher goroutine so edits
	// immediately after mount are never missed.
	last1, last2 := statSig()
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-a.closed:
				return
			case <-ticker.C:
				n1, n2 := statSig()
				if n1 != last1 || n2 != last2 {
					last1, last2 = n1, n2
					a.cacheMu.Lock()
					a.bundle = nil
					a.bundleErr = nil
					a.bundleInit = false
					a.cacheMu.Unlock()
					if ctx != nil {
						ctx.Post(func() {
							rev.Update(func(v int) int { return v + 1 })
						})
					}
				}
			}
		}
	}()

	ui.Dynamic(func() {
		_ = rev.Get()
		a.mountOnce(a.resolveEntryName(entryOverride), inWindow)
	})
}

func (a *App) resolveEntryName(entry ...string) string {
	if len(entry) > 0 && entry[0] != "" {
		return cleanModPath(entry[0])
	}
	if a.opts.Entry != "" {
		return cleanModPath(a.opts.Entry)
	}
	if b, err := a.prebuiltBundle(); err == nil && b != nil && b.Entry != "" {
		return cleanModPath(b.Entry)
	}
	if a.opts.Source != "" {
		return "App.tsx"
	}
	for _, cand := range []string{"App.tsx", "main.tsx", "index.tsx", "app.tsx", "main.ts", "index.ts"} {
		if _, err := a.readSource(cand); err == nil {
			return cand
		}
	}
	return "App.tsx"
}

func (a *App) mountHotReload(entryPath string, inWindow bool) {
	a.devTypes()
	rev := ui.NewSignal(0)
	ctx := ui.Current()
	stop := make(chan struct{})
	ui.OnCleanup(func() { close(stop) })

	interval := hotReloadInterval
	// Snapshot synchronously before spawning the watcher goroutine so edits
	// immediately after mount are never missed.
	initialSnap := snapshotDir(a.opts.Dir)
	go a.watchDir(stop, interval, initialSnap, func() {
		a.invalidateCache()
		if ctx != nil {
			ctx.Post(func() {
				rev.Update(func(v int) int { return v + 1 })
			})
		}
	})

	ui.Dynamic(func() {
		_ = rev.Get()
		a.mountOnce(entryPath, inWindow)
	})
}

type dirFileStamp struct {
	mtime int64
	size  int64
}

func (a *App) watchDir(stop <-chan struct{}, interval time.Duration, snap map[string]dirFileStamp, onChange func()) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-a.closed:
			return
		case <-ticker.C:
			next := snapshotDir(a.opts.Dir)
			if !sameSnapshot(snap, next) {
				snap = next
				onChange()
			}
		}
	}
}

func snapshotDir(dir string) map[string]dirFileStamp {
	m := make(map[string]dirFileStamp)
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		lower := strings.ToLower(p)
		if strings.HasSuffix(lower, ".d.ts") {
			return nil
		}
		ext := filepath.Ext(lower)
		if ext != ".tsx" && ext != ".ts" && ext != ".jsx" && ext != ".js" {
			return nil
		}
		if info, err := d.Info(); err == nil {
			m[p] = dirFileStamp{mtime: info.ModTime().UnixNano(), size: info.Size()}
		}
		return nil
	})
	return m
}

func sameSnapshot(a, b map[string]dirFileStamp) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func (a *App) invalidateCache() {
	a.cacheMu.Lock()
	clear(a.modCache)
	a.cacheMu.Unlock()
}

func (a *App) mountOnce(entryPath string, inWindow bool) {
	a.mountOnceProps(entryPath, inWindow, nil)
}

func (a *App) mountOnceProps(entryPath string, inWindow bool, props any) {
	if props != nil && !inWindow {
		a.mountSharedProps(entryPath, props)
		return
	}
	s, err := a.newSession(ui.Current(), false, inWindow)
	if err != nil {
		a.reportError(err)
		renderErrorView(err)
		return
	}
	ui.OnCleanup(s.close)

	if err := s.loadEntry(entryPath); err != nil {
		err = formatRuntimeError(s.r, err)
		a.reportError(err)
		renderErrorView(err)
		return
	}

	// Find root component: export default, or export function App, or export function View.
	rootFn, ok := s.export("default")
	if !ok || rootFn.IsUndefined() {
		rootFn, ok = s.export("App")
	}
	if !ok || rootFn.IsUndefined() {
		rootFn, ok = s.export("View")
	}
	if !ok || rootFn.IsUndefined() {
		return
	}
	if engine.IsCallable(rootFn) {
		var rootArgs []engine.Value
		if props != nil {
			pv, err := goToJS(s.r, props)
			if err != nil {
				a.reportError(err)
				renderErrorView(err)
				return
			}
			rootArgs = []engine.Value{pv}
		}
		res, err := s.callFn(rootFn.AsObject(), engine.Undefined(), rootArgs)
		if err != nil {
			err = formatRuntimeError(s.r, err)
			a.reportError(err)
			renderErrorView(err)
			return
		}
		if err := s.mountValue(res); err != nil {
			err = formatRuntimeError(s.r, err)
			a.reportError(err)
			renderErrorView(err)
		}
		return
	}
	if err := s.mountValue(rootFn); err != nil {
		err = formatRuntimeError(s.r, err)
		a.reportError(err)
		renderErrorView(err)
	}
}

// sharedEntry 是一份共享 session:同 entry 多实例共用。
type sharedEntry struct {
	sess   *session
	rootFn engine.Value
	refs   int
}

// instanceScope 记录一个共享实例创建的 timer/RAF,卸载时取消。
type instanceScope struct {
	timers map[int]bool
	rafs   map[int]bool
}

func (s *session) currentScope() *instanceScope {
	s.scopeMu.Lock()
	defer s.scopeMu.Unlock()
	return s.curScope
}

// withScope 在 scope 归属下跑 fn:其间创建的 timer/RAF 记到
// 该实例名下。scope 为 nil 时直跑(非共享挂载)。
func (s *session) withScope(scope *instanceScope, fn func()) {
	if scope == nil {
		fn()
		return
	}
	s.scopeMu.Lock()
	prev := s.curScope
	s.curScope = scope
	s.scopeMu.Unlock()
	defer func() {
		s.scopeMu.Lock()
		s.curScope = prev
		s.scopeMu.Unlock()
	}()
	fn()
}

func (s *session) recordTimer(id int) {
	sc := s.currentScope()
	if sc == nil {
		return
	}
	s.scopeMu.Lock()
	if sc.timers == nil {
		sc.timers = map[int]bool{}
	}
	sc.timers[id] = true
	s.scopeMu.Unlock()
}

func (s *session) recordRAF(id int) {
	sc := s.currentScope()
	if sc == nil {
		return
	}
	s.scopeMu.Lock()
	if sc.rafs == nil {
		sc.rafs = map[int]bool{}
	}
	sc.rafs[id] = true
	s.scopeMu.Unlock()
}

// cancelScope 取消实例名下全部 timer/RAF(实例卸载)。
func (s *session) cancelScope(sc *instanceScope) {
	if sc == nil {
		return
	}
	s.scopeMu.Lock()
	timers := sc.timers
	rafs := sc.rafs
	sc.timers, sc.rafs = nil, nil
	s.scopeMu.Unlock()
	s.timerMu.Lock()
	var cancels []func()
	var loops []*ui.FrameLoop
	for id := range timers {
		if c, ok := s.timers[id]; ok {
			cancels = append(cancels, c)
			delete(s.timers, id)
		}
	}
	for id := range rafs {
		if l, ok := s.rafs[id]; ok {
			loops = append(loops, l)
			delete(s.rafs, id)
		}
	}
	s.timerMu.Unlock()
	for _, c := range cancels {
		if c != nil {
			c()
		}
	}
	for _, l := range loops {
		if l != nil {
			l.Stop()
		}
	}
}

// mountSharedProps 在共享 session 里挂一个 props 实例。
func (a *App) mountSharedProps(entryPath string, props any) {
	a.sharedMu.Lock()
	if a.shared == nil {
		a.shared = map[string]*sharedEntry{}
	}
	ent := a.shared[entryPath]
	if ent == nil || ent.sess.isClosed() {
		s, err := a.newSession(ui.Current(), false, false)
		if err != nil {
			a.sharedMu.Unlock()
			a.reportError(err)
			renderErrorView(err)
			return
		}
		if err := s.loadEntry(entryPath); err != nil {
			err = formatRuntimeError(s.r, err)
			s.close()
			a.sharedMu.Unlock()
			a.reportError(err)
			renderErrorView(err)
			return
		}
		rootFn, ok := s.export("default")
		if !ok || rootFn.IsUndefined() {
			rootFn, ok = s.export("App")
		}
		if !ok || rootFn.IsUndefined() {
			rootFn, ok = s.export("View")
		}
		if !ok || rootFn.IsUndefined() {
			s.close()
			a.sharedMu.Unlock()
			return
		}
		ent = &sharedEntry{sess: s, rootFn: rootFn}
		a.shared[entryPath] = ent
	}
	ent.refs++
	s := ent.sess
	rootFn := ent.rootFn
	a.sharedMu.Unlock()

	scope := &instanceScope{}
	ui.OnCleanup(func() {
		s.cancelScope(scope)
		a.sharedMu.Lock()
		ent.refs--
		last := ent.refs <= 0
		if last && a.shared[entryPath] == ent {
			delete(a.shared, entryPath)
		}
		a.sharedMu.Unlock()
		if last {
			s.close()
		}
	})

	if !engine.IsCallable(rootFn) {
		s.withScope(scope, func() {
			if err := s.mountValue(rootFn); err != nil {
				err = formatRuntimeError(s.r, err)
				a.reportError(err)
				renderErrorView(err)
			}
		})
		return
	}
	pv, err := goToJS(s.r, props)
	if err != nil {
		a.reportError(err)
		renderErrorView(err)
		return
	}
	s.withScope(scope, func() {
		res, err := s.callFn(rootFn.AsObject(), engine.Undefined(), []engine.Value{pv})
		if err != nil {
			err = formatRuntimeError(s.r, err)
			a.reportError(err)
			renderErrorView(err)
			return
		}
		if err := s.mountValue(res); err != nil {
			err = formatRuntimeError(s.r, err)
			a.reportError(err)
			renderErrorView(err)
		}
	})
}

// sessionCountForTest 返回当前存活 session 数(基准/守卫用)。
func (a *App) sessionCountForTest() int {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return len(a.sessions)
}

func (a *App) reportError(err error) {
	if a.opts.OnError != nil {
		a.opts.OnError(err)
		return
	}
	log.Printf("tsx error: %v", err)
}

func renderErrorView(err error) {
	ui.Column().Style(
		style.Width(style.Fill),
		style.Height(style.Fill),
		style.Padding(20),
		style.Gap(10),
		style.Background(style.Palette.Background),
	).Children(func() {
		ui.Text("TSX Error").Style(
			style.FontSize(18),
			style.FontWeight(style.Bold),
			style.TextColor(style.Palette.Danger),
		)
		ui.ScrollView().Style(
			style.Grow(1),
			style.Width(style.Fill),
			style.Padding(12),
			style.Radius(6),
			style.Background(style.Palette.Surface),
			style.BorderWidth(1),
			style.BorderColor(style.Palette.Border),
		).Children(func() {
			ui.Text(err.Error()).Style(
				style.FontSize(13),
				style.TextColor(style.Palette.Text),
			).Selectable()
		})
	})
}

func formatRuntimeError(r *engine.Realm, err error) error {
	if exc, ok := errors.AsType[*engine.Exception](err); ok {
		if stack := r.StackTrace(exc.Value); stack != "" {
			return fmt.Errorf("%s", stack)
		}
		return fmt.Errorf("%s", r.DisplayString(exc.Value))
	}
	return err
}

// Start initializes a headless TypeScript/TSX runtime session (without opening
// a UI window) and loads the entry module. The session runs its timers, async
// Go calls and events until Close, and Call, CallAsync and Eval reach it, also
// while views of the App are mounted: each view runs in a runtime of its own,
// so its module state is not the started session's. Calling Start again while
// that session runs returns at once.
func (a *App) Start(entry ...string) error {
	_, err := a.ensureHeadlessSession(entry...)
	return err
}

// Close shuts down any sessions started on App and cancels in-flight async Go calls.
func (a *App) Close() {
	a.closeOnce.Do(func() {
		if a.closed != nil {
			close(a.closed)
		}
	})
	a.mu.Lock()
	sessions := make([]*session, 0, len(a.sessions))
	for s := range a.sessions {
		sessions = append(sessions, s)
	}
	a.primary = nil
	a.mu.Unlock()

	for _, s := range sessions {
		s.close()
	}
}

// ensureSession returns the session Call, CallAsync and Eval run in: the
// headless session (started by Start, or by an earlier call), else the
// earliest mounted view, else a new headless session.
func (a *App) ensureSession() (*session, error) {
	a.mu.RLock()
	p := a.primary
	a.mu.RUnlock()
	if p != nil && !p.isClosed() {
		return p, nil
	}
	return a.ensureHeadlessSession()
}

// ensureHeadlessSession returns the App's headless session, creating it and
// loading the entry module if none runs. Mounted views don't count: a view's
// runtime closes with it.
func (a *App) ensureHeadlessSession(entry ...string) (*session, error) {
	a.startMu.Lock()
	defer a.startMu.Unlock()
	a.mu.RLock()
	p := a.primary
	a.mu.RUnlock()
	if p != nil && p.headless && !p.isClosed() {
		return p, nil
	}

	s, err := a.newSession(nil, true, false)
	if err != nil {
		return nil, err
	}
	entryPath := a.resolveEntryName(entry...)
	if !a.hasPrebuilt() {
		if _, readErr := a.readSource(entryPath); readErr != nil {
			if errors.Is(readErr, ErrModulePathEscape) {
				s.close()
				return nil, readErr
			}
			return s, nil // no entry module: a session for Eval
		}
	}
	// The loop runs already: the module's timers and calls from Go wait for
	// its evaluation.
	s.headlessMu.Lock()
	err = s.loadEntry(entryPath)
	if err != nil {
		err = formatRuntimeError(s.r, err)
	}
	s.headlessMu.Unlock()
	if err != nil {
		s.close()
		return nil, err
	}
	return s, nil
}

// Call invokes an exported TypeScript function (or dotted member path like
// "math.add") and returns its result converted to a Go value.
func (a *App) Call(exportName string, args ...any) (any, error) {
	s, err := a.ensureSession()
	if err != nil {
		return nil, err
	}
	var out any
	err = s.runSync(func() error {
		v, err := s.callExport(exportName, args...)
		if err != nil {
			return err
		}
		out, err = s.r.ToGoStrict(v)
		return err
	})
	return out, err
}

// Call invokes an exported TypeScript function and decodes its return value
// directly into Go type T.
func Call[T any](a *App, exportName string, args ...any) (T, error) {
	var zero T
	s, err := a.ensureSession()
	if err != nil {
		return zero, err
	}
	var out T
	err = s.runSync(func() error {
		v, err := s.callExport(exportName, args...)
		if err != nil {
			return err
		}
		out, err = jsToGoTyped[T](s.r, v)
		return err
	})
	return out, err
}

// CallAsync invokes an exported TypeScript function (which may be async and
// return a Promise awaiting async Go functions or timers) and waits until the
// Promise settles or ctx is canceled.
func CallAsync[T any](ctx context.Context, a *App, exportName string, args ...any) (T, error) {
	var zero T
	s, err := a.ensureSession()
	if err != nil {
		return zero, err
	}
	return callAsyncPosted[T](ctx, s, exportName, args...)
}

func promiseResult(v engine.Value) (engine.PromiseState, engine.Value, bool) {
	if !v.IsObject() {
		return engine.PromisePending, engine.Undefined(), false
	}
	return v.AsObject().PromiseResult()
}

// callAsyncPosted calls the export on the session's loop (the main thread for
// a view, the headless loop otherwise) and waits for its Promise to settle.
func callAsyncPosted[T any](ctx context.Context, s *session, exportName string, args ...any) (T, error) {
	var zero T
	type result struct {
		val T
		err error
	}
	ch := make(chan result, 1)
	s.post(func() {
		v, err := s.callExport(exportName, args...)
		if err != nil {
			ch <- result{err: err}
			return
		}
		state, res, isProm := promiseResult(v)
		if !isProm {
			gv, err := jsToGoTyped[T](s.r, v)
			ch <- result{val: gv, err: err}
			return
		}
		switch state {
		case engine.PromiseFulfilled:
			gv, err := jsToGoTyped[T](s.r, res)
			ch <- result{val: gv, err: err}
			return
		case engine.PromiseRejected:
			ch <- result{err: fmt.Errorf("tsx: promise rejected: %s", valueToString(s.r, res))}
			return
		}
		thenVal, err := v.AsObject().GetProp(s.r, s.r.KeyFromGoString("then"))
		if err != nil || !engine.IsCallable(thenVal) {
			ch <- result{err: errors.New("tsx: promise missing then method")}
			return
		}
		onFulfill := s.r.NewNativeFunction(s.r.InternGoString("onFulfill"), 1, func(r *engine.Realm, _ engine.Value, a []engine.Value) (engine.Value, error) {
			gv, err := jsToGoTyped[T](r, engine.Arg(a, 0))
			ch <- result{val: gv, err: err}
			return engine.Undefined(), nil
		})
		onReject := s.r.NewNativeFunction(s.r.InternGoString("onReject"), 1, func(r *engine.Realm, _ engine.Value, a []engine.Value) (engine.Value, error) {
			ch <- result{err: fmt.Errorf("tsx: promise rejected: %s", valueToString(r, engine.Arg(a, 0)))}
			return engine.Undefined(), nil
		})
		if _, err := s.callFn(thenVal.AsObject(), v, []engine.Value{
			engine.ObjectValue(onFulfill),
			engine.ObjectValue(onReject),
		}); err != nil {
			ch <- result{err: formatRuntimeError(s.r, err)}
		}
	})
	select {
	case r := <-ch:
		return r.val, r.err
	case <-ctx.Done():
		return zero, ctx.Err()
	case <-s.ctx.Done():
		return zero, errors.New("tsx: runtime closed while awaiting promise")
	}
}

// Eval transpiles (if TSX) and executes a TypeScript/TSX script expression in
// the app's runtime, returning the result as a Go value.
// Requires a dev/full build (not available with -tags mygo_tsx_prebuilt).
func (a *App) Eval(name, source string) (any, error) {
	s, err := a.ensureSession()
	if err != nil {
		return nil, err
	}
	fn, err := compileScriptSource(name, source)
	if err != nil {
		return nil, err
	}
	var out any
	err = s.runSync(func() error {
		defer s.enterExec()()
		s.r.HoldJobs()
		v, err := s.r.RunScript(fn)
		err = s.r.ReleaseJobs(err)
		if err != nil {
			return formatRuntimeError(s.r, err)
		}
		out, err = s.r.ToGoStrict(v)
		return err
	})
	return out, err
}

// Eval compiles and runs a TypeScript/TSX script and decodes the result into T.
func Eval[T any](a *App, name, source string) (T, error) {
	var zero T
	s, err := a.ensureSession()
	if err != nil {
		return zero, err
	}
	fn, err := compileScriptSource(name, source)
	if err != nil {
		return zero, err
	}
	var out T
	err = s.runSync(func() error {
		defer s.enterExec()()
		s.r.HoldJobs()
		v, err := s.r.RunScript(fn)
		err = s.r.ReleaseJobs(err)
		if err != nil {
			return formatRuntimeError(s.r, err)
		}
		out, err = jsToGoTyped[T](s.r, v)
		return err
	})
	return out, err
}

// --- Module loading & linking (prebuilt .moebc bytecode OR dev source) ---

func isVirtualModule(spec string) bool {
	switch spec {
	case "mygo/ui", "mygo/go", "mygo/app", "mygo":
		return true
	}
	return false
}

func (a *App) linkModuleGraph(entryPath string) (*engine.ModuleGraph, *bytecode.Function, error) {
	if a.hasPrebuilt() {
		return a.linkPrebuiltGraph(entryPath)
	}
	return a.linkSourceGraph(entryPath)
}

func (a *App) linkPrebuiltGraph(entryPath string) (*engine.ModuleGraph, *bytecode.Function, error) {
	bun, err := a.prebuiltBundle()
	if err != nil {
		return nil, nil, err
	}
	if bun == nil {
		return nil, nil, errors.New("tsx: prebuilt bundle is empty")
	}
	p := cleanModPath(entryPath)
	entryMod := bun.Modules[p]
	if entryMod == nil {
		entryMod = bun.Modules[cleanModPath(bun.Entry)]
		p = cleanModPath(bun.Entry)
	}
	if entryMod == nil {
		return nil, nil, fmt.Errorf("tsx: entry module %q not found in prebuilt bytecode bundle", entryPath)
	}

	byCode := make(map[*bytecode.Function]string, len(bun.Modules))
	for name, cm := range bun.Modules {
		byCode[cm.Code] = name
	}

	resolve := func(referrer *bytecode.Function, request int) (*bytecode.Function, error) {
		spec := referrer.Module.Links.Requests[request].Specifier
		if vm := a.virtualModule(spec); vm != nil {
			return vm, nil
		}
		base := path.Dir(byCode[referrer])
		target, ok, err := resolveInBundle(bun, base, spec)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, fmt.Errorf("tsx: module %q not found in prebuilt bytecode bundle", spec)
		}
		return bun.Modules[target].Code, nil
	}

	g, err := engine.LinkModules(entryMod.Code, engine.LinkOptions{
		Resolve: resolve,
		EarlyExports: func(code *bytecode.Function) (*bytecode.Function, error) {
			name := byCode[code]
			if cm := bun.Modules[name]; cm != nil && cm.Early != nil {
				return cm.Early, nil
			}
			return nil, fmt.Errorf("tsx: prebuilt bundle missing EarlyExports variant for %q", name)
		},
		HostDefined: func(code *bytecode.Function) any { return byCode[code] },
	})
	if err != nil {
		return nil, nil, err
	}
	return g, entryMod.Code, nil
}

func resolveInBundle(bun *Bundle, baseDir, spec string) (string, bool, error) {
	raw, err := tsxbc.ResolveModPath(baseDir, spec)
	if err != nil {
		return "", false, err
	}
	for _, c := range tsxbc.ModuleCandidates(raw) {
		if _, ok := bun.Modules[c]; ok {
			return c, true, nil
		}
	}
	return "", false, nil
}

func (a *App) linkSourceGraph(entryPath string) (*engine.ModuleGraph, *bytecode.Function, error) {
	p := cleanModPath(entryPath)
	entryMod, err := a.compileModule(p)
	if err != nil {
		return nil, nil, err
	}
	resolved := map[string]*compiledMod{p: entryMod}
	byCode := map[*bytecode.Function]string{entryMod.Code: p}

	g, err := engine.LinkModules(entryMod.Code, engine.LinkOptions{
		Resolve: func(referrer *bytecode.Function, request int) (*bytecode.Function, error) {
			spec := referrer.Module.Links.Requests[request].Specifier
			if vm := a.virtualModule(spec); vm != nil {
				return vm, nil
			}
			base := path.Dir(byCode[referrer])
			target, err := a.resolveModulePath(base, spec)
			if err != nil {
				return nil, err
			}
			if existing, ok := resolved[target]; ok {
				return existing.Code, nil
			}
			cm, err := a.compileModule(target)
			if err != nil {
				return nil, err
			}
			resolved[target] = cm
			byCode[cm.Code] = target
			return cm.Code, nil
		},
		EarlyExports: func(code *bytecode.Function) (*bytecode.Function, error) {
			name := byCode[code]
			cm := resolved[name]
			if cm == nil {
				return nil, fmt.Errorf("tsx: unknown module %q for early exports", name)
			}
			return compileEarlyExports(cm)
		},
		HostDefined: func(code *bytecode.Function) any { return byCode[code] },
	})
	if err != nil {
		return nil, nil, err
	}
	return g, entryMod.Code, nil
}

func (a *App) resolveModulePath(baseDir, spec string) (string, error) {
	raw, err := tsxbc.ResolveModPath(baseDir, spec)
	if err != nil {
		return "", err
	}
	for _, c := range tsxbc.ModuleCandidates(raw) {
		if _, err := a.readSource(c); err == nil {
			return c, nil
		} else if errors.Is(err, ErrModulePathEscape) {
			return "", err // e.g. a symlink pointing out of the root
		}
	}
	return "", fmt.Errorf("tsx: module %q not found", spec)
}

func (a *App) readSource(modPath string) (string, error) {
	p, err := tsxbc.ValidateModPath(modPath)
	if err != nil {
		return "", err
	}
	if a.opts.Modules != nil {
		if src, ok := a.opts.Modules[p]; ok {
			return src, nil
		}
		if src, ok := a.opts.Modules["./"+p]; ok {
			return src, nil
		}
	}
	if a.opts.Source != "" && (p == "App.tsx" || p == cleanModPath(a.opts.Entry)) {
		return a.opts.Source, nil
	}
	if a.opts.Dir != "" {
		joined, err := tsxbc.ContainedJoin(a.opts.Dir, p)
		if err != nil {
			return "", err
		}
		data, err := os.ReadFile(joined)
		if err == nil {
			return string(data), nil
		}
	}
	if a.opts.FS != nil {
		data, err := fs.ReadFile(a.opts.FS, p)
		if err == nil {
			return string(data), nil
		}
	}
	return "", fmt.Errorf("tsx: file %q not found", p)
}

func (a *App) compileModule(modPath string) (*compiledMod, error) {
	p := cleanModPath(modPath)
	src, err := a.readSource(p)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256([]byte(src))

	a.cacheMu.Lock()
	if cached, ok := a.modCache[p]; ok && cached.hash == sum {
		a.cacheMu.Unlock()
		return cached.mod, nil
	}
	a.cacheMu.Unlock()

	ext := strings.ToLower(path.Ext(p))
	cm, err := compileSourceModule(p, src, ext)
	if err != nil {
		return nil, err
	}

	a.cacheMu.Lock()
	a.modCache[p] = cachedModule{hash: sum, mod: cm}
	a.cacheMu.Unlock()
	return cm, nil
}

func (a *App) virtualModule(spec string) *bytecode.Function {
	switch spec {
	case "mygo/ui", "mygo":
		a.cacheMu.Lock()
		defer a.cacheMu.Unlock()
		if a.uiMod == nil {
			a.uiMod = buildGlobalExportModule("mygo/ui", "__mygo_ui", uiExportNames())
		}
		return a.uiMod
	case "mygo/app":
		a.cacheMu.Lock()
		defer a.cacheMu.Unlock()
		if a.appMod == nil {
			a.appMod = buildGlobalExportModule("mygo/app", "__mygo_app", appExportNames())
		}
		return a.appMod
	case "mygo/go":
		a.cacheMu.Lock()
		defer a.cacheMu.Unlock()
		if a.goMod == nil || a.goModDirty {
			a.goMod = buildGlobalExportModule("mygo/go", "__mygo_go", a.goExportNames())
			a.goModDirty = false
		}
		return a.goMod
	}
	return nil
}

func cleanModPath(p string) string {
	return tsxbc.CleanModPath(p)
}

// --- Session: owns one engine.Realm bound to a window (or headless engine) ---

type exportHook struct {
	top   string
	keys  []engine.PropertyKey
	bound engine.ModuleBinding
	hasB  bool
}

type session struct {
	app      *App
	r        *engine.Realm
	uiCtx    *ui.Context
	headless bool
	inWindow bool

	ctx    context.Context
	cancel context.CancelFunc

	graph         *engine.ModuleGraph
	entryCode     *bytecode.Function
	entryEnv      *engine.ModuleEnv
	hooks         map[string]exportHook
	keys          propKeys
	activePainter *ui.Painter
	painterObj    *engine.Object
	pendingAsync  sync.WaitGroup

	// Event listeners for Go -> TS events (onEvent)
	evMu      sync.Mutex
	listeners map[string]map[int]*engine.Object
	nextLisID int

	// Timers & RAF tracking for clean disposal
	timerMu   sync.Mutex
	timers    map[int]func()
	nextTmrID int
	rafs      map[int]*ui.FrameLoop
	nextRafID int

	seq uint64 // creation order, to pick the next primary

	// Plugin element state (elements_plugin.go): retained scroll
	// positions by scrollKey and the inline-image bitmap cache.
	captureElement func(ui.Element)
	scrollStates   map[string]*ui.ScrollState
	bitmaps        map[string]*cachedBitmap
	bitmapSeq      int64

	// Resource limit counters (security.go Limits).
	limitMu       sync.Mutex
	limitNodes    int
	limitHandlers int
	limitSubs     int

	// Exec guard (security.go): outermost JS entry arms the turn timeout.
	execMu    sync.Mutex
	execDepth int
	execGen   uint64
	execTimer *time.Timer
	softTimer *time.Timer
	execStart time.Time

	// curScope 是当前正在挂载/回调的共享实例作用域(批5):
	// 其间创建的 timer/RAF 归该实例,实例卸载时一并取消,
	// 不随共享 session 活到引用归零。只在 UI 线程读写
	// (timer 回调经 uiCtx.Post 回 UI 线程),scopeMu 只护
	// 记录表本身。
	scopeMu  sync.Mutex
	curScope *instanceScope

	// Headless mode: headlessMu serializes everything that touches the realm
	// (calls from Go and the loop); the loop runs what post queues.
	headlessMu sync.Mutex
	queueMu    sync.Mutex
	queue      []func()
	wake       chan struct{}

	closedMu sync.Mutex
	closed   bool
}

func (a *App) newSession(uiCtx *ui.Context, headless, inWindow bool) (*session, error) {
	ctx, cancel := context.WithCancel(context.Background())
	r := engine.NewRealmWith(engine.RealmOptions{
		SharedIntrinsics:   true,
		MemoryLimit:        a.opts.effectiveMemoryLimit(),
		DisableDynamicCode: !a.opts.Security.AllowDynamicCode,
	})
	s := &session{
		app:       a,
		r:         r,
		uiCtx:     uiCtx,
		headless:  headless,
		inWindow:  inWindow,
		ctx:       ctx,
		cancel:    cancel,
		listeners: make(map[string]map[int]*engine.Object),
		hooks:     make(map[string]exportHook),
		timers:    make(map[int]func()),
		rafs:      make(map[int]*ui.FrameLoop),
	}
	if headless {
		s.wake = make(chan struct{}, 1)
	}

	// Dynamic import() support (works for both prebuilt bytecode bundles and dev source!)
	r.SetImportHooks(&engine.ImportHooks{
		Load: func(_ *engine.Realm, referrer any, specifier string) (any, error) {
			if isVirtualModule(specifier) {
				return specifier, nil
			}
			base := ""
			if refName, ok := referrer.(string); ok && refName != "" {
				base = path.Dir(refName)
			}
			if a.hasPrebuilt() {
				bun, err := a.prebuiltBundle()
				if err != nil {
					return nil, err
				}
				target, ok, err := resolveInBundle(bun, base, specifier)
				if err != nil {
					return nil, err
				}
				if !ok {
					return nil, fmt.Errorf("tsx: module %q not found", specifier)
				}
				return target, nil
			}
			return a.resolveModulePath(base, specifier)
		},
		Link: func(_ *engine.Realm, mod any) (*engine.ModuleGraph, error) {
			spec := mod.(string)
			if vm := a.virtualModule(spec); vm != nil {
				return engine.LinkModules(vm, engine.LinkOptions{})
			}
			g, _, err := a.linkModuleGraph(spec)
			return g, err
		},
	})

	s.keys.init(r)
	s.installCoreGlobals()
	s.installUIModule()
	s.installAppModule()
	s.installGoModule()

	a.mu.Lock()
	a.nextSeq++
	s.seq = a.nextSeq
	a.sessions[s] = struct{}{}
	// A headless session takes over from views: it lives until Close, while
	// a view's session closes with the view.
	if a.primary == nil || a.primary.isClosed() || (headless && !a.primary.headless) {
		a.primary = s
	}
	a.mu.Unlock()
	if headless {
		go s.runLoop()
	}
	return s, nil
}

// runLoop is a headless session's event loop: it runs the timers, async Go
// results and events that post queues, one at a time, until the session
// closes.
func (s *session) runLoop() {
	for {
		select {
		case <-s.wake:
		case <-s.ctx.Done():
			return
		}
		for {
			s.queueMu.Lock()
			q := s.queue
			s.queue = nil
			s.queueMu.Unlock()
			if len(q) == 0 {
				break
			}
			for _, fn := range q {
				s.headlessMu.Lock()
				if !s.isClosed() {
					fn()
				}
				s.headlessMu.Unlock()
			}
		}
	}
}

func (s *session) loadEntry(entryPath string) error {
	g, code, err := s.app.linkModuleGraph(entryPath)
	if err != nil {
		return err
	}
	exitExec := s.enterExecLoad()
	menv, prom, err := s.r.EvaluateGraph(g)
	if err == nil && prom != nil {
		err = s.r.ModuleEvaluationError(prom, nil)
	}
	exitExec()
	if err != nil {
		return err
	}
	s.graph = g
	s.entryCode = code
	s.entryEnv = menv
	return nil
}

func (s *session) export(name string) (engine.Value, bool) {
	if s.entryEnv == nil {
		return engine.Undefined(), false
	}
	if v, ok := s.entryEnv.GetBindingValue(name); ok && !v.IsHole() {
		return v, true
	}
	if s.graph != nil {
		if b, ok := s.graph.Binding(name); ok {
			if v, ok := s.r.GraphBinding(s.graph, b); ok && !v.IsHole() {
				return v, true
			}
		}
	}
	return engine.Undefined(), false
}

func (s *session) isClosed() bool {
	s.closedMu.Lock()
	c := s.closed
	s.closedMu.Unlock()
	return c
}

func (s *session) close() {
	s.closedMu.Lock()
	if s.closed {
		s.closedMu.Unlock()
		return
	}
	s.closed = true
	s.closedMu.Unlock()

	s.cancel()
	// Stop plugin JS still running in this realm (a dead loop must not
	// outlive Close). The interrupt is sticky; the session is discarded.
	s.r.Interrupt(ErrSessionClosed)

	s.timerMu.Lock()
	for _, cancelFn := range s.timers {
		cancelFn()
	}
	clear(s.timers)
	for _, loop := range s.rafs {
		loop.Stop()
	}
	clear(s.rafs)
	s.timerMu.Unlock()

	s.evMu.Lock()
	clear(s.listeners)
	s.evMu.Unlock()

	s.queueMu.Lock()
	s.queue = nil
	s.queueMu.Unlock()

	a := s.app
	a.mu.Lock()
	delete(a.sessions, s)
	if a.primary == s {
		a.primary = a.nextPrimaryLocked()
	}
	a.mu.Unlock()
}

// nextPrimaryLocked picks the session that takes over when the primary one
// closes: the earliest headless session still running, else the earliest
// view. a.mu must be held.
func (a *App) nextPrimaryLocked() *session {
	var best *session
	for c := range a.sessions {
		if c.isClosed() {
			continue
		}
		if best == nil || (c.headless && !best.headless) || (c.headless == best.headless && c.seq < best.seq) {
			best = c
		}
	}
	return best
}

func (s *session) post(fn func()) {
	if s.isClosed() {
		return
	}
	if s.uiCtx != nil {
		s.uiCtx.Post(func() {
			if !s.isClosed() {
				fn()
			}
		})
		return
	}
	if s.headless {
		// Queue without blocking: post runs on any goroutine, the loop's
		// own included.
		s.queueMu.Lock()
		s.queue = append(s.queue, fn)
		s.queueMu.Unlock()
		select {
		case s.wake <- struct{}{}:
		default:
		}
		return
	}
	fn()
}

func (s *session) runSync(fn func() error) error {
	if s.isClosed() {
		return errors.New("tsx: session closed")
	}
	if s.inWindow {
		var err error
		mygo.RunOnMain(func() {
			if s.isClosed() {
				err = errors.New("tsx: session closed")
				return
			}
			err = fn()
		})
		return err
	}
	s.headlessMu.Lock()
	defer s.headlessMu.Unlock()
	return fn()
}

func (s *session) callFn(fn *engine.Object, this engine.Value, args []engine.Value) (engine.Value, error) {
	defer s.enterExec()()
	s.r.HoldJobs()
	res, err := s.r.CallObject(fn, this, args)
	err = s.r.ReleaseJobs(err)
	return res, err
}

func (s *session) settlePromise(p *engine.Object, v engine.Value, reject bool) error {
	defer s.enterExec()()
	s.r.HoldJobs()
	err := s.r.SettlePromise(p, v, reject)
	return s.r.ReleaseJobs(err)
}

func (s *session) callExport(exportName string, args ...any) (engine.Value, error) {
	if s.entryEnv == nil {
		return engine.Undefined(), errors.New("tsx: no module loaded")
	}
	hk, ok := s.hooks[exportName]
	if !ok {
		parts := strings.Split(exportName, ".")
		hk = exportHook{top: parts[0]}
		if s.graph != nil {
			hk.bound, hk.hasB = s.graph.Binding(parts[0])
		}
		if len(parts) > 1 {
			hk.keys = make([]engine.PropertyKey, len(parts)-1)
			for i, p := range parts[1:] {
				hk.keys[i] = s.r.KeyFromGoString(p)
			}
		}
		s.hooks[exportName] = hk
	}

	var cur engine.Value
	var found bool
	if hk.hasB {
		cur, found = s.r.GraphBinding(s.graph, hk.bound)
	}
	if !found {
		cur, found = s.entryEnv.GetBindingValue(hk.top)
	}
	if !found || cur.IsHole() || cur.IsUndefined() {
		return engine.Undefined(), fmt.Errorf("tsx: export %q not found", exportName)
	}

	thisVal := engine.Undefined()
	for _, k := range hk.keys {
		if !cur.IsObject() {
			return engine.Undefined(), fmt.Errorf("tsx: export %q is not reachable", exportName)
		}
		thisVal = cur
		var err error
		cur, err = cur.AsObject().GetProp(s.r, k)
		if err != nil {
			return engine.Undefined(), formatRuntimeError(s.r, err)
		}
	}
	if !engine.IsCallable(cur) {
		return engine.Undefined(), fmt.Errorf("tsx: export %q is not a function", exportName)
	}

	var argBuf [4]engine.Value
	var jsArgs []engine.Value
	if len(args) <= len(argBuf) {
		jsArgs = argBuf[:len(args)]
	} else {
		jsArgs = make([]engine.Value, len(args))
	}
	for i, a := range args {
		v, err := goToJS(s.r, a)
		if err != nil {
			return engine.Undefined(), err
		}
		jsArgs[i] = v
	}

	res, err := s.callFn(cur.AsObject(), thisVal, jsArgs)
	if err != nil {
		return engine.Undefined(), formatRuntimeError(s.r, err)
	}
	return res, nil
}

func (s *session) addEventListener(event string, fn *engine.Object) int {
	s.evMu.Lock()
	defer s.evMu.Unlock()
	if s.listeners[event] == nil {
		s.listeners[event] = make(map[int]*engine.Object)
	}
	s.nextLisID++
	id := s.nextLisID
	s.listeners[event][id] = fn
	return id
}

func (s *session) removeEventListener(event string, id int) {
	s.evMu.Lock()
	defer s.evMu.Unlock()
	if m := s.listeners[event]; m != nil {
		delete(m, id)
	}
}

func (s *session) dispatchEvent(event string, payload any) {
	s.evMu.Lock()
	m := s.listeners[event]
	if len(m) == 0 {
		s.evMu.Unlock()
		return
	}
	fns := make([]*engine.Object, 0, len(m))
	for _, fn := range m {
		fns = append(fns, fn)
	}
	s.evMu.Unlock()

	val, err := goToJS(s.r, payload)
	if err != nil {
		s.app.reportError(err)
		return
	}
	for _, fn := range fns {
		if _, err := s.callFn(fn, engine.Undefined(), []engine.Value{val}); err != nil {
			s.app.reportError(formatRuntimeError(s.r, err))
		}
	}
}
